package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	kplan "github.com/dcadolph/kibble/internal/plan"
)

// TestClassifyEmptyRepository checks that git failing on the repository kibble
// made, which has no commits and no remotes, never convicts the document.
func TestClassifyEmptyRepository(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Cmd        string
		Output     string
		Code       int
		WantStatus Status
		WantReason Reason
		WantDetail string
	}{{ // Test 0: ls-tree on an unborn HEAD.
		Cmd:        "tool git ls-tree -r --name-only HEAD",
		Output:     "fatal: Not a valid object name HEAD\n",
		Code:       128,
		WantStatus: StatusBlocked, WantReason: ReasonMissingFixture, WantDetail: "needs git history",
	}, { // Test 1: archive words the same thing with a colon.
		Cmd:        "tool git archive HEAD",
		Output:     "fatal: not a valid object name: HEAD\n",
		Code:       128,
		WantStatus: StatusBlocked, WantReason: ReasonMissingFixture, WantDetail: "needs git history",
	}, { // Test 2: tag on an unborn HEAD.
		Cmd:        "tool git tag v1.0.0",
		Output:     "fatal: Failed to resolve 'HEAD' as a valid ref.\n",
		Code:       128,
		WantStatus: StatusBlocked, WantReason: ReasonMissingFixture, WantDetail: "needs git history",
	}, { // Test 3: revert on an unborn HEAD.
		Cmd:        "tool git revert HEAD",
		Output:     "fatal: bad revision 'HEAD'\n",
		Code:       128,
		WantStatus: StatusBlocked, WantReason: ReasonMissingFixture, WantDetail: "needs git history",
	}, { // Test 4: blame on an unborn HEAD.
		Cmd:        "tool git blame f",
		Output:     "fatal: no such ref: HEAD\n",
		Code:       128,
		WantStatus: StatusBlocked, WantReason: ReasonMissingFixture, WantDetail: "needs git history",
	}, { // Test 5: a branch cut from an unborn HEAD.
		Cmd:        "tool git checkout -b y HEAD",
		Output:     "fatal: 'HEAD' is not a commit and a branch 'y' cannot be created from it\n",
		Code:       128,
		WantStatus: StatusBlocked, WantReason: ReasonMissingFixture, WantDetail: "needs git history",
	}, { // Test 6: rebase onto a branch the repository lacks settles nothing.
		Cmd:        "tool git rebase main",
		Output:     "fatal: invalid upstream 'main'\n",
		Code:       128,
		WantStatus: StatusBlocked, WantReason: ReasonMissingFixture, WantDetail: "names a git ref",
	}, { // Test 7: cherry-pick of a commit the repository lacks settles nothing.
		Cmd:        "tool git cherry-pick abc",
		Output:     "fatal: bad revision 'abc'\n",
		Code:       128,
		WantStatus: StatusBlocked, WantReason: ReasonMissingFixture, WantDetail: "names a git ref",
	}, { // Test 8: branch from a branch with no commits names that branch.
		Cmd:        "tool git branch x",
		Output:     "fatal: not a valid object name: 'master'\n",
		Code:       128,
		WantStatus: StatusBlocked, WantReason: ReasonMissingFixture, WantDetail: "names a git ref",
	}, { // Test 9: push with no remote says what is missing, not git's usage hint.
		Cmd: "tool git push",
		Output: "fatal: No configured push destination.\n" +
			"Either specify the URL from the command-line or configure a remote repository using\n\n" +
			"    git remote add <name> <url>\n\nand then push using the remote name\n\n    git push <name>\n",
		Code:       128,
		WantStatus: StatusBlocked, WantReason: ReasonMissingFixture,
		WantDetail: "pushes to a remote, and the session's repository is one kibble made with none",
	}, { // Test 10: a flag where a revision belongs is the document's word, not a missing ref.
		Cmd:        "tool git log --bogus",
		Output:     "fatal: bad revision '--bogus'\n",
		Code:       128,
		WantStatus: StatusFail, WantDetail: "a flag the tool does not define",
	}, { // Test 11: a flag git does not define still convicts beside an empty repository.
		Cmd:        "tool git push --bogus",
		Output:     "error: unknown option `bogus'\nusage: git push [<options>] [<repository> [<refspec>...]]\n",
		Code:       129,
		WantStatus: StatusFail, WantDetail: "a flag the tool does not define",
	}, { // Test 12: an unknown flag that falls through to another program still convicts.
		Cmd: "tool env --show-all",
		Output: "/usr/bin/env: unrecognized option '--show-all'\n" +
			"Try '/usr/bin/env --help' for more information.\n",
		Code:       125,
		WantStatus: StatusFail, WantDetail: "the docs pass a flag the tool does not define",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			lr := classifyLineResult(lineResult{Cmd: test.Cmd}, kplan.PlanLine{},
				lineOutcome{code: test.Code, output: test.Output}, false, nil, 0)
			if lr.Status != test.WantStatus || lr.Reason != test.WantReason ||
				!strings.Contains(lr.Detail, test.WantDetail) {
				t.Errorf("got %s %s %q, want %s %s %q", lr.Status, lr.Reason, lr.Detail,
					test.WantStatus, test.WantReason, test.WantDetail)
			}
		})
	}
}

// TestClassifyGitFatal checks that git's own exit 128 is read by its words, and
// that a ref or a repository the line writes convicts when git says it is not
// there.
func TestClassifyGitFatal(t *testing.T) {
	t.Parallel()
	const (
		clone  = "tool clone https://github.com/acme/gone"
		gone   = "fatal: repository 'https://github.com/acme/gone/' not found\n"
		branch = "fatal: Remote branch v9 not found in upstream origin\n"
		rebase = "fatal: invalid upstream 'v9'\n"
	)
	tests := []struct {
		Cmd        string
		Line       kplan.PlanLine
		Outcome    lineOutcome
		WantStatus Status
		WantReason Reason
		WantDetail string
	}{{ // Test 0: a fatal message no signature covers settles nothing.
		Cmd: "tool git stash", Outcome: lineOutcome{code: 128, output: "fatal: this operation must be run in a work tree\n"},
		WantStatus: StatusBlocked, WantReason: ReasonNoEvidence, WantDetail: "exited 128: fatal: this operation",
	}, { // Test 1: a silent 128 keeps the exit as the verdict.
		Cmd: "tool git push", Outcome: lineOutcome{code: 128},
		WantStatus: StatusFail, WantDetail: "a code no document calls expected",
	}, { // Test 2: a compiler's fatal error is not git.
		Cmd: "tool build", Outcome: lineOutcome{code: 128, output: "x.c:9:1: fatal error: too many errors emitted\n"},
		WantStatus: StatusFail, WantDetail: "a code no document calls expected",
	}, { // Test 3: a death by signal after git spoke is still a death.
		Cmd: "tool sync", Outcome: lineOutcome{code: 137, output: "fatal: the remote end hung up unexpectedly\n"},
		WantStatus: StatusFail, WantDetail: "a code no document calls expected",
	}, { // Test 4: a flag git log does not have.
		Cmd: "tool git log --bogus", Outcome: lineOutcome{code: 128, output: "fatal: unrecognized argument: --bogus\n"},
		WantStatus: StatusFail, WantDetail: "a flag the tool does not define",
	}, { // Test 5: a branch the line writes and the host lacks.
		Cmd: "tool clone -b v9 https://github.com/acme/x", Outcome: lineOutcome{code: 128, output: branch},
		WantStatus: StatusFail, WantDetail: "a branch or ref the repository does not have",
	}, { // Test 6: a repository the host does not have.
		Cmd: clone, Outcome: lineOutcome{code: 128, output: gone},
		WantStatus: StatusFail, WantDetail: "a repository the host says does not exist",
	}, { // Test 7: the document says access is limited.
		Cmd: clone, Line: kplan.PlanLine{Restricted: true}, Outcome: lineOutcome{code: 128, output: gone},
		WantStatus: StatusBlocked, WantReason: ReasonNeedsCredentials, WantDetail: "restricted access",
	}, { // Test 8: someone checking their own private repository.
		Cmd: clone, Outcome: lineOutcome{code: 128, output: gone, origin: "Acme/gone"},
		WantStatus: StatusBlocked, WantReason: ReasonNeedsCredentials, WantDetail: "the repository being checked",
	}, { // Test 9: a ref missing from a clone with its whole history.
		Cmd: "tool git rebase v9", Outcome: lineOutcome{code: 128, output: rebase, fullHistory: true},
		WantStatus: StatusFail, WantDetail: "a branch or ref the repository does not have",
	}, { // Test 10: the same ref missing from a repository kibble made.
		Cmd: "tool git rebase v9", Outcome: lineOutcome{code: 128, output: rebase},
		WantStatus: StatusBlocked, WantReason: ReasonMissingFixture, WantDetail: "names a git ref",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			lr := classifyLineResult(lineResult{Cmd: test.Cmd}, test.Line, test.Outcome, false, nil, 0)
			if lr.Status != test.WantStatus || lr.Reason != test.WantReason ||
				!strings.Contains(lr.Detail, test.WantDetail) {
				t.Errorf("got %s %s %q, want %s %s %q", lr.Status, lr.Reason, lr.Detail,
					test.WantStatus, test.WantReason, test.WantDetail)
			}
		})
	}
}

// TestHistoryProbe runs the generated history probe in bash against real
// repositories, so what counts as a clone with its whole history is git's
// answer rather than ours.
func TestHistoryProbe(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"bash", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed", tool)
		}
	}
	const commit = "git -c user.name=t -c user.email=t@localhost -c core.hooksPath=/dev/null " +
		"commit -q --allow-empty -m x"
	const source = "git init -q src && (cd src && " + commit + " && " + commit + ") && "
	tests := []struct {
		Setup    string
		Code     int
		WantFull bool
	}{{ // Test 0: a whole clone.
		Setup: source + "git clone -q file://$PWD/src c && cd c", Code: 128, WantFull: true,
	}, { // Test 1: a shallow clone.
		Setup: source + "git clone -q --depth 1 file://$PWD/src c && cd c", Code: 128,
	}, { // Test 2: a clone of a repository with no commits.
		Setup: "git init -q src && git clone -q file://$PWD/src c 2>/dev/null && cd c", Code: 128,
	}, { // Test 3: a repository the document made has no origin.
		Setup: source + "cd src", Code: 128,
	}, { // Test 4: no repository at all.
		Setup: "true", Code: 128,
	}, { // Test 5: any other exit is not asked about.
		Setup: source + "git clone -q file://$PWD/src c && cd c", Code: 1,
	}, { // Test 6: a clone of the repository kibble restored lacks what that one lacks.
		Setup: source + "git clone -q file://$PWD/src c && cd c && git remote set-url origin " + sessionRepoDir,
		Code:  128,
	}}
	var probe strings.Builder
	writeHistoryProbe(&probe, "b1", 0)
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			script := fmt.Sprintf("__pipecode() { echo %d; }\n%s\n%s", test.Code, test.Setup, probe.String())
			cmd := exec.Command("bash", "-c", script)
			cmd.Dir = t.TempDir()
			cmd.Env = append(os.Environ(), "GIT_CEILING_DIRECTORIES="+filepath.Dir(cmd.Dir))
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("probe: %v: %s", err, out)
			}
			if got := strings.Contains(string(out), "KIBBLE-HISTORY b1:0 FULL"); got != test.WantFull {
				t.Errorf("full = %v, want %v: %s", got, test.WantFull, out)
			}
		})
	}
}

// TestFullHistoryOutcome checks that the history marker reaches the verdict,
// that an earlier line that did not pass takes its proof away, and that only a
// document that changed directory is probed.
func TestFullHistoryOutcome(t *testing.T) {
	t.Parallel()
	plan := &kplan.Plan{Steps: []kplan.PlanStep{{ID: "b1", Doc: "README.md", Lines: []kplan.PlanLine{
		{Cmd: "tool fetch"}, {Cmd: "cd x"}, {Cmd: "tool git rebase v9"},
	}}}}
	script, _ := sessionScript(plan, 240, 90)
	for i, want := range []bool{false, true, true} {
		if got := strings.Contains(script, fmt.Sprintf("KIBBLE-HISTORY b1:%d", i)); got != want {
			t.Errorf("line %d probed = %v, want %v", i, got, want)
		}
	}
	for first, want := range map[int]Status{0: StatusFail, 1: StatusBlocked} {
		out := fmt.Sprintf("KIBBLE-STEP b1 START\nKIBBLE-LINE b1:0 CODE=%d CWD=/work/repo\n"+
			"KIBBLE-LINE b1:1 CODE=0 CWD=/work/repo\nfatal: invalid upstream 'v9'\n"+
			"KIBBLE-LINE b1:2 CODE=128 CWD=/work/repo/x\nKIBBLE-HISTORY b1:2 FULL\nKIBBLE-DONE\n", first)
		res := classifyExample(InstallStep{}, plan, out, nil, 0, lineTimeout, sessionEnd{})
		if got := res.example.Steps[0].Lines[2]; got.Status != want {
			t.Errorf("first line exit %d: got %s %q, want %s", first, got.Status, got.Detail, want)
		}
	}
}
