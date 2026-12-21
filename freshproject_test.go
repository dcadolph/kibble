package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	kplan "github.com/dcadolph/kibble/internal/plan"
)

// TestClassifyExampleFresh checks that a fresh document's lines are judged
// from the empty directory it started in, and that its results say so. The
// same line from the checkout's document would read as having inherited a
// directory no section of it entered.
func TestClassifyExampleFresh(t *testing.T) {
	t.Parallel()
	const missing = "ModuleNotFoundError: No module named 'nope_kibble'"
	tests := []struct {
		Fresh      bool
		WantStatus Status
		WantLabel  bool
	}{{ // Test 0: a fresh document failing where it started.
		Fresh: true, WantStatus: StatusFail, WantLabel: true,
	}, { // Test 1: a checkout document found in that directory did not start there.
		Fresh: false, WantStatus: StatusBlocked, WantLabel: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			plan := &kplan.Plan{
				Repo: "repo", Binaries: []string{"tool"}, Installs: []kplan.PlanInstall{{Cmd: "true"}},
				Steps: []kplan.PlanStep{{
					ID: "b1", Doc: "docs/new.md", Fresh: test.Fresh,
					Lines: []kplan.PlanLine{{Cmd: "tool run"}},
				}},
			}
			out := sessionOut("KIBBLE-BUILD CODE=0", "KIBBLE-HAVE tool", "KIBBLE-STEP b1 START", missing,
				"KIBBLE-LINE b1:0 CODE=1 CWD="+freshProjectDir, "KIBBLE-DONE")
			res := classifyExample(InstallStep{Repo: "repo", Kind: "example"}, plan, out, nil, 0,
				lineTimeout, sessionEnd{})
			if diff := cmp.Diff(test.WantStatus, res.Status); diff != "" {
				t.Errorf("status mismatch (-want +got):\n%s\ndetail: %s", diff, res.Detail)
			}
			if got := strings.Contains(res.Detail, "("+freshLabel+")"); got != test.WantLabel {
				t.Errorf("label in detail = %t, want %t: %s", got, test.WantLabel, res.Detail)
			}
		})
	}
}
