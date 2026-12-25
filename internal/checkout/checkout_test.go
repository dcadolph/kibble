package checkout

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// writeFiles writes each named file under dir with a body of its own name.
func writeFiles(t *testing.T, dir string, names ...string) {
	t.Helper()
	for _, name := range names {
		writeFile(t, dir, name, name)
	}
}

// writeFile writes one file under dir.
func writeFile(t *testing.T, dir, name, body string) {
	t.Helper()
	full := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// git runs git in dir.
func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	args = append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid",
		"-c", "protocol.file.allow=always"}, args...)
	cmd := exec.Command("git", args...)
	cmd.Env = withoutRepoEnv(os.Environ())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
}

// newRepo returns a repository that tracks the named files.
func newRepo(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q")
	writeFiles(t, dir, names...)
	git(t, dir, "add", "-A", "-f")
	git(t, dir, "commit", "-qm", "init", "--allow-empty")
	return dir
}

// carriedFiles returns the files a listing carries, sorted.
func carriedFiles(l *Listing) []string {
	var out []string
	for name := range l.carried.Files {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// TestListGit checks what a git checkout sends: what git tracks and what it
// does not ignore, with every source of ignore rules read, and a tracked file
// sent whatever its name.
func TestListGit(t *testing.T) {
	t.Parallel()
	dir := newRepo(t, "README.md", ".env", "sub/keep.go", "vendor/dep/dep.go")
	writeFile(t, dir, ".gitignore", "*.db\nbuildout/\n")
	writeFile(t, dir, "sub/.gitignore", "local.txt\n")
	writeFile(t, dir, ".git/info/exclude", "private.md\n")
	writeFiles(t, dir, "data.db", "buildout/a", "buildout/b/c", "sub/local.txt", "private.md",
		"wip.go", ".env.local", ".env.example", "certs/dev.pem", "node_modules/x/index.js",
		"node_modules/x/test.pem", "vendor/new/n.go")
	if err := os.Symlink("/etc/hosts", filepath.Join(dir, "hosts")); err != nil {
		t.Fatal(err)
	}
	l := List(dir, Options{Skip: map[string]bool{"node_modules": true, "vendor": true}})
	if l.Err != nil || !l.Git || l.TrackedOnly {
		t.Fatalf("listing = git %v, tracked only %v, err %v, want git to answer", l.Git, l.TrackedOnly, l.Err)
	}
	want := []string{".env", ".env.example", ".gitignore", "README.md", "hosts", "sub/.gitignore",
		"sub/keep.go", "vendor/dep/dep.go", "vendor/new/n.go", "wip.go"}
	if diff := cmp.Diff(want, carriedFiles(l)); diff != "" {
		t.Errorf("carried mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"buildout/", "data.db", "private.md", "sub/local.txt"}, l.Ignored); diff != "" {
		t.Errorf("ignored mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{".env.local", "certs/dev.pem"}, l.Secrets); diff != "" {
		t.Errorf("secrets mismatch (-want +got):\n%s", diff)
	}
	if !l.Carries("sub", true) || l.Carries("buildout", true) || l.Carries("certs", true) {
		t.Error("a directory is carried exactly when a file in it is")
	}
	for name, want := range map[string]string{
		"data.db":      "git ignores, so it was not sent",
		"buildout/b/c": "git ignores, so it was not sent",
		"./buildout":   "git ignores, so it was not sent",
		".env.local":   "is named like a secret, so it was not sent",
		".env":         "",
		"absent.txt":   "",
		"buildouts":    "",
	} {
		if got := l.Withheld(name); got != want {
			t.Errorf("Withheld(%q) = %q, want %q", name, got, want)
		}
	}
}

// TestListInclude checks that a named file is sent whatever git says, and that
// one reached through a link, or not there, is not.
func TestListInclude(t *testing.T) {
	t.Parallel()
	dir := newRepo(t, "README.md")
	outside := t.TempDir()
	writeFiles(t, outside, "secret")
	writeFile(t, dir, ".git/info/exclude", ".env\ndist/\nlink\nout\n")
	writeFiles(t, dir, ".env", "dist/tool", "dist/other", "dev.key")
	for name, target := range map[string]string{"link": filepath.Join(outside, "secret"), "out": outside} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	l := List(dir, Options{SendIgnored: true,
		Include: []string{"./.env", "dist/tool", "dev.key", "link", "out/secret", "gone"}})
	if diff := cmp.Diff([]string{".env", "README.md", "dev.key", "dist/tool"}, carriedFiles(l)); diff != "" {
		t.Errorf("carried mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{".env", "dist/tool", "dev.key"}, l.Included); diff != "" {
		t.Errorf("included mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"link", "out/secret", "gone"}, l.Absent); diff != "" {
		t.Errorf("absent mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"dist/", "link", "out"}, l.LeftOut()); diff != "" {
		t.Errorf("left out mismatch (-want +got):\n%s", diff)
	}
	if !l.Kept("dist") || l.Withheld("dist/tool") != "" || l.Withheld("dist/other") == "" {
		t.Error("naming one file of an ignored directory must carry that file alone")
	}
}

// TestListNested checks that a submodule's tracked files are sent, that a
// repository inside the checkout is asked about its own ignored files, and that
// one with no git directory to ask is left out by name.
func TestListNested(t *testing.T) {
	t.Parallel()
	lib := newRepo(t, "lib.go", "testdata/.env")
	dir := newRepo(t, "main.go")
	git(t, dir, "submodule", "add", "-q", lib, "third/lib")
	git(t, dir, "commit", "-qm", "submodule")
	writeFile(t, dir, "third/lib/.gitignore", "local\n")
	writeFiles(t, dir, "third/lib/local", "third/lib/new.go")
	inner := filepath.Join(dir, "inner")
	if err := os.Mkdir(inner, 0o750); err != nil {
		t.Fatal(err)
	}
	git(t, inner, "init", "-q")
	writeFile(t, inner, ".gitignore", "token\n")
	writeFiles(t, inner, "a.go", ".env", "token")
	git(t, inner, "add", "-f", "a.go", ".env", ".gitignore")
	git(t, inner, "commit", "-qm", "init")
	l := List(dir, Options{})
	want := []string{".gitmodules", "inner/.gitignore", "inner/a.go", "main.go", "third/lib/.gitignore",
		"third/lib/lib.go", "third/lib/new.go", "third/lib/testdata/.env"}
	if diff := cmp.Diff(want, carriedFiles(l)); diff != "" {
		t.Errorf("carried mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"inner/.env", "inner/token", "third/lib/local"}, l.LeftOut()); diff != "" {
		t.Errorf("left out mismatch (-want +got):\n%s", diff)
	}

	if err := os.Remove(filepath.Join(dir, "third/lib/.git")); err != nil {
		t.Fatal(err)
	}
	if l = List(dir, Options{}); l.Carries("third/lib/lib.go", false) {
		t.Error("a submodule git cannot be asked about was carried")
	}
	if diff := cmp.Diff([]string{"third/lib/"}, l.Unlisted); diff != "" {
		t.Errorf("unlisted mismatch (-want +got):\n%s", diff)
	}
}

// TestListIncludeRefused checks that without the run's leave a named file is
// sent only when git tracks it or nothing keeps it out, and is still named as
// left out otherwise.
func TestListIncludeRefused(t *testing.T) {
	t.Parallel()
	dir := newRepo(t, "README.md", ".env")
	writeFile(t, dir, ".git/info/exclude", "notes.txt\n")
	writeFiles(t, dir, "notes.txt", "dev.key", "wip.go", "node_modules/x.pem")
	include := []string{".env", "notes.txt", "dev.key", "wip.go", "node_modules/x.pem"}
	l := List(dir, Options{Include: include, Skip: map[string]bool{"node_modules": true}})
	if diff := cmp.Diff([]string{".env", "README.md", "wip.go"}, carriedFiles(l)); diff != "" {
		t.Errorf("carried mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{".env", "wip.go"}, l.Included); diff != "" {
		t.Errorf("included mismatch (-want +got):\n%s", diff)
	}
	refused := []string{"notes.txt", "dev.key", "node_modules/x.pem"}
	if diff := cmp.Diff(refused, l.Refused); diff != "" {
		t.Errorf("refused mismatch (-want +got):\n%s", diff)
	}
	for _, name := range refused {
		if l.Why(name) == "" || l.Carries(name, false) || !slices.Contains(l.LeftOut(), name) {
			t.Errorf("%s: why %q, carried %v, want it left out and named", name, l.Why(name), l.Carries(name, false))
		}
	}
	plain := t.TempDir()
	writeFiles(t, plain, ".env", "main.go")
	if l := List(plain, Options{Include: []string{".env"}}); l.Carries(".env", false) || len(l.Refused) != 1 {
		t.Errorf("without git: refused %v, want .env refused", l.Refused)
	}
}

// TestListWithoutGit checks a directory git knows nothing about, and one under
// an outer repository that ignores it, as a home directory kept in git does.
func TestListWithoutGit(t *testing.T) {
	t.Parallel()
	outer := newRepo(t, "dotfile")
	writeFile(t, outer, ".gitignore", "*\n")
	for testNum, dir := range []string{t.TempDir(), filepath.Join(outer, "src", "tool")} {
		writeFiles(t, dir, "main.go", ".env", "deep/id_rsa", "deep/id_map.go", "node_modules/a.pem")
		l := List(dir, Options{SendIgnored: true, Include: []string{"deep/id_rsa"},
			Skip: map[string]bool{"node_modules": true}})
		if l.Git || l.Err != nil {
			t.Errorf("test %d: git %v, err %v, want a directory git was not asked about", testNum, l.Git, l.Err)
		}
		if diff := cmp.Diff([]string{".env"}, l.LeftOut(), cmpopts.EquateEmpty()); diff != "" {
			t.Errorf("test %d: left out mismatch (-want +got):\n%s", testNum, diff)
		}
		for name, want := range map[string]bool{
			"main.go": true, "deep/id_map.go": true, "deep/id_rsa": true, ".env": false,
		} {
			if got := l.Carries(name, false); got != want {
				t.Errorf("test %d: Carries(%q) = %v, want %v", testNum, name, got, want)
			}
		}
	}
}

// TestListGitFails checks that a checkout git will not list sends what its
// index tracks, and nothing at all when the index cannot be read either.
func TestListGitFails(t *testing.T) {
	t.Parallel()
	dir := newRepo(t, "main.go")
	writeFiles(t, dir, "untracked.go")
	writeFile(t, dir, ".git/config", "[core]\n\trepositoryformatversion = 99\n")
	l := List(dir, Options{})
	if !l.TrackedOnly || l.Err != nil {
		t.Fatalf("tracked only %v, err %v, want the index to answer", l.TrackedOnly, l.Err)
	}
	if diff := cmp.Diff([]string{"main.go"}, carriedFiles(l)); diff != "" {
		t.Errorf("carried mismatch (-want +got):\n%s", diff)
	}
	if l.Withheld("untracked.go") == "" || l.Withheld("absent.go") != "" {
		t.Error("only a file on disk that was not sent is withheld")
	}
	if err := os.Remove(filepath.Join(dir, ".git", "index")); err != nil {
		t.Fatal(err)
	}
	if l = List(dir, Options{}); !errors.Is(l.Err, ErrList) || l.Carries("main.go", false) {
		t.Errorf("err = %v, want %v and nothing carried", l.Err, ErrList)
	}
}

// TestListRunsNothing checks that a program the repository's configuration
// names is not run on the host.
func TestListRunsNothing(t *testing.T) {
	t.Parallel()
	dir := newRepo(t, "main.go")
	ran := filepath.Join(t.TempDir(), "ran")
	hook := filepath.Join(t.TempDir(), "hook")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\ntouch '"+ran+"'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "config", "core.fsmonitor", hook)
	if l := List(dir, Options{}); !l.Git {
		t.Fatalf("listing failed: %v", l.Err)
	}
	if exists(ran) {
		t.Error("listing the checkout ran the repository's file system monitor")
	}
}

// TestSecretName checks which names are read as holding a secret.
func TestSecretName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Name string
		Want bool
	}{
		{Name: ".env", Want: true},                  // Test 0
		{Name: "a/b/.env.production", Want: true},   // Test 1
		{Name: ".env.example", Want: false},         // Test 2
		{Name: ".env.sample", Want: false},          // Test 3
		{Name: ".env.template", Want: false},        // Test 4
		{Name: ".env.example.local", Want: true},    // Test 5
		{Name: ".envrc", Want: false},               // Test 6
		{Name: "server.pem", Want: true},            // Test 7
		{Name: "TLS.KEY", Want: true},               // Test 8
		{Name: "id_rsa", Want: true},                // Test 9
		{Name: "id_ed25519_sk", Want: true},         // Test 10
		{Name: "id_ed25519.pub", Want: false},       // Test 11
		{Name: "id_map.go", Want: false},            // Test 12
		{Name: ".netrc", Want: true},                // Test 13
		{Name: ".npmrc", Want: true},                // Test 14
		{Name: "credentials.json", Want: true},      // Test 15
		{Name: "keyboard.go", Want: false},          // Test 16
		{Name: "secrets.env/notes.md", Want: false}, // Test 17
		{Name: "credentials", Want: true},           // Test 18
		{Name: "aws/.credentials", Want: true},      // Test 19
		{Name: ".Credentials.YAML", Want: true},     // Test 20
		{Name: "credentials.go", Want: false},       // Test 21
		{Name: "credentials_test.py", Want: false},  // Test 22
		{Name: "credentials.md", Want: false},       // Test 23
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := SecretName(test.Name); got != test.Want {
				t.Errorf("SecretName(%q) = %v, want %v", test.Name, got, test.Want)
			}
		})
	}
}
