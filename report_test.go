package main

import (
	"bytes"
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// TestVerdictLine checks the headline a run claims. A run that failed nothing
// but could not settle everything must not read as verified, because the whole
// point of the verdict taxonomy is lost the moment the summary rounds it off.
func TestVerdictLine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Fail    int
		Gap     int
		Other   int
		Skipped int
		Want    string
	}{{ // Test 0: everything ran and worked.
		Want: "VERIFIED  every documented line ran and worked",
	}, { // Test 1: a documented line broke.
		Fail: 1, Want: "FAILED",
	}, { // Test 2: nothing broke, but a gap went unsettled.
		Gap: 1, Want: "INCOMPLETE",
	}, { // Test 3: a skip or timeout is unsettled too.
		Other: 2, Want: "INCOMPLETE",
	}, { // Test 4: a failure outranks a gap, since it is the stronger claim.
		Fail: 1, Gap: 3, Want: "FAILED",
	}, { // Test 5: a skipped line never ran, so the claim leaves it out.
		Skipped: 2, Want: "VERIFIED  every line kibble ran worked, and 2 documented lines were skipped",
	}, { // Test 6: one skipped line.
		Skipped: 1, Want: "VERIFIED  every line kibble ran worked, and 1 documented line was skipped",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := verdictLine(palette{}, test.Fail, test.Gap, test.Other, test.Skipped)
			if !strings.HasPrefix(got, test.Want) {
				t.Errorf("verdict = %q, want it to start with %q", got, test.Want)
			}
		})
	}
}

// TestWriteFailure checks that a failed result prints where the broken line
// lives and what it was. The CI annotation has always carried the file, the
// line, and the command; a person at a terminal was shown a truncated error
// and left to find the rest themselves.
func TestWriteFailure(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Result Result
		Want   []string
		WantNo string
	}{{ // Test 0: an install failure names its README line and command.
		Result: Result{
			Step: InstallStep{
				Kind: "go-install", Raw: "go install example.com/tool@latest",
				Line: 42, dir: "myrepo", readme: "README.md",
			},
			Status: StatusFail,
			Detail: "unrecognized import path",
		},
		Want: []string{"myrepo/README.md:42", "go install example.com/tool@latest", "unrecognized import path"},
	}, { // Test 1: an example failure names the failing line inside the block,
		// not the block's own start.
		Result: Result{
			Step:   InstallStep{Kind: "example", dir: "myrepo", readme: "README.md"},
			Status: StatusFail,
			example: &exampleRun{Steps: []exampleStep{{
				ID: "b1",
				Lines: []lineResult{
					{Cmd: "tool init", Status: StatusVerified, Line: 10},
					{Cmd: "tool start", Status: StatusFail, Line: 11, Detail: `unknown command "start"`},
				},
			}}},
		},
		Want: []string{"myrepo/README.md:11", "tool start", `unknown command "start"`},
	}, { // Test 2: a passing result prints nothing at all.
		Result: Result{
			Step:   InstallStep{Kind: "go-install", Raw: "go install example.com/tool@latest", Line: 4},
			Status: StatusVerified,
		},
		WantNo: "README",
	}, { // Test 3: a gap is reported in the row, not as a broken line, since
		// nothing was executed and found wanting.
		Result: Result{
			Step:   InstallStep{Kind: "brew", Raw: "brew install nope", Line: 9},
			Status: StatusGap,
			Detail: "no formula named nope",
		},
		WantNo: "brew install nope",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			writeFailure(&buf, palette{}, test.Result)
			got := buf.String()
			for _, want := range test.Want {
				if !strings.Contains(got, want) {
					t.Errorf("output missing %q:\n%s", want, got)
				}
			}
			if test.WantNo != "" && strings.Contains(got, test.WantNo) {
				t.Errorf("output should not mention %q:\n%s", test.WantNo, got)
			}
		})
	}
}

// TestWrapDetail checks the error wrapper keeps whole words and elides a long
// tail rather than running off the screen.
func TestWrapDetail(t *testing.T) {
	t.Parallel()
	tests := []struct {
		In    string
		Width int
		Want  []string
	}{{ // Test 0: a short message is one line.
		In: "unknown flag", Width: 20, Want: []string{"unknown flag"},
	}, { // Test 1: empty output produces no lines at all.
		In: "   ", Width: 20, Want: nil,
	}, { // Test 2: words wrap without being cut in half.
		In: "aaa bbb ccc ddd", Width: 7, Want: []string{"aaa bbb", "ccc ddd"},
	}, { // Test 3: a token longer than the width is left whole, since cutting
		// a URL or a module path makes it useless.
		In: "https://example.com/a/very/long/path", Width: 10,
		Want: []string{"https://example.com/a/very/long/path"},
	}, { // Test 4: more than four lines elides rather than filling the screen.
		In: "a b c d e f g h i j k l", Width: 1,
		Want: []string{"a", "b", "c", "d …"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := wrapDetail(test.In, test.Width)
			if diff := cmp.Diff(test.Want, got); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestVersionNote checks the table and JSON mark an install that is older than the newest
// release tag, and say nothing when the versions match or nothing was compared.
func TestVersionNote(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Version string
		Latest  string
		Want    string
	}{{ // Test 0: the rich-cli pair, older than the newest tag.
		Version: "1.8.0", Latest: "v1.8.1", Want: "behind v1.8.1",
	}, { // Test 1: a match renders nothing.
		Version: "1.8.1", Latest: "v1.8.1",
	}, { // Test 2: a tag without a v prefix.
		Version: "15.1.0", Latest: "15.2.0", Want: "behind 15.2.0",
	}, { // Test 3: nothing was compared.
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			r := Result{
				Step:   InstallStep{Repo: "demo", Kind: "go-install"},
				Status: StatusVerified, Version: test.Version, Latest: test.Latest,
			}
			if diff := cmp.Diff(test.Want, versionNote(r)); diff != "" {
				t.Errorf("note mismatch (-want +got):\n%s", diff)
			}
			var buf bytes.Buffer
			reportTable(&buf, []Result{r})
			if got := strings.Contains(buf.String(), "behind"); got != (test.Want != "") {
				t.Errorf("table behind = %v, want note %q:\n%s", got, test.Want, buf.String())
			}
		})
	}
}

// TestReportJSONVersionFields checks the version fields appear only when both were set.
func TestReportJSONVersionFields(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Result      Result
		WantVersion bool
	}{{ // Test 0: both fields set print both.
		Result: Result{
			Step:   InstallStep{Repo: "demo", Kind: "go-install"},
			Status: StatusVerified, Version: "1.8.0", Latest: "v1.8.1",
		},
		WantVersion: true,
	}, { // Test 1: neither set prints neither.
		Result: Result{
			Step:   InstallStep{Repo: "demo", Kind: "go-install"},
			Status: StatusVerified,
		},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			reportJSON(&buf, []Result{test.Result})
			out := buf.String()
			has := strings.Contains(out, `"version": "1.8.0"`) &&
				strings.Contains(out, `"latest": "v1.8.1"`)
			if has != test.WantVersion {
				t.Errorf("version fields present = %v, want %v:\n%s", has, test.WantVersion, out)
			}
			if !test.WantVersion && (strings.Contains(out, `"version"`) || strings.Contains(out, `"latest"`)) {
				t.Errorf("empty fields should be omitted:\n%s", out)
			}
		})
	}
}

// TestReportNoInstallRoute checks the no-install-route row prints through the
// existing paths: the JSON names its reason and bucket, and the table shows the
// row, counts it as other, and does not call the run verified.
func TestReportNoInstallRoute(t *testing.T) {
	t.Parallel()
	row := Result{
		Step:   InstallStep{Repo: "jq", Kind: "install", readme: "README.md"},
		Status: StatusSkipped, Reason: ReasonNoInstallRoute,
		Detail: "no install route kibble runs in README.md and 0 install documents (routes seen: none)",
	}
	var js bytes.Buffer
	reportJSON(&js, []Result{row})
	for _, want := range []string{
		`"kind": "install"`, `"status": "SKIP"`, `"bucket": "not-attempted"`,
		`"reason": "no-install-route"`, `routes seen: none`,
	} {
		if !strings.Contains(js.String(), want) {
			t.Errorf("JSON lacks %s:\n%s", want, js.String())
		}
	}
	var table bytes.Buffer
	reportTable(&table, []Result{row})
	for _, want := range []string{"jq", "no install route", "INCOMPLETE", "1 other"} {
		if !strings.Contains(table.String(), want) {
			t.Errorf("table lacks %q:\n%s", want, table.String())
		}
	}
}

// TestUntestedLine checks the summary line a run prints when it tested no
// claim: install causes before the example skips they cause, each cut at its
// first semicolon, no cause twice, and at most three.
func TestUntestedLine(t *testing.T) {
	t.Parallel()
	row := func(kind string, s Status, detail string) Result {
		return Result{Step: InstallStep{Repo: "r", Kind: kind, doc: "README.md"}, Status: s, Detail: detail}
	}
	examples := row("example", StatusSkipped, "no documented install puts a binary on PATH; examples not run")
	apt := row("os-package", StatusSkipped, "kibble does not run system package installs; verify this one by hand")
	brew := row("brew", StatusExists, "README.md: formula exists (install not attempted)")
	ran := row("git-clone", StatusRan, "recipe exited 0 but produced no binary to smoke-test")
	tests := []struct {
		Results    []Result
		WantResult string
	}{{ // Test 0: shellcheck's shape, the example skip listed after the installs.
		Results: []Result{brew, brew, examples, apt, apt},
		WantResult: "Nothing was tested: formula exists (install not attempted); " +
			"kibble does not run system package installs; " +
			"no documented install puts a binary on PATH.",
	}, { // Test 1: four causes are cut to three, installs first.
		Results: []Result{examples, apt, brew, ran},
		WantResult: "Nothing was tested: kibble does not run system package installs; " +
			"formula exists (install not attempted); " +
			"recipe exited 0 but produced no binary to smoke-test.",
	}, { // Test 2: a row with no detail is named by its status and kind.
		Results:    []Result{{Step: InstallStep{Kind: "cargo-install"}, Status: StatusTimeout}},
		WantResult: "Nothing was tested: timeout cargo-install.",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, untestedLine(test.Results)); diff != "" {
				t.Errorf("mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestReportTableUntested checks the table prints the nothing-tested line only
// when no row settled a claim.
func TestReportTableUntested(t *testing.T) {
	t.Parallel()
	brew := Result{Step: InstallStep{Repo: "r", Kind: "brew"}, Status: StatusExists,
		Detail: "formula exists (install not attempted)"}
	tests := []struct {
		Results  []Result
		WantLine bool
	}{{ // Test 0: a brew lookup alone tested nothing.
		Results: []Result{brew}, WantLine: true,
	}, { // Test 1: a verified row beside it is a tested claim.
		Results: []Result{brew, {Step: InstallStep{Repo: "r", Kind: "go-install"}, Status: StatusVerified}},
	}, { // Test 2: an empty run prints no cause line.
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var b bytes.Buffer
			reportTable(&b, test.Results)
			if got := strings.Contains(b.String(), "Nothing was tested"); got != test.WantLine {
				t.Errorf("line printed = %v, want %v:\n%s", got, test.WantLine, b.String())
			}
		})
	}
}

// TestSharedCauseKeyIgnoresVersion checks the version fields do not split a shared cause.
func TestSharedCauseKeyIgnoresVersion(t *testing.T) {
	t.Parallel()
	base := Result{
		Step:   InstallStep{Repo: "demo", Kind: "go-install"},
		Status: StatusVerified, Detail: "ok",
	}
	withVersion := base
	withVersion.Version, withVersion.Latest = "1.8.0", "v1.8.1"
	if diff := cmp.Diff(sharedCauseKey(base), sharedCauseKey(withVersion)); diff != "" {
		t.Errorf("key mismatch (-base +versioned):\n%s", diff)
	}
}

// TestSharedCauseKeySplitsNpmRoutes checks that a local and a global install
// of one package stay two rows. They are two commands in one document, and
// counting them as one row across two documents misstated both.
func TestSharedCauseKeySplitsNpmRoutes(t *testing.T) {
	t.Parallel()
	row := func(raw, doc string) Result {
		return Result{
			Step:   InstallStep{Repo: "zx", Kind: "npm-install", Module: "zx", Raw: raw, doc: doc},
			Status: StatusVerified, Detail: "zx 1.0",
		}
	}
	local, global := row("npm install zx", "README.md"), row("npm install -g zx", "README.md")
	if sharedCauseKey(local) == sharedCauseKey(global) {
		t.Error("a local and a global install share one key")
	}
	other := row("npm install -g zx", "docs/setup.md")
	if diff := cmp.Diff(sharedCauseKey(global), sharedCauseKey(other)); diff != "" {
		t.Errorf("one route in two documents split (-readme +setup):\n%s", diff)
	}
}

// TestReportTriage checks that the triage listing prints every result that is
// not working, whole, and leaves out the VERIFIED result and VERIFIED lines.
func TestReportTriage(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("long drift detail ", 12)
	results := []Result{{
		Step:   InstallStep{Repo: "okrepo", Kind: "go-install", doc: "OKDOC.md"},
		Status: StatusVerified, Detail: "okdetail",
	}, {
		Step:   InstallStep{Repo: "driftrepo", Kind: "go-install", doc: "DRIFTDOC.md"},
		Status: StatusDrift, Detail: long,
	}, {
		Step:   InstallStep{Repo: "exrepo", Kind: "example", doc: "EXDOC.md"},
		Status: StatusBlocked, Detail: "exdetail",
		example: &exampleRun{Steps: []exampleStep{{Doc: "docs/guide.md", Lines: []lineResult{
			{Cmd: "verifiedcmd", Status: StatusVerified, Line: 3},
			{Cmd: "blockedcmd", Status: StatusBlocked, Line: 7, Detail: "blockeddetail"},
		}}}},
	}}
	tests := []struct {
		Want   []string
		WantNo []string
	}{{ // Test 0: non-working rows appear whole and verified ones are absent.
		Want: []string{
			"driftrepo", "DRIFTDOC.md", long, "exrepo", "EXDOC.md", "exdetail",
			"docs/guide.md:7: blockedcmd", "blockeddetail",
		},
		WantNo: []string{"okrepo", "OKDOC.md", "okdetail", "verifiedcmd", "docs/guide.md:3"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var buf bytes.Buffer
			reportTriage(&buf, results)
			out := buf.String()
			var missing, present []string
			for _, w := range test.Want {
				if !strings.Contains(out, w) {
					missing = append(missing, w)
				}
			}
			for _, w := range test.WantNo {
				if strings.Contains(out, w) {
					present = append(present, w)
				}
			}
			if diff := cmp.Diff([]string(nil), missing); diff != "" {
				t.Errorf("missing (-want +got):\n%s\n%s", diff, out)
			}
			if diff := cmp.Diff([]string(nil), present); diff != "" {
				t.Errorf("unexpected (-want +got):\n%s\n%s", diff, out)
			}
		})
	}
}

// TestReportNameSource checks that the table says where each repository's
// name came from, beside the name.
func TestReportNameSource(t *testing.T) {
	t.Parallel()
	results := []Result{{
		Step:   InstallStep{Repo: "pipx", Kind: "pipx-install", nameFrom: "origin github.com/pypa/pipx"},
		Status: StatusVerified,
	}, {
		Step:   InstallStep{Repo: "tool", Kind: "go-install", nameFrom: "directory"},
		Status: StatusVerified,
	}}
	var buf bytes.Buffer
	reportTable(&buf, results)
	for _, want := range []string{"pipx  name from origin github.com/pypa/pipx", "tool  name from directory"} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("table missing %q:\n%s", want, buf.String())
		}
	}
}

// TestRouteConditionalLines checks that a document with more lines for
// another install route than lines that ran is named, and one where the
// session's route was tested is not.
func TestRouteConditionalLines(t *testing.T) {
	t.Parallel()
	other := lineResult{Cmd: "tool update", Status: StatusSkipped, Reason: ReasonRouteConditional}
	ran := lineResult{Cmd: "tool --version", Status: StatusVerified}
	skipped := lineResult{Cmd: "tool serve", Status: StatusSkipped, Reason: ReasonLongRunning}
	tests := []struct {
		Steps     []exampleStep
		WantLines []string
	}{{ // Test 0: two lines for another route outnumber the one that ran.
		Steps: []exampleStep{{Doc: "README.md", Lines: []lineResult{other, other, ran, skipped}}},
		WantLines: []string{"README.md: 2 lines are for readers of another install route, more than the " +
			"1 line that ran, so little of it was tested on the route the session took."},
	}, { // Test 1: as many lines ran as were for another route, so nothing is said.
		Steps: []exampleStep{{Doc: "README.md", Lines: []lineResult{other, ran}}},
	}, { // Test 2: each document is counted on its own.
		Steps: []exampleStep{
			{Doc: "README.md", Lines: []lineResult{ran, ran}},
			{Doc: "docs/upgrade.md", Lines: []lineResult{other}},
		},
		WantLines: []string{"docs/upgrade.md: 1 line is for readers of another install route, more than the " +
			"0 lines that ran, so little of it was tested on the route the session took."},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			r := Result{Step: InstallStep{Repo: "tool", Kind: "example"}, example: &exampleRun{Steps: test.Steps}}
			got := routeConditionalLines([]Result{r})
			if diff := cmp.Diff(test.WantLines, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("lines mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
