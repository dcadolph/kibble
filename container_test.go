package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	kplan "github.com/dcadolph/kibble/internal/plan"
	"github.com/dcadolph/kibble/internal/sandbox"
)

// TestStarted checks that the start marker is taken out of a container's
// output, and that output without one is an error naming the last thing said.
func TestStarted(t *testing.T) {
	t.Parallel()
	exit := errors.New("exit status 255")
	tests := []struct {
		Out       string
		Err       error
		Want      string
		WantError string
	}{{ // Test 0: what Docker printed while pulling stays ahead of the script's output.
		Out: "pulling\n\nKIBBLE-START\nhello\n", Want: "pulling\n\nhello\n",
	}, { // Test 1: the script's own exit error is passed through.
		Out: "\nKIBBLE-START\nhello\n", Err: exit, Want: "\nhello\n", WantError: "exit status 255",
	}, { // Test 2: no marker, with a reason printed.
		Out: "exec /bin/bash: argument list too long\n", Err: exit,
		Want:      "exec /bin/bash: argument list too long\n",
		WantError: errNotStarted.Error() + ": exec /bin/bash: argument list too long",
	}, { // Test 3: no marker and nothing printed.
		Err: exit, WantError: errNotStarted.Error() + ": exit status 255",
	}, { // Test 4: a container that says nothing and exits cleanly still never started.
		WantError: errNotStarted.Error(),
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			out, err := started([]byte(test.Out), test.Err)
			got := ""
			if err != nil {
				got = err.Error()
			}
			if diff := cmp.Diff(test.WantError, got); diff != "" {
				t.Errorf("error mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.Want, string(out)); diff != "" {
				t.Errorf("output mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestNotStartedIsKibbles checks that a container that never began reads as
// kibble's own error for every kind of step, with no document line blamed.
func TestNotStartedIsKibbles(t *testing.T) {
	t.Setenv("KIBBLE_DOCKER", "/usr/bin/false")
	runner := &DockerRunner{Image: "debian:stable-slim", Timeout: time.Second, BrewInstall: true}
	plan := &kplan.Plan{Repo: "repo", Installs: []kplan.PlanInstall{{Cmd: "true"}},
		Steps: []kplan.PlanStep{{ID: "b1", Lines: []kplan.PlanLine{{Cmd: "echo hi"}}}}}
	for _, step := range []InstallStep{
		{Repo: "repo", Kind: "example", Run: true, plan: plan, dir: t.TempDir()},
		{Repo: "repo", Kind: "go-install", Run: true, Module: "example.com/x@latest", Binary: "x"},
		{Repo: "repo", Kind: "brew", Run: true, Module: "x"},
	} {
		res := runner.Run(context.Background(), step)
		if res.Status != StatusError || !strings.Contains(res.Detail, errNotStarted.Error()) {
			t.Errorf("%s: %s %q, want %s naming kibble", step.Kind, res.Status, res.Detail, StatusError)
		}
		if res.example != nil {
			t.Errorf("%s: lines were given verdicts", step.Kind)
		}
	}
}

// TestDockerTreeFollowsScript checks that what follows the script reaches it
// whole, in an image with GNU tools and in one with busybox.
func TestDockerTreeFollowsScript(t *testing.T) {
	if os.Getenv("KIBBLE_INTEGRATION") == "" {
		t.Skip("set KIBBLE_INTEGRATION=1 to run container tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := sandbox.Available(ctx); err != nil {
		t.Skipf("docker is not reachable: %v", err)
	}
	tree := strings.Repeat("a\x00é", 5000)
	for _, image := range []string{"debian:stable-slim", "bash:5"} {
		out, err := containerRun{
			kind: "test", image: image, script: "# café\nwc -c\n",
			tree: func(w io.Writer) error { _, err := io.WriteString(w, tree); return err },
		}.run(ctx)
		if err != nil {
			t.Errorf("%s: %v: %s", image, err, out)
			continue
		}
		if got, want := strings.TrimSpace(string(out)), fmt.Sprint(len(tree)); !strings.HasSuffix(got, want) {
			t.Errorf("%s: the script read %q, want %s bytes", image, got, want)
		}
	}
}

// TestDockerShortScript checks that a script cut off on its way in is never
// run, since half a script could settle lines it did not finish.
func TestDockerShortScript(t *testing.T) {
	if os.Getenv("KIBBLE_INTEGRATION") == "" {
		t.Skip("set KIBBLE_INTEGRATION=1 to run container tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := sandbox.Available(ctx); err != nil {
		t.Skipf("docker is not reachable: %v", err)
	}
	const script = "echo ran\n"
	cmd := exec.CommandContext(ctx, sandbox.Bin(), "run", "--rm", "-i", "debian:stable-slim",
		"bash", "-c", scriptLoader(len(script)+1))
	cmd.Stdin = strings.NewReader(script)
	out, err := cmd.CombinedOutput()
	if strings.Contains(string(out), "ran") {
		t.Errorf("a short script ran: %q", out)
	}
	if _, err = started(out, err); !errors.Is(err, errNotStarted) {
		t.Errorf("error = %v, want %v", err, errNotStarted)
	}
}
