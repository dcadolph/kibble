// Package evidence holds the closed catalog of output signatures that show a
// document is wrong. A documented line or recipe that exits nonzero proves
// only that it stopped. It convicts the document when its output carries one
// of these signatures, and otherwise it is blocked: kibble ran it and nothing
// shows the document is at fault. Every signature here is tied to a real
// documentation bug, and a new one needs a case of its own before it goes in.
package evidence

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/dcadolph/kibble/internal/docblock"
	"github.com/dcadolph/kibble/internal/shell"
)

// Signature names one kind of output that shows a document is wrong.
type Signature string

const (
	// UnknownFlag means the tool rejected a flag the document passes.
	UnknownFlag Signature = "unknown-flag"
	// UnknownCommand means the tool rejected a subcommand the document runs.
	UnknownCommand Signature = "unknown-command"
	// InvalidValue means the tool rejected the value the document gives a flag.
	InvalidValue Signature = "invalid-value"
	// ConflictingFlags means the tool refused two settings the document combines.
	ConflictingFlags Signature = "conflicting-flags"
	// UsageRejected means the tool refused the arguments the document passes.
	UsageRejected Signature = "usage-rejected"
	// MissingModule means a program could not import a module it needs.
	MissingModule Signature = "missing-module"
	// UnknownPackage means a registry has no package by the name the document
	// installs.
	UnknownPackage Signature = "unknown-package"
	// Loader means the dynamic loader could not start a binary the document built.
	Loader Signature = "loader"
	// MissingTool means a documented step needs a program the document never installs.
	MissingTool Signature = "missing-tool"
	// NotFoundURL means a URL the document wrote answered 404 or 410.
	NotFoundURL Signature = "not-found-url"
	// DNSTypo means a host the document wrote does not resolve.
	DNSTypo Signature = "dns-typo"
	// WrongArchiveFormat means a download the document unpacks is not the
	// format the document unpacks it as.
	WrongArchiveFormat Signature = "wrong-archive-format"
	// DocumentedInputRejected means the tool could not parse a file the
	// document names on the line.
	DocumentedInputRejected Signature = "documented-input-rejected"
	// BuildError means code the document builds does not compile.
	BuildError Signature = "build-error"
	// UnsatisfiablePin means a tool refused to run because its own version is
	// outside the range the project pins.
	UnsatisfiablePin Signature = "unsatisfiable-pin"
	// RejectedSetting means a tool rejected the value of a setting it reads,
	// such as an environment variable, that the document or its build sets.
	RejectedSetting Signature = "rejected-setting"
	// ExpressionSyntax means sed rejected an expression the document writes
	// on the line.
	ExpressionSyntax Signature = "expression-syntax"
	// UninstallableModule means the Go module a documented go install names
	// holds files the module zip refuses, so no reader can install it.
	UninstallableModule Signature = "uninstallable-module"
	// MissingRef means git has no branch, tag, or commit by the name the line
	// writes.
	MissingRef Signature = "missing-ref"
	// MissingRepository means the host has no repository at a URL the line
	// writes.
	MissingRepository Signature = "missing-repository"
	// MissingFromArchive means a release archive does not hold a path the
	// recipe names after unpacking it.
	MissingFromArchive Signature = "missing-from-archive"
	// Crash means a program died with a traceback, a panic, or a fatal signal.
	Crash Signature = "crash"
)

// meanings holds each signature's plain-words reading for a verdict detail.
var meanings = map[Signature]string{
	UnknownFlag:             "the docs pass a flag the tool does not define",
	UnknownCommand:          "the docs run a subcommand the tool does not have",
	InvalidValue:            "the docs give a flag a value the tool does not accept",
	ConflictingFlags:        "the docs combine settings the tool refuses together",
	UsageRejected:           "the tool refused the arguments the docs pass",
	MissingModule:           "a module the program needs is not installed",
	UnknownPackage:          "the docs install a package the registry does not have",
	Loader:                  "the binary cannot start because a library it links is missing",
	MissingTool:             "a step needs a program the docs never install",
	NotFoundURL:             "a URL the docs give does not exist",
	DNSTypo:                 "a host the docs give does not resolve",
	WrongArchiveFormat:      "the download is not the archive format the docs unpack",
	DocumentedInputRejected: "the tool could not parse a file the docs name",
	BuildError:              "the code the docs build does not compile",
	UnsatisfiablePin:        "the project pins a tool version the install does not match",
	RejectedSetting:         "the tool rejected a setting the docs or their build make",
	ExpressionSyntax:        "sed rejected the expression the docs write",
	UninstallableModule: "no one can install the module the docs name: files in it have names " +
		"the Go module zip refuses, so the fix is renaming those files and tagging a release",
	MissingRef:         "the docs name a branch or ref the repository does not have",
	MissingRepository:  "the docs clone a repository the host says does not exist",
	MissingFromArchive: "the archive the docs unpack does not hold a path they name",
	Crash:              "the program crashed",
}

// Meaning returns the signature's reading in plain words, or empty for a
// name outside the catalog.
func (s Signature) Meaning() string {
	return meanings[s]
}

// Reading returns what the matched line shows in plain words: the
// signature's meaning, or for a Go module version without the package the
// line installs, the package and the version, since that message carries no
// cause to name.
func (s Signature) Reading(line string) string {
	if s == UnknownPackage {
		if m := reModuleLacksPackage.FindStringSubmatch(line); m != nil {
			return fmt.Sprintf("the docs install %s, but the module version Go resolves (%s) "+
				"does not contain it", m[2], m[1])
		}
	}
	return s.Meaning()
}

// Context carries what the document says about the line, which some
// signatures need before the output can convict it.
type Context struct {
	// Tools are the command names of the tools the document installs.
	Tools []string
	// URLs are the URLs the line writes literally, with any holding a
	// placeholder already left out.
	URLs []string
	// Hosts are the host names the line writes literally, with any holding a
	// placeholder already left out.
	Hosts []string
	// TimedOut reports that kibble's own timeout ended the run.
	TimedOut bool
	// Code is the exit code, which reads 128 plus the signal for a program a
	// signal killed.
	Code int
	// FullHistory reports that the line ran in a clone holding its whole
	// history, so a ref git cannot find there is one the repository lacks.
	FullHistory bool
	// Recipe holds the commands of a release recipe, in order, and is empty for
	// anything else.
	Recipe []string
}

// finder reports the line of output that convicts under one signature, if any.
type finder func(lines []string, cmd string, doc Context) (string, bool)

// catalog lists every signature with its finder, the more specific first, so
// a traceback that ends on a missing module reads as the missing module.
var catalog = []struct {
	Sig  Signature
	Find finder
}{
	{Loader, wording(reLoader)},
	{MissingModule, wording(reMissingModule)},
	{UnknownPackage, unknownPackage},
	{UnknownFlag, wording(reUnknownFlag)},
	{UnknownCommand, wording(reUnknownCommand)},
	{InvalidValue, wording(reInvalidValue)},
	{ConflictingFlags, wording(reConflictingFlags)},
	{UsageRejected, wording(reUsageRejected)},
	{UnsatisfiablePin, wording(reVersionGate)},
	{RejectedSetting, wording(reRejectedSetting)},
	{ExpressionSyntax, expressionSyntax},
	{UninstallableModule, uninstallableModule},
	{MissingTool, missingTool},
	{NotFoundURL, notFoundURL},
	{DNSTypo, dnsTypo},
	{WrongArchiveFormat, wrongArchive},
	{MissingFromArchive, missingFromArchive},
	{DocumentedInputRejected, inputRejected},
	{BuildError, buildError},
	{MissingRef, missingRef},
	{MissingRepository, missingRepository},
	{Crash, crash},
}

// Find reports the first signature in the catalog that the output carries,
// with the line that matched. The output is everything the line or recipe
// printed, cmd is what the document wrote, and doc carries what the gate
// knows about it. Without a match, nothing shows the document is wrong.
func Find(output, cmd string, doc Context) (Signature, string, bool) {
	lines := strings.Split(output, "\n")
	for _, c := range catalog {
		if line, ok := c.Find(lines, cmd, doc); ok {
			return c.Sig, strings.TrimSpace(line), true
		}
	}
	return "", "", false
}

var (
	// reLoader matches the dynamic loader refusing to start a binary.
	reLoader = regexp.MustCompile(`error while loading shared libraries|Library not loaded`)
	// reMissingModule matches Python and Node failing to import a module.
	reMissingModule = regexp.MustCompile(`(ModuleNotFoundError|ImportError): No module named ` +
		`|Cannot find (module|package) '`)
	// reUnknownFlag matches the ways argument parsers reject a flag: Go's flag
	// package, cobra, clap, argparse, click, getopt_long, miller, yargs, and
	// git. Click 8 writes "No such option" with a capital, which counts only when
	// an option follows it. Git names an option in four ways, one of them as a
	// revision it could not read.
	reUnknownFlag = regexp.MustCompile(`flag provided but not defined|unknown (shorthand )?flag` +
		`|unexpected argument|unrecognized (option|arguments)|no such option` +
		`|No such option:?\s+['"]?-` +
		`|option "?-[\w-]+"? not recognized|^Unknown arguments?: ` +
		"|unrecognized argument: -|unknown (?:option|switch) [`'\"][\\w-]" +
		`|bad revision '-`)
	// reUnknownCommand matches a tool rejecting a subcommand.
	reUnknownCommand = regexp.MustCompile(`(?i)no such command|unknown command` +
		`|is not a [\w.-]+ command|subcommand "[^"]+" does not exist`)
	// reInvalidValue matches a parser rejecting a flag's value, yargs naming
	// the value it was given beside the choices it accepts among them.
	reInvalidValue = regexp.MustCompile(`invalid value .* for flag|allowed values are` +
		`|Argument: \S+, Given: .*, Choices: `)
	// reConflictingFlags matches a tool refusing two settings together.
	reConflictingFlags = regexp.MustCompile(`are both set`)
	// reUsageRejected matches a parser or shell refusing the argument count.
	reUsageRejected = regexp.MustCompile(`the following arguments are required` +
		`|requires at least \d+ arg|missing required (argument|flag|option)|: too many arguments` +
		`|accepts \d+ arg\(s\), received \d+`)
	// reVersionGate matches uv refusing to run outside the version range the
	// project pins in its configuration.
	reVersionGate = regexp.MustCompile("error: Required [\\w.-]+ version `[^`]+` does not match the running version")
	// reRejectedSetting matches the Go toolchain rejecting a path setting,
	// such as a GOBIN a Makefile sets to a relative directory.
	reRejectedSetting = regexp.MustCompile(`\b[A-Z][A-Z0-9_]+ must be an absolute path`)
)

// wording returns a finder that convicts on any line rx matches.
func wording(rx *regexp.Regexp) finder {
	return func(lines []string, _ string, _ Context) (string, bool) {
		return firstMatch(lines, rx)
	}
}

// firstMatch returns the first line rx matches.
func firstMatch(lines []string, rx *regexp.Regexp) (string, bool) {
	for _, l := range lines {
		if rx.MatchString(l) {
			return l, true
		}
	}
	return "", false
}

// reMissingTool matches a program reporting that another program it runs is
// absent, capturing that program's name.
var reMissingTool = regexp.MustCompile("failed to run `([^`\\s]+)[^`]*`" +
	"|The `([^`]+)` binary is not available" +
	`|(?:^|: )([\w.+-]+): command not found`)

// missingTool convicts when a step runs a program the document never
// installs. A missing documented tool itself is not this: that is the
// container lacking what the reader installs first.
func missingTool(lines []string, _ string, doc Context) (string, bool) {
	for _, l := range lines {
		m := reMissingTool.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		name := m[1] + m[2] + m[3]
		if slices.Contains(doc.Tools, name) {
			continue
		}
		return l, true
	}
	return "", false
}

var (
	// reUnknownCrate matches cargo answering that its registry has no crate by
	// a name, capturing the name.
	reUnknownCrate = regexp.MustCompile("could not find `([^`]+)` in registry `[^`]+`")
	// reModuleLacksPackage matches the go command resolving a module version
	// that has no package by the path it was asked for, capturing the version
	// and the package.
	reModuleLacksPackage = regexp.MustCompile(`module \S+ found \(([^)]+)\), but does not contain package (\S+)`)
)

// unknownPackage convicts when a registry has no package by a name the line
// itself writes, so a dependency the project pulls in out of sight cannot
// pass for a name the document got wrong. A Go module version without the
// package the line installs counts the same, whatever made Go resolve that
// version: miller's v6 install through the proxy resolves to v5, which has no
// v6 path, and a typo in the path reads the same way.
func unknownPackage(lines []string, cmd string, _ Context) (string, bool) {
	words := strings.Fields(cmd)
	for _, l := range lines {
		if m := reUnknownCrate.FindStringSubmatch(l); m != nil && slices.Contains(words, m[1]) {
			return l, true
		}
		if m := reModuleLacksPackage.FindStringSubmatch(l); m != nil && installsPackage(words, m[2]) {
			return l, true
		}
	}
	return "", false
}

// installsPackage reports whether a word of the line, without its @version,
// is the Go package pkg.
func installsPackage(words []string, pkg string) bool {
	for _, w := range words {
		if path, _, _ := strings.Cut(w, "@"); path == pkg {
			return true
		}
	}
	return false
}

var (
	// reSedExpression matches sed rejecting an expression it was given on the
	// command line. A script read from a file is reported by file and line.
	reSedExpression = regexp.MustCompile(`^sed: -e expression #\d+, char \d+: `)
	// reShellVarRef matches a shell variable reference, which makes an
	// expression one the line assembles rather than one it writes.
	reShellVarRef = regexp.MustCompile(`\$\{?[A-Za-z_]`)
)

// expressionSyntax convicts when sed rejects an expression and every sed on
// the line is given its expression written out, with no variable in it, so
// the expression sed read is one the document wrote.
func expressionSyntax(lines []string, cmd string, _ Context) (string, bool) {
	line, ok := firstMatch(lines, reSedExpression)
	if !ok {
		return "", false
	}
	exprs := sedExpressions(cmd)
	if len(exprs) == 0 {
		return "", false
	}
	for _, e := range exprs {
		if reShellVarRef.MatchString(e) {
			return "", false
		}
	}
	return line, true
}

// sedExpressions returns the expression arguments of every sed the line runs:
// each -e or --expression value, else the first word that is not an option.
// A sed that reads its script from a file with -f gives none.
func sedExpressions(cmd string) []string {
	words := strings.Fields(cmd)
	var out []string
	for i := 0; i < len(words); i++ {
		if words[i] != "sed" {
			continue
		}
		var exprs []string
		file := false
		j := i + 1
		for ; j < len(words); j++ {
			w := words[j]
			switch {
			case (w == "-e" || w == "--expression") && j+1 < len(words):
				j++
				exprs = append(exprs, words[j])
				continue
			case strings.HasPrefix(w, "--expression="):
				exprs = append(exprs, strings.TrimPrefix(w, "--expression="))
				continue
			case w == "-f" || strings.HasPrefix(w, "--file"):
				file = true
				continue
			case strings.HasPrefix(w, "-"):
				continue
			}
			break
		}
		if len(exprs) == 0 && !file && j < len(words) {
			exprs = append(exprs, words[j])
		}
		out = append(out, exprs...)
	}
	return out
}

// reCreateZip matches the go command refusing to zip a module, capturing the
// path and version it was asked for.
var reCreateZip = regexp.MustCompile(`^go: (\S+): create zip: .*: malformed file path `)

// uninstallableModule convicts when the module the go command could not zip
// is the one the line installs, so a dependency's bad file names out of the
// document's sight stay unconvicted.
func uninstallableModule(lines []string, cmd string, _ Context) (string, bool) {
	words := strings.Fields(cmd)
	for _, l := range lines {
		m := reCreateZip.FindStringSubmatch(l)
		if m != nil && slices.Contains(words, m[1]) {
			return l, true
		}
	}
	return "", false
}

var (
	// reMissingBranch matches git clone finding no branch or tag by the name
	// it was given, capturing the name.
	reMissingBranch = regexp.MustCompile(`Remote branch (\S+) not found in upstream` +
		`|[Cc]ould not find remote branch '?([^\s']+)'? to clone`)
	// reAbsentRef matches git finding no ref by a name, capturing the name. Git
	// says "ambiguous argument" of a path as well, so there only a version
	// number is read as a ref.
	reAbsentRef = regexp.MustCompile(
		`^fatal: (?:invalid upstream|bad revision|[Nn]ot a valid object name:?|invalid reference:` +
			`|Failed to resolve|could not resolve) '?([^\s']+)'?` +
			`|^fatal: ambiguous argument '(v?\d+(?:\.\d+)*)': unknown revision`)
	// reStandInRef matches a ref name documents write for the reader's own: a
	// word for the thing itself, a branch named for unfinished work, a version
	// spelled in letters, or a short hash, which no one can tell from a made-up
	// one.
	reStandInRef = regexp.MustCompile(`(?i)^(?:branch|tag|ref|revision|commit|sha|hash|version|feature|foo|bar|baz)$` +
		`|^(?:branch|tag|ref|version|feature)[-_]?name$|^(?:some|new|other)[-_]|something` +
		`|^(?:feature|feat|fix|bugfix)[-/]|^v?x\.y|^[0-9a-f]{3,40}$`)
	// reUpperRef matches a name in capitals, such as TAG, which stands for a
	// value.
	reUpperRef = regexp.MustCompile(`^[A-Z][A-Z0-9_]+$`)
	// reMissingRepo matches git reporting that a host has no repository at a
	// URL, capturing the URL.
	reMissingRepo = regexp.MustCompile(`^fatal: repository '(https?://[^']+)' not found`)
)

// missingRef convicts when git has no ref by a name the line writes. A clone
// asks the host itself, so its answer stands on its own. Anywhere else the ref
// is missing only from the repository the line ran in, which proves something
// only when that is a clone with its whole history.
func missingRef(lines []string, cmd string, doc Context) (string, bool) {
	for _, l := range lines {
		if m := reMissingBranch.FindStringSubmatch(l); m != nil && writesRef(cmd, m[1]+m[2]) {
			return l, true
		}
		if m := reAbsentRef.FindStringSubmatch(l); doc.FullHistory && m != nil && writesRef(cmd, m[1]+m[2]) {
			return l, true
		}
	}
	return "", false
}

// writesRef reports whether a command writes ref out as a word, or as the
// value attached to an option, and the name is not one the reader replaces. A
// ref inside a longer word, such as the end of a pip URL, is not read.
func writesRef(cmd, ref string) bool {
	if docblock.HasPlaceholder(ref) || docblock.IsPlaceholderWord(ref) || docblock.IsReaderNamed(ref) ||
		reStandInRef.MatchString(ref) || reUpperRef.MatchString(ref) {
		return false
	}
	return slices.ContainsFunc(shell.ArgWordsOrFields(cmd), func(w string) bool {
		if strings.HasPrefix(w, "--") {
			_, w, _ = strings.Cut(w, "=")
		}
		return w == ref || w == "-b"+ref
	})
}

// missingRepository convicts when the host says it has no repository at a URL
// the line writes, so a submodule or a clone a script makes out of sight does
// not count.
func missingRepository(lines []string, _ string, doc Context) (string, bool) {
	for _, u := range doc.URLs {
		if docblock.HasPlaceholder(u) {
			continue
		}
		if l, ok := MissingRepo(lines, u); ok {
			return l, true
		}
	}
	return "", false
}

// MissingRepo returns the line in which git says the host has no repository at
// url. Git adds a slash to the address it was given.
func MissingRepo(lines []string, url string) (string, bool) {
	for _, l := range lines {
		if m := reMissingRepo.FindStringSubmatch(l); m != nil && repoURL(m[1]) == repoURL(url) {
			return strings.TrimSpace(l), true
		}
	}
	return "", false
}

// repoURL returns a repository address without a closing slash or .git.
func repoURL(url string) string {
	return strings.TrimSuffix(strings.TrimRight(url, "/"), ".git")
}

// reNotFound matches curl and wget reporting a 404 or 410.
var reNotFound = regexp.MustCompile(`returned error: (404|410)\b|ERROR (404|410):`)

// notFoundURL convicts on a 404 or 410 only when the line wrote a URL
// literally. A URL assembled out of sight, by a script the line fetched,
// is not one the document wrote.
func notFoundURL(lines []string, _ string, doc Context) (string, bool) {
	if len(doc.URLs) == 0 {
		return "", false
	}
	return firstMatch(lines, reNotFound)
}

var (
	// reDNSFail matches a resolver saying a name does not exist, capturing
	// the name when the message gives one.
	reDNSFail = regexp.MustCompile(`Could not resolve host: (\S+)` +
		`|lookup (\S+?)(?: on \S+)?: no such host` +
		`|getaddrinfo ENOTFOUND (\S+)|failed to lookup address information|Name or service not known`)
	// reDNSDown matches a resolver that could not be reached at all, which
	// says nothing about the name.
	reDNSDown = regexp.MustCompile(`Temporary failure in name resolution`)
)

// dnsTypo convicts when a host the document wrote does not resolve. The host
// must be literal and contain a dot, so a placeholder such as EXTERNAL_IP
// never convicts, and when the message names the host it must be one the
// document wrote.
func dnsTypo(lines []string, _ string, doc Context) (string, bool) {
	dotted := slices.IndexFunc(doc.Hosts, func(h string) bool { return strings.Contains(h, ".") })
	if dotted < 0 {
		return "", false
	}
	if _, down := firstMatch(lines, reDNSDown); down {
		return "", false
	}
	for _, l := range lines {
		m := reDNSFail.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		named := m[1] + m[2] + m[3]
		if named == "" || (strings.Contains(named, ".") && slices.Contains(doc.Hosts, named)) {
			return l, true
		}
	}
	return "", false
}

var (
	// reArchiveFormat matches gzip, tar, xz, bzip2, and unzip refusing input
	// that is not their format.
	reArchiveFormat = regexp.MustCompile(`not in gzip format|has more than one entry` +
		`|does not look like a tar archive|End-of-central-directory signature not found` +
		`|File format not recognized|is not a bzip2 file`)
	// reFetchUnpack matches a line that downloads and unpacks in one go.
	reFetchUnpack = regexp.MustCompile(`\b(curl|wget)\b.*\b(tar|unzip|gunzip|bsdtar)\b`)
)

// wrongArchive convicts when the line downloads an archive and unpacks it as
// a format it is not.
func wrongArchive(lines []string, cmd string, _ Context) (string, bool) {
	if !reFetchUnpack.MatchString(cmd) {
		return "", false
	}
	return firstMatch(lines, reArchiveFormat)
}

var (
	// reParseError matches a tool reporting it could not parse its input.
	reParseError = regexp.MustCompile(`(?i)syntax error|parse error|error parsing|unexpected token`)
	// reFileName matches a token shaped like a file name with an extension.
	reFileName = regexp.MustCompile(`[\w./-]*\w\.[A-Za-z]\w*`)
)

// inputRejected convicts when a parse error names a file the line itself
// passes, so the file is one the document gave or told the reader to make.
// A parse error about anything else, such as the shell's own, says nothing
// about the document.
func inputRejected(lines []string, cmd string, _ Context) (string, bool) {
	words := strings.Fields(cmd)
	for _, l := range lines {
		if !reParseError.MatchString(l) {
			continue
		}
		for _, f := range reFileName.FindAllString(l, -1) {
			if slices.Contains(words, f) {
				return l, true
			}
		}
	}
	return "", false
}

var (
	// reCompileError matches a C or C++ compiler error and a Go compiler
	// error. Both name a source position, file, line, and column.
	reCompileError = regexp.MustCompile(`\.(c|cc|cpp|cxx|h|hpp):\d+:\d+: error: |\.go:\d+:\d+: `)
	// reMissingHeader matches a compiler stopping on a header that is not
	// installed, which is a missing system package and not code that fails
	// to compile.
	reMissingHeader = regexp.MustCompile(`fatal error: \S+: No such file or directory`)
	// reGoPackageHeader matches the package line the Go compiler prints
	// above its errors.
	reGoPackageHeader = regexp.MustCompile(`^# \S+$`)
)

// buildError convicts when code the document builds fails to compile. A Go
// position counts only under the compiler's package header, which a
// linter's findings do not carry.
func buildError(lines []string, _ string, _ Context) (string, bool) {
	if _, ok := firstMatch(lines, reMissingHeader); ok {
		return "", false
	}
	goPkg := false
	for _, l := range lines {
		if reGoPackageHeader.MatchString(strings.TrimSpace(l)) {
			goPkg = true
			continue
		}
		if !reCompileError.MatchString(l) {
			continue
		}
		if strings.Contains(l, ".go:") && !goPkg {
			continue
		}
		return l, true
	}
	return "", false
}

var (
	// reCrash matches a Python traceback, a Go panic, a Rust panic, and an
	// uncaught Node exception.
	reCrash = regexp.MustCompile(`^Traceback \(most recent call last\)|^panic: |panicked at` +
		`|^\s*throw \w+;\s*$|Uncaught \w*(Error|Exception)`)
	// reNodeTrailer matches the version line Node prints after an uncaught
	// error, which is how a current Node reports one.
	reNodeTrailer = regexp.MustCompile(`^Node\.js v\d+\.\d+\.\d+\s*$`)
	// reNodeError matches the error line Node prints above the stack.
	reNodeError = regexp.MustCompile(`^\w*(Error|Exception)( \[\w+\])?: `)
	// reBrokenPipe matches a write to a closed pipe, which kills a program
	// whose reader stopped reading, such as one piped into head.
	reBrokenPipe = regexp.MustCompile(`(?i)broken pipe|\bEPIPE\b`)
	// reExceptionLine matches the last line of a Python traceback.
	reExceptionLine = regexp.MustCompile(`^[\w.]*(Error|Exception|Exit|Interrupt)\b`)
)

// fatalSignals names the signals that kill a program for a fault of its own,
// keyed by number. A kill from outside, such as SIGKILL or SIGTERM, and a
// closed pipe are not among them.
var fatalSignals = map[int]string{4: "SIGILL", 6: "SIGABRT", 7: "SIGBUS", 8: "SIGFPE", 11: "SIGSEGV"}

// crash convicts on a traceback, a panic, an uncaught Node error, or a death
// by a fatal signal. A broken pipe is excluded: the program died because its
// reader stopped reading, not because the document is wrong. A run kibble's
// own timeout ended is excluded too, since the kill came from outside. The
// matched line is the exception itself where the traceback ends on one.
func crash(lines []string, _ string, doc Context) (string, bool) {
	if doc.TimedOut {
		return "", false
	}
	if _, ok := firstMatch(lines, reBrokenPipe); ok {
		return "", false
	}
	l, ok := firstMatch(lines, reCrash)
	if !ok {
		if _, node := firstMatch(lines, reNodeTrailer); node {
			if l, ok := firstMatch(lines, reNodeError); ok {
				return l, true
			}
		}
		if name, ok := fatalSignals[doc.Code-128]; ok {
			return "killed by " + name, true
		}
		return "", false
	}
	if strings.HasPrefix(l, "Traceback") {
		for i := len(lines) - 1; i >= 0; i-- {
			if reExceptionLine.MatchString(lines[i]) {
				return lines[i], true
			}
		}
	}
	return l, true
}

var (
	// reLineURL matches an http or https URL written on a line.
	reLineURL = regexp.MustCompile(`\bhttps?://[^\s"'|)<>]+`)
	// reLeadingHost matches a word that opens with a host name, after an
	// optional scheme and user, and captures the name. A host name here is
	// labels joined by dots whose last label starts with a letter.
	reLeadingHost = regexp.MustCompile(`^(?:[a-z][a-z0-9+.-]*://)?(?:[^@/\s]+@)?` +
		`([A-Za-z0-9][A-Za-z0-9-]*(?:\.[A-Za-z0-9][A-Za-z0-9-]*)*\.[A-Za-z][A-Za-z0-9-]*)` +
		`(?::\d+)?(?:[/?#]|$)`)
)

// Literals returns the URLs and the host names a command writes, each once,
// in the order they appear.
func Literals(cmd string) (urls, hosts []string) {
	for _, u := range reLineURL.FindAllString(cmd, -1) {
		if !slices.Contains(urls, u) {
			urls = append(urls, u)
		}
	}
	for _, w := range strings.Fields(cmd) {
		m := reLeadingHost.FindStringSubmatch(strings.Trim(w, `"'`))
		if m != nil && !slices.Contains(hosts, m[1]) {
			hosts = append(hosts, m[1])
		}
	}
	return urls, hosts
}

var (
	// rePythonModule captures the module Python could not import.
	rePythonModule = regexp.MustCompile(`No module named '([^']+)'`)
	// reNodeModule captures the module or package Node could not resolve.
	reNodeModule = regexp.MustCompile(`Cannot find (?:module|package) '([^']+)'`)
)

// Subject returns the name a signature's matched line says is missing: the
// module a program could not import, the program a step could not run, or the
// package a registry does not have. A Python module is named by its top-level
// package and a Node one by its package, since that is what a setup step
// installs or creates. It is empty for a signature that names nothing, and
// for a relative or absolute Node path, which names a file and not a package.
func Subject(sig Signature, line string) string {
	switch sig {
	case MissingModule:
		if m := rePythonModule.FindStringSubmatch(line); m != nil {
			top, _, _ := strings.Cut(m[1], ".")
			return top
		}
		if m := reNodeModule.FindStringSubmatch(line); m != nil {
			return nodePackage(m[1])
		}
	case MissingTool:
		if m := reMissingTool.FindStringSubmatch(line); m != nil {
			return m[1] + m[2] + m[3]
		}
	case UnknownPackage:
		if m := reUnknownCrate.FindStringSubmatch(line); m != nil {
			return m[1]
		}
		if m := reModuleLacksPackage.FindStringSubmatch(line); m != nil {
			return m[2]
		}
	}
	return ""
}

// reRejectedCommand captures the subcommand a tool says it does not have, in
// each wording reUnknownCommand matches.
var reRejectedCommand = regexp.MustCompile("(?i)no such command:?\\s+['\"`]?([\\w.:-]*\\w)" +
	"|unknown command:?\\s+['\"`]?([\\w.:-]*\\w)" +
	"|['\"`]?([\\w.:-]*\\w)['\"`]? is not a [\\w.-]+ command" +
	`|subcommand "([^"]+)" does not exist`)

// RejectedCommand returns the subcommand an unknown-command line names, or
// empty when it names none.
func RejectedCommand(line string) string {
	m := reRejectedCommand.FindStringSubmatch(line)
	if m == nil {
		return ""
	}
	return m[1] + m[2] + m[3] + m[4]
}

// nodePackage returns the package a Node module specifier names, or empty for
// a path.
func nodePackage(spec string) string {
	if strings.HasPrefix(spec, ".") || strings.HasPrefix(spec, "/") {
		return ""
	}
	parts := strings.Split(spec, "/")
	if strings.HasPrefix(spec, "@") && len(parts) > 1 {
		return parts[0] + "/" + parts[1]
	}
	return parts[0]
}
