package main

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/dcadolph/kibble/internal/checkout"
)

// docGate says which documents of a checkout are read. A page git ignores is
// its owner's own note: the reader's clone lacks it, so it documents nothing,
// and its commands would carry its text into the session.
type docGate struct {
	// files is the checkout's listing.
	files *checkout.Listing
	// allowed holds the documents the configuration named that are read
	// although the session is not sent them.
	allowed map[string]bool
	// passed are the documents left unread, sorted.
	passed []string
	// refused are the documents the configuration named that need the
	// -send-ignored flag to be read.
	refused []string
}

// newDocGate returns the gate for a listed checkout. asked are the documents
// the configuration names, which are read whatever git says of them only when
// sendIgnored is set.
func newDocGate(files *checkout.Listing, asked []string, sendIgnored bool) *docGate {
	g := &docGate{files: files, allowed: map[string]bool{}}
	for _, name := range asked {
		name = path.Clean(filepath.ToSlash(name))
		if files.Why(name) == "" {
			continue
		}
		if sendIgnored {
			g.allowed[name] = true
			continue
		}
		if info, err := os.Stat(filepath.Join(files.Dir, name)); err == nil && !info.IsDir() {
			g.refused = append(g.refused, name)
		}
	}
	_ = filepath.WalkDir(files.Dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if p != files.Dir && skipDirs[strings.ToLower(d.Name())] {
				return filepath.SkipDir
			}
			return nil
		}
		ext := filepath.Ext(d.Name())
		if !docExtensions[strings.ToLower(ext)] || skippedDoc(strings.ToLower(strings.TrimSuffix(d.Name(), ext))) {
			return nil
		}
		rel, err := filepath.Rel(files.Dir, p)
		if err != nil {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if g.closed(rel) && !slices.Contains(g.refused, rel) {
			g.passed = append(g.passed, rel)
		}
		return nil
	})
	sort.Strings(g.passed)
	return g
}

// closed reports whether the document at rel, a path under the checkout, is
// left unread. A nil gate reads everything.
func (g *docGate) closed(rel string) bool {
	if g == nil {
		return false
	}
	rel = path.Clean(filepath.ToSlash(rel))
	return !g.allowed[rel] && g.files.Why(rel) != ""
}

// notes says which documents were left unread, one sentence each.
func (g *docGate) notes() []string {
	if g == nil {
		return nil
	}
	var out []string
	if n := len(g.passed); n > 0 {
		why := "git ignores"
		if slices.ContainsFunc(g.passed, func(s string) bool { return g.files.Why(s) != why }) {
			why = "kept from the session"
		}
		note := fmt.Sprintf("Did not read %d %s %s", n, plural(n, "document", "documents"), why)
		if n <= maxNamedFiles {
			note += ": " + fileNames(g.passed)
		}
		out = append(out, note+".")
	}
	for _, name := range g.refused {
		out = append(out, refusedNote(g.files, name, "read"))
	}
	return out
}

// refusedNote says that the configuration asked for a file git keeps out of
// the repository, and how its owner allows it. verb is what was not done.
func refusedNote(l *checkout.Listing, name, verb string) string {
	return fmt.Sprintf(".kibble.yml asks for %s, which %s. It was not %s. Run with -send-ignored to allow it.",
		fileNames([]string{name}), l.Why(name), verb)
}

// noteGates attaches each checkout's gate to the one result row that reports
// it: the example session when there is one, and otherwise the first row of
// that checkout.
func noteGates(gates map[string]*docGate, steps []InstallStep, problems []Result) {
	for dir, gate := range gates {
		if i := slices.IndexFunc(steps, func(s InstallStep) bool { return s.dir == dir && s.plan != nil }); i >= 0 {
			steps[i].gateNotes = gate.notes()
		} else if i := slices.IndexFunc(steps, func(s InstallStep) bool { return s.dir == dir }); i >= 0 {
			steps[i].gateNotes = gate.notes()
		} else if i := slices.IndexFunc(problems, func(r Result) bool { return r.Step.dir == dir }); i >= 0 {
			problems[i].Step.gateNotes = gate.notes()
		}
	}
}
