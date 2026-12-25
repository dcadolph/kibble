package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/index"
	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/kibble/internal/checkout"
	"github.com/dcadolph/kibble/internal/evidence"
	kplan "github.com/dcadolph/kibble/internal/plan"
)

// newConfigCheckout returns a checkout holding the given files, by name and
// content, with a git index that lists only the tracked ones.
func newConfigCheckout(t *testing.T, trackedFiles, untracked map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	idx := &index.Index{Version: 2}
	for i, files := range []map[string]string{trackedFiles, untracked} {
		for name, body := range files {
			full := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				idx.Entries = append(idx.Entries, &index.Entry{Name: name, Mode: filemode.Regular})
			}
		}
	}
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := index.NewEncoder(&buf).Encode(idx); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git", "index"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestReadsOwnConfig checks when a missing module is laid to the checkout's
// own config rather than the document, and each guard that keeps the failure.
func TestReadsOwnConfig(t *testing.T) {
	t.Parallel()
	const (
		mkdocsOut = "ERROR   -  Config value 'markdown_extensions': Failed to load extension " +
			"'pymdownx.highlight'.\n           ModuleNotFoundError: No module named 'pymdownx'\n"
		yamlOut   = "ModuleNotFoundError: No module named 'yaml'\n"
		eslintOut = "Error: Cannot find module 'eslint-rule-extender'\nRequire stack:\n" +
			"- /work/repo/tools/internal-rules/multiline-comment-style.js\n" +
			"- /work/repo/tools/internal-rules/index.js\n- %s\n    at Module._resolve\n"
		mkdocsYml = "theme:\n  hljs_languages:\n    - yaml\nmarkdown_extensions:\n" +
			"  - pymdownx.highlight:\n      use_pygments: false\n"
		needsDetail = "read the checkout's own mkdocs.yml, which needs pymdownx, " +
			"so the claim was not tested as written: before"
	)
	mkdocs := map[string]string{
		"mkdocs.yml": mkdocsYml, "mkdocs/theme.py": "import yaml\n", "docs/hooks.py": "import re\n",
	}
	eslint := map[string]string{
		"eslint.config.js":              "module.exports = [require('./tools/internal-rules')];\n",
		"tools/internal-rules/index.js": "require('eslint-rule-extender');\n",
	}
	tests := []struct {
		// Tracked and Untracked are the checkout's files.
		Tracked, Untracked map[string]string
		// Repo is the repository's name and its documented binary.
		Repo string
		// Earlier are plan lines of the same document that passed.
		Earlier []kplan.PlanLine
		// Cmd is the failing line, Output what it printed, Cwd where it ran.
		Cmd, Output, Cwd string
		// Cloned marks the document as having cloned the repository.
		Cloned     bool
		WantStatus Status
		WantDetail string
	}{{ // Test 0: mkdocs' getting-started page builds MkDocs' own site.
		Tracked: mkdocs, Repo: "mkdocs", Cmd: "mkdocs build", Output: mkdocsOut,
		WantStatus: StatusBlocked, WantDetail: needsDetail,
	}, { // Test 1: A config piped in that inherits the checkout's.
		Tracked: mkdocs, Repo: "mkdocs", Output: mkdocsOut,
		Cmd:        `echo '{INHERIT: mkdocs.yml, site_name: "Renamed site"}' | mkdocs build -f -`,
		WantStatus: StatusBlocked, WantDetail: needsDetail,
	}, { // Test 2: Node's require stack names the config, which does not name the module.
		Tracked: eslint, Repo: "eslint", Cmd: "eslint lib",
		Output:     fmt.Sprintf(eslintOut, "/work/repo/eslint.config.js"),
		WantStatus: StatusBlocked,
		WantDetail: "read the checkout's own eslint.config.js, which loads eslint-rule-extender, " +
			"so the claim was not tested as written: before",
	}, { // Test 3: nve runs npm test and has no config of its own.
		Tracked: map[string]string{"package.json": `{"scripts":{"test":"tape"}}`}, Repo: "nve",
		Cmd: "nve 8 npm test", Output: "Error: Cannot find module 'tape'\nRequire stack:\n- /work/repo/test.js\n",
		WantStatus: StatusFail,
	}, { // Test 4: The config names yaml, and so does mkdocs' own source.
		Tracked: mkdocs, Repo: "mkdocs", Cmd: "mkdocs build", Output: yamlOut, WantStatus: StatusFail,
	}, { // Test 5: The document wrote the config.
		Tracked: mkdocs, Repo: "mkdocs", Cmd: "mkdocs build", Output: mkdocsOut,
		Earlier:    []kplan.PlanLine{{Cmd: "echo 'site_name: x' > mkdocs.yml"}},
		WantStatus: StatusFail,
	}, { // Test 6: The document wrote another config that names the module.
		Tracked: mkdocs, Repo: "mkdocs", Cmd: "mkdocs build -f other.yml", Output: mkdocsOut,
		Earlier: []kplan.PlanLine{{
			Cmd:  "cat > 'other.yml' <<'KIBBLE_FILE_END'\nmarkdown_extensions: [pymdownx.tilde]\nKIBBLE_FILE_END",
			File: "other.yml",
		}},
		WantStatus: StatusFail,
	}, { // Test 7: A file that says nothing of the module or the config changes nothing.
		Tracked: mkdocs, Repo: "mkdocs", Cmd: "mkdocs build", Output: mkdocsOut,
		Earlier:    []kplan.PlanLine{{Cmd: "echo hello > docs/new.md"}},
		WantStatus: StatusBlocked, WantDetail: needsDetail,
	}, { // Test 8: The document cloned the repository, so the checkout is the reader's.
		Tracked: mkdocs, Repo: "mkdocs", Cmd: "mkdocs build", Output: mkdocsOut, Cloned: true,
		WantStatus: StatusFail,
	}, { // Test 9: The line ran below the top of the checkout.
		Tracked: mkdocs, Repo: "mkdocs", Cmd: "mkdocs build", Output: mkdocsOut, Cwd: "/work/repo/docs",
		WantStatus: StatusFail,
	}, { // Test 10: The line stepped into a directory.
		Tracked: mkdocs, Repo: "mkdocs", Cmd: "cd docs && mkdocs build", Output: mkdocsOut,
		WantStatus: StatusFail,
	}, { // Test 11: Git does not track the config.
		Tracked: map[string]string{"README.md": "x"}, Untracked: map[string]string{"mkdocs.yml": mkdocsYml},
		Repo: "mkdocs", Cmd: "mkdocs build", Output: mkdocsOut, WantStatus: StatusFail,
	}, { // Test 12: The name is only part of longer words.
		Tracked: map[string]string{"mkdocs.yml": "x:\n  - mypymdownx\n  - pymdownx2\n  - pymdownx-extra\n"},
		Repo:    "mkdocs", Cmd: "mkdocs build", Output: mkdocsOut, WantStatus: StatusFail,
	}, { // Test 13: Only a comment names the module.
		Tracked: map[string]string{"mkdocs.yml": "site_name: x\n  # - pymdownx.highlight\n"},
		Repo:    "mkdocs", Cmd: "mkdocs build", Output: mkdocsOut, WantStatus: StatusFail,
	}, { // Test 14: The require stack names a config in another directory.
		Tracked: eslint, Repo: "eslint", Cmd: "eslint lib",
		Output:     fmt.Sprintf(eslintOut, "/work/repo/packages/js/eslint.config.js"),
		WantStatus: StatusFail,
	}, { // Test 15: An unknown flag is the document's, whatever the config needs.
		Tracked: mkdocs, Repo: "mkdocs", Cmd: "mkdocs build --dirtyy",
		Output: "Usage: mkdocs build [OPTIONS]\nTry 'mkdocs build -h' for help.\n\nError: no such option: --dirtyy\n", WantStatus: StatusFail,
	}, { // Test 16: The missing module is the tool's own package.
		Tracked: map[string]string{"my-tool.toml": "plugins = [\"my_tool.extra\"]\n"}, Repo: "my-tool",
		Cmd: "my-tool run", Output: "ModuleNotFoundError: No module named 'my_tool'\n",
		WantStatus: StatusFail,
	}, { // Test 17: The line itself names the module.
		Tracked: mkdocs, Repo: "mkdocs", Cmd: "mkdocs build --extension pymdownx.tilde", Output: mkdocsOut,
		WantStatus: StatusFail,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if test.Cwd == "" {
				test.Cwd = sessionRepoDir
			}
			sig, sigLine, ok := evidence.Find(test.Output, test.Cmd, evidence.Context{Tools: []string{test.Repo}, Code: 1})
			if !ok {
				t.Fatalf("no signature in %q", test.Output)
			}
			step := kplan.PlanStep{ID: "b1", Doc: "docs/a.md", ClonedSelf: test.Cloned}
			result := exampleStep{ID: "b1", Doc: "docs/a.md"}
			for _, l := range test.Earlier {
				step.Lines = append(step.Lines, l)
				result.Lines = append(result.Lines,
					lineResult{Cmd: l.Cmd, Status: StatusVerified, cwd: sessionRepoDir})
			}
			step.Lines = append(step.Lines, kplan.PlanLine{Cmd: test.Cmd})
			result.Lines = append(result.Lines, lineResult{Cmd: test.Cmd, Status: StatusFail, Code: 1,
				Detail: "before", output: test.Output, sig: sig, sigLine: sigLine, cwd: test.Cwd})
			run := &exampleRun{Steps: []exampleStep{result}}
			resolveDependentFailures(run, &kplan.Plan{
				Repo: test.Repo, Binaries: []string{test.Repo}, Steps: []kplan.PlanStep{step},
				Dir: newConfigCheckout(t, test.Tracked, test.Untracked),
			})
			got := run.Steps[0].Lines[len(run.Steps[0].Lines)-1]
			wantReason, wantDetail := Reason(""), "before"
			if test.WantStatus == StatusBlocked {
				wantReason, wantDetail = ReasonCheckoutState, test.WantDetail
			}
			if diff := cmp.Diff([]string{string(test.WantStatus), string(wantReason), wantDetail},
				[]string{string(got.Status), string(got.Reason), got.Detail}); diff != "" {
				t.Errorf("result mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestImportsModule checks which import forms show a project needs a module.
func TestImportsModule(t *testing.T) {
	t.Parallel()
	tests := []struct {
		File, Body, Module string
		WantResult         bool
	}{
		{File: "a.py", Body: "import yaml\n", Module: "yaml", WantResult: true},               // Test 0: Plain.
		{File: "a.py", Body: "    from yaml.x import y\n", Module: "yaml", WantResult: true},  // Test 1: Nested.
		{File: "a.py", Body: "import os, yaml\n", Module: "yaml", WantResult: true},           // Test 2: Listed.
		{File: "a.py", Body: "import yaml2\n", Module: "yaml"},                                // Test 3: Longer name.
		{File: "a.js", Body: "const x = require('tape')\n", Module: "tape", WantResult: true}, // Test 4: Require.
		{File: "a.mjs", Body: "import x from \"@a/b/c\"\n", Module: "@a/b", WantResult: true}, // Test 5: Scoped.
		{File: "a.mjs", Body: "import 'tape'\n", Module: "tape", WantResult: true},            // Test 6: Bare.
		{File: "a.md", Body: "import tape\n", Module: "tape"},                                 // Test 7: No script.
		{File: "tool.config.js", Body: "require('tape')\n", Module: "tape"},                   // Test 8: The config.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := newConfigCheckout(t, map[string]string{test.File: test.Body}, nil)
			got := importsModule(dir, checkout.Tracked(dir), configNames("tool"), test.Module)
			if diff := cmp.Diff(test.WantResult, got); diff != "" {
				t.Errorf("imports mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
