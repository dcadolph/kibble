package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dcadolph/kibble/internal/evidence"
	kplan "github.com/dcadolph/kibble/internal/plan"
)

// answers stands in for a resolver. Each name has the errors its lookups give,
// in order, the last one for every look after it. A nil error is an address.
type answers struct {
	mu    sync.Mutex
	by    map[string][]error
	asked map[string]int
}

// LookupHost gives a name's next answer.
func (a *answers) LookupHost(_ context.Context, host string) ([]string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	name, ok := strings.CutSuffix(host, ".")
	if !ok {
		return nil, errors.New("the search domains were not kept out")
	}
	errs := a.by[name]
	if len(errs) == 0 {
		return []string{"192.0.2.1"}, nil
	}
	i := min(a.asked[name], len(errs)-1)
	a.asked[name]++
	if errs[i] != nil {
		return nil, errs[i]
	}
	return []string{"192.0.2.1"}, nil
}

// TestConfirmHosts checks which second looks leave a dead host convicted.
func TestConfirmHosts(t *testing.T) {
	t.Parallel()
	gone := &net.DNSError{Err: "no such host", IsNotFound: true}
	fails := &net.DNSError{Err: "server misbehaving", IsTemporary: true}
	slow := &net.DNSError{Err: "i/o timeout", IsTimeout: true, IsTemporary: true}
	const host = "cdn.tool.dev"
	tests := []struct {
		Name    string
		Host    []error
		Control []error
		Want    Status
	}{
		{"it is there", []error{nil}, nil, StatusBlocked},
		{"it does not exist", []error{gone}, nil, StatusFail},
		{"its servers fail every time", []error{fails}, nil, StatusFail},
		{"its servers failed for a moment", []error{fails, nil}, nil, StatusBlocked},
		{"missing for a moment", []error{gone, nil}, nil, StatusBlocked},
		{"two different answers", []error{fails, gone}, nil, StatusBlocked},
		{"no answer in time", []error{slow}, nil, StatusBlocked},
		{"no resolver error at all", []error{errors.New("offline")}, nil, StatusBlocked},
		{"the resolver finds nothing", []error{gone}, []error{gone}, StatusBlocked},
	}
	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			t.Parallel()
			detail := "exited 6: a host the docs give does not resolve: curl: (6) Could not resolve host: " + host
			results := []Result{
				{Status: StatusFail, Detail: detail, sig: evidence.DNSTypo, Step: InstallStep{Raw: "curl https://" + host + "/x"}},
				{Status: StatusFail, Detail: detail, Step: InstallStep{Kind: "example"}, example: &exampleRun{Steps: []exampleStep{{
					Lines: []lineResult{{Cmd: "curl https://" + host + "/x", Status: StatusFail, Detail: detail, sig: evidence.DNSTypo},
						{Cmd: "tool", Status: StatusVerified}},
				}}}},
			}
			find := &answers{by: map[string][]error{host: test.Host, controlHost: test.Control}, asked: map[string]int{}}
			confirmHosts(context.Background(), results, find, make([]time.Duration, 3))
			line := results[1].example.Steps[0].Lines[0]
			if results[0].Status != test.Want || line.Status != test.Want {
				t.Errorf("install %s, line %s, want %s: %s", results[0].Status, line.Status, test.Want, line.Detail)
			}
			if test.Want == StatusBlocked && results[1].Status != StatusVerified {
				t.Errorf("the run still reads %s: %s", results[1].Status, results[1].Detail)
			}
		})
	}
}

// TestConfirmHostsKeepsTheRun checks that a second look changes only what the
// dead host decided: a session with a verdict of its own keeps it, and so do
// the notes beside the summary.
func TestConfirmHostsKeepsTheRun(t *testing.T) {
	t.Parallel()
	const host = "cdn.tool.dev"
	run := func() *exampleRun {
		return &exampleRun{Steps: []exampleStep{{Lines: []lineResult{
			{Cmd: "curl https://" + host + "/x", Status: StatusFail, sig: evidence.DNSTypo,
				Detail: "exited 6: a host the docs give does not resolve: curl: (6) Could not resolve host: " + host},
			{Cmd: "tool", Status: StatusVerified},
		}}}}
	}
	failed := run()
	_, detail := summarize(failed)
	const died = "the container ended before the session finished"
	results := []Result{
		{Status: StatusFail, Detail: "built from the checkout; " + detail + "; package install failed", example: failed},
		{Status: StatusError, Detail: died, example: run()},
	}
	confirmHosts(context.Background(), results, &answers{asked: map[string]int{}}, make([]time.Duration, 3))
	want := "built from the checkout; 1 lines ran, 0 skipped, 1 blocked; package install failed"
	if results[0].Status != StatusVerified || results[0].Detail != want {
		t.Errorf("got %s %q, want VERIFIED %q", results[0].Status, results[0].Detail, want)
	}
	if results[1].Status != StatusError || results[1].Detail != died {
		t.Errorf("the dead session reads %s %q", results[1].Status, results[1].Detail)
	}
	if got := results[1].example.Steps[0].Lines[0].Status; got != StatusBlocked {
		t.Errorf("the dead session's line reads %s, want BLOCKED", got)
	}
}

// TestConfirmHostsLimit checks that a run asks for each name once over, for no
// more than ten names, and that a name past the limit blocks its line.
func TestConfirmHostsLimit(t *testing.T) {
	t.Parallel()
	gone := &net.DNSError{Err: "no such host", IsNotFound: true}
	find := &answers{by: map[string][]error{}, asked: map[string]int{}}
	var results []Result
	for i := range maxHosts + 1 {
		host := fmt.Sprintf("h%d.tool.dev", i)
		find.by[host] = []error{gone}
		for range 2 {
			results = append(results, Result{Status: StatusFail, sig: evidence.DNSTypo,
				Detail: "curl: (6) Could not resolve host: " + host, Step: InstallStep{Raw: "curl https://" + host + "/x"}})
		}
	}
	confirmHosts(context.Background(), results, find, make([]time.Duration, 3))
	for i, r := range results {
		want := StatusFail
		if i/2 >= maxHosts {
			want = StatusBlocked
		}
		if r.Status != want {
			t.Errorf("result %d reads %s, want %s", i, r.Status, want)
		}
	}
	if len(find.asked) != maxHosts || find.asked["h0.tool.dev"] != 2 {
		t.Errorf("asked for %d names, the first one %d times", len(find.asked), find.asked["h0.tool.dev"])
	}
}

// TestBothEnds checks that a refusal at either end of a long output convicts,
// and that a long output alone does not.
func TestBothEnds(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("Compiling a crate\n", 500)
	refusal := "error: unexpected argument '--bad' found\n"
	tests := []struct {
		Name, Out string
		Want      Status
	}{
		{"at the start", refusal + long, StatusFail},
		{"at the end", long + refusal, StatusFail},
		{"only long", long + "A tool that saves tokens\nUsage: tool [COMMAND]\n", StatusBlocked},
	}
	for _, test := range tests {
		t.Run(test.Name, func(t *testing.T) {
			t.Parallel()
			o := lineOutcome{code: 2, tools: []string{"tool"}}
			o.output, o.truncated = bothEnds(strings.Split(test.Out, "\n"))
			if !o.truncated {
				t.Fatal("the output was not cut")
			}
			lr := classifyLineResult(lineResult{Cmd: "tool run --bad"}, kplan.PlanLine{}, o, false, nil, lineTimeout)
			if lr.Status != test.Want {
				t.Errorf("got %s, want %s: %s", lr.Status, test.Want, lr.Detail)
			}
		})
	}
}

// ageRefusal is what age-keygen prints for a flag it does not have.
const ageRefusal = `flag provided but not defined: -kibble-no-such-flag
Usage:
    age-keygen [-pq] [-o OUTPUT]

Options:
    -pq                       Generate a post-quantum key pair.

When generating a key, if the output is not going to a terminal, the public key
is printed to standard error. If OUTPUT already exists, it is not overwritten.
`

// TestGivenPrograms checks that a program the install brought beside the tool
// answers for the document whatever else it printed, and one it did not bring
// leaves the excuse standing.
func TestGivenPrograms(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		Given map[string]bool
		Want  Status
	}{
		{map[string]bool{"age-keygen": true}, StatusFail},
		{nil, StatusBlocked},
	} {
		o := lineOutcome{code: 2, output: "not logged in\n" + ageRefusal, tools: []string{"age"}, given: test.Given}
		lr := classifyLineResult(lineResult{Cmd: "age-keygen --kibble-no-such-flag -y key.txt > recipient.txt"},
			kplan.PlanLine{}, o, false, nil, lineTimeout)
		if lr.Status != test.Want {
			t.Errorf("given %v: got %s, want %s: %s", test.Given, lr.Status, test.Want, lr.Detail)
		}
	}
}

// TestGivenNow checks which programs count as brought by the install: one with a
// new name, and one that takes the place of a copy already in the image.
func TestGivenNow(t *testing.T) {
	t.Parallel()
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	image, install := t.TempDir(), t.TempDir()
	had := filepath.Join(t.TempDir(), "had")
	script := `add() { printf '#!/bin/sh\n' > "$1" && chmod +x "$1"; }
add "$1/kibble-old"; add "$1/kibble-kept"
export PATH="$2:$1:$PATH"
` + programsNow + ` > "$3"
add "$2/kibble-old"; add "$2/kibble-new"
` + strings.ReplaceAll(givenNow, "/tmp/kibble-had", `"$3"`)
	out, err := exec.Command(bash, "-c", script, "bash", image, install, had).CombinedOutput()
	if err != nil {
		t.Fatalf("bash: %v: %s", err, out)
	}
	if got, want := strings.TrimSpace(string(out)), "KIBBLE-GIVES kibble-new kibble-old"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

// TestHelpIsNoEvent checks that age-keygen's own help excuses nothing, even
// where kibble does not know that the install brought the program.
func TestHelpIsNoEvent(t *testing.T) {
	t.Parallel()
	o := lineOutcome{code: 2, output: ageRefusal, tools: []string{"age"}}
	lr := classifyLineResult(lineResult{Cmd: "age-keygen --kibble-no-such-flag -y key.txt > recipient.txt"},
		kplan.PlanLine{}, o, false, nil, lineTimeout)
	if lr.Status != StatusFail {
		t.Errorf("got %s, want FAIL: %s", lr.Status, lr.Detail)
	}
}

// TestHelpToTheEnd checks how far a refusal's help reaches.
func TestHelpToTheEnd(t *testing.T) {
	t.Parallel()
	after := ageRefusal + "fatal: not logged in\n"
	tests := []struct {
		Name, Cmd, Out string
		Want           bool
	}{
		{"one command", "age-keygen --x", ageRefusal, false},
		{"a second command speaks after it", "age-keygen --x; other push", after, true},
		{"an event before the usage", "tool --x", "OUTPUT already exists\n" + ageRefusal, true},
		{"usage with no refusal", "tool", "Usage:\n  tool\n\nOUTPUT already exists\n", true},
	}
	for _, test := range tests {
		said := withoutHelp(test.Cmd, test.Out)
		if got := strings.Contains(said, "already exists") || strings.Contains(said, "not logged in"); got != test.Want {
			t.Errorf("%s: an event is left: %t, want %t in %q", test.Name, got, test.Want, said)
		}
	}
}
