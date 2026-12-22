package main

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/kibble/internal/docblock"
)

// TestClassifyLine checks that install commands are recognized and classified.
func TestClassifyLine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In       string
		WantKind string
		WantMod  string
		WantRun  bool
		WantOK   bool
	}{{ // Test 0: go install with subdir and version.
		In:       "go install example.com/tool/cmd/mytool@latest",
		WantKind: "go-install", WantMod: "example.com/tool/cmd/mytool@latest",
		WantRun: true, WantOK: true,
	}, { // Test 1: go install with a trailing comment.
		In:       "go install example.com/tool@latest   # lands in $(go env GOPATH)/bin",
		WantKind: "go-install", WantMod: "example.com/tool@latest",
		WantRun: true, WantOK: true,
	}, { // Test 2: brew install is recognized and verified.
		In:       "brew install example/tap/mytool",
		WantKind: "brew", WantMod: "example/tap/mytool", WantRun: true, WantOK: true,
	}, { // Test 2a: a brew install quoted inside a call is not one the reader
		// runs. shell_gpt's README shows shell_command="brew install jq"), and
		// the formula read as jq") does not exist.
		In:     `# -> @FunctionCall execute_shell_command(shell_command="brew install jq")`,
		WantOK: false,
	}, { // Test 2b: a brew install followed by a shell operator still names its
		// formula.
		In:       "brew install jq && jq --version",
		WantKind: "brew", WantMod: "jq", WantRun: true, WantOK: true,
	}, { // Test 3: git clone is recognized and its recipe is executed.
		In:       "git clone https://example.com/tool && cd tool && make install",
		WantKind: "git-clone", WantMod: "https://example.com/tool",
		WantRun: true, WantOK: true,
	}, { // Test 4: plain prose is not an install command.
		In: "Run the doctor command to check your setup.", WantOK: false,
	}, { // Test 5: go install without a version is not matched.
		In: "go install ./...", WantOK: false,
	}, { // Test 6: leading flags before the module are skipped.
		In:       "go install -v github.com/x/y@latest",
		WantKind: "go-install", WantMod: "github.com/x/y@latest", WantRun: true, WantOK: true,
	}, { // Test 7: a piped shell installer is recorded but not run.
		In:       "curl -sSfL https://example.com/install.sh | sh",
		WantKind: "script-install", WantMod: "https://example.com/install.sh",
		WantRun: false, WantOK: true,
	}, { // Test 8: sh -c "$(curl ...)" is also a piped installer.
		In:       `sh -c "$(curl -fsSL https://example.com/i.sh)"`,
		WantKind: "script-install", WantMod: "https://example.com/i.sh",
		WantRun: false, WantOK: true,
	}, { // Test 9: a system package install is recorded but not run.
		In:       "sudo apt install ripgrep",
		WantKind: "os-package", WantMod: "apt:ripgrep", WantRun: false, WantOK: true,
	}, { // Test 10: a package manager flag before the name is skipped.
		In:       "sudo dnf install -y fd-find",
		WantKind: "os-package", WantMod: "dnf:fd-find", WantRun: false, WantOK: true,
	}, { // Test 11: A clone of a placeholder URL is recorded but not run.
		In:       "git clone <some-url>/my-dotfiles",
		WantKind: "git-clone", WantMod: "<some-url>/my-dotfiles", WantRun: false, WantOK: true,
	}, { // Test 12: A clone of a real URL still runs.
		In:       "git clone https://github.com/x/y.git",
		WantKind: "git-clone", WantMod: "https://github.com/x/y.git", WantRun: true, WantOK: true,
	}, { // Test 13: A clone under a stand-in owner is a placeholder.
		In:       "git clone https://github.com/example/dotfiles",
		WantKind: "git-clone", WantMod: "https://github.com/example/dotfiles",
		WantRun: false, WantOK: true,
	}, { // Test 14: A go install of a placeholder module is not run.
		In:       "go install <module>@latest",
		WantKind: "go-install", WantMod: "<module>@latest", WantRun: false, WantOK: true,
	}, { // Test 15: A pip install of a placeholder package is not run.
		In:       "pip install <package>",
		WantKind: "pip-install", WantMod: "<package>", WantRun: false, WantOK: true,
	}, { // Test 16: Python extras are not a placeholder, so the install runs.
		In:       "pip install 'httpie[socks]'",
		WantKind: "pip-install", WantMod: "httpie[socks]", WantRun: true, WantOK: true,
	}, { // Test 17: A quoted flag value before the module is skipped.
		In:       "go install -tags 'postgres' github.com/golang-migrate/migrate/v4/cmd/migrate@latest",
		WantKind: "go-install", WantMod: "github.com/golang-migrate/migrate/v4/cmd/migrate@latest",
		WantRun: true, WantOK: true,
	}, { // Test 18: A double-quoted multiword flag value is skipped.
		In:       `go install -ldflags "-s -w" example.com/mod@v1.2.3`,
		WantKind: "go-install", WantMod: "example.com/mod@v1.2.3", WantRun: true, WantOK: true,
	}, { // Test 19: A bare flag value is skipped.
		In:       "go install -tags postgres example.com/mod@v1.0.0",
		WantKind: "go-install", WantMod: "example.com/mod@v1.0.0", WantRun: true, WantOK: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, _, ok := classifyLine("repo", test.In)
			if ok != test.WantOK {
				t.Fatalf("ok mismatch: want %v got %v", test.WantOK, ok)
			}
			if !ok {
				return
			}
			if diff := cmp.Diff(test.WantKind, got.Kind); diff != "" {
				t.Errorf("kind mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantMod, got.Module); diff != "" {
				t.Errorf("module mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantRun, got.Run); diff != "" {
				t.Errorf("run mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestExtract checks extraction across fenced, inline, and indented code, and dedup.
func TestExtract(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In        string
		WantCount int
		WantBins  []string
	}{{ // Test 0: fenced, inline, and indented installs are all found.
		In: "Install it.\n\n```sh\ngo install github.com/x/y@latest\n```\n\n" +
			"Or `go install github.com/x/z/cmd/z@v1.2.3` inline.\n\n    brew install tap/thing\n",
		WantCount: 3, WantBins: []string{"y", "z"},
	}, { // Test 1: the same go install written twice is deduplicated.
		In: "```sh\ngo install github.com/x/y@latest\n```\n\nlater: " +
			"`go install github.com/x/y@latest`\n",
		WantCount: 1, WantBins: []string{"y"},
	}, { // Test 2: a README with no install commands yields nothing.
		In: "# Title\n\nSome prose with no commands.\n", WantCount: 0,
	}, { // Test 3: a transcript of a past run only quotes its commands, so a
		// brew install echoed inside it is not one the reader is asked to run.
		In: "```\nmyrepo\n  ! brew  0s  GAP  no formula named \"acme/tap/nope\"\n" +
			"      $ brew install acme/tap/nope\n```\n",
		WantCount: 0,
	}, { // Test 4: a prompted block the reader runs still yields its install.
		In:        "```console\n$ brew install jq\n```\n",
		WantCount: 1,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			steps := ExtractorWith(repoNames{}).Extract("repo", test.In)
			if diff := cmp.Diff(test.WantCount, len(steps)); diff != "" {
				t.Fatalf("count mismatch (-want +got):\n%s\nsteps: %+v", diff, steps)
			}
			var bins []string
			for _, s := range steps {
				if s.Kind == "go-install" {
					bins = append(bins, s.Binary)
				}
			}
			if diff := cmp.Diff(test.WantBins, bins); diff != "" {
				t.Errorf("binaries mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestInstallRecipeCapture checks that a git-clone step carries the rest of
// its code block as the install recipe.
func TestInstallRecipeCapture(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In        string
		WantBlock []string
	}{{ // Test 0: clone plus following build lines in one fenced block.
		In:        "```sh\ngit clone git@github.com:x/y.git\ncd y\nmake install   # build it\n```\n",
		WantBlock: []string{"git clone git@github.com:x/y.git", "cd y", "make install"},
	}, { // Test 1: a one-line clone with && chain keeps the whole line.
		In:        "```sh\ngit clone https://github.com/x/y && cd y && make install\n```\n",
		WantBlock: []string{"git clone https://github.com/x/y && cd y && make install"},
	}, { // Test 2: an inline clone span is its own one-line recipe.
		In:        "Or `git clone https://github.com/x/y.git` to start.\n",
		WantBlock: []string{"git clone https://github.com/x/y.git"},
	}, { // Test 3: lines before the clone are not part of the recipe.
		In:        "```sh\nbrew update\ngit clone https://github.com/x/y\ncd y\n```\n",
		WantBlock: []string{"git clone https://github.com/x/y", "cd y"},
	}, { // Test 4: capture stops before a documented teardown line.
		In:        "```sh\ngit clone https://github.com/x/y\ncd y\nmake install\nmake uninstall\n```\n",
		WantBlock: []string{"git clone https://github.com/x/y", "cd y", "make install"},
	}, { // Test 5: in a prompted block, printed output is not a command.
		In: "```\n$ git clone https://github.com/x/y\n$ cd y\n$ cargo build --release\n" +
			"$ ./target/release/y --version\n0.1.3\n```\n",
		WantBlock: []string{
			"git clone https://github.com/x/y", "cd y", "cargo build --release",
			"./target/release/y --version",
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			steps := ExtractorWith(repoNames{}).Extract("repo", test.In)
			var clone *InstallStep
			for i := range steps {
				if steps[i].Kind == "git-clone" {
					clone = &steps[i]
					break
				}
			}
			if clone == nil {
				t.Fatalf("no git-clone step extracted from %q", test.In)
			}
			if diff := cmp.Diff(test.WantBlock, clone.Block); diff != "" {
				t.Errorf("block mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestBinaryName checks the binary name go install produces, including the
// major-version suffix case that a plain path.Base would get wrong.
func TestBinaryName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In   string
		Want string
	}{{ // Test 0: command under a cmd directory.
		In: "example.com/tool/cmd/mytool@latest", Want: "mytool",
	}, { // Test 1: main package at the module root.
		In: "example.com/tool@latest", Want: "tool",
	}, { // Test 2: a v2 module root uses the element before the version suffix.
		In: "github.com/foo/bar/v2@latest", Want: "bar",
	}, { // Test 3: a command under a versioned module keeps its own name.
		In: "github.com/foo/bar/v3/cmd/baz@latest", Want: "baz",
	}, { // Test 4: a path with no version segment.
		In: "example.com/tool", Want: "tool",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.Want, binaryName(test.In)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestClassifyPackage checks that documented package installs are recognized
// with the right kind and target, and that a local build is left to the clone
// recipe rather than treated as a package install.
func TestClassifyPackage(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In       string
		WantKind string
		WantPkg  string
		WantOK   bool
	}{{ // Test 0: a crate install.
		In: "cargo install ripgrep", WantOK: true,
		WantKind: "cargo-install", WantPkg: "ripgrep",
	}, { // Test 1: flags before the crate do not hide it.
		In: "cargo install --locked ripgrep", WantOK: true,
		WantKind: "cargo-install", WantPkg: "ripgrep",
	}, { // Test 2: a local build belongs to the clone recipe.
		In: "cargo install --path .", WantOK: false,
	}, { // Test 3: a global node install.
		In: "npm install -g prettier", WantOK: true,
		WantKind: "npm-install", WantPkg: "prettier",
	}, { // Test 4: the short form counts too.
		In: "npm i -g prettier", WantOK: true,
		WantKind: "npm-install", WantPkg: "prettier",
	}, { // Test 5: a project dependency install is not a tool install.
		In: "npm install prettier", WantOK: false,
	}, { // Test 6: yarn spells global differently.
		In: "yarn global add prettier", WantOK: true,
		WantKind: "npm-install", WantPkg: "prettier",
	}, { // Test 7: a pipx install.
		In: "pipx install black", WantOK: true,
		WantKind: "pipx-install", WantPkg: "black",
	}, { // Test 8: a uv tool install.
		In: "uv tool install ruff", WantOK: true,
		WantKind: "uv-install", WantPkg: "ruff",
	}, { // Test 9: sudo does not hide the install.
		In: "sudo npm install -g prettier", WantOK: true,
		WantKind: "npm-install", WantPkg: "prettier",
	}, { // Test 10: an unrelated line matches nothing.
		In: "go build ./...", WantOK: false,
	}, { // Test 11: A global flag named only in a comment is not a global install.
		In: "npm install zx # add -g to install globally", WantOK: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			kind, pkg, ok := classifyPackage("", test.In)
			if diff := cmp.Diff(test.WantOK, ok); diff != "" {
				t.Errorf("ok mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantKind, kind); diff != "" {
				t.Errorf("kind mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantPkg, pkg); diff != "" {
				t.Errorf("package mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestLocalNpmStep checks that a local npm install is an install route only
// for a plain registry name the repository's own manifest declares, and that
// the expected binary is the one the manifest names.
func TestLocalNpmStep(t *testing.T) {
	t.Parallel()
	owned := repoNames{
		names: map[string]bool{"checkout": true},
		npm: map[string][]string{
			"zx": {"zx"}, "chalk": nil, "ink": nil, "@scope/tool": {"other", "tool"},
			"multi": {"aaa", "bbb"}, "core": nil,
		},
	}
	tests := []struct {
		In         string
		WantModule string
		WantBinary string
		WantOK     bool
		WantNoRun  bool
	}{{ // Test 0: A declared package with a binary is a route.
		In: "npm install zx", WantOK: true, WantModule: "zx", WantBinary: "zx",
	}, { // Test 1: A declared package with no binary is a route that expects none.
		In: "npm install chalk", WantOK: true, WantModule: "chalk",
	}, { // Test 2: A package no manifest declares is a dependency install.
		In: "npm install prettier",
	}, { // Test 3: The checkout's folder name alone is not a declaration.
		In: "npm install checkout",
	}, { // Test 4: A URL is not a registry name.
		In: "npm install https://example.com/zx.tgz",
	}, { // Test 5: A GitHub shorthand is not a registry name.
		In: "npm install google/zx",
	}, { // Test 6: A line naming a registry is refused.
		In: "npm install --registry https://npm.example.com zx",
	}, { // Test 7: The glued registry form is refused too.
		In: "npm install zx --registry=https://npm.example.com",
	}, { // Test 8: A global flag named only in a comment leaves the line local.
		In: "npm install zx # add -g to install globally", WantOK: true,
		WantModule: "zx", WantBinary: "zx",
	}, { // Test 9: A global install is not a local route.
		In: "npm install -g zx",
	}, { // Test 10: The first package decides, and the rest ride along.
		In: "npm install ink react", WantOK: true, WantModule: "ink",
	}, { // Test 11: An undeclared first package is not rescued by a later one.
		In: "npm install react ink",
	}, { // Test 12: A version tag is kept on the module and ignored for the match.
		In: "npm i zx@8.8.5", WantOK: true, WantModule: "zx@8.8.5", WantBinary: "zx",
	}, { // Test 13: A scoped package prefers the binary named after it.
		In: "$ npm add @scope/tool", WantOK: true, WantModule: "@scope/tool", WantBinary: "tool",
	}, { // Test 14: An alias installs another package under the declared name.
		In: "npm install zx@npm:other",
	}, { // Test 15: A near spelling is not the declared name.
		In: "npm install ZX",
	}, { // Test 16: A compound line is not a single install.
		In: "npm install zx && zx --version",
	}, { // Test 17: Without a binary named after the package, the first by name is expected.
		In: "npm install multi", WantOK: true, WantModule: "multi", WantBinary: "aaa",
	}, { // Test 18: A path is the checkout, not the registry.
		In: "npm install ./zx",
	}, { // Test 19: A save flag before the name leaves the line a route.
		In: "npm install --save-dev zx", WantOK: true, WantModule: "zx", WantBinary: "zx",
	}, { // Test 20: A save flag after the name does too.
		In: "npm i zx -D", WantOK: true, WantModule: "zx", WantBinary: "zx",
	}, { // Test 21: A workspace flag's value is not the package being installed.
		In: "npm install -w core lodash",
	}, { // Test 22: A workspace install is not an install in a new project.
		In: "npm install --workspace=core zx",
	}, { // Test 23: A prefix sends the install somewhere other than the scratch project.
		In: "npm install --prefix ./app zx",
	}, { // Test 24: A flag outside the known set is not guessed at.
		In: "npm install zx --install-strategy nested",
	}, { // Test 25: A path riding along fails in a new project, so the line is no route.
		In: "npm install zx ./local",
	}, { // Test 26: A URL riding along is refused the same way.
		In: "npm install zx https://example.com/other.tgz",
	}, { // Test 27: A scoped registry setting is a registry by another name.
		In: "npm install zx --@scope:registry=https://npm.example.com",
	}, { // Test 28: A scoped name keeps its version on the module and matches without it.
		In: "npm install @scope/tool@2", WantOK: true, WantModule: "@scope/tool@2", WantBinary: "tool",
	}, { // Test 29: A stand-in version is recorded and not run.
		In: "npm install zx@xxxx", WantOK: true, WantModule: "zx@xxxx", WantBinary: "zx",
		WantNoRun: true,
	}, { // Test 30: The glued prefix form is refused by the flag list alone.
		In: "npm install --prefix=./app zx",
	}, { // Test 31: A quoted name is the name.
		In: `npm install "zx"`, WantOK: true, WantModule: "zx", WantBinary: "zx",
	}, { // Test 32: A quote that never closes is a broken line, not a route.
		In: `npm install "zx`,
	}, { // Test 33: Two names inside one pair of quotes are one argument npm rejects.
		In: `npm install "zx lodash"`,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, _, ok := localNpmStep("checkout", test.In, owned)
			if diff := cmp.Diff(test.WantOK, ok); diff != "" {
				t.Fatalf("ok mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantModule, got.Module); diff != "" {
				t.Errorf("module mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantBinary, got.Binary); diff != "" {
				t.Errorf("binary mismatch (-want +got):\n%s", diff)
			}
			if ok && (got.Kind != "npm-install" || got.Run == test.WantNoRun) {
				t.Errorf("step = %s run %v, want npm-install run %v", got.Kind, got.Run, !test.WantNoRun)
			}
			if _, _, plain := localNpmStep("checkout", test.In, repoNames{}); plain {
				t.Errorf("a repository that declares nothing gave a route for %q", test.In)
			}
		})
	}
}

// TestExtractLocalAndGlobalNpm checks that a local and a global install of one
// package are two routes. Each is a line a reader may type, and sharing one
// key left the second unverified.
func TestExtractLocalAndGlobalNpm(t *testing.T) {
	t.Parallel()
	owned := repoNames{npm: map[string][]string{"zx": {"zx"}}}
	tests := []struct {
		In       string
		WantRaws []string
	}{{ // Test 0: The local line first.
		In:       "```sh\nnpm install zx\nnpm install -g zx\n```\n",
		WantRaws: []string{"npm install zx", "npm install -g zx"},
	}, { // Test 1: The global line first.
		In:       "```sh\nnpm install -g zx\nnpm install zx\n```\n",
		WantRaws: []string{"npm install -g zx", "npm install zx"},
	}, { // Test 2: A repeated local line is still one route.
		In:       "```sh\nnpm install zx\n```\n\n```sh\nnpm install zx\n```\n",
		WantRaws: []string{"npm install zx"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, s := range ExtractorWith(owned).Extract("zx", test.In) {
				got = append(got, s.Raw)
			}
			if diff := cmp.Diff(test.WantRaws, got); diff != "" {
				t.Errorf("steps mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestPackageBinary checks the fallback binary name guessed for a package,
// used only when the install adds nothing detectable to the bin directory.
func TestPackageBinary(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In       string
		WantName string
	}{{ // Test 0: a plain package keeps its name.
		In: "prettier", WantName: "prettier",
	}, { // Test 1: a scope is not part of the binary name.
		In: "@biomejs/biome", WantName: "biome",
	}, { // Test 2: a pinned version is not part of the name.
		In: "prettier@3.3.3", WantName: "prettier",
	}, { // Test 3: a scoped and pinned request reduces to the name.
		In: "@biomejs/biome@1.8.0", WantName: "biome",
	}, { // Test 4: a git URL with a ref names its repository, not name.git.
		In: "git+https://github.com/contributor/pipx.git@fix-something", WantName: "pipx",
	}, { // Test 5: an ssh git URL names its repository.
		In: "git+ssh://git@github.com/psf/black", WantName: "black",
	}, { // Test 6: an archive URL names its repository, not the archive file.
		In: "https://github.com/psf/black/archive/18.9b0.zip", WantName: "black",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantName, packageBinary(test.In)); diff != "" {
				t.Errorf("binary mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestCloneTarget checks the repository is read past any flags. Taking the
// first token after the subcommand reported --depth as the repository for
// fzf's documented clone, and the recipe that followed passed without ever
// cloning anything.
func TestCloneTarget(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In   string
		Want string
	}{{ // Test 0: the plain form.
		In: "git clone https://github.com/example/tool.git", Want: "https://github.com/example/tool.git",
	}, { // Test 1: a flag with a value sits before the target.
		In:   "git clone --depth 1 https://github.com/example/tool.git ~/.tool",
		Want: "https://github.com/example/tool.git",
	}, { // Test 2: several flags, one of them attached to its value.
		In:   "git clone -b main --depth=1 --recursive https://github.com/example/tool.git",
		Want: "https://github.com/example/tool.git",
	}, { // Test 3: an ssh remote is a remote.
		In: "git clone git@github.com:example/tool.git", Want: "git@github.com:example/tool.git",
	}, { // Test 4: a branch name is not mistaken for the target.
		In: "git clone -b v2 https://example.com/t.git", Want: "https://example.com/t.git",
	}, { // Test 5: a bare local path is used when nothing remote-shaped is there.
		In: "git clone --quiet mirror", Want: "mirror",
	}, { // Test 6: a prompt marker and quotes do not become part of the target.
		In: `git clone "https://example.com/t.git"`, Want: "https://example.com/t.git",
	}, { // Test 7: a branch value holding a slash is not the target.
		In:   "git clone -b release/v2 https://github.com/org/repo.git",
		Want: "https://github.com/org/repo.git",
	}, { // Test 8: a --branch value with a slash, separate token form.
		In:   "git clone --branch feature/x https://github.com/org/repo.git",
		Want: "https://github.com/org/repo.git",
	}, { // Test 9: a --reference path is a flag value, not the target.
		In:   "git clone --reference /srv/mirror/repo.git https://github.com/org/repo.git",
		Want: "https://github.com/org/repo.git",
	}, { // Test 10: a config value holding a slash is skipped.
		In:   "git clone -c core.hooksPath=/dev/null https://github.com/org/repo.git",
		Want: "https://github.com/org/repo.git",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := cloneTarget(test.In); got != test.Want {
				t.Errorf("cloneTarget = %q, want %q", got, test.Want)
			}
		})
	}
}

// TestPlaceholderInstallNotRun checks that an install line holding a
// placeholder is reported as one and never becomes the session's install.
// dotdrop documents `git clone <some-url>/my-dotfiles`, which ran and failed.
func TestPlaceholderInstallNotRun(t *testing.T) {
	t.Parallel()

	step, _, ok := classifyLine("my-dotfiles", "git clone <some-url>/my-dotfiles")
	if !ok {
		t.Fatal("placeholder clone not recognized")
	}
	res := unrunResult(step)
	if res.Status != StatusSkipped || res.Reason != ReasonPlaceholder {
		t.Errorf("verdict = %s %q, want %s %q", res.Status, res.Reason, StatusSkipped, ReasonPlaceholder)
	}
	if diff := cmp.Diff("docs use a placeholder the reader must fill in", res.Detail); diff != "" {
		t.Errorf("detail mismatch (-want +got):\n%s", diff)
	}

	step.Block = []string{"git clone <some-url>/my-dotfiles", "cd my-dotfiles", "make install"}
	tests := []struct {
		WantCount int
		Run       bool
	}{{ // Test 0: The placeholder clone is not the session's install.
		Run: false, WantCount: 0,
	}, { // Test 1: The same recipe marked runnable is, which shows the check can fail.
		Run: true, WantCount: 1,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			s := step
			s.Run = test.Run
			_, got := sessionInstalls(t.TempDir(), []InstallStep{s})
			if len(got) != test.WantCount {
				t.Errorf("installs = %d, want %d (%v)", len(got), test.WantCount, got)
			}
		})
	}
}

// nvmGitInstall is nvm's README lines 319 to 327 verbatim at the pinned commit.
const nvmGitInstall = "### Git Install\n" +
	"\n" +
	"If you have `git` installed (requires git v1.7.10+):\n" +
	"\n" +
	"1. clone this repo in the root of your user profile\n" +
	"    - `cd ~/` from anywhere then `git clone https://github.com/nvm-sh/nvm.git .nvm`\n" +
	"1. `cd ~/.nvm` and check out the latest version with `git checkout v0.40.8`\n" +
	"1. activate `nvm` by sourcing it from your shell: `. ./nvm.sh`\n" +
	"\n"

// TestExtractListRecipe checks that a clone written as a span in a list takes
// the recipe from the spans of its outermost list, starting at its own item,
// and keeps the clone alone when a span is not a recipe step.
func TestExtractListRecipe(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In        string
		WantBlock []string
	}{{ // Test 0: nvm's git install, with the nvm prose span dropped.
		In: nvmGitInstall,
		WantBlock: []string{
			"cd ~/", "git clone https://github.com/nvm-sh/nvm.git .nvm", "cd ~/.nvm",
			"git checkout v0.40.8", ". ./nvm.sh",
		},
	}, { // Test 1: a span that is neither a recipe step nor one word keeps the clone alone.
		In:        "1. `git clone https://github.com/o/tool.git`\n1. `now run the tool`\n",
		WantBlock: []string{"git clone https://github.com/o/tool.git"},
	}, { // Test 2: a code block inside the list keeps the clone alone.
		In:        "1. `git clone https://github.com/o/tool.git`\n1. build it:\n\n   ```sh\n   make\n   ```\n",
		WantBlock: []string{"git clone https://github.com/o/tool.git"},
	}, { // Test 3: a clone outside a list is read from its own block as before.
		In:        "```sh\ngit clone https://github.com/o/tool.git\ncd tool\nmake\n```\n",
		WantBlock: []string{"git clone https://github.com/o/tool.git", "cd tool", "make"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, s := range ExtractorWith(repoNames{}).Extract("tool", test.In) {
				if s.Kind == "git-clone" {
					got = s.Block
					break
				}
			}
			if diff := cmp.Diff(test.WantBlock, got); diff != "" {
				t.Errorf("recipe mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestSourceBuildStep checks which blocks document building the checkout from
// source, and that the recipe is the block as written apart from sudo.
func TestSourceBuildStep(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         string
		WantRaw    string
		WantRecipe []string
		WantRun    bool
		Want       bool
	}{{ // Test 0: jq's block is a route, sudo dropped and make clean kept as written.
		In: "```console\ngit submodule update --init    # if building from git\nautoreconf -i\n" +
			"./configure --with-oniguruma=builtin\nmake clean    # if upgrading\nmake -j8\nmake check\n" +
			"sudo make install\n```\n",
		WantRaw: "sudo make install",
		WantRecipe: []string{"git submodule update --init", "autoreconf -i",
			"./configure --with-oniguruma=builtin", "make clean", "make -j8", "make check", "make install"},
		WantRun: true, Want: true,
	}, { // Test 1: configure with no install is not a route.
		In: "```sh\n./configure\nmake\n```\n",
	}, { // Test 2: make install with no configure step is not a route.
		In: "```sh\nmake\nsudo make install\n```\n",
	}, { // Test 3: a cmake generate, build, and install is a route.
		In:         "```sh\ncmake -B build\ncmake --build build\nsudo cmake --install build\n```\n",
		WantRaw:    "sudo cmake --install build",
		WantRecipe: []string{"cmake -B build", "cmake --build build", "cmake --install build"},
		WantRun:    true, Want: true,
	}, { // Test 4: a block that clones belongs to the clone route.
		In: "```sh\ngit clone https://github.com/o/r\ncd r\n./configure\nmake install\n```\n",
	}, { // Test 5: a block that installs system packages needs a refused route.
		In: "```sh\nsudo apt-get install -y libfoo-dev\n./configure\nmake install\n```\n",
	}, { // Test 6: lines after the install run, up to a blank line or a teardown.
		In:         "```sh\n./configure\nmake\nsudo make install\nsudo ldconfig\n\nsudo make uninstall\n```\n",
		WantRaw:    "sudo make install",
		WantRecipe: []string{"./configure", "make", "make install", "ldconfig"},
		WantRun:    true, Want: true,
	}, { // Test 7: a placeholder in the recipe records the route unrun.
		In:         "```sh\n./configure --prefix=<dir>\nmake install\n```\n",
		WantRaw:    "make install",
		WantRecipe: []string{"./configure --prefix=<dir>", "make install"},
		Want:       true,
	}, { // Test 8: inline code is not a recipe.
		In: "Run `./configure && make && sudo make install` to build.\n",
	}, { // Test 9: make uninstall is not an install.
		In: "```sh\n./configure\nmake uninstall\n```\n",
	}, { // Test 10: a one-line chain is a route.
		In:         "```sh\n./configure && make && sudo make install\n```\n",
		WantRaw:    "./configure && make && sudo make install",
		WantRecipe: []string{"./configure && make && make install"},
		WantRun:    true, Want: true,
	}, { // Test 11: a cmake build-only call does not count as the generate step.
		In: "```sh\ncmake --build build\ncmake --install build\n```\n",
	}, { // Test 12: a prose block is not shell.
		In: "```yaml\n./configure\nmake install\n```\n",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var got InstallStep
			found := false
			for _, b := range docblock.CodeBlocks(test.In) {
				if s, ok := sourceBuildStep("repo", b); ok {
					got, found = s, true
				}
			}
			if found != test.Want {
				t.Fatalf("found = %v, want %v (step %+v)", found, test.Want, got)
			}
			if !found {
				return
			}
			if diff := cmp.Diff(test.WantRaw, got.Raw); diff != "" {
				t.Errorf("raw mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantRecipe, got.Block); diff != "" {
				t.Errorf("recipe mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantRun, got.Run); diff != "" {
				t.Errorf("run mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestExtractSourceBuildRecipes checks that two builds ending on the same
// install line are two routes, and that a loader step the document gives
// outside a recipe is recorded on it.
func TestExtractSourceBuildRecipes(t *testing.T) {
	t.Parallel()
	fromGit := "```sh\nautoreconf -i\n./configure\nmake\nsudo make install\n```\n"
	fromTar := "```sh\n./configure\nmake\nsudo make install\n```\n"
	tests := []struct {
		In        string
		WantNotes []string
	}{{ // Test 0: two recipes with one install line are both kept.
		In: fromGit + "\nOr from a tarball:\n\n" + fromTar, WantNotes: []string{"", ""},
	}, { // Test 1: the same recipe written twice is one route.
		In: fromTar + "\nAgain:\n\n" + fromTar, WantNotes: []string{""},
	}, { // Test 2: ldconfig in a later sentence is noted.
		In: fromTar + "\nOn Linux run `sudo ldconfig` afterwards.\n", WantNotes: []string{"ldconfig"},
	}, { // Test 3: a library path variable in a later block is noted.
		In:        fromTar + "\n```sh\nexport LD_LIBRARY_PATH=/usr/local/lib\n```\n",
		WantNotes: []string{"LD_LIBRARY_PATH"},
	}, { // Test 4: a recipe that runs ldconfig itself has nothing left to note.
		In:        "```sh\n./configure\nmake\nsudo make install\nsudo ldconfig\n```\n\nRun ldconfig again if needed.\n",
		WantNotes: []string{""},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var notes []string
			for _, s := range ExtractorWith(repoNames{}).Extract("repo", test.In) {
				if s.Kind == "source-build" {
					notes = append(notes, s.loaderNote)
				}
			}
			if diff := cmp.Diff(test.WantNotes, notes); diff != "" {
				t.Errorf("loader notes mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestExtractSourceBuildLine checks that the route points at the README line
// of its install command, sudo and all.
func TestExtractSourceBuildLine(t *testing.T) {
	t.Parallel()
	md := "# T\n\n```sh\n./configure\nmake\nsudo make install\n```\n"
	steps := ExtractorWith(repoNames{}).Extract("repo", md)
	if len(steps) != 1 || steps[0].Kind != "source-build" {
		t.Fatalf("steps = %+v, want one source-build", steps)
	}
	if diff := cmp.Diff(6, steps[0].Line); diff != "" {
		t.Errorf("line mismatch (-want +got):\n%s", diff)
	}
}

// TestReleaseStep checks which blocks document downloading the checkout's own
// GitHub release, what recipe each runs, and why one is recorded unrun.
func TestReleaseStep(t *testing.T) {
	t.Parallel()
	const (
		base   = "https://github.com/acme/tool/releases/download/v1.2.3/"
		latest = "https://github.com/acme/tool/releases/latest/download/"
		varURL = "https://github.com/acme/tool/releases/download/v${VERSION}/tool_${VERSION}_linux_arm64.tar.gz"
		arm64  = "```sh\ncurl -LO " + base + "tool_1.2.3_linux_arm64.tar.gz\n" +
			"tar xzf tool_1.2.3_linux_arm64.tar.gz\n```\n"
	)
	tests := []struct {
		In         string
		Origin     string
		Arch       string
		WantModule string
		WantRecipe []string
		WantNote   string
		WantReason Reason
		WantRun    bool
		Want       bool
	}{{ // Test 0: A tagged own-repo URL with tar and mv is a route, sudo dropped.
		In: "```sh\ncurl -LO " + base + "tool_1.2.3_linux_arm64.tar.gz\n" +
			"tar -xzf tool_1.2.3_linux_arm64.tar.gz\nsudo mv tool /usr/local/bin/\ntool serve\n```\n",
		Arch:       "arm64",
		WantModule: base + "tool_1.2.3_linux_arm64.tar.gz",
		WantRecipe: []string{"curl -LO " + base + "tool_1.2.3_linux_arm64.tar.gz",
			"tar -xzf tool_1.2.3_linux_arm64.tar.gz", "mv tool /usr/local/bin/"},
		WantRun: true, Want: true,
	}, { // Test 1: A releases/latest/download URL piped into tar is a route.
		In:         "```sh\ncurl -L " + latest + "tool-linux-amd64.tar.gz | tar xz\n```\n",
		Arch:       "amd64",
		WantModule: latest + "tool-linux-amd64.tar.gz",
		WantRecipe: []string{"curl -L " + latest + "tool-linux-amd64.tar.gz | tar xz"},
		WantRun:    true, Want: true,
	}, { // Test 2: The wget form, with cp -a into a bin directory, is a route.
		In: "```bash\nwget " + base + "tool_1.2.3_linux_amd64.tar.gz\ntar zxvf tool_1.2.3_linux_amd64.tar.gz\n" +
			"sudo cp -a tool_1.2.3_linux_amd64/tool /usr/local/bin/tool\n```\n",
		Arch:       "amd64",
		WantModule: base + "tool_1.2.3_linux_amd64.tar.gz",
		WantRecipe: []string{"wget " + base + "tool_1.2.3_linux_amd64.tar.gz",
			"tar zxvf tool_1.2.3_linux_amd64.tar.gz", "cp -a tool_1.2.3_linux_amd64/tool /usr/local/bin/tool"},
		WantRun: true, Want: true,
	}, { // Test 3: The gh release download form naming its repository is a route.
		In: "```sh\ngh release download v1.2.3 -R acme/tool -p 'tool_linux_arm64.zip'\n" +
			"unzip tool_linux_arm64.zip\nsudo install -m755 tool /usr/local/bin/tool\n```\n",
		Arch:       "arm64",
		WantModule: "gh release download v1.2.3 -R acme/tool -p 'tool_linux_arm64.zip'",
		WantRecipe: []string{"gh release download v1.2.3 -R acme/tool -p 'tool_linux_arm64.zip'",
			"unzip tool_linux_arm64.zip", "install -m755 tool /usr/local/bin/tool"},
		WantRun: true, Want: true,
	}, { // Test 4: Another repository's release is not a route.
		In: "```sh\ncurl -LO https://github.com/other/helper/releases/download/v1/helper_linux_arm64.tar.gz\n" +
			"tar xzf helper_linux_arm64.tar.gz\n```\n",
		Arch: "arm64",
	}, { // Test 5: A darwin_arm64 asset with no Linux variant in the block is skipped by platform.
		In: "```sh\ncurl -LO " + base + "tool_1.2.3_darwin_arm64.tar.gz\n" +
			"tar xzf tool_1.2.3_darwin_arm64.tar.gz\n```\n",
		Arch:       "arm64",
		WantModule: base + "tool_1.2.3_darwin_arm64.tar.gz",
		WantRecipe: []string{"curl -LO " + base + "tool_1.2.3_darwin_arm64.tar.gz",
			"tar xzf tool_1.2.3_darwin_arm64.tar.gz"},
		WantNote: "release asset tool_1.2.3_darwin_arm64.tar.gz is built for darwin/arm64 and the container " +
			"runs linux/arm64, and this block lists no linux/arm64 variant to run instead",
		WantReason: ReasonOtherPlatform, Want: true,
	}, { // Test 6: A block listing amd64 and arm64 builds runs the arm64 one in an arm64 container.
		In: "```sh\n# x86_64\ncurl -LO " + base + "tool_1.2.3_linux_amd64.tar.gz\n# arm64\ncurl -LO " + base +
			"tool_1.2.3_linux_arm64.tar.gz\ntar xzf tool_1.2.3_linux_amd64.tar.gz\n" +
			"sudo mv tool_1.2.3_linux_amd64/tool /usr/local/bin/\n```\n",
		Arch:       "arm64",
		WantModule: base + "tool_1.2.3_linux_arm64.tar.gz",
		WantRecipe: []string{"curl -LO " + base + "tool_1.2.3_linux_arm64.tar.gz",
			"tar xzf tool_1.2.3_linux_arm64.tar.gz", "mv tool_1.2.3_linux_arm64/tool /usr/local/bin/"},
		WantRun: true, Want: true,
	}, { // Test 7: The same block runs the amd64 build as written in an amd64 container.
		In: "```sh\n# x86_64\ncurl -LO " + base + "tool_1.2.3_linux_amd64.tar.gz\n# arm64\ncurl -LO " + base +
			"tool_1.2.3_linux_arm64.tar.gz\ntar xzf tool_1.2.3_linux_amd64.tar.gz\n" +
			"sudo mv tool_1.2.3_linux_amd64/tool /usr/local/bin/\n```\n",
		Arch:       "amd64",
		WantModule: base + "tool_1.2.3_linux_amd64.tar.gz",
		WantRecipe: []string{"curl -LO " + base + "tool_1.2.3_linux_amd64.tar.gz",
			"tar xzf tool_1.2.3_linux_amd64.tar.gz", "mv tool_1.2.3_linux_amd64/tool /usr/local/bin/"},
		WantRun: true, Want: true,
	}, { // Test 8: A URL holding a $VERSION the block never sets is skipped.
		In: "```sh\ncurl -LO https://github.com/acme/tool/releases/download/v$VERSION/tool_linux_arm64.tar.gz\n" +
			"tar xzf tool_linux_arm64.tar.gz\n```\n",
		Arch:       "arm64",
		WantModule: "https://github.com/acme/tool/releases/download/v$VERSION/tool_linux_arm64.tar.gz",
		WantRecipe: []string{
			"curl -LO https://github.com/acme/tool/releases/download/v$VERSION/tool_linux_arm64.tar.gz",
			"tar xzf tool_linux_arm64.tar.gz"},
		WantNote: "the release URL uses $VERSION, which this block never sets, " +
			"so kibble does not guess its value",
		WantReason: ReasonPlaceholder, Want: true,
	}, { // Test 9: A block that sets VERSION=1.2.3 first and then uses ${VERSION} is a route.
		In:         "```sh\nVERSION=1.2.3\ncurl -LO " + varURL + "\ntar xzf tool_${VERSION}_linux_arm64.tar.gz\n```\n",
		Arch:       "arm64",
		WantModule: varURL,
		WantRecipe: []string{"VERSION=1.2.3", "curl -LO " + varURL, "tar xzf tool_${VERSION}_linux_arm64.tar.gz"},
		WantRun:    true, Want: true,
	}, { // Test 10: A download with no extract after it is not a route.
		In: "```sh\nsudo wget " + base + "tool-linux-arm64 -O /usr/local/bin/tool\n" +
			"sudo chmod +x /usr/local/bin/tool\n```\n",
		Arch: "arm64",
	}, { // Test 11: A piped installer from a release stays a script install, not this route.
		In:   "```sh\ncurl -fsSL https://github.com/acme/tool/releases/latest/download/install.sh | sh\n```\n",
		Arch: "arm64",
	}, { // Test 12: With an origin remote, a same-named repository under another owner is not the checkout's.
		In: arm64, Origin: "someone/tool", Arch: "arm64",
	}, { // Test 13: With an origin remote that matches, the route is found.
		In: arm64, Origin: "Acme/Tool", Arch: "arm64",
		WantModule: base + "tool_1.2.3_linux_arm64.tar.gz",
		WantRecipe: []string{"curl -LO " + base + "tool_1.2.3_linux_arm64.tar.gz",
			"tar xzf tool_1.2.3_linux_arm64.tar.gz"},
		WantRun: true, Want: true,
	}, { // Test 14: gh release download without a repository is not a route.
		In:   "```sh\ngh release download v1.2.3 -p 'tool_linux_arm64.zip'\nunzip tool_linux_arm64.zip\n```\n",
		Arch: "arm64",
	}, { // Test 15: A fence indented under a mkdocs tab, as ntfy documents it, is a route.
		In: "=== \"arm64\"\n    ```bash\n    wget " + base + "tool_1.2.3_linux_arm64.tar.gz\n" +
			"    tar zxvf tool_1.2.3_linux_arm64.tar.gz\n    sudo cp -a tool_1.2.3_linux_arm64/tool /usr/bin/tool\n" +
			"    sudo tool serve\n    ```\n",
		Arch:       "arm64",
		WantModule: base + "tool_1.2.3_linux_arm64.tar.gz",
		WantRecipe: []string{"wget " + base + "tool_1.2.3_linux_arm64.tar.gz",
			"tar zxvf tool_1.2.3_linux_arm64.tar.gz", "cp -a tool_1.2.3_linux_arm64/tool /usr/bin/tool"},
		WantRun: true, Want: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			type view struct {
				Module string
				Recipe []string
				Note   string
				Reason Reason
				Run    bool
				Found  bool
			}
			want := view{test.WantModule, test.WantRecipe, test.WantNote, test.WantReason, test.WantRun, test.Want}
			var got view
			rc := releaseContext{Origin: test.Origin, Arch: test.Arch}
			for _, s := range extractorFor(repoNames{}, rc).Extract("tool", test.In) {
				if s.Kind == "release-binary" {
					got = view{s.Module, s.Block, s.skipNote, s.skipReason, s.Run, true}
					break
				}
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("release step mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestReleaseStepUnrunResult checks that a release step skipped by the
// extractor reports the extractor's reason, and a placeholder the generic one.
func TestReleaseStepUnrunResult(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In         InstallStep
		WantReason Reason
		WantDetail string
	}{{ // Test 0: A platform skip carries its own reason and detail.
		In: InstallStep{
			Kind: "release-binary", skipNote: "built for darwin", skipReason: ReasonOtherPlatform,
		},
		WantReason: ReasonOtherPlatform, WantDetail: "built for darwin",
	}, { // Test 1: A placeholder in the recipe reads as a placeholder.
		In:         InstallStep{Kind: "release-binary"},
		WantReason: ReasonPlaceholder, WantDetail: "docs use a placeholder the reader must fill in",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			res := unrunResult(test.In)
			got := []string{string(res.Status), string(res.Reason), res.Detail}
			want := []string{string(StatusSkipped), string(test.WantReason), test.WantDetail}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("result mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestGitHubRepo checks that an origin remote reduces to owner/name.
func TestGitHubRepo(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In       string
		WantRepo string
	}{{ // Test 0: An HTTPS remote with .git.
		In: "https://github.com/acme/tool.git", WantRepo: "acme/tool",
	}, { // Test 1: An HTTPS remote without .git.
		In: "https://github.com/acme/tool", WantRepo: "acme/tool",
	}, { // Test 2: Another host is not a GitHub repository.
		In: "https://gitlab.com/acme/tool.git", WantRepo: "",
	}, { // Test 3: An SSH remote after the rewrite every remote gets.
		In: httpRemote("git@github.com:acme/tool.git"), WantRepo: "acme/tool",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantRepo, githubRepo(test.In)); diff != "" {
				t.Errorf("repo mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestNewTap checks which repository a documented tap's formulas are read
// from. A tap added from its own URL lives there: ani-cli's formula is in
// pystardust/ani-cli, and looking in pystardust/homebrew-ani-cli called a
// working install missing.
func TestNewTap(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Name     string
		URL      string
		WantRepo string
	}{{ // Test 0: ani-cli's tap, added from its own repository's URL.
		Name: "pystardust/ani-cli", URL: "https://github.com/pystardust/ani-cli.git",
		WantRepo: "pystardust/ani-cli",
	}, { // Test 1: with no URL, Homebrew's default repository name.
		Name: "pystardust/ani-cli", WantRepo: "pystardust/homebrew-ani-cli",
	}, { // Test 2: a name that already carries the prefix is not doubled.
		Name: "acme/homebrew-tools", WantRepo: "acme/homebrew-tools",
	}, { // Test 3: a URL off GitHub cannot be checked, so the default stays.
		Name: "acme/tools", URL: "https://gitlab.com/acme/tools.git",
		WantRepo: "acme/homebrew-tools",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := newTap(test.Name, test.URL)
			if diff := cmp.Diff(test.WantRepo, got.Repo); diff != "" {
				t.Errorf("repo mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
