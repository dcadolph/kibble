package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/dcadolph/kibble/internal/checkout"
)

// newNotesRepo returns a checkout whose git ignores one page under docs, one
// install document, and .env, and whose .kibble.yml asks for that page and
// that file. An untracked page git does not ignore sits beside them.
func newNotesRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	page := func(cmd string) string { return "# P\n\n```sh\n" + cmd + "\n```\n" }
	writeRepoFile(t, dir, "package.json", `{"name": "demo", "bin": "x.js"}`)
	writeRepoFile(t, dir, "README.md", page("npm install -g demo")+page("demo readme"))
	writeRepoFile(t, dir, ".gitignore", "docs/private.md\nINSTALL.md\n.env\n")
	writeRepoFile(t, dir, ".kibble.yml",
		"version: 1\nexamples:\n  docs: [docs/private.md]\n  include: [.env]\n")
	for _, args := range [][]string{
		{"init", "-q"}, {"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", "init"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o750); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, dir, "docs/private.md", page("demo private --token hunter2"))
	writeRepoFile(t, dir, "docs/draft.md", page("demo draft"))
	writeRepoFile(t, dir, "INSTALL.md", page("npm install -g demo@9.9.9"))
	writeRepoFile(t, dir, ".env", "TOKEN=x\n")
	return dir
}

// TestIgnoredDocuments checks that a page git ignores is not read, for its
// examples, its installs, or its flags, unless the configuration names it and
// the run allows that, and that the report says so once.
func TestIgnoredDocuments(t *testing.T) {
	t.Parallel()
	const (
		noDocs  = "Did not read 1 document git ignores: INSTALL.md."
		askDoc  = ".kibble.yml asks for docs/private.md, which git ignores. It was not read. Run with -send-ignored to allow it."
		askFile = ".kibble.yml asks for .env, which git ignores. It was not sent. Run with -send-ignored to allow it."
	)
	tests := []struct {
		Name        string
		SendIgnored bool
		WantDocs    []string
		WantNotes   []string
		// WantIncluded are the files sent for the configuration's asking.
		WantIncluded []string
	}{
		{Name: "default", WantDocs: []string{"README.md", "docs/draft.md"},
			WantNotes: []string{noDocs, askDoc, askFile}},
		{Name: "allowed", SendIgnored: true, WantDocs: []string{"README.md", "docs/draft.md", "docs/private.md"},
			WantNotes:    []string{noDocs, "Sent 1 file that .kibble.yml includes: .env."},
			WantIncluded: []string{".env"}},
	}
	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			t.Parallel()
			steps, plans, problems := collect([]string{newNotesRepo(t)}, true, test.SendIgnored)
			if len(plans) != 1 || len(problems) != 0 {
				t.Fatalf("got %d plans and problems %+v, want one plan", len(plans), problems)
			}
			var docs []string
			for _, s := range plans[0].Steps {
				if !slices.Contains(docs, s.Doc) {
					docs = append(docs, s.Doc)
				}
			}
			if diff := cmp.Diff(test.WantDocs, docs); diff != "" {
				t.Errorf("documents mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantIncluded, plans[0].Included, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("included mismatch (-want +got):\n%s", diff)
			}
			var results []Result
			for _, s := range steps {
				if strings.Contains(s.Raw, "9.9.9") {
					t.Errorf("an ignored document gave the step %q", s.Raw)
				}
				if s.Usage != nil && slices.Contains(s.Usage.Flags, "token") != test.SendIgnored {
					t.Errorf("flags to check = %v, want the ignored page's flag only when allowed", s.Usage.Flags)
				}
				results = append(results, Result{Step: s, Status: StatusVerified})
			}
			var table bytes.Buffer
			report(&table, results, false, false)
			for _, note := range test.WantNotes {
				if n := strings.Count(table.String(), note); n != 1 {
					t.Errorf("report says %q %d times, want once:\n%s", note, n, table.String())
				}
			}
			if test.SendIgnored && strings.Contains(table.String(), "Run with -send-ignored") {
				t.Errorf("report asks for a flag the run had:\n%s", table.String())
			}
		})
	}
}

// TestIgnoredREADME checks that a README git ignores is passed by for one it
// does not, and that a repository with no other is reported.
func TestIgnoredREADME(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q")
	writeRepoFile(t, dir, ".gitignore", "/README.md\n")
	writeRepoFile(t, dir, "README.md", "# Mine\n\n```sh\nnpm install -g secretly\n```\n")
	steps, _, problems := collect([]string{dir}, true, false)
	if len(steps) != 0 || len(problems) != 1 || problems[0].Status != StatusError ||
		len(problems[0].Step.gateNotes) != 1 {
		t.Errorf("steps %+v problems %+v, want one error that says a document was not read", steps, problems)
	}
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o750); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, dir, "docs/README.md", "# Ours\n")
	gate := newDocGate(checkout.List(dir, checkout.Options{}), nil, false)
	if _, name, err := readREADME(dir, gate); err != nil || name != "docs/README.md" {
		t.Errorf("README = %q, %v, want docs/README.md", name, err)
	}
}

// TestStrayDocuments checks that a page is not read when it leads outside the
// checkout, into .git, or to a file the gate closes, that leave given to a link
// is not leave given to its file, and that the report names each page.
func TestStrayDocuments(t *testing.T) {
	t.Parallel()
	page := func(cmd string) string { return "# P\n\n```sh\n" + cmd + "\n```\n" }
	parent := t.TempDir()
	dir := filepath.Join(parent, "repo")
	if err := os.MkdirAll(filepath.Join(dir, "docs"), 0o750); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "init", "-q")
	writeRepoFile(t, parent, "above.md", page("demo above"))
	writeRepoFile(t, dir, ".git/page.md", page("demo git"))
	writeRepoFile(t, dir, ".gitignore", "secret.md\n")
	writeRepoFile(t, dir, "secret.md", page("demo secret"))
	writeRepoFile(t, dir, "notes.md", page("demo guide"))
	writeRepoFile(t, dir, "README.md", page("npm install -g demo")+page("demo readme"))
	for name, target := range map[string]string{
		"docs/above.md": "../../above.md", "docs/git.md": "../.git/page.md",
		"docs/linked.md": "../secret.md", "docs/guide.md": "../notes.md",
	} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	const (
		above  = "docs/above.md is a link that leads outside the repository. It was not read."
		inGit  = "docs/git.md is a link that leads inside a git directory. It was not read."
		linked = "docs/linked.md is a link to secret.md, which git ignores. It was not read."
		named  = "../above.md is outside the repository. It was not read."
	)
	tests := []struct {
		Name        string
		Docs        string
		SendIgnored bool
		WantDocs    []string
		WantNotes   []string
	}{
		{Name: "default", WantDocs: []string{"README.md", "docs/guide.md"},
			WantNotes: []string{above, inGit, linked}},
		{Name: "link named", Docs: "docs/linked.md, ../above.md, docs/git.md", SendIgnored: true,
			WantDocs: []string{"README.md", "docs/guide.md"}, WantNotes: []string{above, inGit, linked, named}},
		{Name: "file named", Docs: "secret.md", SendIgnored: true,
			WantDocs:  []string{"README.md", "docs/guide.md", "docs/linked.md", "secret.md"},
			WantNotes: []string{above, inGit}},
	}
	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			writeRepoFile(t, dir, ".kibble.yml", "version: 1\nexamples:\n  docs: ["+test.Docs+"]\n")
			steps, plans, problems := collect([]string{dir}, true, test.SendIgnored)
			if len(plans) != 1 || len(problems) != 0 {
				t.Fatalf("got %d plans and problems %+v, want one plan", len(plans), problems)
			}
			var docs []string
			for _, s := range plans[0].Steps {
				if !slices.Contains(docs, s.Doc) {
					docs = append(docs, s.Doc)
				}
			}
			if diff := cmp.Diff(test.WantDocs, docs); diff != "" {
				t.Errorf("documents mismatch (-want +got):\n%s", diff)
			}
			var notes []string
			for _, s := range steps {
				notes = append(notes, s.gateNotes...)
			}
			for _, note := range test.WantNotes {
				if !slices.Contains(notes, note) {
					t.Errorf("notes lack %q: %q", note, notes)
				}
			}
			if test.SendIgnored && test.Name == "file named" && slices.Contains(notes, linked) {
				t.Errorf("a link to a file the run allowed was refused: %q", notes)
			}
		})
	}
}

// TestStrayREADME checks that a README that is a link to an ignored file, or
// out of the checkout, is not read.
func TestStrayREADME(t *testing.T) {
	t.Parallel()
	for _, target := range []string{"secret.md", "../above.md"} {
		parent := t.TempDir()
		dir := filepath.Join(parent, "repo")
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		gitIn(t, dir, "init", "-q")
		page := "# P\n\n```sh\nnpm install -g secretly\n```\n"
		writeRepoFile(t, parent, "above.md", page)
		writeRepoFile(t, dir, "secret.md", page)
		writeRepoFile(t, dir, ".gitignore", "secret.md\n")
		if err := os.Symlink(target, filepath.Join(dir, "README.md")); err != nil {
			t.Fatal(err)
		}
		steps, _, problems := collect([]string{dir}, true, false)
		if len(steps) != 0 || len(problems) != 1 || problems[0].Status != StatusError ||
			!strings.Contains(strings.Join(problems[0].Step.gateNotes, " "), "README.md is a link") {
			t.Errorf("%s: steps %+v problems %+v, want one error that names the link", target, steps, problems)
		}
	}
}

// TestStrayConfig checks that a .kibble.yml that leads outside the checkout, or
// to a file git ignores, is refused without quoting what it holds.
func TestStrayConfig(t *testing.T) {
	t.Parallel()
	for target, want := range map[string]string{
		"../token":   ".kibble.yml is a link that leads outside the repository",
		".env":       "it is a link to .env, which git ignores",
		"shared.yml": "",
	} {
		parent := t.TempDir()
		dir := filepath.Join(parent, "repo")
		if err := os.MkdirAll(dir, 0o750); err != nil {
			t.Fatal(err)
		}
		gitIn(t, dir, "init", "-q")
		writeRepoFile(t, parent, "token", "hunter2\n")
		writeRepoFile(t, dir, ".env", "hunter2\n")
		writeRepoFile(t, dir, "shared.yml", "version: 1\n")
		writeRepoFile(t, dir, ".gitignore", ".env\n")
		writeRepoFile(t, dir, "README.md", "# P\n\n```sh\nnpm install -g demo\ndemo run\n```\n")
		if err := os.Symlink(target, filepath.Join(dir, ".kibble.yml")); err != nil {
			t.Fatal(err)
		}
		_, _, problems := collect([]string{dir}, true, false)
		var details []string
		for _, p := range problems {
			details = append(details, p.Detail)
		}
		all := strings.Join(details, "\n")
		if strings.Contains(all, "hunter2") || !strings.Contains(all, want) || (want == "") != (len(problems) == 0) {
			t.Errorf("%s: problems %q, want %q", target, all, want)
		}
	}
}

// TestUnlistedCheckout checks that no document is read when git will not list
// the checkout and its index cannot be read.
func TestUnlistedCheckout(t *testing.T) {
	t.Parallel()
	dir := newNotesRepo(t)
	writeRepoFile(t, dir, ".git/config", "[core]\n\trepositoryformatversion = 99\n")
	if err := os.Remove(filepath.Join(dir, ".git", "index")); err != nil {
		t.Fatal(err)
	}
	steps, plans, problems := collect([]string{dir}, true, false)
	if len(steps) != 0 || len(plans) != 0 || len(problems) != 1 || problems[0].Status != StatusError ||
		!strings.Contains(problems[0].Detail, "no document was read") {
		t.Errorf("steps %+v plans %d problems %+v, want one error", steps, len(plans), problems)
	}
}
