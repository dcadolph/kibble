package checkout

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// cloneTimeout bounds the copy of a checkout's history, which reads every
// commit behind HEAD.
const cloneTimeout = 5 * time.Minute

// ErrClone reports a checkout whose history could not be copied, so there is
// nothing a source build may be sent.
var ErrClone = errors.New("git could not copy the checkout's history")

// CloneHead copies the history of the checkout at dir into a new directory and
// returns that directory, which holds one bare repository named .git. The
// caller removes it.
//
// The checkout's own object store holds more than its project: a stash made
// with -a keeps ignored files as objects, and private branches and dropped
// commits stay beside it. A clone is made of what HEAD and the tags on its
// history reach, and of nothing else.
func CloneHead(ctx context.Context, dir string) (string, error) {
	src, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrClone, err)
	}
	// Git given a directory with no repository in it tries the same name with
	// .git added, which is somebody else's repository.
	if !exists(filepath.Join(src, ".git")) {
		return "", fmt.Errorf("%w: no .git in the checkout", ErrClone)
	}
	tmp, err := os.MkdirTemp("", "kibble-source-")
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrClone, err)
	}
	ctx, cancel := context.WithTimeout(ctx, cloneTimeout)
	defer cancel()
	// The source is a path and not a file:// address, which git would decode
	// percent signs in. Without --no-local a path is copied object store and
	// all. The empty template and hooks path keep the host's hooks from running.
	cmd := exec.CommandContext(ctx, "git", "-c", "core.hooksPath=", "-c", "protocol.file.allow=always",
		"clone", "--quiet", "--bare", "--single-branch", "--no-local", "--no-reject-shallow", "--template=",
		"--", src, filepath.Join(tmp, ".git"))
	cmd.Env = append(withoutRepoEnv(os.Environ()), "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0")
	cmd.WaitDelay = time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		_ = os.RemoveAll(tmp)
		if ctx.Err() != nil {
			return "", fmt.Errorf("%w: %w", ErrClone, ctx.Err())
		}
		return "", fmt.Errorf("%w: %w: %s", ErrClone, err, gitReason(stderr.String()))
	}
	return tmp, nil
}

// gitReason returns the line of git's error output that says why it failed:
// the first fatal one, or the first line when none is.
func gitReason(stderr string) string {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	for _, line := range lines {
		if strings.HasPrefix(line, "fatal: ") {
			return line
		}
	}
	return lines[0]
}
