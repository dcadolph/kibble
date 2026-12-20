package main

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/kibble/internal/evidence"
	kplan "github.com/dcadolph/kibble/internal/plan"
)

// TestUnrunSubject checks which convicted lines tie to a block the plan left
// out.
func TestUnrunSubject(t *testing.T) {
	t.Parallel()
	const typerModule = "ModuleNotFoundError: No module named 'rick_portal_gun'"
	tests := []struct {
		Line        lineResult
		Unrun       []string
		WantSubject string
		WantCmd     string
	}{{ // Test 0: the module of the project an unrun scaffold creates.
		Line:        lineResult{Status: StatusFail, sig: evidence.MissingModule, sigLine: typerModule},
		Unrun:       []string{"uv add typer", "uv init --package rick-portal-gun"},
		WantSubject: "rick_portal_gun", WantCmd: "uv init --package rick-portal-gun",
	}, { // Test 1: underscores in the unrun line match hyphens in the subject.
		Line: lineResult{Status: StatusFail, sig: evidence.MissingTool,
			sigLine: "bash: rick-portal-gun: command not found"},
		Unrun:       []string{"pip install -e ./rick_portal_gun"},
		WantSubject: "rick-portal-gun", WantCmd: "pip install -e ./rick_portal_gun",
	}, { // Test 2: a module path's last part names the project.
		Line: lineResult{Status: StatusFail, sig: evidence.MissingModule,
			sigLine: "ModuleNotFoundError: No module named 'your_repo'"},
		Unrun:       []string{"go mod init github.com/you/your-repo"},
		WantSubject: "your_repo", WantCmd: "go mod init github.com/you/your-repo",
	}, { // Test 3: a command is cited before a tree drawing naming the same subject.
		Line:        lineResult{Status: StatusFail, sig: evidence.MissingModule, sigLine: typerModule},
		Unrun:       []string{"│   └── rick_portal_gun", "uv sync --package rick-portal-gun"},
		WantSubject: "rick_portal_gun", WantCmd: "uv sync --package rick-portal-gun",
	}, { // Test 4: a tree drawing alone still ties.
		Line:        lineResult{Status: StatusFail, sig: evidence.MissingModule, sigLine: typerModule},
		Unrun:       []string{"│   └── rick_portal_gun"},
		WantSubject: "rick_portal_gun", WantCmd: "│   └── rick_portal_gun",
	}, { // Test 5: an unrelated failure after unrun blocks still convicts.
		Line:  lineResult{Status: StatusFail, sig: evidence.MissingModule, sigLine: typerModule},
		Unrun: []string{"uv add typer", "uv sync"},
	}, { // Test 6: a part of a name is not the name.
		Line: lineResult{Status: StatusFail, sig: evidence.MissingModule,
			sigLine: "ModuleNotFoundError: No module named 'rick'"},
		Unrun: []string{"uv init --package rick-portal-gun"},
	}, { // Test 7: a signature that names nothing ties to nothing.
		Line:  lineResult{Status: StatusFail, sig: evidence.Crash, sigLine: "panic: boom"},
		Unrun: []string{"panic"},
	}, { // Test 8: a failure without a signature is left alone.
		Line:  lineResult{Status: StatusFail},
		Unrun: []string{"uv init --package rick-portal-gun"},
	}, { // Test 9: a line that did not fail is left alone.
		Line:  lineResult{Status: StatusBlocked, sig: evidence.MissingModule, sigLine: typerModule},
		Unrun: []string{"uv init --package rick-portal-gun"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			subject, cmd := unrunSubject(test.Line, test.Unrun)
			if diff := cmp.Diff([]string{test.WantSubject, test.WantCmd}, []string{subject, cmd}); diff != "" {
				t.Errorf("unrun subject mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestClassifyExampleUnrun checks typer's case end to end: the typer line's
// missing module is the project a left-out block creates, so it reads BLOCKED
// depends-on-unrun and never FAIL.
func TestClassifyExampleUnrun(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Unrun      []string
		WantStatus Status
		WantReason Reason
	}{{ // Test 0: the scaffold was left out.
		Unrun:      []string{"uv init --package rick-portal-gun", "uv add typer", "uv sync"},
		WantStatus: StatusBlocked, WantReason: ReasonDependsOnUnrun,
	}, { // Test 1: nothing left out names the module, so the failure stands.
		Unrun:      []string{"uv add typer"},
		WantStatus: StatusFail, WantReason: "",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			cmd := "typer rick_portal_gun.main utils docs --output README.md --name rick-portal-gun"
			plan := &kplan.Plan{
				Repo: "typer", Binaries: []string{"typer"}, Installs: []kplan.PlanInstall{{Cmd: "true"}},
				Unrun: test.Unrun,
				Steps: []kplan.PlanStep{{
					ID: "b1", Doc: "docs/tutorial/package.md", Lines: []kplan.PlanLine{{Cmd: cmd}},
				}},
			}
			out := sessionOut("KIBBLE-BUILD CODE=0", "KIBBLE-HAVE typer", "KIBBLE-STEP b1 START",
				"Traceback (most recent call last):",
				"ModuleNotFoundError: No module named 'rick_portal_gun'",
				"KIBBLE-LINE b1:0 CODE=1 CWD=/work/repo", "KIBBLE-DONE")
			res := classifyExample(InstallStep{Repo: "typer", Kind: "example"}, plan, out, nil, 0,
				lineTimeout, sessionEnd{})
			if res.example == nil {
				t.Fatalf("no per-line outcomes, status %s: %s", res.Status, res.Detail)
			}
			l := res.example.Steps[0].Lines[0]
			got := []any{l.Status, l.Reason}
			if diff := cmp.Diff([]any{test.WantStatus, test.WantReason}, got); diff != "" {
				t.Errorf("verdict mismatch (-want +got):\n%s\ndetail: %s", diff, l.Detail)
			}
		})
	}
}
