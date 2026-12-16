package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// TestFailureLineSkipsLocationTail checks that a failure ending on a stack
// frame or a bare path is explained by the line that says what went wrong,
// and that an ordinary last line is still the one reported.
func TestFailureLineSkipsLocationTail(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Output   string
		WantLine string
	}{{ // Test 0: lux's Go panic ends on a runtime source location.
		Output: "Downloading https://www.youtube.com/watch?v=x error:\nunable to find basejs URL in playerConfig\n" +
			"main.main\n\t/go/pkg/mod/github.com/iawia002/lux@v0.24.1/main.go:13\n" +
			"runtime.goexit\n\t/usr/local/go/src/runtime/asm_arm64.s:1447",
		WantLine: "Downloading https://www.youtube.com/watch?v=x error: unable to find basejs URL in playerConfig",
	}, { // Test 1: rtk ends on the path it looked in.
		Output: "rtk: rtk-proxy not found.\nThe daemon ships as its own release archive.\n" +
			"Looked in:\n  /root/.local/bin/rtk-proxy",
		WantLine: "rtk: rtk-proxy not found.",
	}, { // Test 2: an error declaration wins over an earlier plain line.
		Output:   "starting\nError: config missing\n  at load (/app/x.js:3:1)",
		WantLine: "Error: config missing",
	}, { // Test 3: a plain two-line error keeps its last line.
		Output:   "reading config\ncannot parse key 'x'",
		WantLine: "cannot parse key 'x'",
	}, { // Test 4: a Go test log line that names a location and then the cause keeps the cause.
		Output:   "go: downloading github.com/google/go-cmp v0.7.0\npostgres.go:26: PostgreSQL is not installed",
		WantLine: "postgres.go:26: PostgreSQL is not installed",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := failureLine(strings.Split(test.Output, "\n"))
			if diff := cmp.Diff(test.WantLine, got); diff != "" {
				t.Errorf("line mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestConvictBuild checks that an install recipe that exits nonzero is FAIL
// only when its output carries a catalog signature, and BLOCKED otherwise.
func TestConvictBuild(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Step       InstallStep
		In         string
		WantStatus Status
		WantReason Reason
		WantDetail string
	}{{ // Test 0: A C compile error in the documented build convicts on its line.
		Step: InstallStep{Kind: "git-clone", Binary: "pipx", Raw: "make install"},
		In: "BUILDCODE=2\nIn file included from Python/compile.c:3:\n" +
			"Include/compile.h:12:5: error: unknown type name 'PyFutureFeatures'\n" +
			"make: *** [Makefile:12: install] Error 1\n",
		WantStatus: StatusFail,
		WantDetail: "the code the docs build does not compile: " +
			"Include/compile.h:12:5: error: unknown type name 'PyFutureFeatures'",
	}, { // Test 1: A recipe needing a program the docs never install convicts.
		Step:       InstallStep{Kind: "git-clone", Binary: "tool", Raw: "make build"},
		In:         "BUILDCODE=2\nError: failed to run `cargo build`: No such file or directory\n",
		WantStatus: StatusFail,
		WantDetail: "a step needs a program the docs never install: " +
			"Error: failed to run `cargo build`: No such file or directory",
	}, { // Test 2: A recipe that stopped on a prompt shows nothing wrong with the docs.
		Step:       InstallStep{Kind: "git-clone", Binary: "tool", Raw: "./install.sh"},
		In:         "BUILDCODE=1\nInstall to /usr/local/bin? [y/N] \nAborted.\n",
		WantStatus: StatusBlocked, WantReason: ReasonNoEvidence,
		WantDetail: "the install exited 1: Aborted., and nothing in the output shows the document is wrong",
	}, { // Test 3: A 404 on the URL the recipe writes convicts.
		Step: InstallStep{Kind: "git-clone", Binary: "d2",
			Raw: "curl -fsSL https://example.com/d2/v1/d2.tar.gz -o d2.tar.gz"},
		In:         "BUILDCODE=22\ncurl: (22) The requested URL returned error: 404\n",
		WantStatus: StatusFail,
		WantDetail: "a URL the docs give does not exist: curl: (22) The requested URL returned error: 404",
	}, { // Test 4: The documented tool missing from its own recipe is not the docs.
		Step:       InstallStep{Kind: "git-clone", Binary: "tool", Raw: "make demo"},
		In:         "BUILDCODE=1\nError: failed to run `tool demo`: No such file or directory\n",
		WantStatus: StatusBlocked, WantReason: ReasonNoEvidence,
	}, { // Test 5: The recipe's later lines count as what the document wrote.
		Step: InstallStep{Kind: "git-clone", Binary: "lighthouse",
			Raw:   "git clone https://github.com/o/lighthouse",
			Block: []string{"curl -L https://example.com/main.zip | tar -xzv"}},
		In:         "BUILDCODE=2\ngzip: stdin has more than one entry--rest ignored\n",
		WantStatus: StatusFail,
		WantDetail: "the download is not the archive format the docs unpack: " +
			"gzip: stdin has more than one entry--rest ignored",
	}, { // Test 6: A recipe the shell could not execute keeps its exit as the verdict.
		Step:       InstallStep{Kind: "git-clone", Binary: "tool", Raw: "./install.sh"},
		In:         "BUILDCODE=126\nsh: ./install.sh: Permission denied\n",
		WantStatus: StatusFail,
		WantDetail: "the install exited 126, a code no document calls expected: " +
			"sh: ./install.sh: Permission denied",
	}, { // Test 7: A recipe that died by a fatal signal convicts as a crash.
		Step:       InstallStep{Kind: "git-clone", Binary: "tool", Raw: "make build"},
		In:         "BUILDCODE=134\nlinking tool\n",
		WantStatus: StatusFail,
		WantDetail: "the program crashed: killed by SIGABRT",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := classify(test.Step, test.In, time.Second)
			if diff := cmp.Diff(test.WantStatus, got.Status); diff != "" {
				t.Errorf("status mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantReason, got.Reason); diff != "" {
				t.Errorf("reason mismatch (-want +got):\n%s", diff)
			}
			if test.WantDetail != "" && got.Detail != test.WantDetail {
				t.Errorf("detail = %q, want %q", got.Detail, test.WantDetail)
			}
		})
	}
}

// TestConvictBuildDetail checks that the detail names the line that explains
// the stop, from real tails whose last line is a wrapper's summary.
func TestConvictBuildDetail(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Step       InstallStep
		In         string
		WantStatus Status
		WantDetail string
	}{{ // Test 0: vercel's build ends on pnpm's summary, and turbo said what was missing.
		Step: InstallStep{Kind: "git-clone", Binary: "vercel", Raw: "pnpm build"},
		In: "BUILDCODE=1\n> turbo --no-update-notifier run build:package build:docs\n" +
			"  x failed to run `cargo metadata`: No such file or directory (os error 2)\n" +
			"  `-> No such file or directory (os error 2)\n\n" +
			" ELIFECYCLE  Command failed with exit code 1.\n",
		WantStatus: StatusFail,
		WantDetail: "a step needs a program the docs never install: " +
			"x failed to run `cargo metadata`: No such file or directory (os error 2)",
	}, { // Test 1: genact's broken-pipe panic ends on Rust's backtrace hint.
		Step: InstallStep{Kind: "git-clone", Binary: "genact", Raw: "cargo run --release"},
		In: "BUILDCODE=101\nthread 'main' panicked at library/std/src/io/stdio.rs:1123:9:\n" +
			"failed printing to stdout: Broken pipe (os error 32)\n" +
			"note: run with `RUST_BACKTRACE=1` environment variable to display a backtrace\n",
		WantStatus: StatusBlocked,
		WantDetail: "the install exited 101: failed printing to stdout: Broken pipe (os error 32), " +
			"and nothing in the output shows the document is wrong",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := classify(test.Step, test.In, time.Second)
			if diff := cmp.Diff([]any{test.WantStatus, test.WantDetail},
				[]any{got.Status, got.Detail}); diff != "" {
				t.Errorf("verdict mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
