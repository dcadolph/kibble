package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/dcadolph/kibble/internal/evidence"
	kplan "github.com/dcadolph/kibble/internal/plan"
	"github.com/dcadolph/kibble/internal/shell"
)

// A documented tool that refuses the document's own words has answered the
// claim. No account, network, terminal, file, or directory changes that
// answer, so it is read before anything that only resembles an excuse.

// refusedArguments stands for the word a refused argument count does not name.
const refusedArguments = "arguments"

// rejection returns the refusal that settles a line, if one does. A crash has
// a verdict of its own, a refusal the document states or shows for this very
// line is the outcome it describes, and kibble's own timeout ended the line
// before it could answer. An exit of zero hides a refusal only where the line
// throws the failure away, and there the refusal must name a word.
func rejection(cmd string, l kplan.PlanLine, o lineOutcome) (evidence.Rejection, bool) {
	out := stripANSI(o.output)
	if o.background || o.code < 0 || o.code == 124 || l.NonzeroShown || crashed(out) {
		return evidence.Rejection{}, false
	}
	r, ok := provenRejection(cmd, out, o)
	if !ok || shownInOutput(l.Shown, r.Line) {
		return evidence.Rejection{}, false
	}
	return r, true
}

// provenRejection returns the parser refusal that settles a line whatever else
// it printed. Only a tool the document installs answers for the document, whether
// the plan names it or the install brought it along. Another one, such as cargo
// without a subcommand's program, can lack what the reader has. A refusal that
// names a word settles the line when the document
// wrote the word. One that names none, such as a wrong argument count, settles
// it only when the line is one command with nothing for the shell to expand,
// since an empty variable changes the count too.
func provenRejection(cmd, out string, o lineOutcome) (evidence.Rejection, bool) {
	line, ok := shell.Parse(cmd)
	if !ok {
		return evidence.Rejection{}, false
	}
	var words []string
	ran, expanded := false, false
	for _, c := range line.Cmds {
		inner := shell.Invoked(c)
		if !slices.Contains(o.tools, inner.Name()) && !o.given[inner.Name()] || o.code == 0 && !c.Discarded {
			continue
		}
		ran = true
		words = append(words, inner.Words[1:]...)
		expanded = expanded || c.Expanded || c.Globbed
	}
	if !ran {
		return evidence.Rejection{}, false
	}
	r, ok := evidence.Rejected(out, words)
	switch {
	case !ok:
		return r, false
	case r.Word == "":
		return r, r.Sig == evidence.UsageRejected && o.code != 0 && len(line.Cmds) == 1 && !expanded
	case r.Sig == evidence.UnknownCommand:
		// A project can define subcommands of its own, as a cargo alias does,
		// so a directory an earlier section entered can be what lacks it.
		return r, !o.inherited
	case r.Sig == evidence.InvalidValue:
		return r, !expanded
	}
	return r, true
}

// refusesUsage reports whether a parser refused the words of some command,
// whether or not the document wrote them.
func refusesUsage(output string) bool {
	_, ok := evidence.Rejected(output, nil)
	return ok
}

// rejected gives the verdict for a proven rejection.
func rejected(lr lineResult, o lineOutcome, r evidence.Rejection) lineResult {
	lr.Status, lr.Reason = StatusFail, ""
	lr.Detail = fmt.Sprintf("exited %d: %s: %s", o.code, r.Sig.Reading(r.Line), r.Line)
	lr.sig, lr.sigLine, lr.refused = r.Sig, r.Line, r.Word
	if lr.refused == "" {
		lr.refused = refusedArguments
	}
	return lr
}

var (
	// reHelpHead matches the line that opens a block of a help screen.
	reHelpHead = regexp.MustCompile(`(?i)^\s*(?:usage(?: of [^:]+)?:|usage$|` +
		`[\w ()-]{0,40}\b(?:commands|subcommands|options|flags|arguments|examples|aliases):\s*$)`)
	// reUsageHead matches the line that opens a usage screen.
	reUsageHead = regexp.MustCompile(`(?i)^\s*usage(?: of [^:]+)?(?::|$)`)
	// reHelpHint matches a line that only sends the reader to the help.
	reHelpHint = regexp.MustCompile("(?i)^\\s*(?:run|try|see|use|for (?:more|usage)\\b[^,]*,? (?:run|try|see|use))\\b" +
		".*(?:--help|['\"`][^'\"`]*\\bhelp\\b)")
)

// withoutHelp returns the output without the help screen a parser prints with
// its error. What a help screen describes, a login, a terminal, an API key, is
// something the tool can do and not something that happened.
//
// A parser that refuses a word prints its error and then its usage, and what
// follows the usage is help to the end, prose included. That holds where the
// line is one command. After a second one, the end can be that one's words.
func withoutHelp(cmd, output string) string {
	line, ok := shell.Parse(cmd)
	alone := ok && len(line.Cmds) == 1
	var out []string
	in, refused := false, false
	for _, l := range strings.Split(output, "\n") {
		if refused && reUsageHead.MatchString(l) {
			break
		}
		refused = refused || alone && refusesUsage(l)
		switch {
		case reHelpHead.MatchString(l):
			in = true
			continue
		case reHelpHint.MatchString(l):
			continue
		case in && (strings.TrimSpace(l) == "" || l[0] == ' ' || l[0] == '\t'):
			continue
		}
		in = false
		out = append(out, l)
	}
	return strings.Join(out, "\n")
}

// unrunProvider returns a command that did not pass, from an earlier line of
// the document or a block kibble did not run, that names the subcommand the
// tool says it lacks, as `tool plugin install deploy` does before `tool
// deploy`. A line that only runs the subcommand provides nothing.
func unrunProvider(l lineResult, earlier []lineResult, unrun []string) string {
	if l.sig != evidence.UnknownCommand {
		return ""
	}
	for _, p := range earlier {
		if p.Status != StatusVerified && provides(p.Cmd, l) {
			return p.Cmd
		}
	}
	for _, c := range unrun {
		if provides(c, l) {
			return c
		}
	}
	return ""
}

// provides reports whether a command names the subcommand l was refused, whole
// or as a part of a package's name, other than by running it.
func provides(cmd string, l lineResult) bool {
	line, ok := shell.Parse(cmd)
	if !ok {
		return false
	}
	for _, c := range line.Cmds {
		c = shell.Invoked(c)
		if len(c.Words) == 0 || c.Arg(0) == l.refused && runsBinary(l.Cmd, c.Name()) {
			continue
		}
		for _, w := range c.Words[1:] {
			parts := strings.FieldsFunc(w, func(r rune) bool { return strings.ContainsRune("-_/@=.", r) })
			if w == l.refused || slices.Contains(parts, l.refused) {
				return true
			}
		}
	}
	return false
}
