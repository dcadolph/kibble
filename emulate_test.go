package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	kplan "github.com/dcadolph/kibble/internal/plan"
)

// amd64Only documents one Linux release asset, built for amd64, as
// shellcheck's README does.
const amd64Only = "```sh\nwget https://github.com/acme/tool/releases/download/v1/tool-v1.linux.x86_64.tar.xz\n" +
	"tar -xvf tool-v1.linux.x86_64.tar.xz\ncp tool-v1/tool /usr/bin/\n```\n"

// TestEmulatedRelease checks that an amd64-only release asset runs under
// emulation on an arm64 machine, and only when the documents offer no asset
// that machine runs natively.
func TestEmulatedRelease(t *testing.T) {
	t.Parallel()
	arm64 := "```sh\nwget https://github.com/acme/tool/releases/download/v1/tool-v1.linux.aarch64.tar.xz\n" +
		"tar -xvf tool-v1.linux.aarch64.tar.xz\ncp tool-v1/tool /usr/bin/\n```\n"
	tests := []struct {
		In           string
		Arch         string
		WantRun      []bool
		WantEmulated bool
	}{{ // Test 0: the only asset is amd64 on an arm64 machine, so it runs emulated.
		In: amd64Only, Arch: "arm64", WantRun: []bool{true}, WantEmulated: true,
	}, { // Test 1: on an amd64 machine it runs natively.
		In: amd64Only, Arch: "amd64", WantRun: []bool{true},
	}, { // Test 2: an s390x machine is not the case emulation is for.
		In: amd64Only, Arch: "s390x", WantRun: []bool{false},
	}, { // Test 3: a native arm64 asset in another block wins, and the amd64 one is skipped.
		In: amd64Only + "\n" + arm64, Arch: "arm64", WantRun: []bool{false, true},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			steps := extractorFor(repoNames{}, releaseContext{Arch: test.Arch}).Extract("tool", test.In)
			nativeReleaseWins(steps)
			var run []bool
			for _, s := range steps {
				if s.Kind == "release-binary" {
					run = append(run, s.Run)
				}
			}
			if diff := cmp.Diff(test.WantRun, run); diff != "" {
				t.Errorf("run mismatch (-want +got):\n%s", diff)
			}
			_, installs := sessionInstalls(t.TempDir(), steps)
			emulatedGot := len(installs) == 1 && installs[0].Emulated
			if emulatedGot != test.WantEmulated {
				t.Errorf("session install emulated = %v, want %v (%+v)", emulatedGot, test.WantEmulated, installs)
			}
		})
	}
}

// TestEmulatedResult checks that a step run under emulation is labeled and
// that its timeout reads BLOCKED.
func TestEmulatedResult(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         Result
		WantStatus Status
		WantReason Reason
		WantDetail string
		WantWhole  bool
	}{{ // Test 0: a timeout is BLOCKED, never a verdict on the document.
		In:         Result{Status: StatusTimeout, Detail: "exceeded timeout after 4m0s"},
		WantStatus: StatusBlocked, WantReason: ReasonEmulated, WantDetail: emulatedTimeoutNote,
	}, { // Test 1: a pass is labeled.
		In: Result{Status: StatusVerified}, WantStatus: StatusVerified, WantDetail: emulatedNote,
		WantWhole: true,
	}, { // Test 2: a failure keeps its verdict and is labeled.
		In: Result{Status: StatusFail, Detail: "exited 2"}, WantStatus: StatusFail, WantDetail: emulatedNote + "; exited 2",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := emulatedResult(test.In)
			if got.Status != test.WantStatus || got.Reason != test.WantReason {
				t.Errorf("got %s %s, want %s %s", got.Status, got.Reason, test.WantStatus, test.WantReason)
			}
			if test.WantWhole && got.Detail != test.WantDetail {
				t.Errorf("detail %q, want exactly %q", got.Detail, test.WantDetail)
			}
			if !strings.HasPrefix(got.Detail, test.WantDetail) {
				t.Errorf("detail %q does not start with %q", got.Detail, test.WantDetail)
			}
		})
	}
}

// TestClassifyExampleEmulated checks that an emulated session is labeled, run
// in the pinned amd64 image, and that a line that times out reads BLOCKED.
func TestClassifyExampleEmulated(t *testing.T) {
	t.Parallel()
	plan := examplePlan()
	plan.Installs = []kplan.PlanInstall{{Cmd: "wget x", Dir: "/work", Binary: "tool",
		Release: "https://github.com/acme/tool/releases/download/v1/tool-v1.linux.x86_64.tar.xz", Emulated: true}}
	step := InstallStep{Repo: "repo", Kind: "example", plan: plan}
	out := sessionOut("KIBBLE-BUILD CODE=0", "KIBBLE-STEP b1 START", "KIBBLE-LINE b1:0 CODE=0",
		"KIBBLE-LINE b1:1 CODE=124", "KIBBLE-LINE b1:2 CODE=0", "KIBBLE-DONE")
	res := classifyExample(step, plan, out, map[string]bool{"b1:1": true}, 0, lineTimeout, sessionEnd{})
	if res.Status == StatusTimeout || !strings.HasPrefix(res.Detail, emulatedNote) {
		t.Errorf("status %s detail %q, want no TIMEOUT and the emulated label", res.Status, res.Detail)
	}
	var timedOut []Status
	for _, s := range res.example.Steps {
		for _, l := range s.Lines {
			if l.Reason == ReasonEmulated {
				timedOut = append(timedOut, l.Status)
			}
		}
	}
	if diff := cmp.Diff([]Status{StatusBlocked}, timedOut); diff != "" {
		t.Errorf("emulated line verdicts mismatch (-want +got):\n%s", diff)
	}
	d := &DockerRunner{Image: "golang:1.26"}
	if pick, ok := d.exampleImage(t.Context(), plan, t.TempDir()); !ok || pick.Name != emulatedImage {
		t.Errorf("emulated session image = %q ok=%v, want %q", pick.Name, ok, emulatedImage)
	}
}
