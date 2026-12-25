package checkout

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// link makes a link at name under dir.
func link(t *testing.T, dir, target, name string) {
	t.Helper()
	full := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, full); err != nil {
		t.Fatal(err)
	}
}

// TestReadFile checks that a file is read only when every link on the way to it
// stays inside the checkout and out of its git directory.
func TestReadFile(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	dir := filepath.Join(parent, "repo")
	writeFiles(t, parent, "outside.md")
	writeFiles(t, dir, "docs/README.md", ".git/config", "sub/.git/config", "sub/deep/a.md")
	link(t, dir, "docs/README.md", "README.md")
	link(t, dir, "../outside.md", "out.md")
	link(t, dir, filepath.Join(dir, "docs/README.md"), "abs.md")
	link(t, dir, "../repo/docs/README.md", "back.md")
	link(t, dir, "../docs/README.md", "sub/up.md")
	link(t, dir, "README.md", "twice.md")
	link(t, dir, "sub/deep", "short")
	link(t, dir, "..", "above")
	link(t, dir, ".git/config", "conf.md")
	link(t, dir, "loop.md", "loop.md")
	tests := []struct {
		Name       string
		WantTarget string
		Want       error
		WantReason string
	}{{ // Test 0: a link inside the checkout.
		Name: "README.md", WantTarget: "docs/README.md",
	}, { // Test 1: a name above the checkout.
		Name: "../outside.md", Want: ErrOutside, WantReason: "is outside the repository",
	}, { // Test 2: a link that leads outside.
		Name: "out.md", Want: ErrOutside, WantReason: "is a link that leads outside the repository",
	}, { // Test 3: an absolute link that points back inside.
		Name: "abs.md", Want: ErrOutside, WantReason: "is a link that leads outside the repository",
	}, { // Test 4: a link that leaves and comes back in.
		Name: "back.md", Want: ErrOutside, WantReason: "is a link that leads outside the repository",
	}, { // Test 5: a link that climbs without leaving.
		Name: "sub/up.md", WantTarget: "docs/README.md",
	}, { // Test 6: a link to a link.
		Name: "twice.md", WantTarget: "docs/README.md",
	}, { // Test 7: a linked directory.
		Name: "short/a.md", WantTarget: "sub/deep/a.md",
	}, { // Test 8: a linked directory that leads outside.
		Name: "above/outside.md", Want: ErrOutside, WantReason: "is a link that leads outside the repository",
	}, { // Test 9: a link into the git directory.
		Name: "conf.md", Want: ErrGitDir, WantReason: "is a link that leads inside a git directory",
	}, { // Test 10: a nested git directory under another case.
		Name: "sub/.GIT/config", Want: ErrGitDir, WantReason: "is inside a git directory",
	}, { // Test 11: an absolute name.
		Name: filepath.Join(dir, "docs/README.md"), Want: ErrOutside, WantReason: "is outside the repository",
	}, { // Test 12: links that never end.
		Name: "loop.md", Want: errLinkLoop,
	}, { // Test 13: a file that is not there.
		Name: "gone.md", Want: fs.ErrNotExist,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			target, err := Resolve(dir, test.Name)
			if !errors.Is(err, test.Want) || target != test.WantTarget {
				t.Errorf("Resolve(%q) = %q, %v, want %q, %v", test.Name, target, err, test.WantTarget, test.Want)
			}
			var stray *StrayError
			if errors.As(err, &stray) && stray.Reason() != test.WantReason {
				t.Errorf("reason = %q, want %q", stray.Reason(), test.WantReason)
			}
			body, err := ReadFile(dir, test.Name)
			if !errors.Is(err, test.Want) || string(body) != test.WantTarget {
				t.Errorf("ReadFile(%q) = %q, %v, want %q, %v", test.Name, body, err, test.WantTarget, test.Want)
			}
		})
	}
}

// TestReadDir checks that a directory is listed in order, and not through a
// link that leads outside.
func TestReadDir(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	dir := filepath.Join(parent, "repo")
	writeFiles(t, dir, "cmd/b", "cmd/a")
	link(t, dir, "..", "up")
	entries, err := ReadDir(dir, "cmd")
	if err != nil || len(entries) != 2 || entries[0].Name() != "a" {
		t.Errorf("entries = %v, %v, want a and b", entries, err)
	}
	if _, err := ReadDir(dir, "up"); !errors.Is(err, ErrOutside) {
		t.Errorf("err = %v, want %v", err, ErrOutside)
	}
}

// TestSpell checks that a name in another case is read as the file the disk has,
// whether it was written or a link gave it.
func TestSpell(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFiles(t, dir, "docs/secret.md")
	link(t, dir, "DOCS/Secret.md", "README.md")
	if got := Spell(dir, "./gone/a.md"); got != "gone/a.md" {
		t.Errorf("a missing name = %q, want it clean", got)
	}
	if got := Spell(dir, "../a.md"); got != "../a.md" {
		t.Errorf("a name outside = %q, want it as written", got)
	}
	if !exists(filepath.Join(dir, "DOCS")) {
		t.Skip("this file system tells names apart by case")
	}
	if got := Spell(dir, "Docs/SECRET.md"); got != "docs/secret.md" {
		t.Errorf("Spell = %q, want docs/secret.md", got)
	}
	if got, err := Resolve(dir, "README.md"); err != nil || got != "docs/secret.md" {
		t.Errorf("Resolve = %q, %v, want docs/secret.md", got, err)
	}
}
