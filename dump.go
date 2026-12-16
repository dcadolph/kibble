package main

import (
	"fmt"
	"os"
	"path/filepath"
)

// dumpEnv names the environment variable that, set to a directory, makes
// kibble keep each container run's script and full output there.
const dumpEnv = "KIBBLE_DUMP"

// dumpRun writes a container run's script and output to the directory dumpEnv
// names, as prefix.sh and prefix.out. A verdict's detail keeps one line, and
// this keeps the rest for whoever checks the verdict. Nothing is written when
// the variable is unset, and a write that fails is reported on stderr without
// touching the verdict.
func dumpRun(prefix, script string, out []byte) {
	dir := os.Getenv(dumpEnv)
	if dir == "" {
		return
	}
	err := os.MkdirAll(dir, 0o750)
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, prefix+".sh"), []byte(script), 0o600)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(dir, prefix+".out"), out, 0o600)
	}
	if err != nil {
		fmt.Fprintf(os.Stderr, "kibble: could not keep the run's output: %v\n", err)
	}
}
