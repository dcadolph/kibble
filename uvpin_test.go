package main

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	kplan "github.com/dcadolph/kibble/internal/plan"
)

// TestUvInstallParses checks that the uv install is valid bash on its own
// and as the bootstrap a package install prepends.
func TestUvInstallParses(t *testing.T) {
	t.Parallel()
	for _, script := range []string{uvInstall, uvInstall + " >/dev/null 2>&1 || true"} {
		if out, err := exec.Command("bash", "-n", "-c", script).CombinedOutput(); err != nil {
			t.Errorf("uv install does not parse: %v\n%s", err, out)
		}
	}
	for arch, sum := range uvChecksums {
		if !strings.Contains(uvInstall, sum) {
			t.Errorf("uv install lacks the %s checksum", arch)
		}
	}
	if !strings.Contains(uvInstall, "/download/"+uvVersion+"/") {
		t.Errorf("uv install does not fetch %s", uvVersion)
	}
}

// TestSessionScriptUv checks that the session installs uv once, before the
// documented installs, only when the plan asks for it.
func TestSessionScriptUv(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Uv           bool
		Bootstrap    string
		WantInstalls int
		WantMarker   bool
	}{{ // Test 0: no uv in the documents.
		WantInstalls: 0, WantMarker: false,
	}, { // Test 1: the documents call uv.
		Uv: true, WantInstalls: 1, WantMarker: true,
	}, { // Test 2: a uv tool install's bootstrap is not run a second time.
		Uv: true, Bootstrap: uvInstall, WantInstalls: 1, WantMarker: true,
	}, { // Test 3: without the flag the bootstrap still runs for the install.
		Bootstrap: uvInstall, WantInstalls: 1, WantMarker: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			plan := &kplan.Plan{
				Repo: "repo", Uv: test.Uv, Binaries: []string{"tool"},
				Installs: []kplan.PlanInstall{{Cmd: "uv tool install tool", Bootstrap: test.Bootstrap}},
				Steps:    []kplan.PlanStep{{ID: "b1", Lines: []kplan.PlanLine{{Cmd: "tool run"}}}},
			}
			script, _ := sessionScript(plan, 240, 90)
			got := []any{strings.Count(script, uvInstall), strings.Contains(script, "KIBBLE-UV CODE=")}
			want := []any{test.WantInstalls, test.WantMarker}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("uv install mismatch (-want +got):\n%s", diff)
			}
			if test.WantMarker && strings.Index(script, uvInstall) > strings.Index(script, "KIBBLE-BUILD") {
				t.Error("uv is installed after the documented install")
			}
		})
	}
}

// TestClassifyExampleUv checks that the uv release is recorded with the run
// and that a session whose uv install failed has no verdict.
func TestClassifyExampleUv(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Uv         bool
		UvCode     string
		WantStatus Status
		WantUv     string
	}{{ // Test 0: no uv asked for, none recorded.
		WantStatus: StatusVerified, WantUv: "",
	}, { // Test 1: uv installed and recorded.
		Uv: true, UvCode: "KIBBLE-UV CODE=0", WantStatus: StatusVerified, WantUv: uvVersion,
	}, { // Test 2: uv failed to install, so the session has no verdict.
		Uv: true, UvCode: "KIBBLE-UV CODE=1", WantStatus: StatusError, WantUv: uvVersion,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			plan := &kplan.Plan{
				Repo: "repo", Uv: test.Uv, Binaries: []string{"tool"},
				Installs: []kplan.PlanInstall{{Cmd: "true"}},
				Steps:    []kplan.PlanStep{{ID: "b1", Lines: []kplan.PlanLine{{Cmd: "tool run"}}}},
			}
			out := sessionOut(test.UvCode, "KIBBLE-BUILD CODE=0", "KIBBLE-HAVE tool",
				"KIBBLE-STEP b1 START", "ran", "KIBBLE-LINE b1:0 CODE=0 CWD=/work/repo", "KIBBLE-DONE")
			res := classifyExample(InstallStep{Repo: "repo", Kind: "example"}, plan, out, nil, 0,
				lineTimeout, sessionEnd{})
			got := []any{res.Status, res.Uv}
			want := []any{test.WantStatus, test.WantUv}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("result mismatch (-want +got):\n%s\ndetail: %s", diff, res.Detail)
			}
		})
	}
}
