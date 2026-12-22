package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	kplan "github.com/dcadolph/kibble/internal/plan"
)

const (
	// pipMissingExtra is the warning pip 26.3 prints.
	pipMissingExtra = "WARNING: pycowsay 0.0.0.2 does not provide the extra 'nope'"
	// uvMissingExtra is the warning uv 0.14.0 prints.
	uvMissingExtra = "warning: The package `pycowsay==0.0.0.2` does not have an extra named `nope`"
)

// TestMissingExtraLine checks that an example line which exited 0 without an
// extra it names is blocked with the warning as its detail.
func TestMissingExtraLine(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Cmd        string
		Output     string
		WantStatus Status
		WantReason Reason
		WantDetail string
	}{{ // Test 0: pip's warning.
		Cmd: `pip install "pycowsay[nope]"`, Output: "Collecting pycowsay\n" + pipMissingExtra + "\nDone\n",
		WantStatus: StatusBlocked, WantReason: ReasonNoEvidence, WantDetail: missingExtraDetail + pipMissingExtra,
	}, { // Test 1: uv's warning.
		Cmd: `uv tool install "pycowsay[nope]"`, Output: uvMissingExtra + "\n",
		WantStatus: StatusBlocked, WantReason: ReasonNoEvidence, WantDetail: missingExtraDetail + uvMissingExtra,
	}, { // Test 2: Names compare the way package indexes compare them.
		Cmd: `pip install "PyCowsay[d, Nope]"`, Output: pipMissingExtra,
		WantStatus: StatusBlocked, WantReason: ReasonNoEvidence, WantDetail: missingExtraDetail + pipMissingExtra,
	}, { // Test 3: A local project is known by its path, so its extra decides.
		Cmd: `pip install -e ".[nope]"`, Output: pipMissingExtra,
		WantStatus: StatusBlocked, WantReason: ReasonNoEvidence, WantDetail: missingExtraDetail + pipMissingExtra,
	}, { // Test 4: A dependency's missing extra says nothing about the line.
		Cmd: `pip install "black[nope]"`, Output: pipMissingExtra, WantStatus: StatusVerified,
	}, { // Test 5: A line that names no extra is not about one.
		Cmd: "pip install pycowsay", Output: pipMissingExtra, WantStatus: StatusVerified,
	}, { // Test 6: An extra the package provides prints no warning.
		Cmd: `pip install "pycowsay[nope]"`, Output: "Successfully installed", WantStatus: StatusVerified,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			lr := classifyLineResult(lineResult{Cmd: test.Cmd}, kplan.PlanLine{},
				lineOutcome{output: test.Output}, false, nil, lineTimeout)
			want := []any{test.WantStatus, test.WantReason, test.WantDetail}
			if diff := cmp.Diff(want, []any{lr.Status, lr.Reason, lr.Detail}); diff != "" {
				t.Errorf("verdict mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestMissingExtraInstall checks the same rule on an install row, whose
// warning the package script prints after the exit code.
func TestMissingExtraInstall(t *testing.T) {
	t.Parallel()
	step := InstallStep{Kind: "pip-install", Raw: `pip install "pycowsay[nope]"`, Module: "pycowsay[nope]"}
	res := classify(step, "BUILDCODE=0\n"+pipMissingExtra+"\nSMOKECODE=0\nSMOKELINE=1.0\n", time.Second)
	want := []any{StatusBlocked, ReasonNoEvidence, missingExtraDetail + pipMissingExtra}
	if diff := cmp.Diff(want, []any{res.Status, res.Reason, res.Detail}); diff != "" {
		t.Errorf("verdict mismatch (-want +got):\n%s", diff)
	}
	script := pkgScriptFor(step, 60)
	if !strings.Contains(script, "pip show -f 'pycowsay'") {
		t.Errorf("script does not look up the bare name:\n%s", script)
	}
}

// TestExtractExtrasRows checks that a package and the same package with extras
// each get a row, that both name one binary, and that a stand-in does not run.
func TestExtractExtrasRows(t *testing.T) {
	t.Parallel()
	md := "```sh\npipx install pipx\npipx install \"pipx[uv]\"\npipx install 'pipx[extra]'\npip install '.[dev]'\n```\n"
	type row struct {
		Module string
		Binary string
		Run    bool
	}
	var got []row
	for _, s := range extractorFor(repoNames{}, releaseContext{}).Extract("pipx", md) {
		got = append(got, row{Module: s.Module, Binary: s.Binary, Run: s.Run})
	}
	want := []row{
		{Module: "pipx", Binary: "pipx", Run: true},
		{Module: "pipx[uv]", Binary: "pipx", Run: true},
		{Module: "pipx[extra]", Binary: "pipx"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("rows mismatch (-want +got):\n%s", diff)
	}
}
