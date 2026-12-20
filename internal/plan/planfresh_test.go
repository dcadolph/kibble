package plan

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestStartsProject checks which documents open on a block that creates a
// project and so run in an empty directory.
func TestStartsProject(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Markdown   string
		WantResult bool
	}{{ // Test 0: typer's packaging tutorial.
		Markdown: "```console\n$ uv init --package rick-portal-gun\n```\n", WantResult: true,
	}, { // Test 1: goreleaser's quick start.
		Markdown: "```sh\ngo mod init github.com/you/your-repo\n```\n", WantResult: true,
	}, { // Test 2: a scaffold after a mkdir in the same block.
		Markdown: "```sh\nmkdir hello && cd hello\ncargo new app\n```\n", WantResult: true,
	}, { // Test 3: an npx create- package.
		Markdown: "```sh\nnpx --yes create-vite@latest web\n```\n", WantResult: true,
	}, { // Test 4: npm create with options first.
		Markdown: "```sh\nnpm --silent create vite@latest\n```\n", WantResult: true,
	}, { // Test 5: a scaffold only in a later block.
		Markdown: "```sh\ntool --help\n```\n\n```sh\nuv init app\n```\n", WantResult: false,
	}, { // Test 6: the documented install's block is passed over.
		Markdown:   "```sh\ngo install example.com/tool@latest\n```\n\n```sh\nuv init app\n```\n",
		WantResult: true,
	}, { // Test 7: a block that only installs packages is passed over.
		Markdown: "```sh\npip install fastapi\n```\n\n```sh\nuv init app\n```\n", WantResult: true,
	}, { // Test 8: a clone recipe is passed over.
		Markdown:   "```sh\ngit clone https://github.com/o/r\n```\n\n```sh\npoetry new app\n```\n",
		WantResult: true,
	}, { // Test 9: uv add is not a scaffold.
		Markdown: "```sh\nuv add typer\n```\n", WantResult: false,
	}, { // Test 10: go mod tidy is not a scaffold.
		Markdown: "```sh\ngo mod tidy\n```\n", WantResult: false,
	}, { // Test 11: a Python block is not runnable.
		Markdown: "```python\nuv init\n```\n", WantResult: false,
	}, { // Test 12: no blocks.
		Markdown: "# Title\n", WantResult: false,
	}, { // Test 13: npx running something other than a create- package.
		Markdown: "```sh\nnpx prettier --write .\n```\n", WantResult: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := startsProject(test.Markdown, testRecognizer())
			if diff := cmp.Diff(test.WantResult, got); diff != "" {
				t.Errorf("startsProject mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestPlanFresh checks that a document creating a project marks every step
// fresh and plans as if the checkout held nothing, so a file the checkout has
// is checked for at run time rather than assumed.
func TestPlanFresh(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte("a: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		Markdown  string
		WantFresh bool
		WantNeed  string
	}{{ // Test 0: a scaffold first, so the checkout's file is not assumed.
		Markdown:  "```sh\nuv init app\n```\n\n```sh\ntool check config.yaml\n```\n",
		WantFresh: true, WantNeed: "config.yaml",
	}, { // Test 1: no scaffold, so the checkout's file is there.
		Markdown:  "```sh\ntool check config.yaml\n```\n",
		WantFresh: false, WantNeed: "",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			plan := BuildPlan("repo", dir, test.Markdown, []string{"tool"}, nil, nil, testRecognizer())
			if len(plan.Steps) == 0 {
				t.Fatal("no steps planned")
			}
			for _, s := range plan.Steps {
				if s.Fresh != test.WantFresh {
					t.Errorf("step %s fresh = %t, want %t", s.ID, s.Fresh, test.WantFresh)
				}
			}
			last := plan.Steps[len(plan.Steps)-1]
			if diff := cmp.Diff(test.WantNeed, last.Lines[0].Need); diff != "" {
				t.Errorf("need mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
