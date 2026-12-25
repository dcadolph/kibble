package main

import (
	"fmt"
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
		WantStatus: StatusFail, WantDetail: "exited 128",
	}, { // Test 11: a flag git does not define still convicts beside an empty repository.
		Cmd:        "tool git push --bogus",
		Output:     "error: unknown option `bogus'\nusage: git push [<options>] [<repository> [<refspec>...]]\n",
		Code:       129,
		WantStatus: StatusFail, WantDetail: "exited 129",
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
