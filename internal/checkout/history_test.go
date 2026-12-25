package checkout

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// gitOut runs a git command in dir and returns the lines it printed.
func gitOut(t *testing.T, dir string, args ...string) []string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = withoutRepoEnv(os.Environ())
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return strings.Fields(string(out))
}

// newPrivateRepo returns a repository with one tagged commit on main and one
// after it, whose object store also holds a stashed .env, a private branch with
// a tag of its own, and a dropped commit. Its directory name holds a percent
// escape.
func newPrivateRepo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "a%20b")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	commit := func(name string) {
		t.Helper()
		write(name, name+"\n")
		git(t, dir, "add", "-A")
		git(t, dir, "commit", "-qm", name)
	}
	git(t, dir, "init", "-q", "-b", "main")
	write(".gitignore", ".env\n")
	commit("one")
	git(t, dir, "tag", "-a", "v1", "-m", "v1")
	commit("two")
	write(".env", "TOKEN=stashed\n")
	git(t, dir, "stash", "-a", "-q")
	git(t, dir, "checkout", "-q", "-b", "private")
	commit("secret-plan")
	git(t, dir, "tag", "private-tag")
	git(t, dir, "checkout", "-q", "main")
	commit("dropped")
	git(t, dir, "reset", "-q", "--hard", "HEAD~1")
	return dir
}

// TestCloneHead checks that a copy holds HEAD, its history and the tags on it,
// and no object from anywhere else in the checkout's store.
func TestCloneHead(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Prepare func(t *testing.T, dir string) string
		// WantTags are the tags the copy holds.
		WantTags []string
	}{{ // Test 0: a branch is checked out.
		WantTags: []string{"v1"},
	}, { // Test 1: HEAD is detached ahead of every branch.
		Prepare: func(t *testing.T, dir string) string {
			git(t, dir, "checkout", "-q", "--detach")
			git(t, dir, "commit", "-q", "--allow-empty", "-m", "detached")
			return dir
		},
		WantTags: []string{"v1"},
	}, { // Test 2: HEAD is detached behind the branch, whose later commit stays home.
		Prepare: func(t *testing.T, dir string) string {
			git(t, dir, "checkout", "-q", "--detach", "HEAD~1")
			return dir
		},
		WantTags: []string{"v1"},
	}, { // Test 3: a shallow checkout stays shallow.
		Prepare: func(t *testing.T, dir string) string {
			shallow := filepath.Join(t.TempDir(), "shallow")
			git(t, dir, "clone", "-q", "--depth", "1", "--no-local", dir, shallow)
			return shallow
		},
	}, { // Test 4: a linked worktree gives its own HEAD.
		Prepare: func(t *testing.T, dir string) string {
			tree := filepath.Join(t.TempDir(), "tree")
			git(t, dir, "worktree", "add", "-q", "--detach", tree, "main~1")
			return tree
		},
		WantTags: []string{"v1"},
	}}
	for _, test := range tests {
		t.Run("", func(t *testing.T) {
			t.Parallel()
			dir := newPrivateRepo(t)
			if test.Prepare != nil {
				dir = test.Prepare(t, dir)
			}
			tmp, err := CloneHead(t.Context(), dir)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = os.RemoveAll(tmp) }()
			bare := filepath.Join(tmp, ".git")
			if diff := cmp.Diff(gitOut(t, dir, "rev-parse", "HEAD"), gitOut(t, bare, "rev-parse", "HEAD")); diff != "" {
				t.Errorf("HEAD mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantTags, gitOut(t, bare, "tag"), cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("tags mismatch (-want +got):\n%s", diff)
			}
			allowed := map[string]bool{}
			for _, id := range gitOut(t, dir, "rev-list", "--objects", "--no-object-names", "HEAD") {
				allowed[id] = true
			}
			for _, tag := range test.WantTags {
				allowed[gitOut(t, dir, "rev-parse", tag)[0]] = true
			}
			got := gitOut(t, bare, "cat-file", "--batch-all-objects", "--batch-check=%(objectname)")
			if len(got) == 0 {
				t.Error("the copy holds no objects")
			}
			for _, id := range got {
				if !allowed[id] {
					t.Errorf("object %s is outside HEAD's history: %q", id, gitOut(t, bare, "cat-file", "-p", id))
				}
			}
		})
	}
}

// TestCloneHeadFails checks that a checkout with no repository of its own is an
// error, even beside a repository git would try in its place, and that a
// canceled copy is one too.
func TestCloneHeadFails(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	plain := filepath.Join(root, "tool")
	if err := os.Mkdir(plain, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, root, "init", "-q", "--bare", "tool.git")
	broken := t.TempDir()
	if err := os.WriteFile(filepath.Join(broken, ".git"), []byte("gitdir: /nowhere\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	tests := []struct {
		Ctx context.Context
		Dir string
	}{{ // Test 0: no repository in the checkout, and one named like it beside it.
		Ctx: t.Context(), Dir: plain,
	}, { // Test 1: a pointer to a repository that is gone.
		Ctx: t.Context(), Dir: broken,
	}, { // Test 2: a canceled run.
		Ctx: canceled, Dir: newRepo(t, "a"),
	}}
	for _, test := range tests {
		t.Run("", func(t *testing.T) {
			t.Parallel()
			tmp, err := CloneHead(test.Ctx, test.Dir)
			if !errors.Is(err, ErrClone) || tmp != "" {
				t.Errorf("CloneHead = %q, %v, want %v", tmp, err, ErrClone)
			}
		})
	}
}
