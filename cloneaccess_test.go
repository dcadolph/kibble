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
		missing = "fatal: repository 'https://github.com/acme/tool/' not found"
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
	}, { // Test 13: a host that says the repository does not exist.
		Markdown: "# Setup\n\nClone it:\n\n" + clone, Output: missing,
		WantStatus: StatusFail, WantDetail: "the docs clone a repository the host says does not exist: " + missing,
	}, { // Test 14: the same answer where the document says access is limited.
		Markdown: "# Setup\n\nFor sponsors:\n\n" + clone, Output: missing,
		WantStatus: StatusBlocked, WantReason: ReasonNeedsCredentials,
		WantDetail: "the docs say this repository has restricted access, and the host says it does not exist, " +
			"as it does to anyone without access: " + missing,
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

// TestRefusedCloneNegatedAccess checks that an access word the introduction
// negates does not excuse a refused clone, and that the nearest introduction
// that speaks of access decides.
func TestRefusedCloneNegatedAccess(t *testing.T) {
	t.Parallel()
	const (
		private = "This repository isn't public, it's private:"
		invite  = "You can't clone this private repository without an invite:"
	)
	tests := []struct {
		Heading    string
		Above      string
		Comment    string
		WantStatus Status
	}{{ // Test 0: gh-dash's line for everyone outside the program.
		Above: "If you're **not** in the insiders program:", WantStatus: StatusFail,
	}, { // Test 1: the line for those in it.
		Above: "If you are in the insiders program:", WantStatus: StatusBlocked,
	}, { // Test 2: a contracted negation.
		Above: "If you aren't a sponsor:", WantStatus: StatusFail,
	}, { // Test 3: a non prefix.
		Above: "For non-sponsors:", WantStatus: StatusFail,
	}, { // Test 4: a comma ends the negation's reach.
		Above: private, WantStatus: StatusBlocked,
	}, { // Test 5: only a form of "to be" negates.
		Above: invite, WantStatus: StatusBlocked,
	}, { // Test 6: a negated paragraph outranks the heading.
		Heading: "Sponsors", Above: "If you are not a sponsor:", WantStatus: StatusFail,
	}, { // Test 7: a negated comment outranks the paragraph.
		Above: "For sponsors:", Comment: "# if you are not a sponsor", WantStatus: StatusFail,
	}, { // Test 8: a comment that says nothing of access leaves it to the paragraph.
		Above: "For sponsors:", Comment: "# with git", WantStatus: StatusBlocked,
	}, { // Test 9: curly apostrophe, any case, and underscore emphasis.
		Above: "If you’re _NOT_ part of the insiders:", WantStatus: StatusFail,
	}, { // Test 10: four words between is out of reach.
		Above: "This is not open to everyone but private:", WantStatus: StatusBlocked,
	}, { // Test 11: a word that is not negated still counts beside one that is.
		Above: "If you are not a sponsor, request access:", WantStatus: StatusBlocked,
	}, { // Test 12: a dash ends the negation's reach.
		Above: "This is not public - private for now:", WantStatus: StatusBlocked,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			heading := test.Heading
			if heading == "" {
				heading = "Setup"
			}
			markdown := "# " + heading + "\n\n" + test.Above + "\n\n```bash\n" + test.Comment +
				"\ngit clone https://github.com/acme/tool\n```\n"
			var step InstallStep
			for _, s := range ExtractorWith(repoNames{}).Extract("tool", markdown) {
				if s.Kind == "git-clone" {
					step = s
				}
			}
			if step.Kind == "" {
				t.Fatal("no clone step extracted")
			}
			got := classify(step, "BUILDCODE=128\nCloning into 'tool'...\n"+testRefusal+"\n", time.Second)
			if diff := cmp.Diff(test.WantStatus, got.Status); diff != "" {
				t.Errorf("status mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
