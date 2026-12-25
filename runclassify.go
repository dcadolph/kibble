package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dcadolph/kibble/internal/evidence"
)

// Reading a step's container output into a verdict, and pulling the one line
// worth showing out of a build log. What counts as the failure line matters:
// a reader given the wrong line goes looking in the wrong place.

// classify turns container output into a Result.
func classify(step InstallStep, out string, dur time.Duration) Result {
	// Tools colorize their own output, and those escapes are noise everywhere
	// they land: they corrupt a JSON report a caller parses, break column
	// alignment in the table, and turn a CI annotation into gibberish. Kibble
	// adds its own color at render time, so the captured text is stripped once
	// here and every consumer downstream gets clean strings.
	out = stripANSI(out)
	res := Result{Step: step, Duration: dur}
	buildCode, smokeCode := -1, -1
	noBin := false
	inHelp := false
	subCodes := map[string]int{}
	helpBySub := map[string]string{}
	helpByFlag := map[string]string{}
	var tail, help, cur []string
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "KIBBLE-HELP-START"):
			inHelp = true
		case strings.HasPrefix(line, "KIBBLE-HELP-END"):
			inHelp = false
		case strings.HasPrefix(line, "KIBBLE-ROOT-END"):
			res.helpRoot = strings.Join(help, "\n")
			cur = nil
		case reSubMarker.MatchString(line):
			m := reSubMarker.FindStringSubmatch(line)
			subCodes[m[1]], _ = strconv.Atoi(m[2])
			helpBySub[m[1]] = strings.Join(cur, "\n")
			cur = nil
		case reFlagMarker.MatchString(line):
			m := reFlagMarker.FindStringSubmatch(line)
			name := strings.TrimLeft(m[1], "-")
			// A probe screen never joins the help corpus: an unknown-flag
			// error quotes the flag, and a corpus holding that quote would
			// count the missing flag as known and blind the check.
			help = help[:len(help)-len(cur)]
			helpByFlag[name] = strings.Join(cur, "\n")
			cur = nil
		case inHelp:
			help = append(help, line)
			cur = append(cur, line)
		case strings.HasPrefix(line, "BUILDCODE="):
			buildCode, _ = strconv.Atoi(strings.TrimPrefix(line, "BUILDCODE="))
		case strings.HasPrefix(line, "SMOKECODE="):
			smokeCode, _ = strconv.Atoi(strings.TrimPrefix(line, "SMOKECODE="))
		case strings.HasPrefix(line, "SMOKELINE="):
			res.SmokeLine = strings.TrimPrefix(line, "SMOKELINE=")
		case strings.HasPrefix(line, "NOBIN="):
			noBin = true
		case strings.HasPrefix(line, "BINKIND="):
			res.BinKind = strings.TrimPrefix(line, "BINKIND=")
		default:
			if strings.TrimSpace(line) != "" {
				tail = append(tail, line)
			}
		}
	}
	res.helpText = strings.Join(help, "\n")
	if res.helpRoot == "" {
		res.helpRoot = res.helpText
	}
	if len(helpBySub) > 0 {
		res.helpBySub = helpBySub
	}
	if len(helpByFlag) > 0 {
		res.helpByFlag = helpByFlag
	}
	if len(subCodes) > 0 {
		res.subCodes = subCodes
	}
	switch {
	case buildCode == -1:
		res.Status = StatusError
		res.Detail = "kibble could not run the step (container error): " + lastLine(tail)
	case buildCode == 124:
		res.Status = StatusTimeout
		res.Detail = fmt.Sprintf("exceeded timeout after %s", dur.Round(time.Second))
	case buildCode != 0:
		res = convictBuild(res, step, tail, buildCode)
	case missingExtra(step.Raw, strings.Join(tail, "\n")) != "":
		res.Status = StatusBlocked
		res.Reason = ReasonNoEvidence
		res.Detail = missingExtraDetail + missingExtra(step.Raw, strings.Join(tail, "\n"))
	case noBin:
		res.Status = StatusRan
		res.Detail = "recipe exited 0 but produced no binary to smoke-test"
	case smokeCode == 0:
		res.Status = StatusVerified
		if res.BinKind == "function" {
			res.Detail = "a shell function the documented sourcing defines"
			if res.SmokeLine != "" {
				res.Detail += ", which reports " + res.SmokeLine
			}
		}
	case reArchMismatch.MatchString(res.SmokeLine):
		// Only the smoke line convicts. Scanning the whole output once let an
		// arch string anywhere in a build log or help screen relabel a real
		// smoke-test crash as a harmless cross-architecture skip.
		res.Status = StatusCrossArch
		res.SmokeLine = ""
		res.Detail = "installed, but the binary targets another architecture, smoke test not possible here"
	case step.Kind == "source-build" && reLoaderError.MatchString(res.SmokeLine) && step.loaderNote != "":
		// The document covers the loader in a place the recipe did not reach,
		// so the reader who follows all of it may well have a working binary.
		// kibble ran only the block, and its own shortfall is not a failure.
		res.Status = StatusBuilt
		res.Detail = fmt.Sprintf("installed, but the binary cannot start until the %s step the document "+
			"gives outside this block, which kibble did not run", step.loaderNote)
	case step.Kind == "source-build" && reLoaderError.MatchString(res.SmokeLine):
		// A failed smoke test is normally only BUILT, since --version and --help
		// can fail on a working tool. A dynamic loader refusing to start it
		// cannot: no argument gets that binary to run. After a source build
		// every library it linked against was present at link time, so the
		// install the document gave is what left it unable to find one.
		res.Status = StatusFail
		res.Detail = "the documented install leaves a binary that cannot start: " + res.SmokeLine
	default:
		res.Status = StatusBuilt
		res.Detail = fmt.Sprintf("binary built but smoke exit=%d", smokeCode)
	}
	return res
}

// convictBuild settles an install recipe that exited nonzero. Two failures
// have an answer the document itself gives, a clone it says needs access and a
// library it installs elsewhere, and both are read before anything convicts. A
// recipe bash could not parse never ran, and kibble wrote it.
func convictBuild(res Result, step InstallStep, tail []string, code int) Result {
	if line := firstLineMatching(tail, reRecipeSyntax); line != "" && !reOwnShell.MatchString(
		strings.Join(append([]string{step.Raw}, step.Block...), "\n")) {
		res.Status = StatusError
		res.Detail = "bash could not read the recipe kibble assembled, so this step has no verdict: " + line
		return res
	}
	if refused, ok := refusedClone(res, step, tail); ok {
		return refused
	}
	return listedLibrary(convictOutput(res, step, tail, code), step, tail)
}

var (
	// reRecipeSyntax matches bash failing to read the recipe it was handed,
	// which is text kibble put together from the document's lines.
	reRecipeSyntax = regexp.MustCompile(
		`^bash: (?:-c|eval): line \d+: (?:.*\bsyntax error\b|unexpected EOF while looking for)`)
	// reOwnShell matches a recipe that hands a script to a shell itself, whose
	// syntax is the document's.
	reOwnShell = regexp.MustCompile(`\b(?:ba|da|z)?sh\s+-\w*c\b|\beval\b`)
)

// convictOutput settles an install recipe that exited nonzero. Like a
// documented line, the exit alone proves only that the recipe stopped, so it
// convicts when the output carries a signature from the evidence catalog and
// is blocked otherwise. A recipe that stopped on a prompt or a terminal check
// carries none. An exit code no document calls expected, such as 126 or a
// death by signal, keeps the exit as the verdict, since kibble cannot tell a
// real failure from a false one there. A 128 with a line from git is not such
// a code: git gives it for every error it reports, a host that would not answer
// included.
func convictOutput(res Result, step InstallStep, tail []string, code int) Result {
	cmd := strings.Join(append([]string{step.Raw}, step.Block...), "\n")
	urls, hosts := evidence.Literals(cmd)
	doc := evidence.Context{URLs: urls, Hosts: hosts, Code: code}
	if step.Kind == "release-binary" {
		doc.Recipe = step.Block
	}
	if step.Binary != "" {
		doc.Tools = []string{step.Binary}
	}
	out := strings.Join(tail, "\n")
	sig, line, ok := evidence.Find(out, cmd, doc)
	res.gitExit = code == 128 && reGitFatal.MatchString(out)
	if !ok && !documentedNonzeroCode(code) && !res.gitExit {
		res.Status = StatusFail
		res.Detail = fmt.Sprintf("the install exited %d, a code no document calls expected: %s",
			code, buildFailLine(tail))
		return res
	}
	if ok && sig == evidence.Crash && reTTYErr.MatchString(out) {
		// Some programs panic to say that they need a terminal, as genact does.
		res.Status, res.Reason = StatusBlocked, ReasonInteractive
		res.Detail = "needs a terminal, which the container lacks: " + line
		return res
	}
	if !ok {
		res.Status = StatusBlocked
		res.Reason = ReasonNoEvidence
		res.Detail = fmt.Sprintf("the install exited %d: %s, and nothing in the output shows "+
			"the document is wrong", code, buildFailLine(tail))
		return res
	}
	res.Status, res.sig = StatusFail, sig
	res.Detail = sig.Reading(line) + ": " + line
	return res
}

// reSubMarker parses a KIBBLE-SUB marker into the cited subcommand and the
// exit code its help probe returned.
var reSubMarker = regexp.MustCompile(`^KIBBLE-SUB (.+) CODE=(-?\d+)$`)

// reFlagMarker parses a KIBBLE-FLAG marker into the probed flag and the exit
// code the binary answered with.
var reFlagMarker = regexp.MustCompile(`^KIBBLE-FLAG (--?\S+) CODE=(-?\d+)$`)

// reArchMismatch matches the errors a binary built for another architecture
// produces, so an emulation artifact of the host is not reported as the tool
// failing its smoke test.
var reArchMismatch = regexp.MustCompile(`qemu-\w+: |Exec format error|cannot execute binary file`)

// reLoaderError matches the dynamic loader refusing to start a binary because
// a shared library it needs cannot be found or loaded.
var reLoaderError = regexp.MustCompile(`error while loading shared libraries|Library not loaded`)

// reANSI matches the escape sequences a program writes to color or reposition
// its own output. Both the color form and the wider set of control sequences
// are covered, since a progress bar redrawing itself is as unwelcome in a
// report as a color code.
var reANSI = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\r`)

// stripANSI removes terminal control sequences from captured output.
func stripANSI(s string) string {
	if !strings.ContainsAny(s, "\x1b\r") {
		return s
	}
	return reANSI.ReplaceAllString(s, "")
}

// lastLine returns the final non-empty line, for compact error detail.
func lastLine(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return strings.TrimSpace(lines[len(lines)-1])
}

// reShellTiming matches a line of the report the shell's `time` keyword writes
// after the command it timed. A document writing `time rg ...` is showing the
// reader how long the search takes, and the three lines that come back are the
// shell talking about the run rather than the command talking about its work.
// Left in, they are the last thing in the output, so they become the failure's
// explanation and hide the real one, and a command that said nothing at all
// looks like a command that spoke.
var reShellTiming = regexp.MustCompile(`^(real|user|sys)\s+[0-9]+m[0-9.]+s$`)

// stripShellTiming removes the shell's timing report from captured output.
func stripShellTiming(s string) string {
	lines := strings.Split(s, "\n")
	out := lines[:0]
	for _, line := range lines {
		if reShellTiming.MatchString(strings.TrimSpace(line)) {
			continue
		}
		out = append(out, line)
	}
	return strings.Join(out, "\n")
}

// reWrapperSummary matches the closing line a build tool prints after the tool
// it invoked has already reported the real error. It names the target that
// failed and nothing about why.
var reWrapperSummary = regexp.MustCompile(
	`^(make(\[\d+\])?: (\*\*\*|Entering|Leaving)|npm ERR!|yarn ERR|` +
		`error: could not compile|error: failed to compile|error: build failed|` +
		`FAILED:|ninja: build stopped|` +
		`To reuse those artifacts|Blocking waiting for file lock|` +
		`(Compiling|Building|Finished|Downloading|Updating) )|` +
		// Modern npm prefixes every line, so the bare prefix says nothing about
		// which line matters. These are the ones that never do: the exit code,
		// the install path, the command it ran, its own upgrade nagging, and
		// the footer naming a debug log inside a container nobody can open.
		// Skipping them is what leaves the sentence that names the cause.
		`^npm (notice|warn|WARN)\b|` +
		`^npm error (code|path|signal|errno|syscall|command|A complete log)\b|` +
		// cargo prints this after the compiler has already said what broke, and
		// it is the last line, so a tail-first reader hands it back as the
		// explanation. mise's install reported exactly this and nothing else.
		`^warning: build failed, waiting for other jobs|` +
		// Rust ends every panic on this hint, below the message that says what
		// went wrong. genact's broken pipe was reported as the hint.
		"^note: run with `RUST_BACKTRACE=")

// reUsageHeading matches the banner a tool prints above its own usage screen
// when it rejects an argument.
var reUsageHeading = regexp.MustCompile(`(?i)^(usage|options|flags|commands)\b|^usage:`)

// reErrorDeclaration matches the line where a parser says what it refused.
// It is the sentence a reader needs, and it sits at the top of the output,
// above the usage screen a tool prints after it.
var reErrorDeclaration = regexp.MustCompile(
	`(?i)^(error|fatal|panic)\b|flag provided but not defined|` +
		`\b(unknown|unrecognized|invalid|unexpected) (flag|option|command|subcommand|argument)\b|` +
		`\bno such (flag|option|command|subcommand)\b|` +
		// npm says "npm error" rather than starting the line with the word, so
		// without this every npm failure fell past the declarations to the last
		// line printed, which npm reserves for the path of a debug log.
		`^npm error\b`)

// buildFailLine picks the line that best explains a failed build. A real error
// declaration, such as cargo's "error[E0432]: unresolved import", is preferred
// over a build tool's trailing summary, since the summary names the target
// that failed and nothing about why. It falls back to failureLine when no such
// declaration was captured.
func buildFailLine(lines []string) string {
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if reErrorDeclaration.MatchString(line) && !reWrapperSummary.MatchString(line) {
			return line
		}
	}
	return failureLine(lines)
}

// failureLine returns the most informative line of a failure. Reporting a
// wrapper's summary hides the error a reader needs, so the summary is skipped
// in favor of the last line that says what actually broke. A tool that answers
// a bad argument by printing its whole usage screen is the other direction of
// the same mistake: the last line there is the final flag's description, which
// tells a reader nothing, so an error the parser declared above the screen
// wins over anything below it. A tail that is only a location, a stack frame
// or a path, gives way to the line that says what went wrong: lux ends a Go
// panic on runtime/asm_arm64.s:1447, and rtk ends on the path it looked in.
func failureLine(lines []string) string {
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if !reErrorDeclaration.MatchString(line) {
			continue
		}
		// The declaration only outranks the tail when a usage screen follows
		// it, since that is the case where the tail is boilerplate.
		for _, rest := range lines[i+1:] {
			if reUsageHeading.MatchString(strings.TrimSpace(rest)) {
				return line
			}
		}
		break
	}
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" || reWrapperSummary.MatchString(line) {
			continue
		}
		if reLocationLine.MatchString(line) {
			if first := explainingLine(lines); first != "" {
				return first
			}
		}
		return line
	}
	return lastLine(lines)
}

// reLocationLine matches a line that only says where something happened: a
// source location with nothing after it, a stack frame, a traceback header, or
// a bare path. A log line that opens with a location and goes on to say what
// failed, as Go tests print them, is not one.
var reLocationLine = regexp.MustCompile(
	`^\S+\.(go|s|rs|py|c|cc|cpp):\d+(:\d+)?( \+0x[0-9a-f]+)?$|^goroutine \d+|^at .+\(.+:\d+\)$` +
		`|^Traceback|^/[^\s:]+$`)

// explainingLine returns the first error declaration in lines, or failing
// that the first line that is not itself a location, empty when there is none.
// A line that ends in a colon introduces the next one, as lux prints
// "Downloading <url> error:" above the cause, so the two are joined.
func explainingLine(lines []string) string {
	first := -1
	for i, line := range lines {
		line = strings.TrimSpace(line)
		if reErrorDeclaration.MatchString(line) {
			return line
		}
		if first < 0 && line != "" && !reLocationLine.MatchString(line) {
			first = i
		}
	}
	if first < 0 {
		return ""
	}
	out := strings.TrimSpace(lines[first])
	if strings.HasSuffix(out, ":") {
		for _, next := range lines[first+1:] {
			if next = strings.TrimSpace(next); next != "" {
				if !reLocationLine.MatchString(next) {
					out += " " + next
				}
				break
			}
		}
	}
	return out
}
