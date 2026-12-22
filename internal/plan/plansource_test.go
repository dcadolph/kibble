package plan

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// writeCheckout writes files into a new directory and returns it.
func writeCheckout(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// TestBuildPlanOwnSettings checks that an all-caps name runs only when it
// carries the tool's prefix and the project's source spells it.
func TestBuildPlanOwnSettings(t *testing.T) {
	t.Parallel()
	source := map[string]string{
		"src/pipx/paths.py":     "HOME = env('PIPX_HOME')\nPACKAGE = 1\nx = 'PIPX_HOME_DIR'\n",
		"bin/pipx-helper":       "#!/bin/sh\necho $PIPX_BIN_DIR\n",
		"notes":                 "PIPX_NOTES\n",
		"docs/conf.py":          "PIPX_DOCS_ONLY = 1\n",
		"docs/index.md":         "PIPX_PACKAGE\n",
		"tests/test_paths.py":   "PIPX_TESTS_ONLY = 1\n",
		"src/pipx/test_unit.py": "PIPX_UNIT_ONLY = 1\n",
	}
	tests := []struct {
		Repo     string
		Binary   string
		Files    map[string]string
		Cmd      string
		WantSkip bool
	}{{ // Test 0: A variable the source reads.
		Cmd: "pipx environment --value PIPX_HOME",
	}, { // Test 1: A name only an extensionless script spells.
		Cmd: "pipx environment --value PIPX_BIN_DIR",
	}, { // Test 2: The prefix without the source is a synopsis.
		Cmd: "pipx install PIPX_PACKAGE", WantSkip: true,
	}, { // Test 3: The source without the prefix is a common word.
		Cmd: "pipx install PACKAGE", WantSkip: true,
	}, { // Test 4: A name only the documents spell.
		Cmd: "pipx environment --value PIPX_DOCS_ONLY", WantSkip: true,
	}, { // Test 5: A name only the tests spell.
		Cmd: "pipx environment --value PIPX_TESTS_ONLY", WantSkip: true,
	}, { // Test 6: A name only a test beside the source spells.
		Cmd: "pipx environment --value PIPX_UNIT_ONLY", WantSkip: true,
	}, { // Test 7: Part of a longer name is not the name.
		Cmd: "pipx environment --value PIPX_HOME_DI", WantSkip: true,
	}, { // Test 8: A file with no extension and no interpreter is not source.
		Cmd: "pipx environment --value PIPX_NOTES", WantSkip: true,
	}, { // Test 9: The other stand-ins pipx's docs use.
		Cmd: "pipx install MY_PACKAGE", WantSkip: true,
	}, { // Test 10: A one-word stand-in.
		Cmd: "pipx run --refresh APP", WantSkip: true,
	}, { // Test 11: Another one.
		Cmd: "pipx reinstall TOOL", WantSkip: true,
	}, { // Test 12: A lowercase stand-in.
		Cmd: "pipx install my-package", WantSkip: true,
	}, { // Test 13: A stand-in with an extra.
		Cmd: "pipx inject mytool 'mytool[feature]'", WantSkip: true,
	}, { // Test 14: Real extras run.
		Cmd: `pipx install "nox[tox_to_nox]" --include-resources-from tox`,
	}, { // Test 15: The command the line starts with does not matter.
		Cmd: "env PIPX_DEBUG=1 pipx environment --value PIPX_HOME",
	}, { // Test 16: A tool name with a hyphen carries an underscore in its prefix.
		Repo: "rich-cli", Binary: "rich",
		Files: map[string]string{"main.go": "RICH_CLI_THEME"}, Cmd: "rich show RICH_CLI_THEME",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			repo, bin, files := test.Repo, test.Binary, test.Files
			if repo == "" {
				repo, bin, files = "pipx", "pipx", source
			}
			plan := BuildPlan(repo, writeCheckout(t, files), "```sh\n"+test.Cmd+"\n```\n",
				[]string{bin}, nil, nil, testRecognizer())
			want := [][]planLine{{{Cmd: test.Cmd, Skip: test.WantSkip}}}
			if diff := cmp.Diff(want, projectPlan(plan)); diff != "" {
				t.Errorf("steps mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
