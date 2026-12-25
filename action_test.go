package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"gopkg.in/yaml.v3"
)

// actionRunScript returns the shell script of the action's Run kibble step.
func actionRunScript(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("action.yml")
	if err != nil {
		t.Fatalf("read action.yml: %v", err)
	}
	var action struct {
		Runs struct {
			Steps []struct {
				Name string `yaml:"name"`
				Run  string `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"runs"`
	}
	if err := yaml.Unmarshal(raw, &action); err != nil {
		t.Fatalf("parse action.yml: %v", err)
	}
	for _, s := range action.Runs.Steps {
		if s.Name == "Run kibble" {
			if strings.Contains(s.Run, "${{") {
				t.Fatalf("Run kibble interpolates an expression into shell source:\n%s", s.Run)
			}
			return s.Run
		}
	}
	t.Fatal("action.yml has no Run kibble step")
	return ""
}

// TestActionEmptyExit checks that the action passes the job with a warning
// when kibble exits 3, fails it on exit 3 only with fail-on-empty, and passes
// every other code through unchanged, with the caller's args split into
// words and the repo path kept whole.
func TestActionEmptyExit(t *testing.T) {
	t.Parallel()
	script := actionRunScript(t)
	tests := []struct {
		Code        string
		FailOnEmpty string
		SendIgnored string
		WantCode    int
		WantWarning bool
	}{
		// Test 0: nothing tested, default input, passes with a warning.
		{Code: "3", FailOnEmpty: "false", WantCode: 0, WantWarning: true},
		// Test 1: nothing tested, fail-on-empty set, keeps exit 3.
		{Code: "3", FailOnEmpty: "true", WantCode: 3},
		// Test 2: a failed run still fails whatever the input says.
		{Code: "1", FailOnEmpty: "false", WantCode: 1},
		// Test 3: a usage error still fails.
		{Code: "2", FailOnEmpty: "false", WantCode: 2},
		// Test 4: a passing run passes with no warning.
		{Code: "0", FailOnEmpty: "true", WantCode: 0},
		// Test 5: send-ignored reaches kibble as its flag.
		{Code: "0", FailOnEmpty: "false", SendIgnored: "true", WantCode: 0},
		// Test 6: any other value of send-ignored does not.
		{Code: "0", FailOnEmpty: "false", SendIgnored: "false", WantCode: 0},
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			argsFile := filepath.Join(dir, "args")
			stub := "#!/bin/sh\nprintf '%s\\n' \"$@\" > " + argsFile + "\nexit " + test.Code + "\n"
			if err := os.WriteFile(filepath.Join(dir, "kibble"), []byte(stub), 0o755); err != nil {
				t.Fatalf("write stub: %v", err)
			}
			// GitHub runs a composite step's bash with these flags.
			cmd := exec.Command("bash", "--noprofile", "--norc", "-eo", "pipefail", "-c", script)
			cmd.Env = []string{
				"PATH=" + dir + string(os.PathListSeparator) + os.Getenv("PATH"),
				"KIBBLE_ARGS=-strict  -json",
				"KIBBLE_REPO=my repo",
				"FAIL_ON_EMPTY=" + test.FailOnEmpty,
				"SEND_IGNORED=" + test.SendIgnored,
			}
			out, err := cmd.CombinedOutput()
			code := 0
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				code = exitErr.ExitCode()
			} else if err != nil {
				t.Fatalf("run script: %v", err)
			}
			if code != test.WantCode {
				t.Errorf("exit %d, want %d; output:\n%s", code, test.WantCode, out)
			}
			gotWarning := strings.Contains(string(out), "::warning ")
			if gotWarning != test.WantWarning {
				t.Errorf("warning %v, want %v; output:\n%s", gotWarning, test.WantWarning, out)
			}
			args, err := os.ReadFile(argsFile)
			if err != nil {
				t.Fatalf("read args: %v", err)
			}
			want := []string{"-strict", "-json", "my repo"}
			if test.SendIgnored == "true" {
				want = []string{"-strict", "-json", "-send-ignored", "my repo"}
			}
			got := strings.Split(strings.TrimSuffix(string(args), "\n"), "\n")
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("args mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
