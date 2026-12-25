//go:build !windows

package main

import (
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
	"time"
)

// TestPipeDocument checks that a page that is a named pipe is reported and not
// opened, and that the rest of the checkout is still planned.
func TestPipeDocument(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "docs"), 0o750); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "init", "-q")
	writeRepoFile(t, dir, "README.md", "# P\n\n```sh\nnpm install -g demo\n```\n\n```sh\ndemo run\n```\n")
	writeRepoFile(t, dir, "docs/other.md", "# O\n\n```sh\ndemo other\n```\n")
	if err := syscall.Mkfifo(filepath.Join(dir, "docs", "guide.md"), 0o600); err != nil {
		t.Fatal(err)
	}
	type result struct {
		notes []string
		plans int
	}
	done := make(chan result, 1)
	go func() {
		steps, plans, _ := collect([]string{dir}, true, false)
		r := result{plans: len(plans)}
		for _, s := range steps {
			r.notes = append(r.notes, s.gateNotes...)
		}
		done <- r
	}()
	select {
	case r := <-done:
		if want := "docs/guide.md is not a regular file. It was not read."; r.plans != 1 || !slices.Contains(r.notes, want) {
			t.Errorf("got %d plans and notes %q, want one plan and %q", r.plans, r.notes, want)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("planning a checkout that holds a named pipe did not return")
	}
}
