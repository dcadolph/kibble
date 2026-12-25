package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// TestHelpCommands checks that the public command list is read from help
// output across the shapes cobra, clap, and argparse print.
func TestHelpCommands(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Help string
		Want []string
	}{{ // Test 0: cobra lists commands under its own heading.
		Help: "Usage:\n  tool [command]\n\nAvailable Commands:\n" +
			"  attest      Produce a signed seal\n  connect     Attach a source\n\n" +
			"Flags:\n  -h, --help   help for tool\n",
		Want: []string{"attest", "connect"},
	}, { // Test 1: help, completion, and version are not commands a document
		// is expected to cover.
		Help: "Available Commands:\n  completion  Generate script\n  help        Help about any command\n" +
			"  version     Print the version\n  index       Build the index\n",
		Want: []string{"index"},
	}, { // Test 2: clap and argparse use a bare Commands heading.
		Help: "Commands:\n  build    Build it\n  ship     Ship it\n\nOptions:\n  -h\n",
		Want: []string{"build", "ship"},
	}, { // Test 3: grouped help such as docker's lists commands under several
		// headings, and every group is part of the public surface. Keeping a
		// subcommand's own screen out of the root surface is the root-screen
		// segmentation's job, not this parser's.
		Help: "Management Commands:\n  builder  Manage builds\n\n" +
			"Commands:\n  attach   Attach local streams\n  run      Run a command\n",
		Want: []string{"builder", "attach", "run"},
	}, { // Test 4: a binary with no command list yields nothing.
		Help: "Usage: tool [options]\n\nOptions:\n  -h, --help\n",
		Want: nil,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := helpCommands(test.Help)
			if diff := cmp.Diff(test.Want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestMentions checks that a command counts as documented only when the text
// ties it to its binary or heads a reference row with it.
func TestMentions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Text string
		Cmd  string
		Want bool
	}{{ // Test 0: an invocation names the binary and the command together.
		Text: "Run `tool attest --out seal.json` to seal it.", Cmd: "attest", Want: true,
	}, { // Test 1: a reference table heads its row with the command.
		Text: "| `attest` | Produce a signed seal |", Cmd: "attest", Want: true,
	}, { // Test 2: a heading counts.
		Text: "### attest\n\nProduces a seal.", Cmd: "attest", Want: true,
	}, { // Test 3: prose using the word without the binary does not count,
		// so a command named list is not covered by unrelated sentences.
		Text: "The results list is sorted by score.", Cmd: "list", Want: false,
	}, { // Test 4: absent entirely.
		Text: "Nothing about it here.", Cmd: "attest", Want: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := mentions(test.Text, "tool", test.Cmd); got != test.Want {
				t.Errorf("mentions(%q) = %v, want %v", test.Cmd, got, test.Want)
			}
		})
	}
}

// TestReadDocSet checks that the document set the flag check and doc coverage
// read includes ordinary docs but leaves out a changelog or contributing
// guide, so a deprecated flag shown in a history document is not cited.
func TestReadDocSet(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	files := map[string]string{
		"README.md":         "tool --keep\n",
		"docs/usage.md":     "tool run --current\n",
		"CHANGELOG.md":      "removed tool --gone in v2\n",
		"CONTRIBUTING.md":   "run tool --maintainer-only\n",
		"docs/dev/notes.md": "tool --internal\n",
		// The shapes of ruff's and schemathesis's history documents, which cited
		// removed flags and commands and were reported as drift.
		"BREAKING_CHANGES.md":      "ruff --format json --explain E402   # No longer works.\n",
		"changelogs/0.5.x.md":      "- `ruff --generate-shell-completion`; use `ruff generate-shell-completion`\n",
		"MIGRATION.md":             "- `schemathesis auth` & `schemathesis upload`. Removed.\n",
		"docs/upgrading.md":        "tool --old-form\n",
		"RELEASE_NOTES.md":         "tool --released-once\n",
		"docs/release-notes/v2.md": "tool --noted\n",
	}
	for name, body := range files {
		full := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(full), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	all := readDocSet(dir, "README.md", nil).All
	for _, want := range []string{"--keep", "--current"} {
		if !strings.Contains(all, want) {
			t.Errorf("doc set missing %q", want)
		}
	}
	for _, unwanted := range []string{
		"--gone", "--maintainer-only", "--internal", "--explain", "--generate-shell-completion",
		"schemathesis auth", "--old-form", "--released-once", "--noted",
	} {
		if strings.Contains(all, unwanted) {
			t.Errorf("doc set should not include a history or dev document citing %q", unwanted)
		}
	}
}

// TestDocCoverageChecks checks the two tiers: a command documented nowhere is
// a gap, and one documented only outside the README is reported without
// failing, since which commands earn README space is the author's call.
func TestDocCoverageChecks(t *testing.T) {
	t.Parallel()
	help := "Available Commands:\n  attest   Seal it\n  index    Build it\n"
	tests := []struct {
		Readme     string
		Reference  string
		WantStatus Status
		WantDetail string
	}{{ // Test 0: both commands in the README.
		Readme:     "Run `tool attest` then `tool index`.",
		WantStatus: StatusVerified,
		WantDetail: "2 commands documented",
	}, { // Test 1: one missing from every document is a gap.
		Readme:     "Run `tool index`.",
		WantStatus: StatusGap,
		WantDetail: "1 of 2 commands documented nowhere: attest",
	}, { // Test 2: a command covered only by a reference file is documented,
		// and the README omission is reported without failing.
		Readme:     "Run `tool index`.",
		Reference:  "### attest\n\nSeals a finding.",
		WantStatus: StatusVerified,
		WantDetail: "2 commands documented, 1 only outside the README (attest)",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "README.md"),
				[]byte(test.Readme), 0o600); err != nil {
				t.Fatalf("write README: %v", err)
			}
			if test.Reference != "" {
				if err := os.WriteFile(filepath.Join(dir, "REFERENCE.md"),
					[]byte(test.Reference), 0o600); err != nil {
					t.Fatalf("write REFERENCE: %v", err)
				}
			}
			in := []Result{{
				Status:   StatusVerified,
				helpText: help,
				Step: InstallStep{Repo: "repo", Kind: "go-install", Binary: "tool",
					dir: dir, readme: "README.md"},
			}}
			got := docCoverageChecks(in)
			if len(got) != 1 {
				t.Fatalf("got %d checks, want 1", len(got))
			}
			if got[0].Status != test.WantStatus {
				t.Errorf("status = %s, want %s (detail %q)",
					got[0].Status, test.WantStatus, got[0].Detail)
			}
			if got[0].Detail != test.WantDetail {
				t.Errorf("detail = %q, want %q", got[0].Detail, test.WantDetail)
			}
		})
	}
}

// TestChecksCollapseEqualRows checks that two install routes of one binary
// with the same outcome yield one flag-check and one doc-coverage row, while
// routes whose outcomes differ keep a row each.
func TestChecksCollapseEqualRows(t *testing.T) {
	t.Parallel()
	ok := map[string]string{"json": "ok", "yaml": "ok"}
	tests := []struct {
		SecondProbes map[string]string
		SecondBinary string
		WantFlag     int
		WantCoverage int
	}{{ // Test 0: a global and a local install of one binary answer alike.
		SecondProbes: ok, SecondBinary: "tool", WantFlag: 1, WantCoverage: 1,
	}, { // Test 1: a second route that rejects a flag drifts, so both rows stay.
		SecondProbes: map[string]string{"json": "unknown flag: --json", "yaml": "ok"},
		SecondBinary: "tool", WantFlag: 2, WantCoverage: 1,
	}, { // Test 2: two binaries with equal outcomes are separate findings.
		SecondProbes: ok, SecondBinary: "other", WantFlag: 2, WantCoverage: 2,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "README.md"),
				[]byte("Run `tool attest --json --yaml` or `other attest`."), 0o600); err != nil {
				t.Fatalf("write README: %v", err)
			}
			in := []Result{
				collapseRoute(dir, "tool", ok),
				collapseRoute(dir, test.SecondBinary, test.SecondProbes),
			}
			if got := len(flagChecks(in)); got != test.WantFlag {
				t.Errorf("flag-check rows = %d, want %d", got, test.WantFlag)
			}
			if got := len(docCoverageChecks(in)); got != test.WantCoverage {
				t.Errorf("doc-coverage rows = %d, want %d", got, test.WantCoverage)
			}
		})
	}
}

// TestChecksKeepEqualStatusApart checks that two routes of one binary that
// both drift on different flags keep a row each, since the detail differs.
func TestChecksKeepEqualStatusApart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	in := []Result{
		collapseRoute(dir, "tool", map[string]string{"json": "unknown flag: --json", "yaml": "ok"}),
		collapseRoute(dir, "tool", map[string]string{"json": "ok", "yaml": "unknown flag: --yaml"}),
	}
	got := flagChecks(in)
	if len(got) != 2 {
		t.Fatalf("got %d flag-check rows, want 2", len(got))
	}
	if got[0].Status != StatusDrift || got[1].Status != StatusDrift {
		t.Errorf("statuses = %s, %s, want both %s", got[0].Status, got[1].Status, StatusDrift)
	}
}

// collapseRoute builds a passing npm install result for binary in dir whose
// cited flags json and yaml were probed with the given answers.
func collapseRoute(dir, binary string, probes map[string]string) Result {
	return Result{
		Status:     StatusVerified,
		helpText:   "Usage: tool [options]\nCommands:\n  attest   Seal it\n",
		helpByFlag: probes,
		Step: InstallStep{Repo: "repo", Kind: "npm-install", Binary: binary,
			dir: dir, readme: "README.md", Usage: &Usage{
				Flags:   []string{"json", "yaml"},
				FlagSub: map[string]string{"json": "", "yaml": ""},
			}},
	}
}
