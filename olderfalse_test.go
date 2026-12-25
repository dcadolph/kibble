package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	kplan "github.com/dcadolph/kibble/internal/plan"
)

// TestInstallWantsTerminal checks that a program that panics for want of a
// terminal does not convict its install, and that any other panic does.
func TestInstallWantsTerminal(t *testing.T) {
	t.Parallel()
	const panicked = "thread 'main' panicked at src/io.rs:117:9:\n"
	step := InstallStep{Kind: "source-build", Raw: "cargo run --release"}
	for _, test := range []struct {
		Says string
		Want Status
	}{
		{"Couldn't get terminal width. Is an interactive terminal attached?", StatusBlocked},
		{"index out of bounds: the len is 0 but the index is 0", StatusFail},
	} {
		got := convictOutput(Result{Step: step}, step, strings.Split(panicked+test.Says, "\n"), 101)
		if got.Status != test.Want {
			t.Errorf("%q: got %s, want %s: %s", test.Says, got.Status, test.Want, got.Detail)
		}
	}
}

// TestCloudShellTutorial checks that a program a Cloud Shell tutorial takes for
// granted convicts nothing there, and still does on any other page.
func TestCloudShellTutorial(t *testing.T) {
	t.Parallel()
	const page = "# Tour\n\n%s\n\n```sh\nskaffold dev --default-repo=gcr.io/$(gcloud config get-value project)\n```\n"
	for _, test := range []struct {
		Tag  string
		Want Status
	}{
		{"<walkthrough-tutorial-duration duration=15></walkthrough-tutorial-duration>", StatusBlocked},
		{"This is a walkthrough-style page.", StatusFail},
	} {
		plan := kplan.BuildPlan("skaffold", "", strings.Replace(page, "%s", test.Tag, 1),
			[]string{"skaffold"}, nil, nil, nil)
		key := plan.Steps[0].ID + ":0"
		run, _, _ := buildOutcomes(plan, map[string]lineOutcome{key: {code: 1,
			output: "bash: line 1: gcloud: command not found\nno skaffold.yaml here"}},
			map[string]bool{}, true, false, map[string]bool{"skaffold": true}, time.Minute)
		if got := run.Steps[0].Lines[0]; got.Status != test.Want {
			t.Errorf("%q: got %s, want %s: %s", test.Tag, got.Status, test.Want, got.Detail)
		}
	}
}

// TestOneOfSettings checks that a message offering a choice of settings is met
// by the one the document sets.
func TestOneOfSettings(t *testing.T) {
	t.Parallel()
	const choice = "Please set an Auth method or specify one of the following environment variables before running: " +
		"GEMINI_API_KEY, GOOGLE_GENAI_USE_VERTEXAI, GOOGLE_GENAI_USE_GCA"
	tests := []struct {
		Line string
		Docs []string
		Want string
	}{
		{choice, []string{"GEMINI_API_KEY"}, ""},
		{choice, []string{"OTHER_KEY"}, "GEMINI_API_KEY"},
		{"please set TOOL_KEY and TOOL_URL", []string{"TOOL_KEY"}, "TOOL_URL"},
		{"TOOL_URL is required, with one of TOOL_KEY, TOOL_TOKEN", []string{"TOOL_URL"}, "TOOL_KEY"},
	}
	for _, test := range tests {
		docs := map[string]bool{}
		for _, d := range test.Docs {
			docs[d] = true
		}
		if got := undocumentedSetting([]string{test.Line}, docs); got != test.Want {
			t.Errorf("%q with %v: got %q, want %q", test.Line, test.Docs, got, test.Want)
		}
	}
}

// TestReadersHost checks that a host named for the reader convicts nothing.
func TestReadersHost(t *testing.T) {
	t.Parallel()
	for host, want := range map[string]Status{"your-app.com": StatusBlocked, "api.example.com": StatusBlocked, "img9.bcyimg.com": StatusFail} {
		o := lineOutcome{code: 6, output: "curl: (6) Could not resolve host: " + host}
		lr := classifyLineResult(lineResult{Cmd: "curl https://" + host + "/x"}, kplan.PlanLine{}, o, false, nil, time.Minute)
		if lr.Status != want {
			t.Errorf("%s: got %s, want %s: %s", host, lr.Status, want, lr.Detail)
		}
	}
}

// TestGobinStaysHome checks that a Makefile's own GOBIN does not reach go
// through kibble's session.
func TestGobinStaysHome(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("make"); err != nil {
		t.Skip("no make")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "Makefile"), []byte("GOBIN := go\nx:\n\t@echo \"[$$GOBIN]\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	script, _ := sessionScript(&kplan.Plan{}, 1, 1)
	from := strings.Index(script, "export -n GOBIN")
	to := strings.Index(script, "export PATH=")
	if from < 0 || to < from {
		t.Fatal("the session does not set GOBIN as expected")
	}
	cmd := exec.Command("bash", "-c", script[from:to]+"make -s x")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOBIN=/image/bin")
	out, err := cmd.CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "[]" {
		t.Errorf("make saw %q, %v, want an empty GOBIN", out, err)
	}
}
