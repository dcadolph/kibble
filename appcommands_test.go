package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/kibble/internal/evidence"
	kplan "github.com/dcadolph/kibble/internal/plan"
)

// testFlaskPage is the shape of flask's own page on custom commands, literal
// blocks included.
const testFlaskPage = `Custom Commands
---------------

Add a command. ::

    from flask import Flask

    app = Flask(__name__)

    @app.cli.command("create-user")
    def create_user(name):
        ...

::

    $ flask create-user admin

A group. ::

    from flask.cli import AppGroup

    user_cli = AppGroup('user')

::

    $ flask user create demo

.. code-block:: python

    from flask import Blueprint

    bp = Blueprint('students', __name__)

    @bp.cli.command('create')
    def create(name):
        ...

.. code-block:: text

    $ flask students create alice

.. code-block:: python

    app.register_blueprint(bp, cli_group='other')

.. code-block:: text

    $ flask other create alice

.. code-block:: text

    $ flask create alice
`

// TestExcusedCommand checks when a rejected subcommand or flag is laid to
// something other than the document, and each guard that keeps the failure.
func TestExcusedCommand(t *testing.T) {
	t.Parallel()
	const (
		origin    = "git@github.com:infracost/infracost.git"
		script    = "curl -fsSL https://raw.githubusercontent.com/%s/master/scripts/install.sh | sh"
		loaded    = "Error: Could not import '%s'.\n\nUsage: flask [OPTIONS] COMMAND [ARGS]...\n\nError: No such command 'init-db'.\n"
		elsewhere = "kibble ran a build of this checkout, and the docs install the tool from infracost/cli: before"
		notLoaded = "flask could not load flaskr, the app this line names, so its commands were not there: before"
	)
	defined := func(name string) string {
		return fmt.Sprintf("the docs define %q in a code block kibble did not run: before", name)
	}
	noCommand := func(name string) string { return fmt.Sprintf("Error: No such command '%s'.\n", name) }
	python := func(code string) string { return "```python\n" + code + "\n```\n\n" }
	shell := func(cmd string) string { return "```sh\n" + cmd + "\n```\n\n" }
	infracost := func(repo string) string {
		return shell("brew install infracost") + shell(fmt.Sprintf(script, repo)) + shell("infracost setup")
	}
	setup := `Error: unknown command "setup" for "infracost"` + "\n"
	tests := []struct {
		// Doc is the page's name, a.md when empty, and Page its text.
		Doc, Page string
		// Cmd is the failing line, which the page must hold, and Output what
		// it printed.
		Cmd, Output string
		// Origin is the checkout's origin remote.
		Origin string
		// Earlier are lines of the same document that passed.
		Earlier []string
		// Built marks the tool as a build of the checkout.
		Built      bool
		WantReason Reason
		WantDetail string
	}{{ // Test 0: flask's decorator, in a literal block with no prompt.
		Doc: "cli.rst", Page: testFlaskPage, Cmd: "flask create-user admin", Output: noCommand("create-user"),
		WantReason: ReasonDependsOnUnrun, WantDetail: defined("create-user"),
	}, { // Test 1: a command group.
		Doc: "cli.rst", Page: testFlaskPage, Cmd: "flask user create demo", Output: noCommand("user"),
		WantReason: ReasonDependsOnUnrun, WantDetail: defined("user"),
	}, { // Test 2: a blueprint.
		Doc: "cli.rst", Page: testFlaskPage, Cmd: "flask students create alice", Output: noCommand("students"),
		WantReason: ReasonDependsOnUnrun, WantDetail: defined("students"),
	}, { // Test 3: a keyword argument, with the import in an earlier block.
		Doc: "cli.rst", Page: testFlaskPage, Cmd: "flask other create alice", Output: noCommand("other"),
		WantReason: ReasonDependsOnUnrun, WantDetail: defined("other"),
	}, { // Test 4: a blueprint's command merged into the app.
		Doc: "cli.rst", Page: testFlaskPage, Cmd: "flask create alice", Output: noCommand("create"),
		WantReason: ReasonDependsOnUnrun, WantDetail: defined("create"),
	}, { // Test 5: only prose names it.
		Page: python("import flask") + "Call `command(\"seed\")` first.\n\n" + shell("flask seed"),
		Cmd:  "flask seed", Output: noCommand("seed"),
	}, { // Test 6: only a TOML block names it.
		Page: python("import flask") + "```toml\nx = f(\"seed\")\n```\n\n" + shell("flask seed"),
		Cmd:  "flask seed", Output: noCommand("seed"),
	}, { // Test 7: only a later block defines it.
		Page: shell("flask seed") + python("import flask\n@app.cli.command(\"seed\")"),
		Cmd:  "flask seed", Output: noCommand("seed"),
	}, { // Test 8: the page never imports the tool.
		Page: python("import click\n@click.command(\"seed\")") + shell("flask seed"),
		Cmd:  "flask seed", Output: noCommand("seed"),
	}, { // Test 9: the name is only part of a longer string.
		Page: python("import flask\n@app.cli.command(\"seed-all\")") + shell("flask seed"),
		Cmd:  "flask seed", Output: noCommand("seed"),
	}, { // Test 10: a plain assignment and a comment pass nothing to a call.
		Page: python("import flask\nname = \"seed\"  # command(\"seed\")") + shell("flask seed"),
		Cmd:  "flask seed", Output: noCommand("seed"),
	}, { // Test 11: a flag the tool rejects still convicts.
		Page: python("import flask\n@app.cli.command(\"seed\")") + shell("flask seed --all"),
		Cmd:  "flask seed --all", Output: "Error: No such option: --all\n",
	}, { // Test 12: flask could not load the app the line names.
		Page: shell("flask --app flaskr init-db"), Cmd: "flask --app flaskr init-db",
		Output:     fmt.Sprintf(loaded, "flaskr"),
		WantReason: ReasonMissingFixture, WantDetail: notLoaded,
	}, { // Test 13: the app it could not load is not on the line.
		Page: shell("flask init-db"), Cmd: "flask init-db", Output: fmt.Sprintf(loaded, "hello"),
	}, { // Test 14: the document wrote the app.
		Page: shell("flask --app flaskr init-db"), Cmd: "flask --app flaskr init-db",
		Output: fmt.Sprintf(loaded, "flaskr"), Earlier: []string{"echo 'x' > flaskr/__init__.py"},
	}, { // Test 15: infracost's README installs another repository of the same owner.
		Page: infracost("infracost/cli"), Cmd: "infracost setup", Output: setup, Origin: origin, Built: true,
		WantReason: ReasonNoInstallRoute, WantDetail: elsewhere,
	}, { // Test 16: a flag counts the same way.
		Page: infracost("infracost/cli") + shell("infracost --new"), Cmd: "infracost --new",
		Output: "Error: unknown flag: --new\n", Origin: origin, Built: true,
		WantReason: ReasonNoInstallRoute, WantDetail: elsewhere,
	}, { // Test 17: the script is the checkout's own.
		Page: infracost("infracost/infracost"), Cmd: "infracost setup", Output: setup, Origin: origin, Built: true,
	}, { // Test 18: a script from an unrelated owner.
		Page: infracost("acme/helpers"), Cmd: "infracost setup", Output: setup, Origin: origin, Built: true,
	}, { // Test 19: kibble ran a documented install.
		Page: infracost("infracost/cli"), Cmd: "infracost setup", Output: setup, Origin: origin,
	}, { // Test 20: the checkout has no origin.
		Page: infracost("infracost/cli"), Cmd: "infracost setup", Output: setup, Built: true,
	}, { // Test 21: cloning another repository of the owner installs nothing.
		Page: shell("git clone https://github.com/infracost/examples") + shell("infracost setup"),
		Cmd:  "infracost setup", Output: setup, Origin: origin, Built: true,
	}, { // Test 22: a helper of the same owner does not provide the tool.
		Page: infracost("infracost/infracost-lsp"), Cmd: "infracost setup", Output: setup, Origin: origin,
		Built: true,
	}, { // Test 23: an owner named for the tool keeps its command line under the tool's name too.
		Page: infracost("infracost/infracost-cli"), Cmd: "infracost setup", Output: setup, Origin: origin,
		Built: true, WantReason: ReasonNoInstallRoute,
		WantDetail: strings.Replace(elsewhere, "infracost/cli", "infracost/infracost-cli", 1),
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if test.Origin != "" {
				dir = newOriginCheckout(t, test.Origin)
			}
			if test.Doc == "" {
				test.Doc = "a.md"
			}
			if err := os.WriteFile(filepath.Join(dir, test.Doc), []byte(test.Page), 0o600); err != nil {
				t.Fatal(err)
			}
			at := strings.Index(test.Page, test.Cmd)
			if at < 0 {
				t.Fatalf("page does not hold %q", test.Cmd)
			}
			bin, _, _ := strings.Cut(test.Cmd, " ")
			sig, sigLine, ok := evidence.Find(test.Output, test.Cmd, evidence.Context{Tools: []string{bin}, Code: 2})
			if !ok {
				t.Fatalf("no signature in %q", test.Output)
			}
			step := kplan.PlanStep{ID: "b1", Doc: test.Doc}
			result := exampleStep{ID: "b1", Doc: test.Doc}
			for _, cmd := range test.Earlier {
				step.Lines = append(step.Lines, kplan.PlanLine{Cmd: cmd})
				result.Lines = append(result.Lines, lineResult{Cmd: cmd, Status: StatusVerified, cwd: sessionRepoDir})
			}
			step.Lines = append(step.Lines, kplan.PlanLine{Cmd: test.Cmd})
			result.Lines = append(result.Lines, lineResult{Cmd: test.Cmd, Status: StatusFail, Code: 2,
				Line: 1 + strings.Count(test.Page[:at], "\n"), Detail: "before", output: test.Output,
				sig: sig, sigLine: sigLine, cwd: sessionRepoDir})
			run := &exampleRun{Steps: []exampleStep{result}}
			resolveDependentFailures(run, &kplan.Plan{
				Repo: bin, Binaries: []string{bin}, Steps: []kplan.PlanStep{step}, Dir: dir,
				Installs: []kplan.PlanInstall{{Binary: bin, FromCheckout: test.Built}},
			})
			got := run.Steps[0].Lines[len(run.Steps[0].Lines)-1]
			want := []string{string(StatusFail), "", "before"}
			if test.WantReason != "" {
				want = []string{string(StatusBlocked), string(test.WantReason), test.WantDetail}
			}
			if diff := cmp.Diff(want, []string{string(got.Status), string(got.Reason), got.Detail}); diff != "" {
				t.Errorf("result mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
