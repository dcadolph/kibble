package main

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/dcadolph/kibble/internal/docblock"
	"github.com/dcadolph/kibble/internal/evidence"
	kplan "github.com/dcadolph/kibble/internal/plan"
	"github.com/dcadolph/kibble/internal/shell"
)

// Subcommands a tool rejects for a reason the document gives. A framework's
// tool takes commands from the reader's own app, and a checkout can build a
// different program than the one the document installs. Neither rejection says
// the document is wrong.

var (
	// reAppNotLoaded matches a tool saying it could not import the app it was
	// pointed at, capturing the app's name.
	reAppNotLoaded = regexp.MustCompile(`Could not import '([^']+)'`)
	// reGitHubAddress matches a GitHub repository inside any address a command
	// writes, raw file addresses included, capturing the owner and the name.
	reGitHubAddress = regexp.MustCompile(
		`(?:raw\.githubusercontent\.com|\bgithub\.com)[/:]([\w.-]+)/([\w.-]+)`)
	// reCallee matches code that ends in something a parenthesis would call,
	// capturing the name when it is one.
	reCallee = regexp.MustCompile(`(?:([\w$]+)|[\])])[ \t]*$`)
	// dataLangs are fence languages that hold data rather than code.
	dataLangs = map[string]bool{
		"json": true, "json5": true, "jsonc": true, "yaml": true, "yml": true, "toml": true,
	}
	// callKeywords are the words a parenthesis can follow without a call.
	callKeywords = map[string]bool{
		"if": true, "elif": true, "while": true, "for": true, "switch": true, "catch": true,
		"return": true, "in": true, "and": true, "or": true, "not": true, "with": true,
	}
)

// excusedCommand says why a rejected subcommand or flag is not the document's
// error, with the reason that goes with it. Both are empty when nothing
// excuses the line.
func excusedCommand(run *exampleRun, plan *kplan.Plan, step, line int, bins map[string]bool) (Reason, string) {
	l := run.Steps[step].Lines[line]
	if l.sig != evidence.UnknownCommand && l.sig != evidence.UnknownFlag || plan.Dir == "" {
		return "", ""
	}
	bin, _ := kplan.InvokedBinary(l.Cmd, bins)
	if bin == "" {
		return "", ""
	}
	if l.sig == evidence.UnknownCommand {
		if name := definedInPage(l, plan.Dir, run.Steps[step].Doc, bin); name != "" {
			return ReasonDependsOnUnrun,
				fmt.Sprintf("the docs define %q in a code block kibble did not run", name)
		}
		if app := appNotLoaded(run, plan, step, line); app != "" {
			return ReasonMissingFixture, fmt.Sprintf(
				"%s could not load %s, the app this line names, so its commands were not there", bin, app)
		}
	}
	if repo := installedElsewhere(plan, run.Steps[step].Doc, bin); repo != "" {
		return ReasonNoInstallRoute,
			"kibble ran a build of this checkout, and the docs install the tool from " + repo
	}
	return "", ""
}

// definedInPage returns the subcommand the tool rejected when an earlier code
// block of the same document defines it. flask's guide shows
// @app.cli.command("create-user") and then runs `flask create-user admin`,
// which works once the reader puts the code in their app. The name must be a
// whole string passed to a call, and that block or an earlier one must import
// the tool, so an unrelated quoted word excuses nothing.
func definedInPage(l lineResult, dir, doc, bin string) string {
	name := evidence.RejectedCommand(l.sigLine)
	if name == "" || l.Line == 0 || !slices.Contains(shell.ArgWordsOrFields(l.Cmd), name) {
		return ""
	}
	source, err := readDocCode(dir, doc)
	if err != nil {
		return ""
	}
	python, node := moduleImports(bin)
	imported := false
	for _, b := range docblock.CodeBlocks(source) {
		if b.Line >= l.Line {
			break
		}
		if b.Span || docblock.ShellLangs[b.Lang] || dataLangs[strings.ToLower(b.Lang)] {
			continue
		}
		code := strings.Join(b.Lines, "\n")
		imported = imported || python.MatchString(code) || node.MatchString(code)
		if imported && passedToCall(code, name) {
			return name
		}
	}
	return ""
}

// passedToCall reports whether code passes the whole string value inside the
// parentheses of a call, at any depth.
func passedToCall(code, value string) bool {
	var calls []bool
	for i := 0; i < len(code); i++ {
		switch c := code[i]; c {
		case '#':
			i = lineEnd(code, i)
		case '/':
			if strings.HasPrefix(code[i:], "//") {
				i = lineEnd(code, i)
			}
		case '\'', '"', '`':
			text, end := quoted(code, i)
			if text == value && slices.Contains(calls, true) {
				return true
			}
			i = end
		case '(':
			m := reCallee.FindStringSubmatch(code[:i])
			calls = append(calls, m != nil && !callKeywords[m[1]])
		case '[', '{':
			calls = append(calls, false)
		case ')', ']', '}':
			if len(calls) > 0 {
				calls = calls[:len(calls)-1]
			}
		}
	}
	return false
}

// lineEnd returns the index of the newline that ends the line holding i, or
// the length of code on its last line.
func lineEnd(code string, i int) int {
	if n := strings.IndexByte(code[i:], '\n'); n >= 0 {
		return i + n
	}
	return len(code)
}

// quoted returns the text of the string literal that opens at i and the index
// of its last character. A one-line string left open ends with its line.
func quoted(code string, i int) (text string, end int) {
	mark := code[i : i+1]
	if triple := strings.Repeat(mark, 3); strings.HasPrefix(code[i:], triple) {
		mark = triple
	}
	start := i + len(mark)
	for j := start; j < len(code); j++ {
		switch {
		case code[j] == '\\':
			j++
		case strings.HasPrefix(code[j:], mark):
			return code[start:j], j + len(mark) - 1
		case code[j] == '\n' && len(mark) == 1 && mark != "`":
			return "", j
		}
	}
	return "", len(code)
}

// appNotLoaded returns the app a failing line names and the tool said it could
// not import, which leaves the tool without the app's own commands. An app the
// document itself wrote should have loaded, so that failure stands.
func appNotLoaded(run *exampleRun, plan *kplan.Plan, step, line int) string {
	l := run.Steps[step].Lines[line]
	m := reAppNotLoaded.FindStringSubmatch(stripANSI(l.output))
	if m == nil || !namedInCommand(l.Cmd, m[1]) {
		return ""
	}
	module, _, _ := strings.Cut(m[1], ".")
	for _, w := range writtenBefore(run, plan, step, line) {
		for _, f := range w.Files {
			for _, part := range strings.Split(strings.TrimPrefix(f, sessionRepoDir), "/") {
				if strings.TrimSuffix(part, path.Ext(part)) == module {
					return ""
				}
			}
		}
	}
	return m[1]
}

// installedElsewhere returns the GitHub repository the document installs the
// tool from, when the session ran a build of the checkout and that repository
// is another one. infracost's README installs infracost/cli, whose setup and
// scan commands the infracost/infracost checkout does not have. The other
// repository must be one that provides the tool itself, since a helper from
// anywhere else says nothing of it.
func installedElsewhere(plan *kplan.Plan, doc, bin string) string {
	built := false
	for _, in := range plan.Installs {
		if in.Binary != bin {
			continue
		}
		if !in.FromCheckout {
			return ""
		}
		built = true
	}
	origin := originRepo(plan.Dir)
	if !built || origin == "" {
		return ""
	}
	markdown, err := readDoc(plan.Dir, doc)
	if err != nil {
		return ""
	}
	other := ""
	for _, s := range ExtractorWith(repoNames{}).Extract(plan.Repo, markdown) {
		for _, m := range reGitHubAddress.FindAllStringSubmatch(s.Raw, -1) {
			name := strings.TrimSuffix(m[2], ".git")
			repo := m[1] + "/" + name
			switch {
			case strings.EqualFold(repo, origin):
				// The page also installs this checkout's own repository.
				return ""
			case s.Binary == bin, providesTool(m[1], name, bin):
				if other == "" {
					other = repo
				}
			}
		}
	}
	return other
}

// providesTool reports whether a repository's own name says it holds bin: it is
// named for the tool, or it is the command line of an owner named for the tool,
// as infracost/cli is. A checkout's owner alone proves nothing, since acme-lsp
// is not acme.
func providesTool(owner, name, bin string) bool {
	if strings.EqualFold(name, bin) {
		return true
	}
	return strings.EqualFold(owner, bin) && (strings.EqualFold(name, "cli") ||
		strings.EqualFold(name, bin+"-cli") || strings.EqualFold(name, bin+"cli"))
}
