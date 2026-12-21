package main

import (
	"archive/tar"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/dcadolph/kibble/internal/config"
	"github.com/dcadolph/kibble/internal/evidence"
	kplan "github.com/dcadolph/kibble/internal/plan"
	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// examplePlan builds a small plan for executor tests: one step of runnable
// lines around one planned skip.
func examplePlan() *kplan.Plan {
	return &kplan.Plan{
		Repo: "repo", Binaries: []string{"tool"},
		Installs: []kplan.PlanInstall{{Cmd: "go install example.com/tool@latest", Ecosystem: "go"}},
		Steps: []kplan.PlanStep{{
			ID: "b1",
			Lines: []kplan.PlanLine{
				{Cmd: "tool init"},
				{Cmd: "tool ask"},
				{Cmd: "tool check", NonzeroOK: true},
			},
		}},
	}
}

// sessionOut fabricates container output for a plan's markers.
func sessionOut(lines ...string) string {
	return strings.Join(lines, "\n") + "\n"
}

func TestClassifyExample(t *testing.T) {
	t.Parallel()
	step := InstallStep{Repo: "repo", Kind: "example"}
	tests := []struct {
		Out        string
		Wrapped    map[string]bool
		Plan       *kplan.Plan
		End        sessionEnd
		WantStatus Status
		WantLines  []Status
	}{{ // Test 0: all lines pass.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=0",
			"KIBBLE-LINE b1:1 CODE=0",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		WantStatus: StatusVerified,
		WantLines:  []Status{StatusVerified, StatusVerified, StatusVerified},
	}, { // Test 1: a plain failure names the line and fails the repo.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=0",
			"flag provided but not defined: -corrupt",
			"KIBBLE-LINE b1:1 CODE=2",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		WantStatus: StatusFail,
		WantLines:  []Status{StatusVerified, StatusFail, StatusVerified},
	}, { // Test 2: a documented nonzero exit passes.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=0",
			"KIBBLE-LINE b1:1 CODE=0",
			"KIBBLE-LINE b1:2 CODE=1",
			"KIBBLE-DONE"),
		WantStatus: StatusVerified,
		WantLines:  []Status{StatusVerified, StatusVerified, StatusVerified},
	}, { // Test 2a: a setting the document never names is the document's gap.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=0",
			"mytool: MYTOOL_CLIENT_ID not set: register an Entra app",
			"KIBBLE-LINE b1:1 CODE=1",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		WantStatus: StatusGap,
		WantLines:  []Status{StatusVerified, StatusGap, StatusVerified},
	}, { // Test 2b: a credential-shaped name without missing wording is not
		// excused as credentials, so the gate judges the line.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=0",
			"mytool: MY_TOKEN was rejected by the parser",
			"KIBBLE-LINE b1:1 CODE=1",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		WantStatus: StatusVerified,
		WantLines:  []Status{StatusVerified, StatusBlocked, StatusVerified},
	}, { // Test 2c: when the document names the setting, supplying it is the
		// reader's job, so the same failure is a skip and not a gap.
		Plan: &kplan.Plan{
			Repo: "repo", Binaries: []string{"tool"},
			Steps: []kplan.PlanStep{{ID: "b1", Lines: []kplan.PlanLine{
				{Cmd: "export MYTOOL_CLIENT_ID=<application-client-id>", Skip: "placeholder"},
				{Cmd: "tool ask"},
				{Cmd: "tool check", NonzeroOK: true},
			}}},
		},
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=0",
			"mytool: MYTOOL_CLIENT_ID not set: register an Entra app",
			"KIBBLE-LINE b1:1 CODE=1",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		WantStatus: StatusVerified,
		WantLines:  []Status{StatusSkipped, StatusSkipped, StatusVerified},
	}, { // Test 2d: a setting named only on a hint line is advice, so the
		// gate judges the line.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=0",
			"error: build failed",
			"hint: set MYTOOL_HOME=/tmp/x to move the cache",
			"KIBBLE-LINE b1:1 CODE=1",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		WantStatus: StatusVerified,
		WantLines:  []Status{StatusVerified, StatusBlocked, StatusVerified},
	}, { // Test 2e: a missing phrase on one line and a setting on an info line
		// do not combine into a missing setting.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=0",
			"mytool: cache is missing",
			"info: see MYTOOL_CACHE_DIR in the manual",
			"KIBBLE-LINE b1:1 CODE=1",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		WantStatus: StatusVerified,
		WantLines:  []Status{StatusVerified, StatusBlocked, StatusVerified},
	}, { // Test 3: a named setting the document omits is a gap, so this
		// fixture's key reports rather than disappearing into a skip.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=0",
			"error: ANTHROPIC_API_KEY is not set",
			"KIBBLE-LINE b1:1 CODE=2",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		WantStatus: StatusGap,
		WantLines:  []Status{StatusVerified, StatusGap, StatusVerified},
	}, { // Test 4: a wrapped 124 is a hang, and it wins over pass lines.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=124",
			"KIBBLE-LINE b1:1 CODE=0",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		Wrapped:    map[string]bool{"b1:0": true},
		WantStatus: StatusTimeout,
		WantLines:  []Status{StatusTimeout, StatusVerified, StatusVerified},
	}, { // Test 5: a killed session times out the running line, and the lines
		// behind it are blocked rather than skipped. The session spent its
		// budget before reaching them, which is kibble's limit and not a
		// decision it made about the document.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=0"),
		End:        sessionEnd{expired: true},
		WantStatus: StatusTimeout,
		WantLines:  []Status{StatusVerified, StatusTimeout, StatusBlocked},
	}, { // Test 6: an aborted install skips the examples.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=1",
			"build error tail",
			"KIBBLE-ABORT"),
		WantStatus: StatusSkipped,
	}, { // Test 7: a query with no data in the fresh session skips.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=0",
			"no entries on 2026-07-11",
			"KIBBLE-LINE b1:1 CODE=4",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		WantStatus: StatusVerified,
		WantLines:  []Status{StatusVerified, StatusSkipped, StatusVerified},
	}, { // Test 8: a missing helper command skips.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=0",
			"exec: \"dbus-launch\": executable file not found in $PATH",
			"KIBBLE-LINE b1:1 CODE=3",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		WantStatus: StatusVerified,
		WantLines:  []Status{StatusVerified, StatusSkipped, StatusVerified},
	}, { // Test 8a: a tool that asks for an interactive terminal skips.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=0",
			"tool: connect needs an interactive terminal; use 'tool index' for scripts",
			"KIBBLE-LINE b1:1 CODE=1",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		WantStatus: StatusVerified,
		WantLines:  []Status{StatusVerified, StatusSkipped, StatusVerified},
	}, { // Test 8b: a tool that aborts an interactive approval changed
		// nothing, so the document is not broken.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=0",
			"Aborted. Nothing was changed.",
			"KIBBLE-LINE b1:1 CODE=8",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		WantStatus: StatusVerified,
		WantLines:  []Status{StatusVerified, StatusSkipped, StatusVerified},
	}, { // Test 8c: a Makefile reaching for a tool the image lacks skips.
		// dash reports it without the word command, and make exits 2 rather
		// than 127, so neither of the older signals fires.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=0",
			"sh: 1: zip: not found",
			"make: *** [Makefile:70: extension-package] Error 127",
			"KIBBLE-LINE b1:1 CODE=2",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		WantStatus: StatusVerified,
		WantLines:  []Status{StatusVerified, StatusSkipped, StatusVerified},
	}, { // Test 8d: an exit 1 with nothing to say is blocked. A search that
		// matches nothing looks exactly like this, and so does a command that
		// died without a word, so the silence is not evidence for the good
		// reading.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=0",
			"KIBBLE-LINE b1:1 CODE=1",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		WantStatus: StatusVerified,
		WantLines:  []Status{StatusVerified, StatusBlocked, StatusVerified},
	}, { // Test 8e: an exit 1 that printed an error is not silence, so the gate judges it.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=0",
			"tool: cannot parse config at line 3",
			"KIBBLE-LINE b1:1 CODE=1",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		WantStatus: StatusVerified,
		WantLines:  []Status{StatusVerified, StatusBlocked, StatusVerified},
	}, { // Test 8f: a capability left out of this build is the install's
		// shape, not a mistake in the line.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=0",
			"rg: PCRE2 is not available in this build of ripgrep",
			"KIBBLE-LINE b1:1 CODE=2",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		WantStatus: StatusVerified,
		WantLines:  []Status{StatusVerified, StatusSkipped, StatusVerified},
	}, { // Test 9: a tool reporting something not installed is blocked, not
		// skipped and not failed. This wording is how a tool names a system
		// package the container lacks and how it names its own plugin, which
		// would be a step the document never wrote down. Kibble cannot read
		// which from the sentence, so it claims neither.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=0",
			"ffmpeg is not installed. Install it from https://ffmpeg.org",
			"KIBBLE-LINE b1:1 CODE=1",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		WantStatus: StatusVerified,
		WantLines:  []Status{StatusVerified, StatusBlocked, StatusVerified},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			plan := test.Plan
			if plan == nil {
				plan = examplePlan()
			}
			res := classifyExample(step, plan, test.Out, test.Wrapped, 0, lineTimeout, test.End)
			if res.Status != test.WantStatus {
				t.Errorf("status = %s, want %s (detail %q)", res.Status, test.WantStatus, res.Detail)
			}
			if test.WantLines == nil {
				return
			}
			var got []Status
			for _, s := range res.example.Steps {
				for _, l := range s.Lines {
					got = append(got, l.Status)
				}
			}
			if diff := cmp.Diff(test.WantLines, got); diff != "" {
				t.Errorf("line statuses mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestClassifyExampleMarkerRecovery checks that a documented line whose
// output ends without a trailing newline still reports its own result. The
// session prints each marker on a fresh line, and the parser recovers one
// that arrives glued to earlier output anyway, so a real failure is never
// filed as a line that did not run.
func TestClassifyExampleMarkerRecovery(t *testing.T) {
	t.Parallel()
	step := InstallStep{Repo: "repo", Kind: "example"}
	tests := []struct {
		Out        string
		WantStatus Status
		WantLines  []Status
	}{{ // Test 0: a passing line whose output has no trailing newline.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"1.2.3KIBBLE-LINE b1:0 CODE=0",
			"KIBBLE-LINE b1:1 CODE=0",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		WantStatus: StatusVerified,
		WantLines:  []Status{StatusVerified, StatusVerified, StatusVerified},
	}, { // Test 1: a failing line whose output has no trailing newline.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=0",
			"unknown flag: --boomKIBBLE-LINE b1:1 CODE=3",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		WantStatus: StatusFail,
		WantLines:  []Status{StatusVerified, StatusFail, StatusVerified},
	}, { // Test 2: the newline the session prints keeps the marker on its own line.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"1.2.3",
			"KIBBLE-LINE b1:0 CODE=0",
			"KIBBLE-LINE b1:1 CODE=0",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		WantStatus: StatusVerified,
		WantLines:  []Status{StatusVerified, StatusVerified, StatusVerified},
	}, { // Test 3: output glued to the marker is still that line's output.
		Out: sessionOut(
			"KIBBLE-BUILD CODE=0",
			"KIBBLE-STEP b1 START",
			"KIBBLE-LINE b1:0 CODE=0",
			"ffmpeg is not installedKIBBLE-LINE b1:1 CODE=1",
			"KIBBLE-LINE b1:2 CODE=0",
			"KIBBLE-DONE"),
		WantStatus: StatusVerified,
		WantLines:  []Status{StatusVerified, StatusBlocked, StatusVerified},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			res := classifyExample(step, examplePlan(), test.Out, nil, 0, lineTimeout, sessionEnd{})
			if res.Status != test.WantStatus {
				t.Errorf("status = %s, want %s (detail %q)", res.Status, test.WantStatus, res.Detail)
			}
			var got []Status
			for _, s := range res.example.Steps {
				for _, l := range s.Lines {
					got = append(got, l.Status)
				}
			}
			if diff := cmp.Diff(test.WantLines, got); diff != "" {
				t.Errorf("line statuses mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestResolveDependentFailures(t *testing.T) {
	t.Parallel()
	plan := &kplan.Plan{Binaries: []string{"tool"}}
	tests := []struct {
		Steps []exampleStep
		Want  []Status
	}{{ // Test 0: a failure citing a skipped command is blocked. Naming the
		// command is grounds to stop calling the line broken, since the
		// session never ran what it asked for, but not grounds to call the
		// document fine.
		Steps: []exampleStep{{ID: "b1", Lines: []lineResult{
			{Cmd: "tool recall x", Status: StatusFail,
				output: "no index found: run `tool reindex` first"},
			{Cmd: "tool reindex", Status: StatusSkipped},
		}}},
		Want: []Status{StatusBlocked, StatusSkipped},
	}, { // Test 1: a failure after a skip in the same family stays a failure.
		// The shared subcommand is a resemblance, not a cause, and this case
		// said so while expecting the failure to be suppressed anyway. A skip
		// is kibble's own choice not to run something; it is a fact about
		// kibble and not about the document's sequence.
		Steps: []exampleStep{{ID: "b1", Lines: []lineResult{
			{Cmd: "tool encrypt enable", Status: StatusSkipped},
			{Cmd: "tool encrypt disable", Status: StatusFail, output: "vault is not encrypted"},
		}}},
		Want: []Status{StatusSkipped, StatusFail},
	}, { // Test 2: an unrelated failure stays a failure.
		Steps: []exampleStep{{ID: "b1", Lines: []lineResult{
			{Cmd: "tool stats", Status: StatusFail, output: "panic: bad state"},
		}}},
		Want: []Status{StatusFail},
	}, { // Test 2a: a failure whose output tells the reader to run a sibling
		// command that never ran is describing session state. That is reason
		// enough not to convict the document and not reason to clear it.
		Steps: []exampleStep{{ID: "b1", Lines: []lineResult{
			{Cmd: "tool login", Status: StatusSkipped},
			{Cmd: "tool promote", Status: StatusFail,
				output: "tool: no hold id: pass --id or run tool request first"},
		}}},
		Want: []Status{StatusSkipped, StatusBlocked},
	}, { // Test 2b: the same failure stands when the named command did run
		// and passed, since then the document's sequence really is broken.
		Steps: []exampleStep{{ID: "b1", Lines: []lineResult{
			{Cmd: "tool request", Status: StatusVerified},
			{Cmd: "tool promote", Status: StatusFail,
				output: "tool: no hold id: pass --id or run tool request first"},
		}}},
		Want: []Status{StatusVerified, StatusFail},
	}, { // Test 3: a failure citing a line the document's own gap stopped is
		// blocked, so the gap is reported once instead of once per dependent
		// command. The gap itself stays a gap, and it is the finding worth
		// fixing.
		Steps: []exampleStep{{ID: "b1", Lines: []lineResult{
			{Cmd: "tool recall x", Status: StatusFail,
				output: "no index found: run `tool reindex` first"},
			{Cmd: "tool reindex", Status: StatusGap},
		}}},
		Want: []Status{StatusBlocked, StatusGap},
	}, { // Test 4: a failure after a gap in the same family is blocked too.
		Steps: []exampleStep{{ID: "b1", Lines: []lineResult{
			{Cmd: "tool index build", Status: StatusGap},
			{Cmd: "tool index query", Status: StatusFail, output: "no index"},
		}}},
		Want: []Status{StatusGap, StatusBlocked},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			run := &exampleRun{Steps: test.Steps}
			resolveDependentFailures(run, plan)
			var got []Status
			for _, s := range run.Steps {
				for _, l := range s.Lines {
					got = append(got, l.Status)
				}
			}
			if diff := cmp.Diff(test.Want, got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestSessionScript(t *testing.T) {
	t.Parallel()
	plan := examplePlan()
	plan.Packages = []string{"age"}
	plan.Env = map[string]string{"B": "2", "A": "1"}
	plan.Fixtures = []config.Fixture{{Path: "docs/notes.md", Contents: "hello\n"}}
	plan.Steps[0].Lines[1].Skip = "needs an interactive sign-in"
	script, wrapped := sessionScript(plan, 240, 90)

	for _, want := range []string{
		"bash -ec 'go install example.com/tool@latest'",
		"apt-get install -y -qq --no-install-recommends age",
		"mkdir -p 'docs'",
		"export A='1'",
		"export B='2'",
		"KIBBLE-STEP b1 START",
		"timeout 90 tool init",
		`printf '\nKIBBLE-LINE b1:1 SKIP\n'`,
		// Each runnable line captures its pipeline status so a failing
		// producer is not hidden by a consumer that exits zero.
		"__pipecode()",
		`__ps=("${PIPESTATUS[@]}")`,
		`__pipecode "${__ps[@]}"`,
		"KIBBLE-DONE",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script missing %q", want)
		}
	}
	// Every marker starts its own line, so output that ends without a newline
	// cannot swallow the marker printed after it.
	for _, marker := range []string{"KIBBLE-STEP", "KIBBLE-LINE", "KIBBLE-DONE", "KIBBLE-BUILD"} {
		for _, line := range strings.Split(script, "\n") {
			if strings.Contains(line, marker) && !strings.Contains(line, `printf '\n`) {
				t.Errorf("marker %s printed without a leading newline: %q", marker, line)
			}
		}
	}
	if !wrapped["b1:0"] || !wrapped["b1:2"] {
		t.Errorf("wrapped = %v, want b1:0 and b1:2 wrapped", wrapped)
	}
	if idx := strings.Index(script, "export A='1'"); idx > strings.Index(script, "export B='2'") {
		t.Error("env exports are not in sorted order")
	}
}

func TestIsSimpleCommand(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In   string
		Want bool
	}{{ // Test 0: a plain invocation wraps.
		In: "tool run notes.md", Want: true,
	}, { // Test 1: pipes do not wrap.
		In: "echo x | tool run", Want: false,
	}, { // Test 2: redirects do not wrap.
		In: "echo x > f.yaml", Want: false,
	}, { // Test 3: builtins do not wrap.
		In: "export K=v", Want: false,
	}, { // Test 4: assignments do not wrap.
		In: "PUB=$(tool key)", Want: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := isSimpleCommand(test.In); got != test.Want {
				t.Errorf("isSimpleCommand(%q) = %v, want %v", test.In, got, test.Want)
			}
		})
	}
}

// TestRedirectDirs checks that redirect targets get their parent directories
// created, so docs redirecting into standard user paths do not fail.
func TestRedirectDirs(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In       string
		WantDirs []string
	}{{ // Test 0: a home-relative completion path.
		In:       "tool --gen bash > ~/.local/share/bash-completion/completions/tool",
		WantDirs: []string{`"$HOME"/.local/share/bash-completion/completions`},
	}, { // Test 1: a bare filename needs no directory.
		In: "tool list > out.txt",
	}, { // Test 2: a relative nested path.
		In:       "tool export > exports/data.json",
		WantDirs: []string{"'exports'"},
	}, { // Test 3: a target with an expansion is left alone.
		In: "tool export > $OUT/data.json",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := redirectDirs(test.In)
			if diff := cmp.Diff(test.WantDirs, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("dirs mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestResolveMissingBinaries checks that a failing line invoking a documented
// binary the session lacks becomes a skip, while other failures stay real.
func TestResolveMissingBinaries(t *testing.T) {
	t.Parallel()
	plan := &kplan.Plan{Binaries: []string{"tool", "conda"}}
	tests := []struct {
		Have map[string]bool
		In   []lineResult
		Want []Status
	}{{ // Test 0: the absent binary's failure becomes a skip.
		Have: map[string]bool{"tool": true},
		In: []lineResult{
			{Cmd: "conda install -c conda-forge tool", Status: StatusFail},
			{Cmd: "tool run", Status: StatusVerified},
		},
		Want: []Status{StatusSkipped, StatusVerified},
	}, { // Test 1: a failure on a present binary stays a failure.
		Have: map[string]bool{"tool": true},
		In:   []lineResult{{Cmd: "tool run", Status: StatusFail}},
		Want: []Status{StatusFail},
	}, { // Test 2: no recorded binaries leaves everything alone.
		Have: nil,
		In:   []lineResult{{Cmd: "conda install tool", Status: StatusFail}},
		Want: []Status{StatusFail},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			run := &exampleRun{Steps: []exampleStep{{ID: "b1", Lines: test.In}}}
			resolveMissingBinaries(run, plan, test.Have)
			var got []Status
			for _, l := range run.Steps[0].Lines {
				got = append(got, l.Status)
			}
			if diff := cmp.Diff(test.Want, got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestRepoTar checks that generated directories are left out of the session
// stream. Streaming them wastes the budget on output nobody documents and can
// push the source a document needs past the cap.
func TestRepoTar(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	files := map[string]string{
		"wasm/main.go":                   "package main",
		"README.md":                      "# T",
		"node_modules/pkg/index.js":      "x",
		"jetbrains/build/reports/a.html": "<html>",
		".git/config":                    "[core]",
		"target/debug/app":               "bin",
	}
	for name, body := range files {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	data, truncated := repoTar(dir)
	if truncated {
		t.Error("small tree reported as truncated")
	}
	var got []string
	tr := tar.NewReader(bytes.NewReader(data))
	for {
		h, err := tr.Next()
		if err != nil {
			break
		}
		got = append(got, h.Name)
	}
	sort.Strings(got)
	want := []string{"README.md", "wasm/main.go"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("streamed files mismatch (-want +got):\n%s", diff)
	}
}

// TestRepoTarKeepsTrackedDirs checks that a directory named like build output
// is streamed when git tracks files in it, since goreleaser keeps source in
// internal/pipe/dist and k6 in internal/build, and that the same names stay out
// when nothing in them is tracked. A checkout cloned into a directory that is
// itself named like build output is still streamed.
func TestRepoTarKeepsTrackedDirs(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "build")
	tracked := map[string]string{
		"main.go":                  "package main",
		"internal/build/build.go":  "package build",
		"internal/pipe/dist/d.go":  "package dist",
		"vendor/dep/dep.go":        "package dep",
		"docs/guide.md":            "# G",
		"internal/build/sub/s.txt": "s",
	}
	untracked := map[string]string{
		"dist/app.tar.gz":           "bin",
		"node_modules/pkg/index.js": "x",
		"cmd/tool/build/out.o":      "obj",
		"internal/build/cache.bin":  "generated beside tracked source",
	}
	write := func(files map[string]string) {
		for name, body := range files {
			full := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
				t.Fatalf("write %s: %v", name, err)
			}
		}
	}
	write(tracked)
	for _, args := range [][]string{
		{"init", "-q"}, {"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", "init"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	write(untracked)
	names := func() []string {
		data, _ := repoTar(dir)
		var got []string
		tr := tar.NewReader(bytes.NewReader(data))
		for {
			h, err := tr.Next()
			if err != nil {
				break
			}
			got = append(got, h.Name)
		}
		sort.Strings(got)
		return got
	}
	want := []string{
		"docs/guide.md", "internal/build/build.go", "internal/build/cache.bin",
		"internal/build/sub/s.txt", "internal/pipe/dist/d.go", "main.go", "vendor/dep/dep.go",
	}
	if diff := cmp.Diff(want, names()); diff != "" {
		t.Errorf("streamed files mismatch (-want +got):\n%s", diff)
	}
	if !repoFits(dir) {
		t.Error("small tree reported as not fitting")
	}
	// Without an index there is nothing to say a name is source, so the skip
	// list decides alone, as it does for a source tarball.
	if err := os.RemoveAll(filepath.Join(dir, ".git")); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"docs/guide.md", "main.go"}, names()); diff != "" {
		t.Errorf("streamed files without an index mismatch (-want +got):\n%s", diff)
	}
}

// TestCheckoutTreeCarriesTrackedFilesWhole checks that a session building from
// the checkout receives a tracked file over the size limit, since k6 vendors a
// 4.9 MB source table and does not compile without it, that an untracked file
// of the same size stays out, and that a session with a documented install
// keeps the limit for both.
func TestCheckoutTreeCarriesTrackedFilesWhole(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	big := bytes.Repeat([]byte("x"), 3<<20)
	write := func(name string, body []byte) {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(full, body, 0o600); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	write("main.go", []byte("package main"))
	write("vendor/dep/tables.go", big)
	for _, args := range [][]string{
		{"init", "-q"}, {"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", "init"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	write("core.dump", big)
	built := &kplan.Plan{Installs: []kplan.PlanInstall{{FromCheckout: true}}}
	tests := []struct {
		Plan      *kplan.Plan
		WantNames []string
	}{{ // Test 0: a checkout build takes the tracked file whole and no stray one.
		Plan: built, WantNames: []string{"main.go", "vendor/dep/tables.go"},
	}, { // Test 1: a documented install keeps the size limit.
		Plan: &kplan.Plan{Installs: []kplan.PlanInstall{{}}}, WantNames: []string{"main.go"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			if _, err := treeTarTo(&buf, dir, sessionSpec(test.Plan, dir)); err != nil {
				t.Fatalf("treeTarTo: %v", err)
			}
			var got []string
			tr := tar.NewReader(&buf)
			for {
				h, err := tr.Next()
				if err != nil {
					break
				}
				got = append(got, h.Name)
			}
			sort.Strings(got)
			if diff := cmp.Diff(test.WantNames, got); diff != "" {
				t.Errorf("streamed files mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestEmptyPipelineSkips checks that a consumer reporting empty input reads
// as the search matching nothing, not as the document being wrong. The exit
// code it arrives with depends only on which stage the pipeline reports, so
// xargs answering 123 and the search itself answering 1 must read the same.
func TestEmptyPipelineSkips(t *testing.T) {
	t.Parallel()
	for _, code := range []int{123, 1} {
		lr := classifyLineResult(lineResult{Cmd: "rg foo -0 | xargs -0 sed -i 's/foo/bar/g'"},
			kplan.PlanLine{}, lineOutcome{code: code, output: "sed: no input files"}, false, nil, lineTimeout)
		if lr.Status != StatusBlocked {
			t.Errorf("code %d: status = %s, want %s", code, lr.Status, StatusBlocked)
		}
		if !strings.Contains(lr.Detail, "matched nothing") {
			t.Errorf("code %d: detail = %q, want it to mention matching nothing", code, lr.Detail)
		}
	}
	// A code that is evidence on its own is not excused by the wording.
	lr := classifyLineResult(lineResult{Cmd: "rg foo | xargs sed -i 's/foo/bar/'"},
		kplan.PlanLine{}, lineOutcome{code: 139, output: "sed: no input files"}, false, nil, lineTimeout)
	if lr.Status != StatusFail {
		t.Errorf("segfault: status = %s, want %s", lr.Status, StatusFail)
	}
	// A sed that failed for another reason is not excused as an empty search.
	// Its expression is written on the line, so its syntax error convicts.
	lr = classifyLineResult(lineResult{Cmd: "rg foo | xargs sed -i 's/foo/'"},
		kplan.PlanLine{}, lineOutcome{code: 123, output: "sed: -e expression #1, char 7: unterminated `s' command"}, false, nil, lineTimeout)
	if lr.Status != StatusFail || lr.sig != evidence.ExpressionSyntax {
		t.Errorf("verdict = %s %q, want %s %q", lr.Status, lr.sig, StatusFail, evidence.ExpressionSyntax)
	}
}

// TestGoModuleLacksPackage checks that a go install resolving to a module
// version without the documented package convicts, and that its detail names
// the package and the version without guessing a cause.
func TestGoModuleLacksPackage(t *testing.T) {
	t.Parallel()
	out := "go: github.com/johnkerl/miller/v6/cmd/mlr@latest: module github.com/johnkerl/miller@latest " +
		"found (v5.10.4+incompatible), but does not contain package github.com/johnkerl/miller/v6/cmd/mlr"
	lr := classifyLineResult(lineResult{Cmd: "go install github.com/johnkerl/miller/v6/cmd/mlr@latest"},
		kplan.PlanLine{}, lineOutcome{code: 1, output: out}, false, nil, lineTimeout)
	if lr.Status != StatusFail || lr.sig != evidence.UnknownPackage {
		t.Errorf("verdict = %s %q, want %s %q", lr.Status, lr.sig, StatusFail, evidence.UnknownPackage)
	}
	want := "exited 1: the docs install github.com/johnkerl/miller/v6/cmd/mlr, but the module version " +
		"Go resolves (v5.10.4+incompatible) does not contain it: " + out
	if diff := cmp.Diff(want, lr.Detail); diff != "" {
		t.Errorf("detail mismatch (-want +got):\n%s", diff)
	}
}

// TestNonzeroOKCap checks that a documented nonzero exit excuses only an
// ordinary program exit, so a crash or a missing command cannot be laundered
// into a pass by a note that some nonzero exits are expected.
func TestNonzeroOKCap(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Name       string
		Code       int
		Output     string
		WantStatus Status
	}{{ // Test 0: a linter exiting 1 to signal a finding is the documented case.
		Name: "found", Code: 1, WantStatus: StatusVerified,
	}, { // Test 1: a segfault is never documented behavior.
		Name: "segfault", Code: 139, WantStatus: StatusFail,
	}, { // Test 2: an abort is never documented behavior.
		Name: "abort", Code: 134, WantStatus: StatusFail,
	}, { // Test 3: a missing command is a skip, not a laundered pass.
		Name: "notfound", Code: 127, Output: "tool: command not found", WantStatus: StatusSkipped,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d %s", testNum, test.Name), func(t *testing.T) {
			t.Parallel()
			lr := classifyLineResult(lineResult{Cmd: "tool check"},
				kplan.PlanLine{NonzeroOK: true}, lineOutcome{code: test.Code, output: test.Output}, false, nil, lineTimeout)
			if lr.Status != test.WantStatus {
				t.Errorf("status = %s, want %s (detail %q)", lr.Status, test.WantStatus, lr.Detail)
			}
		})
	}
}

// TestMissingFileArg checks that only an error naming one of the command's
// own arguments reads as a missing file. ripgrep's guide searches a
// some-utf16-file the reader is meant to bring, and calling that a failure
// convicted a document that says "that's just an example" one line later.
func TestMissingFileArg(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Cmd    string
		Output string
		Want   string
	}{{ // Test 0: ripgrep's IO error names the missing argument.
		Cmd:    "rg '(?-u)\\(' -E none -a some-utf16-file",
		Output: "rg: some-utf16-file: IO error for operation on some-utf16-file: No such file or directory (os error 2)",
		Want:   "some-utf16-file",
	}, { // Test 1: a plain shell error names the missing argument.
		Cmd:    "tool render report.md",
		Output: "tool: report.md: No such file or directory",
		Want:   "report.md",
	}, { // Test 2: a file the command never names is the tool's own problem.
		Cmd:    "tool run",
		Output: "tool: config.toml: No such file or directory",
		Want:   "",
	}, { // Test 3: a failure that is not about a file is left alone.
		Cmd:    "tool run input.txt",
		Output: "tool: input.txt: parse error at line 3",
		Want:   "",
	}, { // Test 4: a quoted argument still matches the reported name.
		Cmd:    "tool render 'report.md'",
		Output: "tool: report.md: No such file or directory",
		Want:   "report.md",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := missingFileArg(test.Cmd, test.Output); got != test.Want {
				t.Errorf("missingFileArg = %q, want %q", got, test.Want)
			}
		})
	}
}
