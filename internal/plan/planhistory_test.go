package plan

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/kibble/internal/docblock"
	"github.com/dcadolph/kibble/internal/verdict"
)

// quickStart is goreleaser's quick start in miniature: a new module, a build
// and a release that read history, a tag, and a push.
const quickStart = "```sh\ngo mod init github.com/you/app\n```\n\n" +
	"```sh\ngoreleaser build --snapshot\n```\n\n" +
	"```sh\ngit tag -a v0.1.0 -m \"First release\"\ngit push origin v0.1.0\n```\n\n" +
	"```sh\ngoreleaser release --clean\n```\n"

// TestAssumesRepo checks which documents expect the reader's own repository.
func TestAssumesRepo(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Markdown string
		Want     bool
	}{{ // Test 0: a history command and no git init.
		Markdown: quickStart, Want: true,
	}, { // Test 1: a document that runs git init makes its own repository.
		Markdown: "```sh\ngit init\ngit tag v1\n```\n",
	}, { // Test 2: nothing reads history.
		Markdown: "```sh\ngo mod init github.com/you/app\ngo build ./...\n```\n",
	}, { // Test 3: a history command named only in a comment does not count.
		Markdown: "```sh\ngo build ./... # then git tag it\n```\n",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := assumesRepo(test.Markdown); got != test.Want {
				t.Errorf("assumesRepo = %t, want %t", got, test.Want)
			}
		})
	}
}

// TestExistingWorkCommit checks the quick start's plan: one supplied commit
// right before the first command that reads history, a tag that runs, and a
// push skipped for want of a remote the reader owns.
func TestExistingWorkCommit(t *testing.T) {
	t.Parallel()
	bins := []string{"goreleaser"}
	plan := BuildPlan("goreleaser", "", quickStart, bins, nil, nil, testRecognizer())
	type row struct {
		Cmd        string
		Supplied   bool
		SkipReason verdict.Reason
		Skip       string
	}
	var got []row
	for _, s := range plan.Steps {
		if !s.Fresh || !s.AssumesRepo {
			t.Errorf("step %s fresh %t assumesRepo %t, want both", s.ID, s.Fresh, s.AssumesRepo)
		}
		for _, l := range s.Lines {
			got = append(got, row{docblock.Flatten(l.Cmd), l.Supplied, l.SkipReason, l.Skip})
		}
	}
	want := []row{
		{Cmd: "go mod init github.com/you/app"},
		{Cmd: ExistingWorkCommit, Supplied: true},
		{Cmd: "goreleaser build --snapshot"},
		{Cmd: `git tag -a v0.1.0 -m "First release"`},
		{
			Cmd: "git push origin v0.1.0", SkipReason: verdict.ReasonMissingFixture,
			Skip: "needs a remote the reader owns",
		},
		{Cmd: "goreleaser release --clean"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("plan mismatch (-want +got):\n%s", diff)
	}
}

// TestNoCommitOutsideFreshProject checks that a checkout's document gets no
// supplied commit and its git reads still skip, since the session's
// repository there is one kibble made and not the reader's.
func TestNoCommitOutsideFreshProject(t *testing.T) {
	t.Parallel()
	md := "```sh\ngoreleaser build --snapshot\ngit tag v1\n```\n"
	bins := []string{"goreleaser"}
	plan := BuildPlan("goreleaser", "", md, bins, nil, nil, testRecognizer())
	for _, s := range plan.Steps {
		for _, l := range s.Lines {
			if l.Supplied {
				t.Errorf("supplied line %q in a checkout document", l.Cmd)
			}
			if docblock.Flatten(l.Cmd) == "git tag v1" && l.SkipReason != verdict.ReasonMissingFixture {
				t.Errorf("git tag reason = %q, want %q", l.SkipReason, verdict.ReasonMissingFixture)
			}
		}
	}
}
