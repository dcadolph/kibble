package checkout

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// maxLinks bounds the links followed for one name, so a loop ends.
const maxLinks = 40

var (
	// ErrOutside reports a name that leads out of the checkout.
	ErrOutside = errors.New("outside the repository")
	// ErrGitDir reports a name that leads into a git directory, which holds
	// the owner's configuration and history and is no part of the project.
	ErrGitDir = errors.New("inside a git directory")
	// ErrNotRegular reports a name that leads to a pipe, a socket, or a device.
	// Opening a pipe nobody writes to never returns.
	ErrNotRegular = errors.New("not a regular file")
	// errLinkLoop reports a name whose links never end.
	errLinkLoop = errors.New("too many links")
)

// StrayError reports a name kibble does not follow, for where it leads.
type StrayError struct {
	// Name is the name asked for.
	Name string
	// Link reports that a link leads there, and not the name as written.
	Link bool
	// Err is ErrOutside, ErrGitDir, or ErrNotRegular.
	Err error
}

// Error returns the name and where it leads.
func (e *StrayError) Error() string { return e.Name + " " + e.Reason() }

// Reason says where the name leads, in words that follow it.
func (e *StrayError) Reason() string {
	if e.Link && !errors.Is(e.Err, ErrNotRegular) {
		return "is a link that leads " + e.Err.Error()
	}
	return "is " + e.Err.Error()
}

// Unwrap returns the place the name leads to.
func (e *StrayError) Unwrap() error { return e.Err }

// Resolve returns the slash-separated path under dir that name leads to once
// every link in it is followed. A link that leaves dir is ErrOutside even when
// it comes back in, and an absolute link always is. Only a regular file or a
// directory is resolved. A path a link gave is spelled as the disk has it.
func Resolve(dir, name string) (string, error) {
	r, err := openRoot(dir)
	if err != nil {
		return "", err
	}
	defer func() { _ = r.Close() }()
	target, err := resolve(r, name)
	if err != nil || target == path.Clean(filepath.ToSlash(name)) {
		return target, err
	}
	return spell(r, target), nil
}

// Spell returns name as the disk spells it. A file system that takes
// Secret.md for secret.md would otherwise answer to a name the listing never
// heard of. A name that is not there, or leads out, is returned clean.
func Spell(dir, name string) string {
	name = path.Clean(filepath.ToSlash(name))
	r, err := openRoot(dir)
	if err != nil {
		return name
	}
	defer func() { _ = r.Close() }()
	if _, err := resolve(r, name); err != nil {
		return name
	}
	return spell(r, name)
}

// spell is Spell on an open root, for a clean name that is there.
func spell(r *os.Root, name string) string {
	parts := strings.Split(name, "/")
	for i, part := range parts {
		parent := path.Join(append([]string{"."}, parts[:i]...)...)
		entries, err := fs.ReadDir(r.FS(), parent)
		if err != nil || slices.ContainsFunc(entries, func(e fs.DirEntry) bool { return e.Name() == part }) {
			continue
		}
		info, err := r.Lstat(path.Join(parent, part))
		if err != nil {
			continue
		}
		for _, e := range entries {
			if other, err := e.Info(); err == nil && os.SameFile(info, other) {
				parts[i] = e.Name()
				break
			}
		}
	}
	return strings.Join(parts, "/")
}

// Stat describes the file name leads to, under the rule ReadFile has.
func Stat(dir, name string) (fs.FileInfo, error) {
	r, err := openRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	target, err := resolve(r, name)
	if err != nil {
		return nil, err
	}
	return r.Stat(target)
}

// ReadFile reads the file name leads to under dir, and nothing outside dir,
// inside a git directory, or that is not a regular file.
func ReadFile(dir, name string) ([]byte, error) {
	r, err := openRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	target, err := resolve(r, name)
	if err != nil {
		return nil, err
	}
	return r.ReadFile(target)
}

// Open opens the file name leads to, under the rule ReadFile has.
func Open(dir, name string) (*os.File, error) {
	r, err := openRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	target, err := resolve(r, name)
	if err != nil {
		return nil, err
	}
	return r.Open(target)
}

// ReadDir lists the directory name leads to, sorted, under the rule ReadFile
// has.
func ReadDir(dir, name string) ([]fs.DirEntry, error) {
	f, err := Open(dir, name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	entries, err := f.ReadDir(-1)
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, err
}

// openRoot opens dir as the root reads stay inside. An empty dir is the
// current one.
func openRoot(dir string) (*os.Root, error) {
	if dir == "" {
		dir = "."
	}
	return os.OpenRoot(dir)
}

// resolve is Resolve on an open root. The root refuses to leave dir on its own.
// This names the file a link ends at, so its own standing can be asked about.
func resolve(r *os.Root, name string) (string, error) {
	name = filepath.ToSlash(name)
	links := 0
	stray := func(where error) error { return &StrayError{Name: name, Link: links > 0, Err: where} }
	if absolute(name) {
		return "", stray(ErrOutside)
	}
	todo := strings.Split(name, "/")
	var at []string
	for len(todo) > 0 {
		part := todo[0]
		todo = todo[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			if len(at) == 0 {
				return "", stray(ErrOutside)
			}
			at = at[:len(at)-1]
			continue
		}
		if strings.EqualFold(part, ".git") {
			return "", stray(ErrGitDir)
		}
		next := path.Join(append(slices.Clone(at), part)...)
		info, err := r.Lstat(next)
		if err != nil {
			return "", err
		}
		if info.Mode()&fs.ModeSymlink == 0 {
			if !info.IsDir() && !info.Mode().IsRegular() {
				return "", stray(ErrNotRegular)
			}
			at = append(at, part)
			continue
		}
		if links++; links > maxLinks {
			return "", fmt.Errorf("%s: %w", name, errLinkLoop)
		}
		target, err := r.Readlink(next)
		if err != nil {
			return "", err
		}
		target = filepath.ToSlash(target)
		if absolute(target) {
			return "", stray(ErrOutside)
		}
		todo = append(strings.Split(target, "/"), todo...)
	}
	if len(at) == 0 {
		return ".", nil
	}
	return strings.Join(at, "/"), nil
}

// absolute reports whether a slash-separated name starts at a file system root.
func absolute(name string) bool {
	return path.IsAbs(name) || filepath.IsAbs(name) || filepath.VolumeName(name) != ""
}
