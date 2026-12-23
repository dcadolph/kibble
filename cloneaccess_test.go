package main

import (
	"fmt"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

// testRefusal is git's answer for a repository GitHub wants a sign-in for.
const testRefusal = "fatal: could not read Username for 'https://github.com': No such device or address"

// newOriginCheckout returns a git checkout whose origin remote is url.
func newOriginCheckout(t *testing.T, url string) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"remote", "add", "origin", url}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	return dir
}

// TestRefusedClone checks that a clone GitHub refuses without a sign-in is
// blocked only when the document or the checkout gives the reason, and that a
// dead link still fails.
func TestRefusedClone(t *testing.T) {
	t.Parallel()
	const (
		clone   = "```bash\ngit clone https://github.com/acme/tool\n```\n"
		refused = "Cloning into 'tool'...\n" + testRefusal
		says    = "the docs say this repository has restricted access, and GitHub asked for a sign-in: " + testRefusal
		dead    = "GitHub asks for a sign-in, so the repository is private or gone, " +
			"and the docs do not say access is needed"
	)
	tests := []struct {
		Markdown   string
		Origin     string
		Output     string
		WantStatus Status
		WantReason Reason
		WantDetail string
	}{{ // Test 0: gh-dash's page gives the insiders their own clone line.
		Markdown: "# Setup\n\n- If you are in the insiders program:\n\n  ```bash\n    # Git\n" +
			"    git clone https://github.com/dlvhdr-insiders/gh-enhance\n\n    # or with the GitHub CLI\n" +
			"    gh repo clone dlvhdr-insiders/gh-enhance\n  ```\n",
		Output:     "Cloning into 'gh-enhance'...\n" + testRefusal,
		WantStatus: StatusBlocked, WantReason: ReasonNeedsCredentials, WantDetail: says,
	}, { // Test 1: a clone the page says nothing about is a dead link.
		Markdown: "# Setup\n\nClone the repository:\n\n" + clone, Output: refused,
		WantStatus: StatusFail, WantDetail: dead,
	}, { // Test 2: a sponsor badge and a sponsors section elsewhere do not count.
		Markdown: "# Tool\n\n[![Sponsors](b.svg)](https://x)\n\n## Setup\n\nClone it:\n\n" + clone +
			"\n## Sponsors\n\nThanks to our sponsors.\n",
		Output: refused, WantStatus: StatusFail, WantDetail: dead,
	}, { // Test 3: a tight list item introduces the block under it.
		Markdown: "# Setup\n\n1. Request access, then:\n   " + strings.ReplaceAll(clone, "\n", "\n   ") + "\n",
		Output:   refused, WantStatus: StatusBlocked, WantReason: ReasonNeedsCredentials, WantDetail: says,
	}, { // Test 4: the nearest heading introduces it.
		Markdown: "# Early Access\n\nClone it:\n\n" + clone, Output: refused,
		WantStatus: StatusBlocked, WantReason: ReasonNeedsCredentials, WantDetail: says,
	}, { // Test 5: a comment inside the block, above the clone.
		Markdown: "# Setup\n\n```bash\n# for enterprise customers\ngit clone https://github.com/acme/tool\n```\n",
		Output:   refused, WantStatus: StatusBlocked, WantReason: ReasonNeedsCredentials, WantDetail: says,
	}, { // Test 6: a comment that introduces another line of the block does not.
		Markdown: "# Setup\n\n```bash\n# if you are in the insiders program\ngh auth login\n# everyone\n" +
			"git clone https://github.com/acme/tool\n```\n",
		Output: refused, WantStatus: StatusFail, WantDetail: dead,
	}, { // Test 7: a paragraph above an earlier block does not reach past it.
		Markdown: "# Setup\n\nSponsors run:\n\n```bash\necho hi\n```\n\n" + clone, Output: refused,
		WantStatus: StatusFail, WantDetail: dead,
	}, { // Test 8: only whole words count.
		Markdown: "# Setup\n\nThis is sponsored work:\n\n" + clone, Output: refused,
		WantStatus: StatusFail, WantDetail: dead,
	}, { // Test 9: someone checking their own private repository.
		Markdown: "# Setup\n\nClone it:\n\n" + clone, Origin: "git@github.com:Acme/tool.git", Output: refused,
		WantStatus: StatusBlocked, WantReason: ReasonNeedsCredentials,
		WantDetail: "this is the repository being checked, and GitHub asked for a sign-in, " +
			"so it is likely private: " + testRefusal,
	}, { // Test 10: another owner's repository of the same name is not the checkout.
		Markdown: "# Setup\n\nClone it:\n\n" + clone, Origin: "https://github.com/other/tool", Output: refused,
		WantStatus: StatusFail, WantDetail: dead,
	}, { // Test 11: a submodule's refusal says nothing of the clone the page introduces.
		Markdown:   "# Setup\n\nFor sponsors:\n\n" + clone,
		Output:     refused + "\nfatal: clone of 'https://github.com/acme/part' into submodule path 'part' failed",
		WantStatus: StatusFail,
		WantDetail: "the install exited 128, a code no document calls expected: " + testRefusal,
	}, { // Test 12: a restricted clone that fails some other way keeps its verdict.
		Markdown: "# Setup\n\nFor sponsors:\n\n" + clone, Output: "fatal: Remote branch v9 not found in upstream origin",
		WantStatus: StatusFail,
		WantDetail: "the install exited 128, a code no document calls expected: " +
			"fatal: Remote branch v9 not found in upstream origin",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var step InstallStep
			for _, s := range ExtractorWith(repoNames{}).Extract("tool", test.Markdown) {
				if s.Kind == "git-clone" {
					step = s
				}
			}
			if step.Kind == "" {
				t.Fatal("no clone step extracted")
			}
			if test.Origin != "" {
				step.dir = newOriginCheckout(t, test.Origin)
			}
			got := classify(step, "BUILDCODE=128\n"+test.Output+"\n", time.Second)
			if diff := cmp.Diff([]string{string(test.WantStatus), string(test.WantReason), test.WantDetail},
				[]string{string(got.Status), string(got.Reason), got.Detail}); diff != "" {
				t.Errorf("result mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
