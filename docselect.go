package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/dcadolph/kibble/internal/checkout"
	"github.com/dcadolph/kibble/internal/config"
	"github.com/dcadolph/kibble/internal/docblock"
)

// replayDirs are the directories whose documents are replayed alongside the
// README. A docs tree is where install and usage instructions go once a README
// gets crowded, and it rots faster than the front page because nobody reads it
// on the way past.
var replayDirs = map[string]bool{"docs": true, "doc": true}

// replayNames are top-level documents replayed by name. Each one exists to
// walk a reader through commands, so its lines are meant to work.
var replayNames = map[string]bool{
	"getting_started": true, "getting-started": true, "gettingstarted": true,
	"quickstart": true, "quick-start": true, "install": true,
	"installation": true, "usage": true, "tutorial": true, "upgrading": true,
	"guide": true, "user-guide": true, "user_guide": true, "userguide": true,
	"howto": true, "how-to": true, "cookbook": true, "recipes": true,
	"examples": true, "walkthrough": true, "migration": true, "faq": true,
}

// skipNames are documents that describe the project rather than instruct a
// reader, so running their commands proves nothing about the docs a user
// follows. Contributing guides in particular tell maintainers to run tests,
// which is not what a reader is being asked to do. A backlog or todo list
// names commands that do not exist yet: usql's docs/BACKLOG.md ran \chart,
// a planned command, and reported it as broken.
var skipNames = map[string]bool{
	"changelog": true, "contributing": true, "code_of_conduct": true,
	"security": true, "license": true, "authors": true, "history": true,
	"notice": true, "roadmap": true, "commercial": true, "architecture": true,
	"skill": true, "agents": true, "claude": true, "backlog": true, "todo": true,
}

// historyNames are documents that record what changed rather than how the
// tool works now. They cite removed flags and commands on purpose, so the flag
// check and doc coverage leave them out: ruff's BREAKING_CHANGES.md and
// schemathesis's MIGRATION.md were reported as drift for naming what they say
// is gone. Replay still reads a migration guide, since its steps are meant to
// run. The prefixes catch numbered and versioned forms such as migrating-to-v4.
var (
	historyNames    = map[string]bool{"changes": true, "news": true, "releases": true}
	historyPrefixes = []string{
		"breaking_change", "breaking-change", "migrat", "upgrad",
		"release_note", "release-note", "releasenote",
	}
	historyDirs = map[string]bool{
		"changelog": true, "changelogs": true, "changes": true, "history": true,
		"releases": true, "release-notes": true, "release_notes": true,
		"migration": true, "migrations": true, "upgrading": true,
	}
)

// isHistoryDoc reports whether a document base name marks a history document.
func isHistoryDoc(base string) bool {
	if historyNames[base] {
		return true
	}
	for _, p := range historyPrefixes {
		if strings.HasPrefix(base, p) {
			return true
		}
	}
	return false
}

// skipPrefixes drop documents written for an agent or a maintainer rather
// than a reader following instructions, whatever suffix the name carries.
var skipPrefixes = []string{"claude", "agent", "skill", "adr-", "rfc-", "design"}

// skipDirs are directories whose markdown is generated, vendored, or internal
// notes rather than documentation a reader follows.
var skipDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "testdata": true,
	"dist": true, "build": true, "public": true, "site": true, "target": true,
	"adr": true, "decisions": true, "rfcs": true, "plans": true, "internal": true,
	"dev": true, "development": true, "contributing": true, "maintainers": true,
	"versioned_docs": true,
}

// versionDirPattern matches a directory name that is only a version, such as
// @v1, v1, v1.x, 1.x, or 1.0. A bare integer needs a v prefix, since a
// directory named for a year or an issue number is not a version.
var versionDirPattern = regexp.MustCompile(`^(@?v\d+(\.\d+)*(\.x)?|\d+(\.\d+)*\.x|\d+(\.\d+)+)$`)

// versionParts returns the numeric parts of a version-named directory, with
// the prefix and a trailing .x removed.
func versionParts(name string) []int {
	return parts(strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(name, "@"), "v"), ".x"))
}

// staleVersionDir reports whether the directory name under parent is a
// version-named directory that does not hold the current docs. A bare version
// directory is stale when any sibling directory or document is not
// version-named, because the unversioned tree is the current docs. When every
// sibling is version-named, only the highest version is current. Hidden
// entries, entries that are neither directories nor documents, and
// unversioned directories with no document beneath them are ignored, since a
// snippets or assets directory is not a docs tree.
func staleVersionDir(parent string, name string) bool {
	if !versionDirPattern.MatchString(name) {
		return false
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		return false
	}
	self := versionParts(name)
	stale := false
	for _, e := range entries {
		if e.Name() == name || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if !e.IsDir() && !replayable(e.Name()) {
			continue
		}
		if e.IsDir() && !versionDirPattern.MatchString(e.Name()) &&
			!holdsMarkdown(filepath.Join(parent, e.Name())) {
			continue
		}
		if !e.IsDir() || !versionDirPattern.MatchString(e.Name()) {
			return true
		}
		if compareParts(versionParts(e.Name()), self) > 0 {
			stale = true
		}
	}
	return stale
}

// holdsMarkdown reports whether any Markdown or reStructuredText file sits
// under dir.
func holdsMarkdown(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !d.IsDir() && replayable(d.Name()) {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}

// replayDocs returns the documents whose examples are replayed, as paths
// relative to dir, with the README first. Selection is conservative on
// purpose: a document kibble runs by mistake spends a container and reports a
// failure about instructions nobody was following. Translated trees come after
// every original, because a run reads only the first maxReplayDocs documents
// and a site such as fastapi's, with docs/de sorting before docs/en, otherwise
// spent the whole budget on German copies and never reached the English pages.
// A document gate closes is left out.
func replayDocs(dir, readme string, cfg *config.ExamplesConfig, gate *docGate) []string {
	if dir == "" {
		return []string{readme}
	}
	out := []string{readme}
	seen := map[string]bool{readme: true}
	var found, translated []string
	var langDirs []string
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, rerr := filepath.Rel(dir, path)
		if rerr != nil {
			return nil
		}
		if d.IsDir() {
			if path != dir && skipDirs[strings.ToLower(d.Name())] {
				return filepath.SkipDir
			}
			if path != dir && staleVersionDir(filepath.Dir(path), d.Name()) {
				return filepath.SkipDir
			}
			if path != dir && translationDir(filepath.Dir(path), d.Name()) {
				langDirs = append(langDirs, filepath.ToSlash(rel)+"/")
			}
			return nil
		}
		if !replayable(d.Name()) || seen[rel] || gate.closed(rel) {
			return nil
		}
		base := strings.ToLower(strings.TrimSuffix(d.Name(), filepath.Ext(d.Name())))
		if skippedDoc(base) {
			return nil
		}
		top := strings.Split(filepath.ToSlash(rel), "/")[0]
		inDocs := top != rel && replayDirs[strings.ToLower(top)]
		if !inDocs && !replayNames[base] {
			return nil
		}
		if !hasShellBlock(dir, rel) {
			return nil
		}
		if underAny(filepath.ToSlash(rel), langDirs) {
			translated = append(translated, rel)
			return nil
		}
		found = append(found, rel)
		return nil
	})
	sort.Strings(found)
	sort.Strings(translated)
	for _, f := range append(found, translated...) {
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return applyDocRules(out, readme, cfg, gate)
}

// translationLangs are the language tags documentation sites name their
// translated trees with. English is left out because it is the source the
// others are translated from, and tags that double as common directory names
// for code, such as go, js, or ts, are left out too.
var translationLangs = map[string]bool{
	"ar": true, "az": true, "bg": true, "bn": true, "ca": true, "cs": true, "da": true,
	"de": true, "el": true, "es": true, "et": true, "fa": true, "fi": true, "fr": true,
	"he": true, "hi": true, "hu": true, "hy": true, "id": true, "it": true, "ja": true,
	"ko": true, "lt": true, "lv": true, "ms": true, "nl": true, "no": true, "pl": true,
	"pt": true, "ro": true, "ru": true, "sk": true, "sl": true, "sr": true, "sv": true,
	"ta": true, "th": true, "tr": true, "uk": true, "ur": true, "uz": true, "vi": true,
	"zh": true,
}

// langTag reports whether a directory name is a translation language tag,
// alone or with a region or script, such as de, pt-BR, zh_CN, or zh-hant.
func langTag(name string) bool {
	lang, _, _ := strings.Cut(strings.ToLower(name), "-")
	lang, _, _ = strings.Cut(lang, "_")
	return translationLangs[lang] && len(name) <= 7
}

// translationDir reports whether the directory name under parent holds a
// translated copy of the docs. A lone directory that happens to carry a
// language tag, such as it for integration tests, is not one: the name counts
// only beside at least one other translation, as docs/de sits beside docs/es.
func translationDir(parent, name string) bool {
	if !langTag(name) {
		return false
	}
	ents, err := os.ReadDir(parent)
	if err != nil {
		return false
	}
	n := 0
	for _, e := range ents {
		if e.IsDir() && langTag(e.Name()) {
			n++
		}
	}
	return n >= 2
}

// underAny reports whether the slash-separated path rel sits under one of the
// directory prefixes, each of which ends in a slash.
func underAny(rel string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(rel, p) {
			return true
		}
	}
	return false
}

// isInstallDoc reports whether a document's base name marks it as install
// instructions a reader follows to get the tool. It is deliberately narrower
// than replayNames: a tutorial or an FAQ can show an install command in
// passing, and extracting that as a step kibble runs would spend a container
// on a line nobody was told to run.
func isInstallDoc(base string) bool {
	if strings.Contains(base, "install") {
		return true
	}
	switch base {
	case "getting_started", "getting-started", "gettingstarted",
		"setup", "quickstart", "quick-start", "start":
		return true
	}
	return false
}

// isInstallIndex reports whether an index document is install instructions,
// judged by the name of its parent directory. Sites such as vite keep their
// install page at guide/index.md, so an index counts when its directory is an
// install-named directory or a guide directory. An index directly under docs
// or the root is a landing page and stays out.
func isInstallIndex(base, parent string) bool {
	if base != "index" {
		return false
	}
	parent = strings.ToLower(parent)
	return isInstallDoc(parent) || parent == "guide" || parent == "guides"
}

// installDocs returns the documents to extract install steps from, as paths
// relative to dir, with the README first. Install instructions live in the
// README and in install-named documents, in the tree or under a docs
// directory, so those are read and nothing else is, to keep a stray command in
// an unrelated document from becoming a step. A document gate closes is left
// out.
func installDocs(dir, readme string, gate *docGate) []string {
	if dir == "" {
		return []string{readme}
	}
	out := []string{readme}
	seen := map[string]bool{readme: true}
	var found []string
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, rerr := filepath.Rel(dir, path)
		if rerr != nil {
			return nil
		}
		if d.IsDir() {
			if path != dir && skipDirs[strings.ToLower(d.Name())] {
				return filepath.SkipDir
			}
			return nil
		}
		if !docExtensions[strings.ToLower(filepath.Ext(d.Name()))] || seen[rel] || gate.closed(rel) {
			return nil
		}
		base := strings.ToLower(strings.TrimSuffix(d.Name(), filepath.Ext(d.Name())))
		install := isInstallDoc(base) || isInstallIndex(base, filepath.Base(filepath.Dir(rel)))
		if skippedDoc(base) || !install {
			return nil
		}
		found = append(found, rel)
		return nil
	})
	sort.Strings(found)
	for _, f := range found {
		if !seen[f] {
			seen[f] = true
			out = append(out, f)
		}
	}
	return out
}

// applyDocRules lets a repository settle what the convention cannot: docs adds
// a document the rules skip, skipDocs drops one they pick up. The README is
// never dropped, since a repository with no runnable README has nothing to say.
// A document gate closes is not added.
func applyDocRules(docs []string, readme string, cfg *config.ExamplesConfig, gate *docGate) []string {
	if cfg == nil {
		return docs
	}
	have := map[string]bool{}
	for _, d := range docs {
		have[d] = true
	}
	for _, d := range cfg.Docs {
		if !have[d] && !gate.closed(d) {
			have[d] = true
			docs = append(docs, d)
		}
	}
	drop := map[string]bool{}
	for _, d := range cfg.SkipDocs {
		if d != readme {
			drop[d] = true
		}
	}
	var out []string
	for _, d := range docs {
		if !drop[d] {
			out = append(out, d)
		}
	}
	return out
}

// hasShellBlock reports whether the document rel of dir contains a fenced shell
// block.
// A document with nothing to run costs a container and proves nothing.
func hasShellBlock(dir, rel string) bool {
	body, err := readDoc(dir, rel)
	if err != nil {
		return false
	}
	for _, b := range docblock.CodeBlocks(body) {
		if !b.Span && docblock.ShellLangs[b.Lang] && len(b.Lines) > 0 {
			return true
		}
	}
	return false
}

// legacyWords mark a document kept for an older or retired form of the tool.
// asdf's getting-started-legacy.md documents the shell version it replaced,
// and its commands were reported as drift against the current binary.
var legacyWords = []string{"legacy", "deprecated", "archived"}

// isLegacyDoc reports whether a document base name marks it as kept for an
// older or retired form of the tool.
func isLegacyDoc(base string) bool {
	for _, w := range legacyWords {
		if strings.Contains(base, w) {
			return true
		}
	}
	return false
}

// skippedDoc reports whether a document base name marks it as one no reader
// is asked to follow: a project record, a document for an agent or a
// maintainer, or a guide kept for a retired version.
func skippedDoc(base string) bool {
	return skipNames[base] || hasSkipPrefix(base) || isLegacyDoc(base)
}

// hasSkipPrefix reports whether a document's name marks it as written for an
// agent or a maintainer.
func hasSkipPrefix(base string) bool {
	for _, p := range skipPrefixes {
		if strings.HasPrefix(base, p) {
			return true
		}
	}
	return false
}

// replayable reports whether a file is a document kibble replays: Markdown, or
// reStructuredText, which readDoc converts.
func replayable(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	return ext == ".md" || ext == ".rst"
}

// readDoc returns the text of the document rel under dir, with a
// reStructuredText document converted so its code blocks read by the same
// rules as Markdown fences.
func readDoc(dir, rel string) (string, error) {
	body, err := checkout.ReadFile(dir, rel)
	if err != nil {
		return "", err
	}
	if docblock.IsRST(rel) {
		return docblock.FromRST(string(body)), nil
	}
	return string(body), nil
}

// readDocCode is readDoc for reading a page's code rather than running it. It
// keeps the reStructuredText literal blocks readDoc leaves out.
func readDocCode(dir, rel string) (string, error) {
	if !docblock.IsRST(rel) {
		return readDoc(dir, rel)
	}
	body, err := checkout.ReadFile(dir, rel)
	if err != nil {
		return "", err
	}
	return docblock.FromRSTWithLiterals(string(body)), nil
}
