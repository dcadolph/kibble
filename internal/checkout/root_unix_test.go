//go:build !windows

package checkout

import (
	"errors"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// TestReadPipe checks that a named pipe, reached by name or through a link, is
// refused and not opened, since opening one nobody writes to never returns.
func TestReadPipe(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "guide.md"), 0o600); err != nil {
		t.Fatal(err)
	}
	link(t, dir, "guide.md", "linked.md")
	for testNum, name := range []string{"guide.md", "linked.md"} {
		errs := make(chan error, 2)
		go func() {
			_, err := ReadFile(dir, name)
			errs <- err
			f, err := Open(dir, name)
			if err == nil {
				_ = f.Close()
			}
			errs <- err
		}()
		for _, call := range []string{"ReadFile", "Open"} {
			select {
			case err := <-errs:
				var stray *StrayError
				if !errors.As(err, &stray) || !errors.Is(err, ErrNotRegular) || stray.Reason() != "is not a regular file" {
					t.Errorf("test %d: %s(%q) err = %v, want %v", testNum, call, name, err, ErrNotRegular)
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("test %d: %s(%q) did not return", testNum, call, name)
			}
		}
	}
}
