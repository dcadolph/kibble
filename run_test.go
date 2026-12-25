package main

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/kibble/internal/checkout"
	"github.com/dcadolph/kibble/internal/config"
	kplan "github.com/dcadolph/kibble/internal/plan"
	"github.com/dcadolph/kibble/internal/sandbox"
)

// TestClassify checks that container output maps to the right status. A build
// timeout must not be reported as a failure.
func TestClassify(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantStatus Status
		WantSmoke  string
		WantDetail string
	}{{ // Test 0: built and smoke test passed.
		In:         "BUILDCODE=0\nSMOKECODE=0\nSMOKELINE=tool version 1.0\n",
		WantStatus: StatusVerified, WantSmoke: "tool version 1.0",
	}, { // Test 1: built but the binary did not respond cleanly.
		In:         "BUILDCODE=0\nSMOKECODE=2\nSMOKELINE=Usage of tool:\n",
		WantStatus: StatusBuilt, WantSmoke: "Usage of tool:",
	}, { // Test 2: build exceeded the timeout, so the result is unknown.
		In:         "BUILDCODE=124\ngo: downloading github.com/pkg/errors v0.9.1\n",
		WantStatus: StatusTimeout,
	}, { // Test 3: build failed with a compile error.
		In:         "BUILDCODE=1\n# example.com/tool/pkg/foo\npkg/foo/bar.go:10:2: undefined: Baz\n",
		WantStatus: StatusFail,
		WantDetail: "the code the docs build does not compile: pkg/foo/bar.go:10:2: undefined: Baz",
	}, { // Test 4: no marker at all is kibble's own error, not a doc failure.
		In:         "docker: Error response from daemon: pull access denied\n",
		WantStatus: StatusError, WantDetail: "kibble could not run the step",
	}, { // Test 5: a recipe that runs but produces no binary is unverified.
		In:         "BUILDCODE=0\nNOBIN=1\n",
		WantStatus: StatusRan, WantDetail: "no binary to smoke-test",
	}, { // Test 6: a smoke test that fails on a cross-architecture binary.
		In:         "BUILDCODE=0\nSMOKECODE=1\nSMOKELINE=qemu-aarch64: Could not open '/lib/ld'\n",
		WantStatus: StatusCrossArch,
	}, { // Test 7: an arch string in the build log does not mask a real crash.
		In:         "cannot execute binary file elsewhere\nBUILDCODE=0\nSMOKECODE=139\nSMOKELINE=segfault\n",
		WantStatus: StatusBuilt, WantSmoke: "segfault", WantDetail: "smoke exit=139",
	}}
	step := InstallStep{Repo: "repo", Kind: "go-install", Binary: "tool"}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := classify(step, test.In, 5*time.Second)
			if diff := cmp.Diff(test.WantStatus, got.Status); diff != "" {
				t.Errorf("status mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantSmoke, got.SmokeLine); diff != "" {
				t.Errorf("smoke mismatch (-want +got):\n%s", diff)
			}
			if test.WantDetail != "" && !strings.Contains(got.Detail, test.WantDetail) {
				t.Errorf("detail %q does not contain %q", got.Detail, test.WantDetail)
			}
		})
	}
}

// TestClassifySubcommandCodes checks that each cited subcommand's help probe
// reports its own exit code, and that the markers do not leak into the help
// text the flag check reads.
func TestClassifySubcommandCodes(t *testing.T) {
	t.Parallel()
	out := "BUILDCODE=0\nSMOKECODE=0\nSMOKELINE=tool 1.0\n" +
		"KIBBLE-HELP-START\nUsage: tool [flags]\n  --json  emit json\n" +
		"KIBBLE-SUB scan CODE=0\n" +
		"KIBBLE-SUB walk rotate CODE=1\n" +
		"KIBBLE-HELP-END\n"
	got := classify(InstallStep{Repo: "repo", Kind: "go-install", Binary: "tool"}, out, 0)
	want := map[string]int{"scan": 0, "walk rotate": 1}
	if diff := cmp.Diff(want, got.subCodes); diff != "" {
		t.Errorf("subCodes mismatch (-want +got):\n%s", diff)
	}
	if strings.Contains(got.helpText, "KIBBLE-SUB") {
		t.Errorf("help text carries a probe marker: %q", got.helpText)
	}
	if !strings.Contains(got.helpText, "--json") {
		t.Errorf("help text lost its flags: %q", got.helpText)
	}
}

// TestInstallScriptFindsBinary checks that the Go install script falls back to
// whatever landed in GOBIN and prints NOBIN when nothing did, so a wrong guess
// at the binary name is never reported as the documented install failing.
func TestInstallScriptFindsBinary(t *testing.T) {
	t.Parallel()
	script := fmt.Sprintf(installScript, 60, "example.com/x/cmd/...@latest", "...")
	for _, want := range []string{
		`bin="$GOBIN/..."`,
		`b=$(ls "$GOBIN" 2>/dev/null | head -n1)`,
		"printf 'NOBIN=1\\n'",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script missing %q", want)
		}
	}
	res := classify(InstallStep{Kind: "go-install", Binary: "..."}, "BUILDCODE=0\nNOBIN=1\n", 0)
	if res.Status != StatusRan {
		t.Errorf("status = %s, want %s", res.Status, StatusRan)
	}
}

// TestCloneScriptAsksNewShell checks that a clone recipe's binary is looked up
// in a new interactive shell only after every other search, and that a
// repository name that could break out of the shell quoting gets no lookup.
func TestCloneScriptAsksNewShell(t *testing.T) {
	t.Parallel()
	script := cloneScriptFor(InstallStep{Repo: "fzf", Block: []string{"true"}}, 60)
	lookup := strings.Index(script, `bash -ic 'command -v "fzf"'`)
	if lookup < 0 {
		t.Fatal("script missing the new-shell lookup")
	}
	if find := strings.Index(script, "find /work"); find < 0 || find > lookup {
		t.Error("new-shell lookup runs before the search of /work")
	}
	if nobin := strings.Index(script, "printf 'NOBIN=1\\n'"); nobin < lookup {
		t.Error("new-shell lookup runs after NOBIN is decided")
	}
	evil := cloneScriptFor(InstallStep{Repo: "x'; rm -rf /; '", Block: []string{"true"}}, 60)
	if strings.Contains(evil, "bash -ic") {
		t.Error("a repository name with shell syntax reached the new-shell lookup")
	}
}

// TestDockerCloneBinaryOnShellPath runs a clone recipe that installs the way
// fzf's does: the binary lands outside GOBIN and /work, and only a line in
// ~/.bashrc puts its directory on PATH. The recipe exits 0 and the binary
// works, so the step must smoke-test it rather than report that it produced
// nothing.
func TestDockerCloneBinaryOnShellPath(t *testing.T) {
	if testing.Short() {
		t.Skip("container test skipped in short mode")
	}
	if os.Getenv("KIBBLE_INTEGRATION") == "" {
		t.Skip("set KIBBLE_INTEGRATION=1 to run container tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := sandbox.Available(ctx); err != nil {
		t.Skipf("docker is not reachable: %v", err)
	}
	step := InstallStep{Repo: "tool", Kind: "git-clone", Run: true, Block: []string{
		"mkdir -p ~/.tool/bin",
		`printf '#!/bin/sh\necho tool 1.2.3\n' > ~/.tool/bin/tool`,
		"chmod +x ~/.tool/bin/tool",
		`echo 'PATH="$PATH:$HOME/.tool/bin"' >> ~/.bashrc`,
	}}
	runner := &DockerRunner{Image: "golang:1.26", Timeout: 60 * time.Second}
	res := runner.Run(ctx, step)
	if res.Status != StatusVerified {
		t.Fatalf("status = %s, want %s (detail %q)", res.Status, StatusVerified, res.Detail)
	}
	if res.SmokeLine != "tool 1.2.3" {
		t.Errorf("smoke line = %q, want %q", res.SmokeLine, "tool 1.2.3")
	}
}

// TestDockerSessionShellPath runs an example session whose install puts the
// binary on PATH only through ~/.bashrc, as fzf's installer does, and runs it
// from /work so a recipe's leftovers stay out of the repository copy. The
// documented line runs the binary and the recipe's directory is absent from
// the copy, so both lines pass only when both hold.
func TestDockerSessionShellPath(t *testing.T) {
	if testing.Short() {
		t.Skip("container test skipped in short mode")
	}
	if os.Getenv("KIBBLE_INTEGRATION") == "" {
		t.Skip("set KIBBLE_INTEGRATION=1 to run container tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := sandbox.Available(ctx); err != nil {
		t.Skipf("docker is not reachable: %v", err)
	}
	recipe := strings.Join([]string{
		"mkdir -p recipe-leftover ~/.tool/bin",
		`printf '#!/bin/sh\necho tool ran\n' > ~/.tool/bin/tool`,
		"chmod +x ~/.tool/bin/tool",
		`echo 'PATH="$PATH:$HOME/.tool/bin"' >> ~/.bashrc`,
	}, "\n")
	plan := &kplan.Plan{
		Repo:     "tool",
		Binaries: []string{"tool"},
		Installs: []kplan.PlanInstall{{Cmd: recipe, Dir: "/work"}},
		Steps: []kplan.PlanStep{{ID: "b1", Lines: []kplan.PlanLine{
			{Cmd: "tool | grep -x 'tool ran'"},
			{Cmd: "test ! -e recipe-leftover"},
		}}},
	}
	runner := &DockerRunner{Image: "golang:1.26", Timeout: 60 * time.Second}
	step := InstallStep{Repo: "tool", Kind: "example", Run: true, plan: plan, dir: t.TempDir()}
	res := runner.runExample(ctx, step)
	if res.example == nil {
		t.Fatalf("no per-line outcomes, status %s: %s", res.Status, res.Detail)
	}
	var got []Status
	for _, l := range res.example.Steps[0].Lines {
		got = append(got, l.Status)
	}
	want := []Status{StatusVerified, StatusVerified}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("line statuses mismatch (-want +got):\n%s\ndetail: %s", diff, res.Detail)
	}
}

// TestDockerExampleSession replays a plan in a real container and checks that
// every documented line reports its own result, including one whose output
// ends without a newline. It is the end-to-end guard on the marker protocol,
// which no amount of parsing tests can cover on its own.
func TestDockerExampleSession(t *testing.T) {
	if testing.Short() {
		t.Skip("container test skipped in short mode")
	}
	if os.Getenv("KIBBLE_INTEGRATION") == "" {
		t.Skip("set KIBBLE_INTEGRATION=1 to run container tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := sandbox.Available(ctx); err != nil {
		t.Skipf("docker is not reachable: %v", err)
	}
	plan := &kplan.Plan{
		Repo:     "repo",
		Installs: []kplan.PlanInstall{{Cmd: "true"}},
		Steps: []kplan.PlanStep{{ID: "b1", Lines: []kplan.PlanLine{
			{Cmd: "printf no-trailing-newline"},
			{Cmd: "echo second"},
			{Cmd: "sh -c 'printf \"unknown flag: --glued\"; exit 3'"},
			{Cmd: "echo fourth"},
			{Cmd: "echo fifth", Skip: "planned skip"},
		}}},
	}
	runner := &DockerRunner{Image: "debian:stable-slim", Timeout: 60 * time.Second}
	step := InstallStep{Repo: "repo", Kind: "example", Run: true, plan: plan, dir: t.TempDir()}
	res := runner.runExample(ctx, step)
	if res.example == nil {
		t.Fatalf("no per-line outcomes, status %s: %s", res.Status, res.Detail)
	}
	var got []Status
	for _, l := range res.example.Steps[0].Lines {
		got = append(got, l.Status)
	}
	want := []Status{StatusVerified, StatusVerified, StatusFail, StatusVerified, StatusSkipped}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("line statuses mismatch (-want +got):\n%s\ndetail: %s", diff, res.Detail)
	}
	if res.Status != StatusFail {
		t.Errorf("status = %s, want %s (detail %q)", res.Status, StatusFail, res.Detail)
	}
}

// TestBinaryRestore checks that a document replacing the tool under test does
// not decide what the next document tests. lla's getting-started page
// upgrades lla to an older release, and every later document then ran the
// older binary. The session puts back the binary the install produced at each
// document boundary.
func TestBinaryRestore(t *testing.T) {
	if testing.Short() {
		t.Skip("container test skipped in short mode")
	}
	if os.Getenv("KIBBLE_INTEGRATION") == "" {
		t.Skip("set KIBBLE_INTEGRATION=1 to run container tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := sandbox.Available(ctx); err != nil {
		t.Skipf("docker is not reachable: %v", err)
	}
	plan := &kplan.Plan{
		Repo: "repo",
		Installs: []kplan.PlanInstall{{
			Cmd:    `printf '#!/bin/sh\necho one\n' > "$GOBIN/kb" && chmod +x "$GOBIN/kb"`,
			Binary: "kb",
		}},
		Binaries: []string{"kb"},
		Steps: []kplan.PlanStep{{
			ID: "b1", Doc: "README.md",
			Lines: []kplan.PlanLine{{Cmd: `printf '#!/bin/sh\necho two\n' > "$(command -v kb)"`}},
		}, {
			ID: "b2", Doc: "docs/next.md",
			Lines: []kplan.PlanLine{{Cmd: "kb | grep -q one"}},
		}},
	}
	runner := &DockerRunner{Image: "golang:1.26", Timeout: 120 * time.Second}
	step := InstallStep{Repo: "repo", Kind: "example", Run: true, plan: plan, dir: t.TempDir()}
	res := runner.runExample(ctx, step)
	if res.example == nil {
		t.Fatalf("no per-line outcomes, status %s: %s", res.Status, res.Detail)
	}
	var got []Status
	for _, s := range res.example.Steps {
		for _, l := range s.Lines {
			got = append(got, l.Status)
		}
	}
	want := []Status{StatusVerified, StatusVerified}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("line statuses mismatch (-want +got):\n%s\ndetail: %s", diff, res.Detail)
	}
}

// TestTreeRestore checks that a document leaving files in the working tree
// does not decide what the next document finds there. cspell's first document
// wrote a cache inside the repository, and the next document read it instead
// of its configuration. The session puts the tree back as the install and the
// fixtures left it at each document boundary, so a removed fixture returns.
func TestTreeRestore(t *testing.T) {
	if testing.Short() {
		t.Skip("container test skipped in short mode")
	}
	if os.Getenv("KIBBLE_INTEGRATION") == "" {
		t.Skip("set KIBBLE_INTEGRATION=1 to run container tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := sandbox.Available(ctx); err != nil {
		t.Skipf("docker is not reachable: %v", err)
	}
	plan := &kplan.Plan{
		Repo:     "repo",
		Installs: []kplan.PlanInstall{{Cmd: "true"}},
		Fixtures: []config.Fixture{{Path: "notes.txt", Contents: "notes\n"}},
		Steps: []kplan.PlanStep{{
			ID: "b1", Doc: "README.md",
			Lines: []kplan.PlanLine{
				{Cmd: "mkdir -p .cache && echo x > .cache/marker"},
				{Cmd: "rm notes.txt"},
			},
		}, {
			ID: "b2", Doc: "docs/next.md",
			Lines: []kplan.PlanLine{{Cmd: "test ! -e .cache/marker"}, {Cmd: "test -f notes.txt"}},
		}},
	}
	runner := &DockerRunner{Image: "golang:1.26", Timeout: 120 * time.Second}
	step := InstallStep{Repo: "repo", Kind: "example", Run: true, plan: plan, dir: t.TempDir()}
	res := runner.runExample(ctx, step)
	if res.example == nil {
		t.Fatalf("no per-line outcomes, status %s: %s", res.Status, res.Detail)
	}
	var got []Status
	for _, s := range res.example.Steps {
		for _, l := range s.Lines {
			got = append(got, l.Status)
		}
	}
	want := []Status{StatusVerified, StatusVerified, StatusVerified, StatusVerified}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("line statuses mismatch (-want +got):\n%s\ndetail: %s", diff, res.Detail)
	}
}

// TestDockerLargeSession runs a session whose script is larger than Linux
// allows a single argument to be. Every line has to run, the checkout has to
// arrive whole behind the script, and bash has to report a missing command
// under the name the verdict rules read.
func TestDockerLargeSession(t *testing.T) {
	if testing.Short() {
		t.Skip("container test skipped in short mode")
	}
	if os.Getenv("KIBBLE_INTEGRATION") == "" {
		t.Skip("set KIBBLE_INTEGRATION=1 to run container tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := sandbox.Available(ctx); err != nil {
		t.Skipf("docker is not reachable: %v", err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "shipped.txt"), []byte("from the checkout\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	const size = 1 << 20
	lines := []kplan.PlanLine{{Cmd: "grep checkout shipped.txt"}}
	for i := range 40 {
		lines = append(lines, kplan.PlanLine{Cmd: fmt.Sprintf("echo %d café %s", i, strings.Repeat("x", 32<<10))})
	}
	lines = append(lines, kplan.PlanLine{Cmd: "kibble-no-such-command | cat"}, kplan.PlanLine{Cmd: "echo last"})
	plan := &kplan.Plan{
		Repo:     "repo",
		Installs: []kplan.PlanInstall{{Cmd: "true"}},
		Steps:    []kplan.PlanStep{{ID: "b1", Lines: lines}},
	}
	if script, _ := sessionScript(plan, 60, 90); len(script) <= size {
		t.Fatalf("script is %d bytes, want more than %d for the test to mean anything", len(script), size)
	}
	runner := &DockerRunner{Image: "debian:stable-slim", Timeout: 60 * time.Second}
	res := runner.runExample(ctx, InstallStep{Repo: "repo", Kind: "example", Run: true, plan: plan, dir: dir})
	if res.example == nil {
		t.Fatalf("no per-line outcomes, status %s: %s", res.Status, res.Detail)
	}
	got := res.example.Steps[0].Lines
	missing := len(got) - 2
	for i, l := range got {
		if i != missing && l.Status != StatusVerified {
			t.Errorf("line %d: status %s, want %s: %s", i, l.Status, StatusVerified, l.Detail)
		}
	}
	if !strings.HasPrefix(got[missing].output, "bash: line ") {
		t.Errorf("missing command reported as %q, want bash's own name first", got[missing].output)
	}
}

// TestDockerIsolatedLineTimeout checks the bound on a line with shell
// structure, in a real container. A line holding a pipe used to receive no
// per-line timeout at all, so a documented `tool serve | tee log` could spend
// the whole session budget and leave every line behind it reporting that the
// session ended rather than what it did. The three cases are the three things
// isolation must get right at once: a working pipeline still passes, a
// failing producer is still convicted rather than hidden behind a consumer
// that exits zero, and a hanging pipeline is killed on its own.
func TestDockerIsolatedLineTimeout(t *testing.T) {
	if testing.Short() {
		t.Skip("container test skipped in short mode")
	}
	if os.Getenv("KIBBLE_INTEGRATION") == "" {
		t.Skip("set KIBBLE_INTEGRATION=1 to run container tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := sandbox.Available(ctx); err != nil {
		t.Skipf("docker is not reachable: %v", err)
	}
	plan := &kplan.Plan{
		Repo:     "repo",
		Installs: []kplan.PlanInstall{{Cmd: "true"}},
		Steps: []kplan.PlanStep{{ID: "b1", Lines: []kplan.PlanLine{
			{Cmd: "echo hello | tee /tmp/x.log"},
			// The producer fails loudly on purpose. A silent exit 1 is
			// blocked rather than failed, by the rule that silence is not
			// evidence, so a quiet `false` here would test that rule instead
			// of the pipeline status this case exists to check.
			{Cmd: "sh -c 'echo unknown flag: --boom >&2; exit 3' | tee /tmp/y.log"},
			{Cmd: "sleep 600 | tee /tmp/z.log"},
		}}},
	}
	// Every line here has shell structure, so every one must be bounded.
	_, wrapped := sessionScript(plan, 60, 3)
	for i := range plan.Steps[0].Lines {
		if key := fmt.Sprintf("b1:%d", i); !wrapped[key] {
			t.Errorf("line %s carries no timeout", key)
		}
	}
	runner := &DockerRunner{Image: "debian:stable-slim", Timeout: 60 * time.Second,
		LineTimeout: 3 * time.Second}
	step := InstallStep{Repo: "repo", Kind: "example", Run: true, plan: plan, dir: t.TempDir()}
	res := runner.runExample(ctx, step)
	if res.example == nil {
		t.Fatalf("no per-line outcomes, status %s: %s", res.Status, res.Detail)
	}
	var got []Status
	var codes []int
	for _, l := range res.example.Steps[0].Lines {
		got = append(got, l.Status)
		codes = append(codes, l.Code)
	}
	want := []Status{StatusVerified, StatusFail, StatusTimeout}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("line statuses mismatch (-want +got):\n%s\ncodes: %v detail: %s",
			diff, codes, res.Detail)
	}
	// The hang is reported as a timeout on its own line rather than as the
	// session running out, which is the whole point of bounding it.
	if codes[2] != 124 {
		t.Errorf("hanging line exited %d, want 124", codes[2])
	}
}

// TestDockerBackgroundPerLine checks that a background step reports evidence
// per line rather than one readiness result repeated. The step here is the
// shape a document actually writes: a setup line, then the server that never
// returns. The setup line fails outright while the service still comes up, so
// the old behavior reported both as fine and the broken line disappeared.
func TestDockerBackgroundPerLine(t *testing.T) {
	if testing.Short() {
		t.Skip("container test skipped in short mode")
	}
	if os.Getenv("KIBBLE_INTEGRATION") == "" {
		t.Skip("set KIBBLE_INTEGRATION=1 to run container tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := sandbox.Available(ctx); err != nil {
		t.Skipf("docker is not reachable: %v", err)
	}
	plan := &kplan.Plan{
		Repo:     "repo",
		Installs: []kplan.PlanInstall{{Cmd: "true"}},
		Steps: []kplan.PlanStep{{
			ID:         "b1",
			Background: true,
			ReadyLog:   "listening on",
			Lines: []kplan.PlanLine{
				{Cmd: "sh -c 'echo setup failed >&2; exit 4'"},
				{Cmd: "sh -c 'echo listening on 8080; sleep 600'"},
			},
		}},
	}
	runner := &DockerRunner{Image: "debian:stable-slim", Timeout: 60 * time.Second}
	step := InstallStep{Repo: "repo", Kind: "example", Run: true, plan: plan, dir: t.TempDir()}
	res := runner.runExample(ctx, step)
	if res.example == nil {
		t.Fatalf("no per-line outcomes, status %s: %s", res.Status, res.Detail)
	}
	lines := res.example.Steps[0].Lines
	var got []Status
	for _, l := range lines {
		got = append(got, l.Status)
	}
	// The setup line is blocked on its own exit, since its output went to a log
	// nobody read. The server is verified on readiness, which is the only thing
	// observed about it.
	want := []Status{StatusBlocked, StatusVerified}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("line statuses mismatch (-want +got):\n%s\ndetail: %s", diff, res.Detail)
	}
	if lines[0].Code != 4 {
		t.Errorf("setup line exited %d, want its own 4", lines[0].Code)
	}
	if !strings.Contains(lines[0].Detail, "went to a log") {
		t.Errorf("setup line detail = %q, want it to name the log", lines[0].Detail)
	}
	if !strings.Contains(lines[1].Detail, "readiness") {
		t.Errorf("server line detail = %q, want it to say readiness", lines[1].Detail)
	}
}

// TestDockerCommitMessage checks that the session's editor reaches git. A
// documented commit with no message aborted on the empty message the editor
// true saved, and kibble failed a line that works for every reader.
func TestDockerCommitMessage(t *testing.T) {
	if testing.Short() {
		t.Skip("container test skipped in short mode")
	}
	if os.Getenv("KIBBLE_INTEGRATION") == "" {
		t.Skip("set KIBBLE_INTEGRATION=1 to run container tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := sandbox.Available(ctx); err != nil {
		t.Skipf("docker is not reachable: %v", err)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("notes\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan := &kplan.Plan{
		Repo:     "repo",
		Installs: []kplan.PlanInstall{{Cmd: "true"}},
		Steps: []kplan.PlanStep{{ID: "b1", Lines: []kplan.PlanLine{
			{Cmd: "git add ."},
			{Cmd: "git commit"},
			{Cmd: "git log -1 --format=%s | grep -x kibble"},
		}}},
	}
	// The image needs git, which debian:stable-slim lacks.
	runner := &DockerRunner{Image: "golang:1.26", Timeout: 60 * time.Second}
	step := InstallStep{Repo: "repo", Kind: "example", Run: true, plan: plan, dir: dir}
	res := runner.runExample(ctx, step)
	if res.example == nil {
		t.Fatalf("no per-line outcomes, status %s: %s", res.Status, res.Detail)
	}
	var got []Status
	for _, l := range res.example.Steps[0].Lines {
		got = append(got, l.Status)
	}
	want := []Status{StatusVerified, StatusVerified, StatusVerified}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("line statuses mismatch (-want +got):\n%s\ndetail: %s", diff, res.Detail)
	}
}

// TestDockerDocumentsStartFresh checks that a document does not inherit what
// an earlier document in the same session left behind. Every line here passes
// in a session of its own document, and each one failed or misled when the
// documents shared one shell and one repository.
func TestDockerDocumentsStartFresh(t *testing.T) {
	if testing.Short() {
		t.Skip("container test skipped in short mode")
	}
	if os.Getenv("KIBBLE_INTEGRATION") == "" {
		t.Skip("set KIBBLE_INTEGRATION=1 to run container tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := sandbox.Available(ctx); err != nil {
		t.Skipf("docker is not reachable: %v", err)
	}
	remote := "git remote add origin https://example.com/x.git && git remote"
	plan := &kplan.Plan{
		Repo:     "repo",
		Installs: []kplan.PlanInstall{{Cmd: "true"}},
		Steps: []kplan.PlanStep{{ID: "b1", Doc: "README.md", Lines: []kplan.PlanLine{
			{Cmd: remote},
			{Cmd: "cd /tmp && pwd"},
			{Cmd: "export KIBBLE_LEAK=1 && echo set"},
			{Cmd: "set -u && echo strict"},
		}}, {ID: "b2", Doc: "docs/guide.md", Lines: []kplan.PlanLine{
			{Cmd: remote},
			{Cmd: `[ "$(pwd)" = /work/repo ] && echo fresh-cwd`},
			{Cmd: `[ -z "${KIBBLE_LEAK:-}" ] && echo fresh-env`},
			{Cmd: `echo "$KIBBLE_NEVER_SET" fresh-options`},
		}}, {ID: "b3", Doc: "docs/exit.md", Lines: []kplan.PlanLine{
			{Cmd: "echo before"},
			// A line that changes the shell runs in it unwrapped, so its
			// exit ends the document's shell rather than a shell of its own.
			{Cmd: "cd . && exit 3"},
			{Cmd: "echo after"},
		}}, {ID: "b4", Doc: "docs/last.md", Lines: []kplan.PlanLine{
			{Cmd: "echo still-running"},
		}}},
	}
	// The image needs git, which debian:stable-slim lacks.
	runner := &DockerRunner{Image: "golang:1.26", Timeout: 60 * time.Second}
	step := InstallStep{Repo: "repo", Kind: "example", Run: true, plan: plan, dir: t.TempDir()}
	res := runner.runExample(ctx, step)
	if res.example == nil {
		t.Fatalf("no per-line outcomes, status %s: %s", res.Status, res.Detail)
	}
	var got [][]Status
	for _, s := range res.example.Steps {
		var row []Status
		for _, l := range s.Lines {
			row = append(row, l.Status)
		}
		got = append(got, row)
	}
	want := [][]Status{
		{StatusVerified, StatusVerified, StatusVerified, StatusVerified},
		{StatusVerified, StatusVerified, StatusVerified, StatusVerified},
		{StatusVerified, StatusBlocked, StatusBlocked},
		{StatusVerified},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("line statuses mismatch (-want +got):\n%s\ndetail: %s", diff, res.Detail)
	}
	if d := res.example.Steps[2].Lines[1].Detail; !strings.Contains(d, "document's shell exited") {
		t.Errorf("exit line detail = %q, want it to say the document's shell exited", d)
	}
}

// TestDockerDocumentServices checks that a document's background service is
// stopped when the document ends. Killing the block's pid stopped only its
// subshell, so a second document serving on the same port found it taken.
func TestDockerDocumentServices(t *testing.T) {
	if testing.Short() {
		t.Skip("container test skipped in short mode")
	}
	if os.Getenv("KIBBLE_INTEGRATION") == "" {
		t.Skip("set KIBBLE_INTEGRATION=1 to run container tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := sandbox.Available(ctx); err != nil {
		t.Skipf("docker is not reachable: %v", err)
	}
	serve := kplan.PlanLine{Cmd: "python3 -u -m http.server 8765"}
	plan := &kplan.Plan{
		Repo:     "repo",
		Installs: []kplan.PlanInstall{{Cmd: "true"}},
		Steps: []kplan.PlanStep{
			{ID: "b1", Doc: "README.md", Background: true, ReadyLog: "Serving HTTP", Lines: []kplan.PlanLine{serve}},
			{ID: "b2", Doc: "docs/serve.md", Background: true, ReadyLog: "Serving HTTP", Lines: []kplan.PlanLine{serve}},
		},
	}
	// The image needs python3, which debian:stable-slim lacks.
	runner := &DockerRunner{Image: "golang:1.26", Timeout: 90 * time.Second}
	step := InstallStep{Repo: "repo", Kind: "example", Run: true, plan: plan, dir: t.TempDir()}
	res := runner.runExample(ctx, step)
	if res.example == nil {
		t.Fatalf("no per-line outcomes, status %s: %s", res.Status, res.Detail)
	}
	var got []Status
	for _, s := range res.example.Steps {
		got = append(got, s.Lines[0].Status)
	}
	want := []Status{StatusVerified, StatusVerified}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("server statuses mismatch (-want +got):\n%s\ndetail: %s", diff, res.Detail)
	}
}

// TestDockerStderrOrder checks that a line's errors are read as that line's
// output. Docker does not keep standard error in order with standard output,
// so errors written just before a marker could arrive after it, leaving the
// line looking silent and handing its errors to the next one.
func TestDockerStderrOrder(t *testing.T) {
	if testing.Short() {
		t.Skip("container test skipped in short mode")
	}
	if os.Getenv("KIBBLE_INTEGRATION") == "" {
		t.Skip("set KIBBLE_INTEGRATION=1 to run container tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := sandbox.Available(ctx); err != nil {
		t.Skipf("docker is not reachable: %v", err)
	}
	const n = 40
	// A burst on standard output first is what lets the other stream
	// overtake it, as a large search result did on ripgrep.
	lines := []kplan.PlanLine{{Cmd: "seq 1 400000"}}
	for i := range n {
		lines = append(lines, kplan.PlanLine{
			Cmd: fmt.Sprintf(`sh -c 'head -c 3000 /dev/zero | tr "\0" e >&2; echo " unknown flag: --line-%d" >&2; exit 3'`, i),
		})
	}
	plan := &kplan.Plan{
		Repo:     "repo",
		Installs: []kplan.PlanInstall{{Cmd: "true"}},
		Steps:    []kplan.PlanStep{{ID: "b1", Lines: lines}},
	}
	runner := &DockerRunner{Image: "debian:stable-slim", Timeout: 120 * time.Second}
	step := InstallStep{Repo: "repo", Kind: "example", Run: true, plan: plan, dir: t.TempDir()}
	res := runner.runExample(ctx, step)
	if res.example == nil {
		t.Fatalf("no per-line outcomes, status %s: %s", res.Status, res.Detail)
	}
	for i, l := range res.example.Steps[0].Lines[1:] {
		if l.Status != StatusFail || !strings.Contains(l.Detail, fmt.Sprintf("line-%d", i)) {
			t.Errorf("line %d: status %s, detail %q, want FAIL naming its own output", i, l.Status, l.Detail)
		}
	}
}

// TestRewriteSSH checks that GitHub SSH remotes become HTTPS for keyless clones.
func TestRewriteSSH(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In   string
		Want string
	}{{ // Test 0: an ssh remote with .git suffix.
		In:   "git clone git@github.com:example/mytool.git",
		Want: "git clone https://github.com/example/mytool.git",
	}, { // Test 1: an ssh remote without the suffix.
		In:   "git clone git@github.com:example/other",
		Want: "git clone https://github.com/example/other.git",
	}, { // Test 2: an https remote is untouched.
		In:   "git clone https://github.com/example/mytool && cd mytool",
		Want: "git clone https://github.com/example/mytool && cd mytool",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.Want, rewriteSSH(test.In)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestTruncate checks the ellipsis helper used by the table report.
func TestTruncate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In   string
		N    int
		Want string
	}{{ // Test 0: shorter than the limit is unchanged.
		In: "short", N: 10, Want: "short",
	}, { // Test 1: longer than the limit is cut with an ellipsis.
		In: "abcdefghij", N: 5, Want: "abcd…",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.Want, truncate(test.In, test.N)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestFailureLine checks that a build wrapper's own summary is skipped in
// favor of the line that says what actually broke.
func TestFailureLine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Lines []string
		Want  string
	}{{ // Test 0: make prints its summary after the real error.
		Lines: []string{"go: cannot find module for ./wasm",
			"make: *** [Makefile:56: wasm] Error 1"},
		Want: "go: cannot find module for ./wasm",
	}, { // Test 1: nested make adds more summary lines, all skipped.
		Lines: []string{"cc: fatal error: no input files",
			"make[1]: *** [all] Error 1", "make: *** [build] Error 2"},
		Want: "cc: fatal error: no input files",
	}, { // Test 2: a plain failure keeps its last line.
		Lines: []string{"setting up", "boom: file corrupted"},
		Want:  "boom: file corrupted",
	}, { // Test 3: nothing but wrapper summaries falls back to the last line.
		Lines: []string{"make: *** [all] Error 1"},
		Want:  "make: *** [all] Error 1",
	}, { // Test 4: a tool that answers a bad flag with its whole usage screen
		// is reported by what it refused, not by the last flag it lists. The
		// tail here is a flag description, which says nothing about the error.
		Lines: []string{
			"flag provided but not defined: -nosuchflag",
			"Usage of kibble:",
			"  -workers int",
			"    max concurrent installs (default 3)",
		},
		Want: "flag provided but not defined: -nosuchflag",
	}, { // Test 5: an error with no usage screen after it keeps the normal
		// tail, since a later line is usually the more specific cause.
		Lines: []string{"error: build started", "ld: symbol not found"},
		Want:  "ld: symbol not found",
	}, { // Test 6: a parser naming an unknown command above its screen.
		Lines: []string{`unknown command "migrate" for "tool"`, "Usage:", "  tool [flags]"},
		Want:  `unknown command "migrate" for "tool"`,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := failureLine(test.Lines); got != test.Want {
				t.Errorf("failureLine = %q, want %q", got, test.Want)
			}
		})
	}
}

// TestClassifyProbeSegments checks that the root screen, subcommand screens,
// and flag probes each land in their own segment. A tool with no subcommands
// once had its whole root screen mistaken for the first probe's output and
// trimmed out of the corpus.
func TestClassifyProbeSegments(t *testing.T) {
	t.Parallel()
	out := strings.Join([]string{
		"BUILDCODE=0",
		"SMOKECODE=0",
		"SMOKELINE=tool 1.0",
		"KIBBLE-HELP-START",
		"Usage of tool:",
		"  -json emit JSON",
		"KIBBLE-ROOT-END",
		"unknown flag: --nope",
		"KIBBLE-FLAG --nope CODE=1",
		"Usage of tool:",
		"KIBBLE-FLAG --json CODE=0",
		"KIBBLE-HELP-END",
	}, "\n")
	res := classify(InstallStep{Repo: "r", Kind: "go-install"}, out, 0)
	if !strings.Contains(res.helpRoot, "-json emit JSON") {
		t.Errorf("helpRoot lost the root screen: %q", res.helpRoot)
	}
	if strings.Contains(res.helpText, "--nope") {
		t.Errorf("a probe's rejection leaked into the corpus: %q", res.helpText)
	}
	if !strings.Contains(res.helpByFlag["nope"], "unknown flag") {
		t.Errorf("probe screen not captured: %q", res.helpByFlag["nope"])
	}
	if res.helpByFlag["json"] == "" || !strings.Contains(res.helpByFlag["json"], "Usage") {
		t.Errorf("accepted probe screen not captured: %q", res.helpByFlag["json"])
	}
}

// TestBrewInstallGuards checks the two documented lines a real install refuses
// to run. Both refusals are skips, because a step kibble declined to run has
// no verdict to report.
func TestBrewInstallGuards(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Module     string
		WantDetail string
	}{{ // Test 0: a cask installs a macOS application, which a Linux
		// container cannot judge either way.
		Module:     "cask:alacritty",
		WantDetail: "installs on macOS",
	}, { // Test 1: a name carrying shell characters is never handed to a
		// shell, since the formula field comes out of a document.
		Module:     "wget; rm -rf /",
		WantDetail: "shell characters",
	}}
	d := &DockerRunner{BrewInstall: true, Timeout: time.Minute}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := d.runBrewInstall(t.Context(), InstallStep{Kind: "brew", Module: test.Module})
			if got.Status != StatusSkipped {
				t.Errorf("status = %s, want %s", got.Status, StatusSkipped)
			}
			if !strings.Contains(got.Detail, test.WantDetail) {
				t.Errorf("detail = %q, want it to mention %q", got.Detail, test.WantDetail)
			}
		})
	}
}

// TestBrewInstallScriptShape checks the install script asks brew which binary
// the formula installed rather than guessing. `brew install rich` resolves an
// alias to rich-cli and installs a binary named rich, and the formula's
// dependencies install binaries of their own, so neither the documented name
// nor the first new file in the bin directory is reliably the tool.
func TestBrewInstallScriptShape(t *testing.T) {
	t.Parallel()
	script := fmt.Sprintf(brewInstallScript, 300, "rich", "rich")
	for _, want := range []string{
		`timeout 300 brew install rich`,
		`brew list --verbose rich`,
		`before=$(ls "$(brew --prefix)/bin"`,
		`comm -13`,
		"printf 'NOBIN=1\\n'",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script missing %q", want)
		}
	}
}

// TestPkgScriptPrefersNamedBinary checks the package script smoke-tests the
// package's own binary when the install added it, not the alphabetically
// first new file. A pip install lands its dependencies' entry points in the
// same directory, and cmark sorting before rich is how a dependency got
// smoke-tested in the tool's name.
func TestPkgScriptPrefersNamedBinary(t *testing.T) {
	t.Parallel()
	script := pkgScriptFor(InstallStep{Kind: "pipx-install", Raw: "pipx install rich-cli", Binary: "rich"}, 300)
	for _, want := range []string{
		`grep -Fx 'rich'`,
		`comm -13`,
		`grep -v '^$'`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script missing %q", want)
		}
	}
	// pip mixes dependency entry points into the shared bin directory and the
	// documented package need not name its binary, rich-cli installs rich, so
	// pip alone asks the manager which binaries the package owns.
	pip := pkgScriptFor(InstallStep{
		Kind: "pip-install", Raw: "pip install rich-cli", Module: "rich-cli", Binary: "rich-cli"}, 300)
	if !strings.Contains(pip, `pip show -f 'rich-cli'`) {
		t.Error("pip script missing the owned-bins lookup")
	}
	evil := pkgScriptFor(InstallStep{
		Kind: "pip-install", Raw: "pip install x", Module: "x; rm -rf /", Binary: "x"}, 300)
	if strings.Contains(evil, "rm -rf") {
		t.Error("shell syntax from the docs reached the owned-bins lookup")
	}
	// A binary name read from a manifest in the checkout is no more trusted
	// than a package name read from a document.
	for _, name := range []string{"x'; touch /tmp/owned; '", "a b", "$(id)", "x\\", "a\nb", "a\x00b", "a\tb"} {
		bad := pkgScriptFor(InstallStep{
			Kind: "npm-install", Raw: "npm install zx", Module: "zx", Binary: name}, 300)
		if strings.Contains(bad, name) {
			t.Errorf("binary name %q reached the script", name)
		}
	}
	if strings.Contains(script, "pip show") {
		t.Error("pipx script gained a lookup only pip needs")
	}
}

// TestStripANSI checks that terminal control sequences are removed from
// captured output. A tool that colors its own errors would otherwise put raw
// escapes into a JSON report, a CI annotation, and the table's alignment.
func TestStripANSI(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In   string
		Want string
	}{{ // Test 0: plain text is returned untouched.
		In: "no such file", Want: "no such file",
	}, { // Test 1: color codes go, the message stays.
		In: "\x1b[31merror:\x1b[0m not found", Want: "error: not found",
	}, { // Test 2: a carriage return from a progress bar goes too.
		In: "downloading\r100%", Want: "downloading100%",
	}, { // Test 3: cursor movement is a control sequence like any other.
		In: "\x1b[2K\x1b[1Gbuilding", Want: "building",
	}, { // Test 4: an operating system command, as used to set a title.
		In: "\x1b]0;title\x07done", Want: "done",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := stripANSI(test.In); got != test.Want {
				t.Errorf("stripANSI = %q, want %q", got, test.Want)
			}
		})
	}
}

// TestClassifyStripsANSI checks the stripping happens where output is turned
// into a verdict, so the detail a report carries is already clean.
func TestClassifyStripsANSI(t *testing.T) {
	t.Parallel()
	out := "BUILDCODE=1\n\x1b[1;31mfatal:\x1b[0m repository not found\n"
	res := classify(InstallStep{Kind: "git-clone"}, out, 0)
	if res.Status != StatusBlocked {
		t.Fatalf("status = %s, want %s", res.Status, StatusBlocked)
	}
	if strings.Contains(res.Detail, "\x1b") {
		t.Errorf("detail carries escapes: %q", res.Detail)
	}
	if !strings.Contains(res.Detail, "repository not found") {
		t.Errorf("detail lost the message: %q", res.Detail)
	}
}

// TestPkgScriptOwnedBinaries runs the pip script against a fake pip. What the
// package owns decides which binary is smoke-tested, wherever pip wrote it: a
// user install lands outside the system bin directory, where the old diff
// never looked, and a package with no console script once had a build
// dependency's tool smoke-tested in its name. A pip that cannot answer still
// falls back to the diff.
func TestPkgScriptOwnedBinaries(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"bash", "readlink", "timeout", "comm"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	tests := []struct {
		Show      string
		ShowCode  int
		Install   string
		Prebuilt  string
		WantLine  string
		WantNoBin bool
	}{{ // Test 0: A user install writes outside the system bin directory.
		Show:     "Location: $T/user/lib/python3/site-packages\n  ../../../bin/pipx",
		Prebuilt: "user/bin/pipx",
		WantLine: "SMOKELINE=pipx 1.18.4",
	}, { // Test 1: A system install is found through its owned path.
		Show:     "Location: $T/sys/lib/python3/site-packages\n  ../../../bin/pipx",
		Install:  "pipx",
		WantLine: "SMOKELINE=pipx 1.18.4",
	}, { // Test 2: A package that owns no binary does not borrow a foreign one.
		Show:      "Location: $T/sys/lib/python3/site-packages\n  code2prompt/__init__.py",
		Install:   "patchelf",
		WantNoBin: true,
	}, { // Test 3: A pip that cannot answer falls back to the diff.
		ShowCode: 1,
		Install:  "patchelf",
		WantLine: "SMOKELINE=patchelf 0.18.0",
	}, { // Test 4: The documented name wins among several owned binaries.
		Show:     "Location: $T/sys/lib/python3/site-packages\n  ../../../bin/aaa\n  ../../../bin/pipx",
		Prebuilt: "sys/bin/aaa",
		Install:  "pipx",
		WantLine: "SMOKELINE=pipx 1.18.4",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			for _, d := range []string{"fake", "user/bin", "user/lib/python3/site-packages",
				"sys/bin", "sys/lib/python3/site-packages"} {
				if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			tools := map[string]string{
				"pipx": "#!/bin/sh\necho 'pipx 1.18.4'\n", "patchelf": "#!/bin/sh\necho 'patchelf 0.18.0'\n",
				"aaa": "#!/bin/sh\necho 'aaa 1.0'\n",
			}
			if test.Prebuilt != "" {
				name := filepath.Base(test.Prebuilt)
				//nolint:gosec // Test fixture must be executable.
				if err := os.WriteFile(filepath.Join(dir, test.Prebuilt), []byte(tools[name]), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			install := "exit 0"
			if test.Install != "" {
				staged := filepath.Join(dir, "fake", test.Install+".staged")
				//nolint:gosec // Test fixture must be executable.
				if err := os.WriteFile(staged, []byte(tools[test.Install]), 0o755); err != nil {
					t.Fatal(err)
				}
				install = fmt.Sprintf("cp %q %q; exit 0", staged, filepath.Join(dir, "sys/bin", test.Install))
			}
			show := filepath.Join(dir, "fake", "show.txt")
			if err := os.WriteFile(show, []byte(strings.ReplaceAll(test.Show, "$T", dir)+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			pip := fmt.Sprintf("#!/bin/sh\ncase \"$1\" in\ninstall) %s ;;\nshow) cat %q; exit %d ;;\nesac\nexit 2\n",
				install, show, test.ShowCode)
			//nolint:gosec // Test fixture must be executable.
			if err := os.WriteFile(filepath.Join(dir, "fake", "pip"), []byte(pip), 0o755); err != nil {
				t.Fatal(err)
			}
			script := pkgScriptFor(InstallStep{
				Kind: "pip-install", Raw: "pip install --user pipx", Module: "pipx", Binary: "pipx"}, 60)
			script = strings.Replace(script, `BINDIR="/usr/local/bin"`, "BINDIR="+filepath.Join(dir, "sys/bin"), 1)
			cmd := exec.Command("bash", "-c", script)
			cmd.Env = append(os.Environ(), "PATH="+filepath.Join(dir, "fake")+":"+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("script: %v\n%s", err, out)
			}
			got := string(out)
			if test.WantNoBin != strings.Contains(got, "NOBIN=1") {
				t.Errorf("NOBIN = %v, want %v\n%s", !test.WantNoBin, test.WantNoBin, got)
			}
			if test.WantLine != "" && !strings.Contains(got, test.WantLine+"\n") {
				t.Errorf("missing %q\n%s", test.WantLine, got)
			}
		})
	}
}

// TestPkgScriptLocalNpmBinaries runs the local npm script against a fake npm.
// The installed package's own manifest decides which binary is smoke-tested:
// the scratch project's bin directory also holds every dependency's tool, and
// a library that ships no binary must not borrow one.
func TestPkgScriptLocalNpmBinaries(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"bash", "timeout", "comm", "node"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("no %s", tool)
		}
	}
	tests := []struct {
		Raw       string
		Package   string
		Manifest  string
		Bins      []string
		Binary    string
		WantLine  string
		WantNoBin bool
	}{{ // Test 0: A library with no binary does not borrow a dependency's tool.
		Raw: "npm install chalk", Package: "chalk", Manifest: `{"name": "chalk"}`,
		Bins: []string{"loose-envify"}, WantNoBin: true,
	}, { // Test 1: A declared binary is smoke-tested, not the dependency sorted before it.
		Raw: "npm install zx # add -g to install globally", Package: "zx",
		Manifest: `{"name": "zx", "bin": {"zx": "build/cli.js"}}`,
		Bins:     []string{"acorn", "zx"}, Binary: "zx", WantLine: "SMOKELINE=zx 1.0",
	}, { // Test 2: A single-path bin is named after the scoped package, with no name documented.
		Raw: "npm i @scope/tool@2", Package: "@scope/tool",
		Manifest: `{"name": "@scope/tool", "bin": "cli.js"}`,
		Bins:     []string{"acorn", "tool"}, WantLine: "SMOKELINE=tool 1.0",
	}, { // Test 3: The documented name wins among several declared binaries.
		Raw: "npm install multi", Package: "multi",
		Manifest: `{"name": "multi", "bin": {"aaa": "a.js", "multi": "m.js"}}`,
		Bins:     []string{"aaa", "multi"}, Binary: "multi", WantLine: "SMOKELINE=multi 1.0",
	}, { // Test 4: A manifest that cannot be read still stands as an answer of none.
		Raw: "npm install broken", Package: "broken", Manifest: `{"name": `,
		Bins: []string{"acorn"}, WantNoBin: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			stage := filepath.Join(dir, "stage", "node_modules")
			for _, d := range []string{filepath.Join(dir, "fake"), filepath.Join(stage, ".bin"),
				filepath.Join(stage, filepath.FromSlash(test.Package))} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			manifest := filepath.Join(stage, filepath.FromSlash(test.Package), "package.json")
			if err := os.WriteFile(manifest, []byte(test.Manifest), 0o600); err != nil {
				t.Fatal(err)
			}
			for _, b := range test.Bins {
				tool := fmt.Sprintf("#!/bin/sh\necho '%s 1.0'\n", b)
				//nolint:gosec // Test fixture must be executable.
				if err := os.WriteFile(filepath.Join(stage, ".bin", b), []byte(tool), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			npm := fmt.Sprintf("#!/bin/sh\ncase \"$1\" in\ninit) echo '{}' > package.json ;;\n"+
				"install|i|add) cp -R %q . ;;\n*) exit 2 ;;\nesac\n", stage)
			//nolint:gosec // Test fixture must be executable.
			if err := os.WriteFile(filepath.Join(dir, "fake", "npm"), []byte(npm), 0o755); err != nil {
				t.Fatal(err)
			}
			script := pkgScriptFor(InstallStep{
				Kind: "npm-install", Raw: test.Raw, Module: test.Package, Binary: test.Binary}, 60)
			cmd := exec.Command("bash", "-c", script)
			cmd.Env = append(os.Environ(), "HOME="+filepath.Join(dir, "home"),
				"PATH="+filepath.Join(dir, "fake")+":"+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("script: %v\n%s", err, out)
			}
			got := string(out)
			if !strings.Contains(got, "BUILDCODE=0\n") {
				t.Fatalf("install did not run clean:\n%s", got)
			}
			if test.WantNoBin != strings.Contains(got, "NOBIN=1") {
				t.Errorf("NOBIN = %v, want %v\n%s", !test.WantNoBin, test.WantNoBin, got)
			}
			if test.WantLine != "" && !strings.Contains(got, test.WantLine+"\n") {
				t.Errorf("missing %q\n%s", test.WantLine, got)
			}
			// An install that ran and left no binary of its own is reported as
			// run, never as verified and never as failed.
			status := classify(InstallStep{Kind: "npm-install", Raw: test.Raw}, got, 0).Status
			if test.WantNoBin && status != StatusRan {
				t.Errorf("status = %s, want %s\n%s", status, StatusRan, got)
			}
			if !test.WantNoBin && status != StatusVerified {
				t.Errorf("status = %s, want %s\n%s", status, StatusVerified, got)
			}
		})
	}
}

// TestCloneScriptFunctionProduct runs a generated clone script whose recipe
// sources a file defining the product as a shell function, and checks that the
// function is found in the recipe's own shell and reported with its version.
func TestCloneScriptFunctionProduct(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"bash", "timeout"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("no " + tool)
		}
	}
	dir := t.TempDir()
	step := InstallStep{Repo: "nvm", Kind: "git-clone", Block: []string{
		`printf 'nvm() { echo 0.40.8; }\n' > f.sh`, ". ./f.sh",
	}}
	script := cloneScriptFor(step, 30)
	script = strings.ReplaceAll(script, "/root/gobin", filepath.Join(dir, "gobin"))
	script = strings.ReplaceAll(script, "/work", filepath.Join(dir, "work"))
	out, err := exec.Command("bash", "-c", script).CombinedOutput()
	if err != nil {
		t.Fatalf("script failed: %v: %s", err, out)
	}
	for _, want := range []string{"BUILDCODE=0\n", "BINKIND=function\n", "SMOKECODE=0\n", "SMOKELINE=0.40.8\n"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

// TestClassifyBinKind checks that a function product reads VERIFIED and says
// what it is, and that an ordinary binary is unchanged.
func TestClassifyBinKind(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Out        string
		WantKind   string
		WantDetail string
		WantStatus Status
	}{{ // Test 0: A shell function product.
		Out:      "BUILDCODE=0\nBINKIND=function\nSMOKECODE=0\nSMOKELINE=0.40.8\n",
		WantKind: "function", WantStatus: StatusVerified,
		WantDetail: "a shell function the documented sourcing defines, which reports 0.40.8",
	}, { // Test 1: An ordinary binary.
		Out:        "BUILDCODE=0\nSMOKECODE=0\nSMOKELINE=tool 1.0\n",
		WantStatus: StatusVerified,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			res := classify(InstallStep{Repo: "nvm", Kind: "git-clone"}, test.Out, 0)
			if diff := cmp.Diff(test.WantStatus, res.Status); diff != "" {
				t.Errorf("status mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantKind, res.BinKind); diff != "" {
				t.Errorf("kind mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantDetail, res.Detail); diff != "" {
				t.Errorf("detail mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestClassifySourceBuildLoader checks that a loader refusing to start the
// binary convicts a source build, and only a source build.
func TestClassifySourceBuildLoader(t *testing.T) {
	t.Parallel()
	loader := "BUILDCODE=0\nSMOKECODE=127\nSMOKELINE=/usr/local/bin/jq: error while loading shared libraries: " +
		"libjq.so.1: cannot open shared object file: No such file or directory\n"
	tests := []struct {
		Kind       string
		In         string
		Note       string
		WantStatus Status
	}{{ // Test 0: a source build whose binary cannot load its library fails.
		Kind: "source-build", In: loader, WantStatus: StatusFail,
	}, { // Test 1: the same smoke line after a go install stays BUILT.
		Kind: "go-install", In: loader, WantStatus: StatusBuilt,
	}, { // Test 2: any other failed smoke test after a source build stays BUILT.
		Kind: "source-build", In: "BUILDCODE=0\nSMOKECODE=2\nSMOKELINE=usage: tool [-x]\n", WantStatus: StatusBuilt,
	}, { // Test 3: a passing smoke test after a source build is VERIFIED.
		Kind: "source-build", In: "BUILDCODE=0\nSMOKECODE=0\nSMOKELINE=jq-1.8.1\n", WantStatus: StatusVerified,
	}, { // Test 4: a checkout the container could not restore is kibble's error.
		Kind: "source-build", In: "kibble could not restore the checkout from its git history\n",
		WantStatus: StatusError,
	}, { // Test 5: a loader step the document gives outside the recipe keeps it BUILT.
		Kind: "source-build", In: loader, Note: "ldconfig", WantStatus: StatusBuilt,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := classify(InstallStep{Repo: "jq", Kind: test.Kind, loaderNote: test.Note}, test.In, time.Second)
			if diff := cmp.Diff(test.WantStatus, got.Status); diff != "" {
				t.Errorf("status mismatch (-want +got):\n%s", diff)
			}
			if test.WantStatus == StatusFail && !strings.Contains(got.Detail, "libjq.so.1") {
				t.Errorf("detail %q does not name the library", got.Detail)
			}
			if test.Note != "" && !strings.Contains(got.Detail, test.Note) {
				t.Errorf("detail %q does not name the step the document gives", got.Detail)
			}
		})
	}
}

// TestSourceTree checks what a source build is sent: a copy of the checkout's
// history, a reason when there is no repository, and an error, with nothing
// sent, when git will not copy it.
func TestSourceTree(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	gitIn(t, repo, "init", "-q")
	gitIn(t, repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", "init", "--allow-empty")
	broken := t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, ".git"), []byte("gitdir: /nowhere\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		Dir         string
		WantTree    bool
		WantBlocked bool
		Want        error
	}{{ // Test 0: a repository is copied.
		Dir: repo, WantTree: true,
	}, { // Test 1: no repository is a reason and not an error.
		Dir: t.TempDir(), WantBlocked: true,
	}, { // Test 2: a repository git cannot read is an error.
		Dir: broken, Want: checkout.ErrClone,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			tree, blocked, err := sourceTree(t.Context(), test.Dir)
			if tree != "" {
				defer func() { _ = os.RemoveAll(tree) }()
			}
			if !errors.Is(err, test.Want) || (tree != "") != test.WantTree || (blocked != "") != test.WantBlocked {
				t.Errorf("sourceTree = %q, %q, %v, want tree %v blocked %v error %v",
					tree, blocked, err, test.WantTree, test.WantBlocked, test.Want)
			}
		})
	}
}

// TestGitTreeStream checks that a source build's stream carries the objects
// and refs of the git directory, empty directories and large packs included,
// and nothing else: not the config a token or a remote password lives in, not
// the host's hooks, not a submodule's git directory, and not the working tree.
func TestGitTreeStream(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, d := range []string{".git/refs/tags", ".git/objects/pack", ".git/hooks", ".git/logs",
		".git/modules/dep/objects"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{
		".git/HEAD":               "ref: refs/heads/main\n",
		".git/packed-refs":        "# pack-refs\n",
		".git/shallow":            "0000\n",
		".git/config":             "[http \"https://github.com/\"]\n\textraheader = AUTHORIZATION: basic c2VjcmV0\n",
		".git/hooks/post-commit":  "#!/bin/sh\n",
		".git/logs/HEAD":          "clone: from https://user:secret@example.test/r\n",
		".git/FETCH_HEAD":         "https://user:secret@example.test/r\n",
		".git/modules/dep/config": "[remote \"origin\"]\n\turl = https://user:secret@example.test/d\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	big := make([]byte, 3<<20)
	if err := os.WriteFile(filepath.Join(dir, ".git/objects/pack/p.pack"), big, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.c"), []byte("int main(){}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if _, err := treeTarTo(&buf, dir, gitTree); err != nil {
		t.Fatal(err)
	}
	got := map[string]int64{}
	tr := tar.NewReader(&buf)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		got[hdr.Name] = hdr.Size
	}
	want := map[string]int64{
		".git/": 0, ".git/refs/": 0, ".git/refs/tags/": 0, ".git/objects/": 0,
		".git/objects/pack/": 0, ".git/objects/pack/p.pack": 3 << 20,
		".git/HEAD": 21, ".git/packed-refs": 12, ".git/shallow": 5,
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("archive mismatch (-want +got):\n%s", diff)
	}
}

// TestCopyPadded checks that a source running short of its declared size is
// filled out with zeros, so the tar entry it feeds stays whole.
func TestCopyPadded(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		Size       int64
		WantResult string
	}{{ // Test 0: a source of the declared size is copied as is.
		In: "abcd", Size: 4, WantResult: "abcd",
	}, { // Test 1: a source that shrank is padded to the declared size.
		In: "ab", Size: 4, WantResult: "ab\x00\x00",
	}, { // Test 2: a source that grew is cut at the declared size.
		In: "abcdef", Size: 4, WantResult: "abcd",
	}, { // Test 3: an empty source of declared size zero writes nothing.
		In: "", Size: 0, WantResult: "",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			if err := copyPadded(&buf, strings.NewReader(test.In), test.Size); err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(test.WantResult, buf.String()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestDockerSourceBuild builds a checkout whose installed binary needs its own
// shared library. Without ldconfig the documented install leaves a binary that
// cannot start, and with it the same project verifies.
func TestDockerSourceBuild(t *testing.T) {
	if testing.Short() {
		t.Skip("container test skipped in short mode")
	}
	if os.Getenv("KIBBLE_INTEGRATION") == "" {
		t.Skip("set KIBBLE_INTEGRATION=1 to run container tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := sandbox.Available(ctx); err != nil {
		t.Skipf("docker is not reachable: %v", err)
	}
	dir := t.TempDir()
	files := map[string]string{
		".gitignore": ".env\n",
		"configure":  "#!/bin/sh\necho configured\n",
		"lib.c":      "const char *greeting(void) { return \"hello 1.0\"; }\n",
		"main.c":     "#include <stdio.h>\nconst char *greeting(void);\nint main(void) { puts(greeting()); return 0; }\n",
		"Makefile": "all: hello\nlibhello.so: lib.c\n\tcc -shared -fPIC -o $@ lib.c\n" +
			"hello: main.c libhello.so\n\tcc -o $@ main.c -L. -lhello\ninstall: all\n" +
			"\tinstall -m755 hello /usr/local/bin/hello\n\tinstall -m644 libhello.so /usr/local/lib/libhello.so\n",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// The stash below keeps this ignored file as an object of the host's store.
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("TOKEN=kibble-marker\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-q"}, {"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", "init"},
		{"config", "--local", "http.https://example.invalid/.extraheader", "AUTHORIZATION: kibble-marker"},
		{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "stash", "-a", "-q"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	runner := &DockerRunner{Image: "golang:1.26", Timeout: 120 * time.Second}
	// The first two lines fail the recipe if the token planted in the host's git
	// config or the stashed file reached the container, so neither result below
	// can be met then.
	recipe := []string{"if grep -rqs kibble-marker .git; then exit 9; fi",
		"if git cat-file --batch-all-objects --batch | grep -aq kibble-marker; then exit 9; fi", "./configure", "make", "make install"}
	res := runner.Run(ctx, InstallStep{Repo: "hello", Kind: "source-build", Run: true, Block: recipe, dir: dir})
	if res.Status != StatusFail || !strings.Contains(res.Detail, "libhello.so") {
		t.Errorf("without ldconfig: status %s detail %q, want FAIL naming libhello.so", res.Status, res.Detail)
	}
	recipe = append(recipe, "ldconfig")
	res = runner.Run(ctx, InstallStep{Repo: "hello", Kind: "source-build", Run: true, Block: recipe, dir: dir})
	if res.Status != StatusVerified || res.SmokeLine != "hello 1.0" {
		t.Errorf("with ldconfig: status %s smoke %q detail %q, want VERIFIED", res.Status, res.SmokeLine, res.Detail)
	}
}

// TestReleaseScript runs a release-binary recipe on the host and checks that
// the binary the recipe put in place is the one smoke-tested: moved onto PATH,
// or left where the archive unpacked, but never a same-named program that was
// there before the recipe ran.
func TestReleaseScript(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"bash", "timeout", "tar"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("no " + tool)
		}
	}
	tests := []struct {
		Recipe    []string
		Stale     bool
		WantLines []string
	}{{ // Test 0: The binary moved onto PATH is smoke-tested.
		Recipe:    []string{"tar xzf tool.tar.gz", "mv tool_1.2.3/tool BINDIR/tool"},
		WantLines: []string{"BUILDCODE=0", "SMOKECODE=0", "SMOKELINE=tool 1.2.3"},
	}, { // Test 1: A same-named program already on PATH loses to the unpacked binary.
		Recipe:    []string{"tar xzf tool.tar.gz"},
		Stale:     true,
		WantLines: []string{"BUILDCODE=0", "SMOKECODE=0", "SMOKELINE=tool 1.2.3"},
	}, { // Test 2: A recipe that writes nothing reports no binary, even with one on PATH.
		Recipe:    []string{"true"},
		Stale:     true,
		WantLines: []string{"BUILDCODE=0", "NOBIN=1"},
	}, { // Test 3: A failing line fails the recipe.
		Recipe:    []string{"exit 3"},
		WantLines: []string{"BUILDCODE=3"},
	}, { // Test 4: With no repo-named binary, the pick among new programs is fixed, not listing order.
		Recipe: []string{
			"printf '#!/bin/sh\\necho zeta\\n' > BINDIR/zeta", "chmod +x BINDIR/zeta",
			"printf '#!/bin/sh\\necho mid\\n' > BINDIR/mid", "chmod +x BINDIR/mid",
			"printf '#!/bin/sh\\necho alpha\\n' > BINDIR/alpha", "chmod +x BINDIR/alpha",
		},
		WantLines: []string{"BUILDCODE=0", "SMOKECODE=0", "SMOKELINE=alpha"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			work, bin, tools := filepath.Join(dir, "work"), filepath.Join(dir, "bin"), filepath.Join(dir, "tools")
			stage := filepath.Join(dir, "stage", "tool_1.2.3")
			for _, d := range []string{work, bin, tools, stage} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			timeoutBin, _ := exec.LookPath("timeout")
			if err := os.Symlink(timeoutBin, filepath.Join(tools, "timeout")); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(stage, "tool"), []byte("#!/bin/sh\necho tool 1.2.3\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			tarball := exec.Command("tar", "czf", filepath.Join(work, "tool.tar.gz"), "-C",
				filepath.Dir(stage), "tool_1.2.3")
			if out, err := tarball.CombinedOutput(); err != nil {
				t.Fatalf("tar: %v: %s", err, out)
			}
			if test.Stale {
				stale := []byte("#!/bin/sh\necho stale 0.0.1\n")
				if err := os.WriteFile(filepath.Join(bin, "tool"), stale, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			recipe := make([]string, 0, len(test.Recipe))
			for _, l := range test.Recipe {
				recipe = append(recipe, strings.ReplaceAll(l, "BINDIR", bin))
			}
			script := releaseScriptFor(InstallStep{Repo: "tool", Kind: "release-binary", Block: recipe}, 30)
			script = strings.ReplaceAll(script, "/tmp/kibble-mark", filepath.Join(dir, "mark"))
			script = strings.ReplaceAll(script, "/work", work)
			cmd := exec.Command("bash", "-c", script)
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+tools+":/usr/bin:/bin")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("script failed: %v: %s", err, out)
			}
			var got []string
			for _, l := range strings.Split(string(out), "\n") {
				for _, p := range []string{"BUILDCODE=", "SMOKECODE=", "SMOKELINE=", "NOBIN="} {
					if strings.HasPrefix(l, p) {
						got = append(got, l)
					}
				}
			}
			if diff := cmp.Diff(test.WantLines, got); diff != "" {
				t.Errorf("markers mismatch (-want +got):\n%s\noutput:\n%s", diff, out)
			}
		})
	}
}
