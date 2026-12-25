package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestPrintableText checks that untrusted text cannot drive the terminal or
// GitHub's runner, and that ordinary text is left alone.
func TestPrintableText(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In      string
		Actions bool
		Want    string
	}{{ // Test 0: ordinary text, including Rust paths and other alphabets, is unchanged.
		In: "error in foo::bar\n\tcafé 日本 ##[note]", Want: "error in foo::bar\n\tcafé 日本 ##[note]",
	}, { // Test 1: a title change and a terminal reset are dropped.
		In: "a\x1b]0;pwned\a\x1bcb", Want: "acb",
	}, { // Test 2: backspaces, a bell and the 8-bit control introducer are dropped.
		In: "FAIL\b\b\b\bPASS\a\u009b2J", Want: "FAILPASS2J",
	}, { // Test 3: invalid UTF-8 is replaced, since a terminal may read it as a control.
		In: "a\x9bb", Want: "a\uFFFDb",
	}, { // Test 4: under Actions a workflow command is broken wherever a word starts with it.
		In: "exited 2: ::stop-commands::x", Actions: true, Want: "exited 2: : :stop-commands::x",
	}, { // Test 5: the older command form is read anywhere in a line.
		In: "x ##[error]y", Actions: true, Want: "x ## [error]y",
	}, { // Test 6: a Rust path is not a command.
		In: "foo::bar", Actions: true, Want: "foo::bar",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.Want, printableText(test.In, test.Actions)); diff != "" {
				t.Errorf("printableText mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestPrintableLeavesResults checks that cleaning text for display does not
// change the results the JSON report and the exit code are read from.
func TestPrintableLeavesResults(t *testing.T) {
	t.Parallel()
	in := []Result{{Detail: "a\x1bcb", example: &exampleRun{
		Steps: []exampleStep{{Doc: "d\a.md", Lines: []lineResult{{Cmd: "x\by", Detail: "z\a"}}}},
	}}}
	got := printable(in)
	if got[0].Detail != "acb" || got[0].example.Steps[0].Lines[0].Cmd != "xy" {
		t.Errorf("text was not cleaned: %q, %q", got[0].Detail, got[0].example.Steps[0].Lines[0].Cmd)
	}
	l := in[0].example.Steps[0]
	if in[0].Detail != "a\x1bcb" || l.Doc != "d\a.md" || l.Lines[0].Cmd != "x\by" || l.Lines[0].Detail != "z\a" {
		t.Errorf("the original results were changed: %+v", in[0])
	}
}

// TestFindingNamesItsDocument checks that a finding outside the README is
// reported against the document that holds it, in the annotation and in the
// table alike.
func TestFindingNamesItsDocument(t *testing.T) {
	t.Setenv("GITHUB_STEP_SUMMARY", "")
	results := []Result{{
		Step: InstallStep{Repo: "tool", Kind: "go-install", Raw: "go install x", Line: 7,
			readme: "README.md", doc: "docs/INSTALL.md"},
		Status: StatusFail, Detail: "gone",
	}, {
		Step: InstallStep{Repo: "tool", Kind: "example", readme: "README.md"}, Status: StatusFail,
		example: &exampleRun{Steps: []exampleStep{
			{Doc: "docs/a,b.md", Lines: []lineResult{{Cmd: "tool x", Line: 42, Status: StatusFail, Detail: "bad"}}},
			{Lines: []lineResult{{Cmd: "tool y", Line: 3, Status: StatusFail, Detail: "bad"}}},
		}},
	}}
	var notes, table bytes.Buffer
	githubOutput(&notes, results)
	report(&table, results, false, false)
	for _, want := range []string{
		"file=docs/INSTALL.md,line=7::", "file=docs/a%2Cb.md,line=42::", "file=README.md,line=3::",
	} {
		if !strings.Contains(notes.String(), want) {
			t.Errorf("annotations missing %q:\n%s", want, notes.String())
		}
	}
	for _, want := range []string{"docs/INSTALL.md:7", "docs/a,b.md:42", "README.md:3"} {
		if !strings.Contains(table.String(), want) {
			t.Errorf("table missing %q:\n%s", want, table.String())
		}
	}
}

// TestStepSummaryEscapes checks that a tool's output cannot put a link or
// markup on the job page.
func TestStepSummaryEscapes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "summary.md")
	t.Setenv("GITHUB_STEP_SUMMARY", path)
	writeStepSummary([]Result{{Step: InstallStep{Repo: "tool", Kind: "example"}, Status: StatusFail,
		Detail: "[sign in](https://evil.example) <img src=x> a|b `c`"}})
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "\\[sign in\\](https://evil.example) &lt;img src=x&gt; a\\|b \\`c\\`"
	if !strings.Contains(string(got), want) {
		t.Errorf("summary does not hold %q:\n%s", want, got)
	}
}
