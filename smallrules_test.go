package main

import (
	"fmt"
	"strings"
	"testing"

	kplan "github.com/dcadolph/kibble/internal/plan"
)

// TestExcuseWordings checks the excuses that once matched a wording too widely, each beside the
// case it exists for.
func TestExcuseWordings(t *testing.T) {
	t.Parallel()
	const refused = "Cloning into 'x'...\nfatal: could not read Username for 'https://github.com': " +
		"No such device or address"
	tests := []struct {
		Cmd        string
		Output     string
		Code       int
		Restricted bool
		Origin     string
		WantStatus Status
		WantReason Reason
	}{{ // Test 0: A query that found no data.
		Cmd: "tool query", Code: 1, Output: "no matching records", WantStatus: StatusSkipped, WantReason: ReasonNoDataExpected,
	}, { // Test 1: A package that does not exist is not an empty query.
		Cmd: "tool add x", Code: 1, Output: "No matching distribution found for x",
		WantStatus: StatusBlocked, WantReason: ReasonNoEvidence,
	}, { // Test 2: A shell reporting a missing program at another exit.
		Cmd: "tool pack", Code: 2, Output: "sh: 1: zip: not found", WantStatus: StatusSkipped,
		WantReason: ReasonMissingDependency,
	}, { // Test 3: A script's own shell names the script.
		Cmd: "tool pack", Code: 2, Output: "./pack.sh: line 3: zip: command not found",
		WantStatus: StatusSkipped, WantReason: ReasonMissingDependency,
	}, { // Test 4: A tool reporting something of its own.
		Cmd: "tool pack", Code: 2, Output: "manifest: not found in bundle", WantStatus: StatusBlocked,
		WantReason: ReasonNoEvidence,
	}, { // Test 5: The word error names no program.
		Cmd: "tool pack", Code: 2, Output: "sh: error: not found here", WantStatus: StatusBlocked,
		WantReason: ReasonNoEvidence,
	}, { // Test 6: A host the line writes that does not exist.
		Cmd: "tool get https://api.tooool.dev/x", Code: 1, WantStatus: StatusFail,
		Output: "dial tcp: lookup api.tooool.dev on 10.0.0.2:53: no such host",
	}, { // Test 7: A host reserved for examples is the reader's to replace.
		Cmd: "tool get https://api.example.com/x", Code: 1, WantStatus: StatusBlocked, WantReason: ReasonMissingDependency,
		Output: "dial tcp: lookup api.example.com on 10.0.0.2:53: no such host",
	}, { // Test 8: A host the line never wrote.
		Cmd: "tool sync", Code: 1, WantStatus: StatusBlocked, WantReason: ReasonMissingDependency,
		Output: "dial tcp: lookup api.tooool.dev on 10.0.0.2:53: no such host",
	}, { // Test 9: A clone the host refused is a dead link to every reader.
		Cmd: "git clone https://github.com/acme/gone", Code: 128, Output: refused, WantStatus: StatusFail,
	}, { // Test 10: The document says access is limited.
		Cmd: "git clone https://github.com/acme/gone", Code: 128, Output: refused, Restricted: true,
		WantStatus: StatusBlocked, WantReason: ReasonNeedsCredentials,
	}, { // Test 11: The repository being checked is likely private.
		Cmd: "git clone https://github.com/acme/gone.git", Code: 128, Output: refused, Origin: "acme/gone",
		WantStatus: StatusBlocked, WantReason: ReasonNeedsCredentials,
	}, { // Test 12: A push asks for the reader's own sign-in.
		Cmd: "git push https://github.com/acme/gone", Code: 128, WantStatus: StatusSkipped, WantReason: ReasonInteractive,
		Output: strings.TrimPrefix(refused, "Cloning into 'x'...\n"),
	}, { // Test 13: make says this of a directory and never of a program.
		Cmd: `make -sC "d2-$VERSION" uninstall`, Code: 2,
		Output:     "make: *** d2-: No such file or directory.  Stop.",
		WantStatus: StatusBlocked, WantReason: ReasonMissingFixture,
	}, { // Test 14: A program make runs is still a program.
		Cmd: "make pack", Code: 2, Output: "make: zip: No such file or directory",
		WantStatus: StatusSkipped, WantReason: ReasonMissingDependency,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			o := lineOutcome{code: test.Code, output: test.Output, tools: []string{"tool"}, origin: test.Origin}
			got := classifyLineResult(lineResult{Cmd: test.Cmd}, kplan.PlanLine{Restricted: test.Restricted},
				o, false, nil, 0)
			if got.Status != test.WantStatus || got.Reason != test.WantReason {
				t.Errorf("got %s %q (%s), want %s %q", got.Status, got.Reason, got.Detail,
					test.WantStatus, test.WantReason)
			}
		})
	}
}

// TestInstallWordings checks the install failures that kibble itself caused or that the address
// settles, and that a listed library explains only a failure it could have caused.
func TestInstallWordings(t *testing.T) {
	t.Parallel()
	const header = "src/a.c:1:10: fatal error: openssl/ssl.h: No such file or directory"
	eof := "bash: -c: line 2: unexpected EOF while looking for matching ``'"
	listed := []packageCommand{{Packages: []string{"libssl-dev"}}}
	tests := []struct {
		Step       InstallStep
		Output     string
		Code       int
		WantStatus Status
	}{{ // Test 0: textual's rows, a recipe kibble cut in the wrong place.
		Step: InstallStep{Kind: "git-clone", Block: []string{"cd textual`"}}, Output: eof, Code: 2,
		WantStatus: StatusError,
	}, { // Test 1: A script the document hands to a shell is the document's.
		Step:   InstallStep{Kind: "git-clone", Block: []string{"bash -c 'echo `'"}},
		Output: eof, Code: 2, WantStatus: StatusBlocked,
	}, { // Test 2: autojump's address fails for every reader, whatever the network says.
		Step:   InstallStep{Kind: "git-clone", Module: "git://github.com/wting/autojump.git"},
		Output: "fatal: unable to connect to github.com:\ngithub.com[0: 1.2.3.4]: errno=Connection timed out", Code: 128,
		WantStatus: StatusFail,
	}, { // Test 3: Another host's address leaves the network its say.
		Step:   InstallStep{Kind: "git-clone", Module: "https://github.com/wting/autojump.git"},
		Output: "fatal: unable to access: Connection timed out", Code: 128, WantStatus: StatusError,
	}, { // Test 4: A library the page lists explains a build that lacks it.
		Step: InstallStep{Kind: "source-build", listed: listed}, Output: header, Code: 2, WantStatus: StatusBlocked,
	}, { // Test 5: It does not explain a flag the build tool refused.
		Step:   InstallStep{Kind: "source-build", Block: []string{"tool --bogus"}, listed: listed},
		Output: header + "\nerror: unexpected argument '--bogus' found", Code: 2, WantStatus: StatusFail,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			tail := strings.Split(test.Output, "\n")
			got := excuseInstall(convictBuild(Result{Step: test.Step}, test.Step, tail, test.Code),
				test.Step, test.Output, "image")
			if got.Status != test.WantStatus {
				t.Errorf("got %s %q (%s), want %s", got.Status, got.Reason, got.Detail, test.WantStatus)
			}
		})
	}
}
