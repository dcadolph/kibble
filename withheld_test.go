package main

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/kibble/internal/checkout"
	kplan "github.com/dcadolph/kibble/internal/plan"
)

// newIgnoringRepo returns a checkout that tracks a README and main.go, and
// ignores .env, notes.txt, and dist, all present on disk beside an untracked
// key.
func newIgnoringRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	write := func(files map[string]string) {
		for name, body := range files {
			full := filepath.Join(dir, name)
			if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(map[string]string{"README.md": "# T", "main.go": "package main",
		".gitignore": ".env\nnotes.txt\ndist/\n"})
	for _, args := range [][]string{
		{"init", "-q"}, {"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "commit", "-qm", "init"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	write(map[string]string{".env": "TOKEN=host-secret", "notes.txt": "n", "dist/app.js": "x",
		"dev.pem": "host-secret", "wip.go": "package main"})
	return dir
}

// TestIgnoredFilesStayOnTheHost checks the archive a session is sent, with and
// without a build from the checkout, and that a file the configuration names is
// the only one added back.
func TestIgnoredFilesStayOnTheHost(t *testing.T) {
	t.Parallel()
	dir := newIgnoringRepo(t)
	sent := []string{".gitignore", "README.md", "main.go", "wip.go"}
	tests := []struct {
		Name      string
		Include   []string
		Installs  []kplan.PlanInstall
		WantNames []string
	}{
		{Name: "documented install", Installs: []kplan.PlanInstall{{}}, WantNames: sent},
		{Name: "checkout build", Installs: []kplan.PlanInstall{{FromCheckout: true}}, WantNames: sent},
		{Name: "included", Include: []string{"dist/app.js"}, Installs: []kplan.PlanInstall{{}},
			WantNames: []string{".gitignore", "README.md", "dist/app.js", "main.go", "wip.go"}},
	}
	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			t.Parallel()
			plan := &kplan.Plan{Installs: test.Installs, Checkout: checkout.List(dir, checkout.Options{
				Include: test.Include, SendIgnored: true, Skip: tarSkipDirs})}
			var buf bytes.Buffer
			if _, err := treeTarTo(&buf, dir, sessionSpec(plan, dir)); err != nil {
				t.Fatal(err)
			}
			if bytes.Contains(buf.Bytes(), []byte("host-secret")) {
				t.Error("the archive holds a secret from the host")
			}
			var got []string
			for tr := tar.NewReader(&buf); ; {
				h, err := tr.Next()
				if err != nil {
					break
				}
				got = append(got, h.Name)
			}
			sort.Strings(got)
			if diff := cmp.Diff(test.WantNames, got); diff != "" {
				t.Errorf("sent files mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestLineNeedingIgnoredFile checks the verdict of lines whose file kibble did
// not send, and that a failure of the document's own still convicts beside
// one.
func TestLineNeedingIgnoredFile(t *testing.T) {
	t.Parallel()
	dir := newIgnoringRepo(t)
	const needsEnv = "needs .env, which git ignores, so it was not sent"
	tests := []struct {
		Name       string
		Line       string
		Code       int
		Output     string
		Absent     bool
		WantStatus Status
		WantDetail string
	}{
		{Name: "file the line names", Line: "tool run --config .env", Code: 1, Output: "boom", Absent: true,
			WantStatus: StatusBlocked, WantDetail: needsEnv},
		{Name: "file the tool reached for", Line: "tool up", Code: 1,
			Output:     "Couldn't find env file: /work/repo/.env",
			WantStatus: StatusBlocked, WantDetail: needsEnv},
		{Name: "text file is not fabricated", Line: "tool cat notes.txt", Code: 1, Output: "boom", Absent: true,
			WantStatus: StatusBlocked, WantDetail: "needs notes.txt, which git ignores"},
		{Name: "program in an ignored directory", Line: "tool build && ./dist/app.js serve", Code: 127,
			Output:     "bash: line 4: ./dist/app.js: No such file or directory",
			WantStatus: StatusBlocked, WantDetail: "needs dist/app.js, which git ignores"},
		{Name: "secret by name", Line: "tool sign dev.pem", Code: 1,
			Output:     "open dev.pem: no such file or directory",
			WantStatus: StatusBlocked, WantDetail: "needs dev.pem, which is named like a secret"},
		{Name: "line that never needed it", Line: "tool run --config .env", Code: 0, Output: "ok", Absent: true,
			WantStatus: StatusVerified},
		{Name: "refused flag beside a mention", Line: "tool up --bogus", Code: 2,
			Output:     "reading .env\nerror: unknown flag: --bogus",
			WantStatus: StatusFail},
		{Name: "crash that names the file", Line: "tool up", Code: 2,
			Output:     "could not read .env\npanic: runtime error: index out of range [0]\n\ngoroutine 1 [running]:",
			WantStatus: StatusBlocked, WantDetail: needsEnv},
		{Name: "traceback over the file", Line: "tool run --config .env", Code: 1, Absent: true,
			Output: "Traceback (most recent call last):\n  File \"t.py\", line 1, in <module>\n" +
				"FileNotFoundError: [Errno 2] No such file or directory: '.env'",
			WantStatus: StatusBlocked, WantDetail: needsEnv},
		{Name: "crash that only mentions the file", Line: "tool up", Code: 2,
			Output:     "reading .env\npanic: runtime error: index out of range [0]\n\ngoroutine 1 [running]:",
			WantStatus: StatusFail, WantDetail: "crashed with exit 2"},
		{Name: "crash on a line that names the file", Line: "tool run --config .env", Code: 2, Absent: true,
			Output:     "panic: runtime error: index out of range [0]\n\ngoroutine 1 [running]:",
			WantStatus: StatusFail, WantDetail: "crashed with exit 2"},
	}
	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			t.Parallel()
			md := "## Use\n\n```sh\n" + test.Line + "\n```\n"
			plan := kplan.BuildPlan("tool", dir, md, []string{"tool"}, nil, nil, nil)
			if len(plan.Steps) != 1 || len(plan.Steps[0].Lines) != 1 || plan.Steps[0].Lines[0].Skip != "" {
				t.Fatalf("plan = %+v, want one runnable line", plan.Steps)
			}
			out := map[string]lineOutcome{"b1:0": {
				code: test.Code, output: test.Output, missing: test.Absent, cwd: sessionRepoDir,
			}}
			run, _, _ := buildOutcomes(plan, out, nil, true, false, nil, lineTimeout)
			got := run.Steps[0].Lines[0]
			if got.Status != test.WantStatus || !strings.HasPrefix(got.Detail, test.WantDetail) {
				t.Errorf("verdict = %s %q, want %s %q", got.Status, got.Detail, test.WantStatus, test.WantDetail)
			}
			if test.WantStatus == StatusBlocked && got.Reason != ReasonMissingFixture {
				t.Errorf("reason = %s, want %s", got.Reason, ReasonMissingFixture)
			}
		})
	}
}

// TestGlobOverIgnoredFiles checks that a pattern over a directory kibble did
// not send is not read as the document's gap, and that a document that starts
// its own project is judged as before.
func TestGlobOverIgnoredFiles(t *testing.T) {
	t.Parallel()
	dir := newIgnoringRepo(t)
	md := "## Use\n\n```sh\ntool lint \"dist/*.js\"\n```\n"
	plan := kplan.BuildPlan("tool", dir, md, []string{"tool"}, nil, nil, nil)
	run, _, _ := buildOutcomes(plan, nil, nil, true, false, nil, lineTimeout)
	got := run.Steps[0].Lines[0]
	if got.Status != StatusBlocked || got.Detail != "needs dist, which git ignores, so it was not sent" {
		t.Errorf("verdict = %s %q, want %s for the ignored directory", got.Status, got.Detail, StatusBlocked)
	}
	o := lineOutcome{cwd: freshProjectDir, withheld: plan.Checkout}
	if why := withheldFile(".env", o); why != "" {
		t.Errorf("a file of another directory reads %q, want nothing", why)
	}
}

// TestReportNamesLeftOutFiles checks what each report says of the files kept
// from a session and of the ones the configuration sent.
func TestReportNamesLeftOutFiles(t *testing.T) {
	t.Parallel()
	dir := newIgnoringRepo(t)
	files := checkout.List(dir, checkout.Options{Include: []string{"notes.txt", "gone.txt"}, SendIgnored: true})
	plan := kplan.BuildCheckoutPlan("tool", files, "```sh\ntool run\n```\n", []string{"tool"}, nil, nil, nil)
	results := []Result{{Step: InstallStep{Repo: "tool", Kind: "example", plan: plan}, Status: StatusVerified}}
	want := []string{
		"Left out 2 files git ignores: .env, dist/.",
		"Left out 1 file named like a secret: dev.pem.",
		"Sent 1 file that .kibble.yml includes: notes.txt.",
		"Did not send gone.txt, which .kibble.yml includes and which is not a plain file in the checkout.",
	}
	if diff := cmp.Diff(want, checkoutNotes(plan.Checkout)); diff != "" {
		t.Errorf("notes mismatch (-want +got):\n%s", diff)
	}
	var table, raw bytes.Buffer
	report(&table, results, false, false)
	for _, s := range append(want, "no credentials but the files .kibble.yml includes") {
		if !strings.Contains(table.String(), s) {
			t.Errorf("table lacks %q:\n%s", s, table.String())
		}
	}
	report(&raw, results, true, false)
	var rows []struct {
		Evidence struct {
			Credentials string   `json:"credentials"`
			LeftOut     []string `json:"left_out"`
			Included    []string `json:"included"`
		} `json:"evidence"`
	}
	if err := json.Unmarshal(raw.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{".env", "dev.pem", "dist/"}, rows[0].Evidence.LeftOut); diff != "" {
		t.Errorf("left_out mismatch (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]string{"notes.txt"}, rows[0].Evidence.Included); diff != "" {
		t.Errorf("included mismatch (-want +got):\n%s", diff)
	}
	if rows[0].Evidence.Credentials == "none" {
		t.Error("credentials reads none for a run that was sent included files")
	}

	plan.Installs = []kplan.PlanInstall{{Source: true}}
	table.Reset()
	report(&table, results, false, false)
	if s := table.String(); strings.Contains(s, "Sent 1 file") || strings.Contains(s, "but the files") ||
		!strings.Contains(s, "sent only what is committed") {
		t.Errorf("a source build's report claims an included file was sent:\n%s", s)
	}

	many := &checkout.Listing{Dir: dir, Git: true, Ignored: []string{"a", "b", "c", "d", "e", "f"}}
	if diff := cmp.Diff([]string{"Left out 6 files git ignores."}, checkoutNotes(many)); diff != "" {
		t.Errorf("notes for many files mismatch (-want +got):\n%s", diff)
	}
	odd := &checkout.Listing{Dir: dir, Git: true, Secrets: []string{"a\n::error::x.pem"}}
	if got := strings.Join(checkoutNotes(odd), ""); strings.Contains(got, "\n") {
		t.Errorf("notes = %q, want a file name unable to start a line", got)
	}
}
