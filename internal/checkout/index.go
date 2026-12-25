package checkout

import (
	"os"
	"path"
	"path/filepath"

	"github.com/go-git/go-git/v5/plumbing/format/index"
)

// Set is what the git index says a checkout tracks.
type Set struct {
	// Dirs holds every directory with at least one tracked file under it, as a
	// slash-separated path relative to the checkout.
	Dirs map[string]bool
	// Files holds every tracked file, named the same way.
	Files map[string]bool
}

// newSet returns an empty set ready to be added to.
func newSet() Set {
	return Set{Dirs: map[string]bool{}, Files: map[string]bool{}}
}

// add records a file and every directory above it.
func (s Set) add(file string) {
	s.Files[file] = true
	for d := path.Dir(file); d != "." && !s.Dirs[d]; d = path.Dir(d) {
		s.Dirs[d] = true
	}
}

// Tracked returns the files of a checkout that git tracks and the directories
// that hold them. It reads the git index and nothing else. A checkout with no
// index of its own, such as a source tarball or a linked worktree, returns an
// empty set.
func Tracked(dir string) Set {
	f, err := os.Open(filepath.Join(dir, ".git", "index"))
	if err != nil {
		return Set{}
	}
	defer func() { _ = f.Close() }()
	var idx index.Index
	if err := index.NewDecoder(f).Decode(&idx); err != nil {
		return Set{}
	}
	set := newSet()
	for _, e := range idx.Entries {
		set.add(e.Name)
	}
	return set
}
