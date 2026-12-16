package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestDumpRun checks that a set KIBBLE_DUMP keeps the script and the whole
// output, creating the directory, and that an unset one writes nothing.
func TestDumpRun(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dump", "repo")
	t.Setenv(dumpEnv, dir)
	dumpRun("git-clone-kibble-1", "make install\n", []byte("line one\nline two\n"))
	for name, want := range map[string]string{
		"git-clone-kibble-1.sh":  "make install\n",
		"git-clone-kibble-1.out": "line one\nline two\n",
	} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		if diff := cmp.Diff(want, string(got)); diff != "" {
			t.Errorf("%s mismatch (-want +got):\n%s", name, diff)
		}
	}

	t.Setenv(dumpEnv, "")
	dumpRun("git-clone-kibble-2", "make install\n", []byte("out\n"))
	if _, err := os.Stat(filepath.Join(dir, "git-clone-kibble-2.out")); !os.IsNotExist(err) {
		t.Errorf("unset %s wrote output: stat err = %v", dumpEnv, err)
	}
}
