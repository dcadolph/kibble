package docblock

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestPrepareLinesUnpromptedCd checks that only a bare cd into a directory the
// block just created, right after a comment, runs without a prompt.
func TestPrepareLinesUnpromptedCd(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Raw        []string
		WantResult []string
	}{{ // Test 0: typer's packaging tutorial.
		Raw: []string{"$ uv init --package rick-portal-gun", "", "Initialized project", "",
			"// Enter the new project directory", "cd ./rick-portal-gun"},
		WantResult: []string{"uv init --package rick-portal-gun", "cd ./rick-portal-gun"},
	}, { // Test 1: a hash comment and a mkdir.
		Raw:        []string{"$ mkdir -p demo", "# go there", "cd demo"},
		WantResult: []string{"mkdir -p demo", "cd demo"},
	}, { // Test 2: no comment right before the cd.
		Raw:        []string{"$ uv init app", "Initialized", "cd app"},
		WantResult: []string{"uv init app"},
	}, { // Test 3: a directory the block did not create.
		Raw:        []string{"$ uv init app", "// enter it", "cd other"},
		WantResult: []string{"uv init app"},
	}, { // Test 4: a cd with more on the line.
		Raw:        []string{"$ uv init app", "// enter it", "cd app && ls"},
		WantResult: []string{"uv init app"},
	}, { // Test 5: an absolute directory.
		Raw:        []string{"$ mkdir /tmp/app", "// enter it", "cd /tmp/app"},
		WantResult: []string{"mkdir /tmp/app"},
	}, { // Test 6: a cd before the line that creates the directory.
		Raw:        []string{"// enter it", "cd app", "$ uv init app"},
		WantResult: []string{"uv init app"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, PrepareLines(test.Raw)); diff != "" {
				t.Errorf("lines mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestHasIncludes checks which documents pull code in through an include.
func TestHasIncludes(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Markdown   string
		WantResult bool
	}{{ // Test 0: mkdocs' include.
		Markdown: "{* docs_src/one_file_per_command/app/main.py *}\n", WantResult: true,
	}, { // Test 1: a snippets include.
		Markdown: "```python\n--8<-- \"app/main.py\"\n```\n", WantResult: true,
	}, { // Test 2: neither.
		Markdown: "Run `typer main.py run`.\n", WantResult: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, HasIncludes(test.Markdown)); diff != "" {
				t.Errorf("includes mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
