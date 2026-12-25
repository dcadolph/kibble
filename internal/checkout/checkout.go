// Package checkout decides which files of a checkout may leave the host.
//
// A session runs commands a document wrote, with the network open, so what it
// is sent is the boundary that keeps a developer's own files out of reach. Git
// already knows which files belong to the project and which the owner set
// aside, so git is asked once per run, and the planner, the archive, and the
// report all read the one answer.
package checkout

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// listTimeout bounds one git call, so a checkout on a stalled disk cannot hold
// a run forever.
const listTimeout = 2 * time.Minute

// gitlinkMode is the index mode of a submodule, whose entry names a directory
// and not a file.
const gitlinkMode = "160000"

// ErrList reports a git checkout whose files could not be listed, so nothing
// says which of them its owner ignores.
var ErrList = errors.New("git could not list the checkout's files")

// errOuter reports a directory whose only repository is one above it that
// tracks nothing in it.
var errOuter = errors.New("the repository above tracks nothing here")

// Listing is what a session may receive from one checkout, and what was left
// out of it.
type Listing struct {
	// Dir is the checkout on the host.
	Dir string
	// Git reports that git answered. Without it every file is carried but the
	// ones named like a secret.
	Git bool
	// TrackedOnly reports that git would not answer for a checkout and its
	// index did, so only tracked files are carried.
	TrackedOnly bool
	// Ignored are the paths git ignores, a wholly ignored directory once and
	// with a trailing slash.
	Ignored []string
	// Secrets are the files left out for their names alone.
	Secrets []string
	// Unlisted are nested repositories git would not list, left out whole.
	Unlisted []string
	// Included are the files the configuration named that are carried.
	Included []string
	// Refused are the files the configuration named that need the run's leave,
	// which it did not give.
	Refused []string
	// Absent are the files the configuration named that are not there to carry.
	Absent []string
	// Err is why no file may be sent, nil when some may.
	Err error
	// carried holds what is sent.
	carried Set
	// tracked holds the part of carried that git tracks.
	tracked Set
	// included holds Included and the directories above each.
	included Set
}

// Options is what a run asks of a listing beyond what git answers.
type Options struct {
	// Include names files the repository's configuration asks for.
	Include []string
	// SendIgnored carries an included file although git ignores it or its name
	// says it holds a secret. The configuration is part of the checkout, so
	// whoever wrote it cannot give this leave.
	SendIgnored bool
	// Skip holds directory names the caller never sends, whose untracked
	// contents are left unread.
	Skip map[string]bool
}

// List asks git which files of the checkout at dir a session may receive: the
// ones git tracks, and the untracked ones it does not ignore and whose names
// do not say they hold a secret.
func List(dir string, opts Options) *Listing {
	l := &Listing{Dir: dir, carried: newSet(), tracked: newSet(), included: newSet()}
	if dir == "" {
		return l
	}
	err := l.ask("", true, opts.Skip)
	switch {
	case err == nil:
		l.Git = true
	case errors.Is(err, errOuter) || !insideCheckout(dir):
		// Either git knows no repository here, or the one it found is an
		// outer repository that tracks nothing under dir, as a home directory
		// kept in git does. That one's ignore rules are not this project's.
		l.reset()
		l.walkSecrets(opts.Skip)
	default:
		l.reset()
		set := Tracked(dir)
		if len(set.Files) == 0 {
			l.Err = fmt.Errorf("%w: %w", ErrList, err)
			return l
		}
		l.Git, l.TrackedOnly = true, true
		l.carried, l.tracked = set, set
	}
	l.include(opts.Include, opts.SendIgnored)
	for _, names := range [][]string{l.Ignored, l.Secrets, l.Unlisted} {
		sort.Strings(names)
	}
	return l
}

// reset drops everything a listing collected.
func (l *Listing) reset() {
	l.carried, l.tracked = newSet(), newSet()
	l.Ignored, l.Secrets, l.Unlisted = nil, nil, nil
}

// ask adds the files of the repository at sub, a path under the checkout and
// empty for the checkout itself. A submodule and an untracked repository inside
// the checkout are repositories of their own, so each is asked in turn. owned
// reports that the files sub tracks are the checkout's to publish, which an
// untracked repository's are not.
func (l *Listing) ask(sub string, owned bool, skip map[string]bool) error {
	dir := filepath.Join(l.Dir, filepath.FromSlash(sub))
	staged, err := lsFiles(dir, "--cached", "--stage")
	if err != nil {
		return err
	}
	if len(staged) == 0 && !exists(filepath.Join(dir, ".git")) {
		return errOuter
	}
	others, err := lsFiles(dir, "--others", "--exclude-standard")
	if err != nil {
		return err
	}
	ignored, err := lsFiles(dir, "--others", "--ignored", "--exclude-standard", "--directory")
	if err != nil {
		return err
	}
	for _, entry := range staged {
		meta, name, ok := strings.Cut(entry, "\t")
		if !ok {
			continue
		}
		name = path.Join(sub, name)
		switch {
		case strings.HasPrefix(meta, gitlinkMode):
			l.nested(name, owned, skip)
		case owned:
			l.tracked.add(name)
			l.carried.add(name)
		default:
			l.untracked(name, skip)
		}
	}
	for _, name := range others {
		nested := strings.HasSuffix(name, "/")
		name = path.Join(sub, name)
		if nested {
			l.nested(name, false, skip)
			continue
		}
		l.untracked(name, skip)
	}
	for _, name := range ignored {
		full := path.Join(sub, name)
		if strings.HasSuffix(name, "/") {
			full += "/"
		}
		l.Ignored = append(l.Ignored, full)
	}
	return nil
}

// nested adds the repository at sub. One with nothing checked out has nothing
// to add. One git will not answer for is left out and named, since nothing
// says which of its files are ignored.
func (l *Listing) nested(sub string, owned bool, skip map[string]bool) {
	dir := filepath.Join(l.Dir, filepath.FromSlash(sub))
	if entries, err := os.ReadDir(dir); err != nil || len(entries) == 0 {
		return
	}
	if !exists(filepath.Join(dir, ".git")) || l.ask(sub, owned, skip) != nil {
		l.Unlisted = append(l.Unlisted, sub+"/")
	}
}

// untracked adds a file git neither tracks nor ignores, unless its name says
// it holds a secret.
func (l *Listing) untracked(name string, skip map[string]bool) {
	for d := path.Dir(name); d != "."; d = path.Dir(d) {
		if skip[path.Base(d)] && !l.tracked.Dirs[d] {
			return
		}
	}
	if SecretName(name) {
		l.Secrets = append(l.Secrets, name)
		return
	}
	l.carried.add(name)
}

// walkSecrets names the files of a directory git knows nothing about that are
// left out for their names.
func (l *Listing) walkSecrets(skip map[string]bool) {
	_ = filepath.WalkDir(l.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != l.Dir && (skip[d.Name()] || d.Name() == ".git") {
				return filepath.SkipDir
			}
			return nil
		}
		if rel, err := filepath.Rel(l.Dir, p); err == nil && SecretName(rel) {
			l.Secrets = append(l.Secrets, filepath.ToSlash(rel))
		}
		return nil
	})
}

// include carries the named files. A name that reaches its file through a link
// is not carried, since the link may lead out of the checkout. A file kept out
// for what git says of it, or for its name, is carried only when sendIgnored is
// set.
func (l *Listing) include(names []string, sendIgnored bool) {
	for _, name := range names {
		name = path.Clean(name)
		if !plainFile(l.Dir, name) {
			l.Absent = append(l.Absent, name)
			continue
		}
		if !sendIgnored {
			// A secret in a directory the caller skips was never listed.
			if SecretName(name) && !l.tracked.Files[name] && l.Why(name) == "" {
				l.Secrets = append(l.Secrets, name)
			}
			if l.Why(name) != "" {
				l.Refused = append(l.Refused, name)
				continue
			}
		}
		l.included.add(name)
		l.carried.add(name)
		l.Included = append(l.Included, name)
		l.Ignored = slices.DeleteFunc(l.Ignored, func(s string) bool { return s == name })
		l.Secrets = slices.DeleteFunc(l.Secrets, func(s string) bool { return s == name })
	}
}

// Carries reports whether the entry at rel, a slash-separated path under the
// checkout, may be sent. A nil listing carries everything.
func (l *Listing) Carries(rel string, dir bool) bool {
	switch {
	case l == nil:
		return true
	case l.Err != nil:
		return false
	case !l.Git:
		return dir || l.included.Files[rel] || !SecretName(rel)
	case dir:
		return l.carried.Dirs[rel]
	}
	return l.carried.Files[rel]
}

// Kept reports whether the directory at rel is carried whatever it is named,
// because git tracks a file in it or the configuration named one.
func (l *Listing) Kept(rel string) bool {
	return l != nil && (l.tracked.Dirs[rel] || l.included.Dirs[rel])
}

// Whole reports whether the file at rel is source and not stray output, because
// git tracks it.
func (l *Listing) Whole(rel string) bool {
	return l != nil && l.tracked.Files[rel]
}

// Named reports whether the configuration named the file at rel.
func (l *Listing) Named(rel string) bool {
	return l != nil && l.included.Files[rel]
}

// Why says what kept the path at rel out of the session, in words that follow
// the path's name, or returns empty when nothing did.
func (l *Listing) Why(rel string) string {
	if l == nil {
		return ""
	}
	rel = path.Clean(rel)
	if l.included.Files[rel] || l.tracked.Files[rel] {
		return ""
	}
	switch {
	case slices.Contains(l.Secrets, rel):
		return "is named like a secret"
	case within(l.Ignored, rel):
		return "git ignores"
	case within(l.Unlisted, rel):
		return "is in a nested repository git could not list"
	case l.TrackedOnly && !l.Carries(rel, false) && plainFile(l.Dir, rel):
		return "git does not track"
	}
	return ""
}

// Withheld is Why with what came of it, or empty when the path at rel was not
// left out.
func (l *Listing) Withheld(rel string) string {
	why := l.Why(rel)
	if why == "" {
		return ""
	}
	return why + ", so it was not sent"
}

// LeftOut returns every path left out of the session, sorted.
func (l *Listing) LeftOut() []string {
	out := slices.Concat(l.Ignored, l.Secrets, l.Unlisted)
	sort.Strings(out)
	return out
}

// within reports whether rel is one of names, or lies under one that is a
// directory.
func within(names []string, rel string) bool {
	return slices.ContainsFunc(names, func(name string) bool {
		dir, ok := strings.CutSuffix(name, "/")
		return rel == dir || ok && strings.HasPrefix(rel, name)
	})
}

// lsFiles runs git ls-files in dir and returns the entries it printed. The
// file system monitor is turned off, since it is a program the repository's own
// configuration names. Names are read as the disk spells them, so an accented
// name on macOS is compared with itself.
func lsFiles(dir string, args ...string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), listTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir,
		"-c", "core.fsmonitor=false", "-c", "core.precomposeUnicode=false", "ls-files", "-z"}, args...)...)
	cmd.Env = append(withoutRepoEnv(os.Environ()), "GIT_OPTIONAL_LOCKS=0")
	cmd.WaitDelay = time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ls-files failed: %w: %s", err, gitReason(stderr.String()))
	}
	var out []string
	for _, name := range strings.Split(stdout.String(), "\x00") {
		if name != "" {
			out = append(out, name)
		}
	}
	return out, nil
}

// repoEnv holds the settings that point git at a repository other than the one
// it is run in. A git hook exports them, and kibble run from one would list the
// wrong files.
var repoEnv = map[string]bool{
	"GIT_DIR": true, "GIT_WORK_TREE": true, "GIT_INDEX_FILE": true, "GIT_COMMON_DIR": true,
	"GIT_OBJECT_DIRECTORY": true, "GIT_ALTERNATE_OBJECT_DIRECTORIES": true,
	"GIT_NAMESPACE": true, "GIT_PREFIX": true,
}

// withoutRepoEnv returns env without the settings in repoEnv.
func withoutRepoEnv(env []string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return repoEnv[name]
	})
}

// insideCheckout reports whether dir or a directory above it holds a .git.
func insideCheckout(dir string) bool {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return true
	}
	for {
		if exists(filepath.Join(abs, ".git")) {
			return true
		}
		up := filepath.Dir(abs)
		if up == abs {
			return false
		}
		abs = up
	}
}

// exists reports whether something is at p, a dangling link included.
func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// plainFile reports whether name is a regular file under dir that no link
// leads to.
func plainFile(dir, name string) bool {
	parts := strings.Split(name, "/")
	for i := range parts {
		info, err := os.Lstat(filepath.Join(dir, filepath.Join(parts[:i+1]...)))
		if err != nil {
			return false
		}
		if last := i == len(parts)-1; last != info.Mode().IsRegular() || !last && !info.IsDir() {
			return false
		}
	}
	return true
}
