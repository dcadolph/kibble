package plan

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/kibble/internal/docblock"
)

// TestOpensEditor checks which lines only open an editor or file browser.
func TestOpensEditor(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Line       string
		WantResult bool
	}{
		{Line: "code ./", WantResult: true},                     // Test 0: typer's line.
		{Line: "xdg-open .", WantResult: true},                  // Test 1: a file browser.
		{Line: "$EDITOR config.toml", WantResult: true},         // Test 2: the reader's editor.
		{Line: "zed src/main.rs", WantResult: true},             // Test 3: a path.
		{Line: "code --install-extension x", WantResult: false}, // Test 4: an option.
		{Line: "vim", WantResult: false},                        // Test 5: no argument.
		{Line: "open https://example.com", WantResult: false},   // Test 6: a URL.
		{Line: "code a b", WantResult: false},                   // Test 7: two arguments.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, opensEditor(test.Line)); diff != "" {
				t.Errorf("opensEditor mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestPlanTyperSetup checks typer's packaging setup end to end in the
// planner: the unprompted cd runs with its note, the editor line is skipped
// on its own, and the rest of its block runs.
func TestPlanTyperSetup(t *testing.T) {
	t.Parallel()
	md := "```console\n$ uv init --package rick-portal-gun\n\n// Enter the new project directory\n" +
		"cd ./rick-portal-gun\n```\n\n" +
		"```console\n$ uv add typer\n\n// Activate\n$ source .venv/bin/activate\n$ code ./\n```\n\n" +
		"{* docs_src/app.py *}\n"
	plan := BuildPlan("typer", "", md, []string{"typer"}, nil, nil, testRecognizer())
	type got struct{ Cmd, Skip, Note string }
	var lines []got
	for _, s := range plan.Steps {
		if !s.Includes || !s.Fresh {
			t.Errorf("step %s includes %t fresh %t, want both", s.ID, s.Includes, s.Fresh)
		}
		for _, l := range s.Lines {
			lines = append(lines, got{l.Cmd, l.Skip, l.Note})
		}
	}
	want := []got{
		{Cmd: "uv init --package rick-portal-gun"},
		{Cmd: "cd ./rick-portal-gun", Note: docblock.UnpromptedCdNote},
		{Cmd: "uv add typer"},
		{Cmd: "source .venv/bin/activate"},
		{Cmd: "code ./", Skip: "opens an editor"},
	}
	if diff := cmp.Diff(want, lines); diff != "" {
		t.Errorf("planned lines mismatch (-want +got):\n%s", diff)
	}
}
