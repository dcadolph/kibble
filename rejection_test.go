package main

import (
	"fmt"
	"testing"

	kplan "github.com/dcadolph/kibble/internal/plan"
)

// helpTail opens a help screen whose last flag a row describes.
const helpTail = "\nUsage:\n  tool sync [flags]\n\nFlags:\n      --watch   "

// TestRejectionBeatsExcuses checks that a parser refusing the document's own words convicts
// whatever else the output resembles, and that a refusal which proves less keeps its excuse.
func TestRejectionBeatsExcuses(t *testing.T) {
	t.Parallel()
	e := "Error: unknown flag: --bogus\n"
	rows := []struct {
		Name, Cmd, Out string
		Code           int
		Line           kplan.PlanLine
		O              func(*lineOutcome)
		Want           Status
	}{
		// The reviewer's table.
		{"plain", "tool sync --bogus", e, 1, kplan.PlanLine{}, nil, StatusFail},
		{"help names a terminal", "tool sync --bogus", e + helpTail + "requires an interactive terminal\n", 1, kplan.PlanLine{}, nil, StatusFail},
		{"help names no results", "tool sync --bogus", e + helpTail + "exit 1 when there are no results\n", 1, kplan.PlanLine{}, nil, StatusFail},
		{"help names login", "tool sync --bogus", e + helpTail + "login or API key\n", 1, kplan.PlanLine{}, nil, StatusFail},
		{"help names not installed", "tool sync --bogus", e + helpTail + "if git is not installed\n", 1, kplan.PlanLine{}, nil, StatusFail},
		// Parsers in the wild.
		{"go flag", "tool --bogus=3", "flag provided but not defined: -bogus\nUsage of tool:\n  -token string\n    \tAPI key\n", 2, kplan.PlanLine{}, nil, StatusFail},
		{"clap", "tool --bogus", "error: unexpected argument '--bogus' found\n\n  tip: to login use 'tool login'\n\nUsage: tool [OPTIONS]\n\nFor more information, try '--help'.\n", 2, kplan.PlanLine{}, nil, StatusFail},
		{"argparse", "tool --bogus x", "usage: tool [-h] [--api-key KEY]\ntool: error: unrecognized arguments: --bogus x\n", 2, kplan.PlanLine{}, nil, StatusFail},
		{"click", "tool --bogus", "Usage: tool [OPTIONS]\nTry 'tool --help' for help.\n\nError: No such option: --bogus\n", 2, kplan.PlanLine{}, nil, StatusFail},
		{"cobra shorthand", "tool -bx", "Error: unknown shorthand flag: 'b' in -bx\n", 1, kplan.PlanLine{}, nil, StatusFail},
		{"tach", "tool install --pre-commit", "usage: tool install [-h] {pre-commit}\ntool install: error: the following arguments are required: target\n", 2, kplan.PlanLine{},
			func(o *lineOutcome) { o.cwd, o.ownProject = sessionRepoDir, true }, StatusFail},
		// Check mode.
		{"check mode", "tool check --bogus", e, 2, kplan.PlanLine{NonzeroOK: true}, nil, StatusFail},
		{"check finding", "tool check .", "a.md:3: broken link\n", 1, kplan.PlanLine{NonzeroOK: true}, nil, StatusVerified},
		{"checked file holds the words", "tool check .", "ci.yml:3: unknown flag: --frozen\n", 1, kplan.PlanLine{NonzeroOK: true}, nil, StatusVerified},
		{"owner allows it", "tool check --bogus", e, 2, kplan.PlanLine{NonzeroOK: true, NonzeroShown: true}, nil, StatusVerified},
		{"document shows it", "tool --bogus", e, 1, kplan.PlanLine{Shown: []string{"Error: unknown flag: --bogus"}}, nil, StatusVerified},
		{"document shows other output", "tool --bogus", "Loading project files\n" + e, 1, kplan.PlanLine{Shown: []string{"Loading project files"}}, nil, StatusFail},
		// Discarded exits.
		{"or true", "tool --bogus || true", e, 0, kplan.PlanLine{}, nil, StatusFail},
		{"or true, other trouble", "tool rm x || true", "Error: no such thing: x\n", 0, kplan.PlanLine{}, nil, StatusVerified},
		{"exit 0 echoing the words", "tool explain --bogus", "unknown flag: --bogus means a typo\n", 0, kplan.PlanLine{}, nil, StatusVerified},
		// Crashes.
		{"shown output then panic", "tool run", "Loading project files\npanic: runtime error\n", 2, kplan.PlanLine{Shown: []string{"Loading project files"}}, nil, StatusFail},
		{"document shows the traceback", "tool run", "Traceback (most recent call last):\nZeroDivisionError: division by zero\n", 1, kplan.PlanLine{Shown: []string{"Traceback (most recent call last):", "ZeroDivisionError: division by zero"}}, nil, StatusVerified},
		{"missing pipe consumer", "tool list --bogus | jq .", e + "bash: line 9: jq: command not found\n", 127, kplan.PlanLine{}, nil, StatusFail},
		{"unknown subcommand", "tool synk", "Error: unknown command \"synk\" for \"tool\"\nRun 'tool --help' for usage.\nlogin first\n", 1, kplan.PlanLine{}, nil, StatusFail},
		// Near misses that must not convict early.
		{"nested tool, word not on the line", "make lint", "unknown flag: --fast\nplease install golangci-lint\n", 2, kplan.PlanLine{}, nil, StatusBlocked},
		{"empty variable", "tool get $ID", "Error: requires at least 1 arg(s), only received 0\nnot logged in\n", 1, kplan.PlanLine{}, nil, StatusBlocked},
		{"count from another program", "make deploy", "Error: requires at least 1 arg(s), only received 0\nconnection refused\n", 2, kplan.PlanLine{}, nil, StatusBlocked},
		{"alias missing in entered directory", "tool deploy", "error: no such command: `deploy`\n", 1, kplan.PlanLine{},
			func(o *lineOutcome) { o.inherited, o.cwd = true, "/work/repo/x" }, StatusBlocked},
		{"only the tool's own name is on the line", "tool run", "Error: unknown command \"hook\" for \"tool\"\nnot logged in\n", 1, kplan.PlanLine{}, nil, StatusBlocked},
		{"another program's plugin", "docker compose up -d", "unknown shorthand flag: 'd' in -d\nCannot connect to the Docker daemon, connection refused\n", 125, kplan.PlanLine{}, nil, StatusBlocked},
		{"help alone names a login", "make sync", "Error: exit 3\n" + helpTail + "login or API key\n", 1, kplan.PlanLine{}, nil, StatusBlocked},
		// The word the parser names.
		{"shorthand in a cluster", "tool -abx", "Error: unknown shorthand flag: 'b' in -bx\nnot logged in\n", 1, kplan.PlanLine{}, nil, StatusFail},
		{"shorthand not on the line", "tool run -v", "Error: unknown shorthand flag: 'q' in -q\nnot logged in\n", 1, kplan.PlanLine{}, nil, StatusBlocked},
		{"yargs drops the dashes", "tool --bogus", "Unknown argument: bogus\nnot logged in\n", 1, kplan.PlanLine{}, nil, StatusFail},
		{"suggestion is not the refused flag", "tool --token x", "error: unexpected argument '--tokn' found, a similar argument exists: '--token'\nnot logged in\n", 2, kplan.PlanLine{}, nil, StatusBlocked},
		{"value joined to its flag", "tool -n=abc", "invalid value \"abc\" for flag -n: parse error\nnot logged in\n", 2, kplan.PlanLine{}, nil, StatusFail},
		{"value from a variable", "tool -n $COUNT", "invalid value \"\" for flag -n: parse error\nnot logged in\n", 2, kplan.PlanLine{}, nil, StatusBlocked},
		{"count from a pattern", "tool get *.log", "Error: accepts 1 arg(s), received 3\nnot logged in\n", 1, kplan.PlanLine{}, nil, StatusBlocked},
		{"behind sudo", "sudo tool --bogus", e + "not logged in\n", 1, kplan.PlanLine{}, nil, StatusFail},
		// Exit codes.
		{"exit 255", "tool --bogus", e + "not logged in\n", 255, kplan.PlanLine{}, nil, StatusFail},
		{"kibble's timeout", "tool --bogus", e, 124, kplan.PlanLine{}, nil, StatusTimeout},
		{"crash after the refusal", "tool --bogus", e + "panic: runtime error\n", 2, kplan.PlanLine{Shown: []string{"Error: unknown flag: --bogus"}}, nil, StatusFail},
		{"followed by another command", "tool --bogus; echo done", e + "done\n", 0, kplan.PlanLine{}, nil, StatusFail},
		{"echo after or", "tool --bogus || echo skipped", e + "skipped\n", 0, kplan.PlanLine{}, nil, StatusFail},
		{"document handles the refusal", "tool --bogus || tool --old", e, 0, kplan.PlanLine{}, nil, StatusVerified},
		{"handled, then discarded", "tool --bogus || tool --old || true", e, 0, kplan.PlanLine{}, nil, StatusVerified},
		{"last command's exit stands", "echo start; tool explain --bogus", "unknown flag: --bogus means a typo\n", 0, kplan.PlanLine{}, nil, StatusVerified},
		{"real login refusal", "tool sync", "Error: not logged in\n", 1, kplan.PlanLine{}, nil, StatusBlocked},
	}
	for _, r := range rows {
		t.Run(r.Name, func(t *testing.T) {
			t.Parallel()
			o := lineOutcome{code: r.Code, output: r.Out, tools: []string{"tool"}}
			if r.O != nil {
				r.O(&o)
			}
			got := classifyLineResult(lineResult{Cmd: r.Cmd}, r.Line, o, r.Code == 124, nil, 0)
			if got.Status != r.Want {
				t.Errorf("got %s %s (%s), want %s", got.Status, got.Reason, got.Detail, r.Want)
			}
		})
	}
}

// TestProvenRejectionInResolver checks which earlier lines excuse a subcommand or a flag the
// tool refused.
func TestProvenRejectionInResolver(t *testing.T) {
	t.Parallel()
	line := func(cmd, out string) lineResult {
		return classifyLineResult(lineResult{Cmd: cmd}, kplan.PlanLine{},
			lineOutcome{code: 1, output: out, tools: []string{"tool"}}, false, nil, 0)
	}
	rows := []struct {
		Name  string
		Prior []lineResult
		Line  lineResult
		Want  Status
	}{
		{"cobra hint", nil, line("tool sync --bogus", "Error: unknown flag: --bogus\nRun 'tool sync --help' for usage.\n"), StatusFail},
		{"shared operand", []lineResult{{Cmd: "tool load data.csv", Status: StatusSkipped}}, line("tool sync --bogus data.csv", "Error: unknown flag: --bogus\n"), StatusFail},
		{"gap in the family", []lineResult{{Cmd: "tool sync x", Status: StatusGap}}, line("tool sync --bogus", "Error: unknown flag: --bogus\n"), StatusFail},
		{"plugin never installed", []lineResult{{Cmd: "tool plugin install deploy", Status: StatusSkipped}}, line("tool deploy", "Error: unknown command \"deploy\" for \"tool\"\n"), StatusBlocked},
		{"plugin package never installed", []lineResult{{Cmd: "pipx install tool-deploy", Status: StatusSkipped}}, line("tool deploy", "Error: unknown command \"deploy\" for \"tool\"\n"), StatusBlocked},
		{"plugin install failed", []lineResult{{Cmd: "tool plugin install deploy", Status: StatusFail}}, line("tool deploy", "Error: unknown command \"deploy\" for \"tool\"\n"), StatusBlocked},
		{"same subcommand skipped earlier", []lineResult{{Cmd: "tool deploy prod", Status: StatusSkipped}}, line("tool deploy", "Error: unknown command \"deploy\" for \"tool\"\n"), StatusFail},
		{"plugin line passed", []lineResult{{Cmd: "tool plugin install deploy", Status: StatusVerified}}, line("tool deploy", "Error: unknown command \"deploy\" for \"tool\"\n"), StatusFail},
	}
	for _, r := range rows {
		t.Run(r.Name, func(t *testing.T) {
			t.Parallel()
			run := &exampleRun{Steps: []exampleStep{{ID: "b1", Doc: "README.md", Lines: append(r.Prior, r.Line)}}}
			resolveDependentFailures(run, &kplan.Plan{Binaries: []string{"tool"}})
			got := run.Steps[0].Lines[len(r.Prior)]
			if got.Status != r.Want {
				t.Errorf("got %s %s (%s), want %s", got.Status, got.Reason, got.Detail, r.Want)
			}
		})
	}
}

// TestRejectionBeforeMissingFile checks that a refusal settles a line whose file was absent when
// it started, and that the absent file still settles a line with no refusal.
func TestRejectionBeforeMissingFile(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Output     string
		WantStatus Status
	}{{ // Test 0: The parser never got as far as the file.
		Output: "Error: unknown flag: --bogus", WantStatus: StatusFail,
	}, { // Test 1: The file is what stopped the line.
		Output: "Error: open in.json: no such file or directory", WantStatus: StatusGap,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			plan := &kplan.Plan{Binaries: []string{"tool"}, Roots: []string{"in.json"},
				Steps: []kplan.PlanStep{{ID: "b1", Doc: "README.md",
					Lines: []kplan.PlanLine{{Cmd: "tool --bogus in.json", Need: "in.json"}}}}}
			outcomes := map[string]lineOutcome{
				"b1:0": {code: 1, output: test.Output, missing: true, cwd: sessionRepoDir}}
			run, _, _ := buildOutcomes(plan, outcomes, nil, true, false, nil, 0)
			if got := run.Steps[0].Lines[0]; got.Status != test.WantStatus {
				t.Errorf("got %s (%s), want %s", got.Status, got.Detail, test.WantStatus)
			}
		})
	}
}
