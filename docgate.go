package main

import (
	"errors"
	"fmt"
	"io/fs"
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
	// passed are the documents left unread for what git says of them, sorted.
	passed []string
	// strayed are the documents left unread for where they lead, sorted.
	strayed []string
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
		if info, err := checkout.Stat(files.Dir, name); err == nil && !info.IsDir() {
			g.refused = append(g.refused, name)
		}
	}
	// A page the walk never reaches, such as one above the checkout, is still
	// one the configuration asked for.
	for _, name := range asked {
		if name = path.Clean(filepath.ToSlash(name)); g.astray(name) != "" {
			g.strayed = append(g.strayed, name)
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
		switch {
		case slices.Contains(g.refused, rel), slices.Contains(g.strayed, rel):
		case g.astray(rel) != "":
			g.strayed = append(g.strayed, rel)
		case g.closed(rel):
			g.passed = append(g.passed, rel)
		}
		return nil
	})
	sort.Strings(g.passed)
	sort.Strings(g.strayed)
	g.strayed = slices.Compact(g.strayed)
	return g
}

// closed reports whether the document at rel, a path under the checkout, is
// left unread. A nil gate reads everything.
func (g *docGate) closed(rel string) bool {
	if g == nil {
		return false
	}
	rel = path.Clean(filepath.ToSlash(rel))
	return !g.allowed[rel] && g.files.Why(rel) != "" || g.astray(rel) != ""
}

// astray says where the document at rel leads when that is somewhere kibble
// does not read, in words that follow its name, or returns empty. A document
// shows whatever its link ends at, so the end has to pass the gate too, and
// leave given to the link is not leave given to the file.
func (g *docGate) astray(rel string) string {
	target, err := checkout.Resolve(g.files.Dir, rel)
	var stray *checkout.StrayError
	if errors.As(err, &stray) {
		return stray.Reason()
	}
	if err != nil || target == rel || g.allowed[target] {
		return ""
	}
	if why := g.files.Why(target); why != "" {
		return fmt.Sprintf("is a link to %s, which %s", fileNames([]string{target}), why)
	}
	return ""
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
	for i, name := range g.strayed {
		if i == maxNamedFiles {
			more := len(g.strayed) - i
			out = append(out, fmt.Sprintf("%d more %s kibble does not read. %s not read.", more,
				plural(more, "document leads where", "documents lead where"), plural(more, "It was", "They were")))
			break
		}
		out = append(out, fmt.Sprintf("%s %s. It was not read.", fileNames([]string{name}), g.astray(name)))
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
