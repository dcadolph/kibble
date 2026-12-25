package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"

	"github.com/dcadolph/kibble/internal/sandbox"
	"github.com/dcadolph/kibble/internal/util"
)

// startMarker is printed once a container holds its whole script, just before
// the script runs. Output without it came from a session that never began.
const startMarker = "KIBBLE-START"

// scriptDir is where a container keeps the script kibble gives it.
const scriptDir = "/tmp/kibble-session"

// errNotStarted reports a container that never began its script, which is a
// failure of kibble or of Docker and says nothing about the document.
var errNotStarted = errors.New("kibble could not start the script in its container")

// containerRun is one script to run in a fresh container.
type containerRun struct {
	// kind names the step, for the dump kept under dumpEnv.
	kind string
	// image is the image the container starts from.
	image string
	// flags are docker run flags beyond the ones every container carries.
	flags []string
	// script is the bash script to run.
	script string
	// tree writes what the script reads from standard input, nil for nothing.
	tree func(io.Writer) error
}

// run starts the container and returns what it printed. The error wraps
// [errNotStarted] when the script never began.
//
// The script goes in on standard input, ahead of the tree. As an argument it
// was refused by Linux once it passed 128 KB, so a repository with enough
// documented lines never got a container.
func (c containerRun) run(ctx context.Context) ([]byte, error) {
	name := sandbox.Name()
	args := append([]string{"run", "--rm", "-i", "--name", name}, c.flags...)
	args = append(args, sandbox.Args()...)
	args = append(args, c.image, "bash", "-c", scriptLoader(len(c.script)))
	cmd := exec.CommandContext(ctx, sandbox.Bin(), args...)
	cmd.Cancel = sandbox.RemoveFunc(cmd, name)
	// Streamed rather than buffered. Holding the whole archive in memory is
	// what kept the size cap small enough to exclude ordinary projects.
	pr, pw := io.Pipe()
	go func() {
		_, err := io.WriteString(pw, c.script)
		if err == nil && c.tree != nil {
			err = c.tree(pw)
		}
		_ = pw.CloseWithError(err)
	}()
	defer func() { _ = pr.Close() }()
	cmd.Stdin = pr
	out, err := cmd.CombinedOutput()
	dumpRun(c.kind+"-"+name, c.script, out)
	return started(out, err)
}

// scriptLoader returns the command that reads a script of size bytes off the
// front of standard input and runs it, leaving the rest of the input to the
// script. A script that arrives short is not run. Bash reads it rather than
// head, because busybox's head reads ahead and swallows the front of the tree,
// and in the C locale, where a character is a byte. The file is named bash
// because bash starts its error messages with the script's name, and the
// verdict rules read those messages.
func scriptLoader(size int) string {
	return fmt.Sprintf(`mkdir -p %[1]s && cd %[1]s && `+
		`(LC_ALL=C; IFS= read -r -d '' -N %[2]d s; printf '%%s' "$s" > bash) && `+
		`[ "$(wc -c < bash)" -eq %[2]d ] && printf '\n%[3]s\n' && exec bash bash`,
		scriptDir, size, startMarker)
}

// started takes the start marker out of a container's output. Without one it
// returns an error that wraps [errNotStarted] and gives the last thing printed,
// which is Docker's own reason when it has one.
func started(out []byte, err error) ([]byte, error) {
	before, after, ok := bytes.Cut(out, []byte("\n"+startMarker+"\n"))
	if ok {
		return append(append(before[:len(before):len(before)], '\n'), after...), err
	}
	why := lastLine(strings.Split(strings.TrimSpace(stripANSI(string(out))), "\n"))
	if why == "" && err != nil {
		why = err.Error()
	}
	if why == "" {
		return out, errNotStarted
	}
	return out, fmt.Errorf("%w: %s", errNotStarted, util.Truncate(why, 160))
}
