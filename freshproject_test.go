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

// TestFreshProjectRepo checks that a fresh project starts as a repository
// only when its document assumes the reader's own, and that the commit kibble
// supplies there comes back as setup with its reason, never as a verified
// line of the document.
func TestFreshProjectRepo(t *testing.T) {
	t.Parallel()
	tests := []struct {
		AssumesRepo bool
		WantInit    bool
	}{{ // Test 0: the document assumes the reader's repository.
		AssumesRepo: true, WantInit: true,
	}, { // Test 1: a new directory, as the reader's would be.
		AssumesRepo: false, WantInit: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			plan := &kplan.Plan{
				Repo: "repo", Binaries: []string{"tool"}, Installs: []kplan.PlanInstall{{Cmd: "true"}},
				Steps: []kplan.PlanStep{{
					ID: "b1", Doc: "docs/new.md", Fresh: true, AssumesRepo: test.AssumesRepo,
					Lines: []kplan.PlanLine{
						{
							Cmd: kplan.ExistingWorkCommit, Note: kplan.ExistingWorkNote,
							Supplied: true,
						},
						{Cmd: "tool build"},
					},
				}},
			}
			script, _ := sessionScript(plan, 60, 60)
			enter := strings.Index(script, freshEnter)
			if enter < 0 {
				t.Fatal("script does not enter the fresh project")
			}
			if got := strings.Contains(script[enter:], freshEnter+freshRepo); got != test.WantInit {
				t.Errorf("git init after entering = %t, want %t", got, test.WantInit)
			}
			out := sessionOut("KIBBLE-BUILD CODE=0", "KIBBLE-HAVE tool", "KIBBLE-STEP b1 START",
				"KIBBLE-LINE b1:0 CODE=0 CWD="+freshProjectDir,
				"KIBBLE-LINE b1:1 CODE=0 CWD="+freshProjectDir, "KIBBLE-DONE")
			res := classifyExample(InstallStep{Repo: "repo", Kind: "example"}, plan, out, nil, 0,
				lineTimeout, sessionEnd{})
			commit := res.example.Steps[0].Lines[0]
			if !commit.Setup || commit.Note != kplan.ExistingWorkNote {
				t.Errorf("commit setup %t note %q, want setup with %q", commit.Setup, commit.Note,
					kplan.ExistingWorkNote)
			}
		})
	}
}
