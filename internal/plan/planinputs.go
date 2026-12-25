package plan

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"mvdan.cc/sh/v3/syntax"

	"github.com/dcadolph/kibble/internal/checkout"
	"github.com/dcadolph/kibble/internal/config"
	"github.com/dcadolph/kibble/internal/docblock"
	"github.com/dcadolph/kibble/internal/shell"
)

// What a documented line needs that the session does not have: files, globs,
// home paths, settings, and the repository tree they are checked against. A
// prose file kibble can fabricate becomes a fixture and is recorded as one, so
// a pass against invented input never reads as a pass against the document's.

// synthExtensions are file extensions kibble fabricates a fixture for when
// the docs reference a file they never create. Only prose formats are safe
// to fake; structured formats would change what the example means.
var synthExtensions = map[string]bool{".md": true, ".txt": true}

// synthFixture is the body written for a fabricated fixture file.
const synthFixture = `# Notes

A few plain lines for the documented example to read.
Nothing here is special; the example only needs a file to exist.
`

// reExcludeFlag matches a flag whose value names files to leave out.
var reExcludeFlag = regexp.MustCompile(`^--?(skip|exclude|ignore)[\w-]*$`)

// missingGlob returns a quoted glob argument whose fixed directory prefix
// matches nothing in the repository, or empty. A doc line such as
// `lint "src/util/**/*.js"` shows the shape of a command against the reader's
// tree, and a repository without src/util cannot honestly run it. A glob
// given to a flag that leaves files out, such as trivy's `--skip-files
// "./testdata/*/bar"`, names what not to read, so nothing it matches is needed.
func (pl *planner) missingGlob(flat string) string {
	words := shell.WordsOrFields(flat)
	excluded := map[string]bool{}
	for i := 1; i < len(words); i++ {
		if reExcludeFlag.MatchString(words[i-1]) {
			excluded[words[i]] = true
		}
	}
	for _, tok := range shell.Operands(flat) {
		if strings.HasPrefix(tok, "-") || strings.ContainsAny(tok, ":,") || excluded[tok] {
			continue
		}
		star := strings.Index(tok, "*")
		if star <= 0 || !strings.Contains(tok[:star], "/") {
			continue
		}
		prefix := tok[:strings.LastIndex(tok[:star], "/")+1]
		if strings.ContainsAny(prefix, "$~") {
			continue
		}
		found := false
		for path := range pl.tree {
			if strings.HasPrefix(path, prefix) {
				found = true
				break
			}
		}
		for path := range pl.created {
			if strings.HasPrefix(path, prefix) {
				found = true
				break
			}
		}
		if !found {
			return tok
		}
	}
	return ""
}

// missingFile returns the first file token a line references that neither
// the repo, an earlier line, nor a fixture provides. Files kibble can fake
// are added as fixtures instead of skipping the line.
func (pl *planner) missingFile(flat string) string {
	flat = docblock.StripComment(flat)
	fields := shell.WordsOrFields(flat)
	for i, raw := range fields {
		if i == 0 || isOutputArg(fields, i) {
			continue
		}
		tok := raw
		if j := strings.LastIndex(tok, "="); j >= 0 {
			tok = tok[j+1:]
		}
		tok = strings.TrimPrefix(tok, "@")
		if strings.HasPrefix(tok, "~/") && reHomeFileArg.MatchString(tok) {
			if pl.created[tok] || createsToken(flat, tok) {
				continue
			}
			return tok
		}
		// A dotfile such as .env is no file argument by shape, and is one when
		// the checkout holds it and kibble left it out.
		dotfile := strings.HasPrefix(path.Base(tok), ".") && pl.withholds(tok) != ""
		if !reFileArg.MatchString(tok) && !reDotSlashArg.MatchString(tok) && !dotfile {
			continue
		}
		rel := strings.TrimPrefix(tok, "./")
		if pl.tree[rel] || pl.created[rel] || createsToken(flat, tok) {
			continue
		}
		if synthExtensions[filepath.Ext(rel)] && !reNeverFabricate.MatchString(rel) && pl.withholds(rel) == "" {
			if !pl.fixed[rel] {
				pl.fixed[rel] = true
				pl.created[rel] = true
				pl.plan.Fixtures = append(pl.plan.Fixtures, config.Fixture{Path: rel, Contents: synthFixture})
			}
			pl.synthetic = append(pl.synthetic, rel)
			continue
		}
		return tok
	}
	return ""
}

// missingRedirectIn returns the operand of a < redirect that is not in the
// repo, not created by an earlier line, and not created by the line itself,
// or empty when there is none. The redirects come from the shell parse, so a
// < inside a quoted argument, a heredoc, or a process substitution is never
// read as one.
func (pl *planner) missingRedirectIn(flat string) string {
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(flat), "")
	if err != nil {
		return ""
	}
	missing := ""
	syntax.Walk(file, func(node syntax.Node) bool {
		r, ok := node.(*syntax.Redirect)
		if !ok || missing != "" || r.Op != syntax.RdrIn || r.Word == nil {
			return missing == ""
		}
		tok := r.Word.Lit()
		rel := strings.TrimPrefix(tok, "./")
		if tok == "" || strings.HasPrefix(tok, "/dev/") || pl.tree[rel] || pl.created[rel] ||
			createsToken(flat, tok) {
			return true
		}
		missing = tok
		return false
	})
	return missing
}

// withholds says that a line needs a file kibble left out of the session, or
// returns empty when the path is not one. A document that starts a project does
// not run in the checkout, so nothing it names was left out.
func (pl *planner) withholds(name string) string {
	if pl.fresh || pl.plan == nil {
		return ""
	}
	why := pl.plan.Checkout.Withheld(strings.TrimPrefix(name, "./"))
	if why == "" {
		return ""
	}
	return fmt.Sprintf("needs %s, which %s", name, why)
}

// reNeverFabricate matches a file name that says it holds checksums or a
// signature, which kibble must never invent.
var reNeverFabricate = regexp.MustCompile(`(?i)checksum|sha\d*sum|SHA\d+SUMS|\.(sig|asc)$`)

// recordCreated tracks the paths a running line will produce, so later
// lines that read them are not flagged as missing their file, and returns
// them in the order the line names them.
func (pl *planner) recordCreated(flat string) []string {
	var out []string
	add := func(name string) {
		name = strings.TrimPrefix(name, "./")
		pl.created[name] = true
		out = append(out, name)
	}
	flat = docblock.StripComment(flat)
	for _, m := range reCreatedToken.FindAllStringSubmatch(flat, -1) {
		for _, tok := range m[1:] {
			if tok != "" {
				add(tok)
			}
		}
	}
	fields := shell.WordsOrFields(flat)
	if len(fields) < 2 {
		return out
	}
	switch fields[0] {
	case "mkdir", "touch":
		for _, tok := range fields[1:] {
			if !strings.HasPrefix(tok, "-") {
				add(tok)
			}
		}
	case "cp", "mv":
		add(fields[len(fields)-1])
	case "curl", "wget":
		for _, name := range downloadedNames(fields) {
			add(name)
		}
	}
	return out
}

// downloadedNames returns the file names a curl or wget line writes into the
// working directory. A curl line with -O or --remote-name, alone or inside a
// flag cluster such as -LO, saves each URL operand under the last segment of
// its path, minus any query or fragment. A wget line does the same unless -O
// names the output file. A URL starts with http://, https:// or ftp://, and
// curl without -O writes to stdout and creates nothing.
func downloadedNames(fields []string) []string {
	if len(fields) < 2 {
		return nil
	}
	curl := fields[0] == "curl"
	if !curl && fields[0] != "wget" {
		return nil
	}
	remoteName := false
	outFile := ""
	var urls []string
	for i := 1; i < len(fields); i++ {
		f := fields[i]
		switch {
		case reDownloadURL.MatchString(f):
			urls = append(urls, f)
		case f == "--remote-name":
			remoteName = true
		case curl && strings.HasPrefix(f, "-") && !strings.HasPrefix(f, "--"):
			if strings.Contains(f, "O") {
				remoteName = true
			}
		case !curl && f == "-O" && i+1 < len(fields):
			outFile = fields[i+1]
			i++
		}
	}
	if !curl && outFile != "" {
		if outFile == "-" {
			return nil
		}
		return []string{strings.TrimPrefix(outFile, "./")}
	}
	if curl && !remoteName {
		return nil
	}
	var names []string
	for _, u := range urls {
		if j := strings.IndexAny(u, "?#"); j >= 0 {
			u = u[:j]
		}
		if name := u[strings.LastIndex(u, "/")+1:]; name != "" {
			names = append(names, name)
		}
	}
	return names
}

// reDownloadURL matches an operand that is a URL curl or wget can fetch.
var reDownloadURL = regexp.MustCompile(`^(https?|ftp)://`)

// createsToken reports whether the line itself creates the token, such as a
// redirect target, so the target of `echo x > f.yaml` is not marked missing.
// isOutputArg reports whether a command writes the argument at i rather than
// reading it. A copy's destination and a mkdir's path are things the line
// produces, so requiring them to exist first would report the document as
// incomplete for a step that is doing the creating.
func isOutputArg(fields []string, i int) bool {
	if len(fields) == 0 {
		return false
	}
	switch fields[0] {
	case "mkdir", "touch", "mktemp":
		return true
	case "cp", "mv", "install", "ln":
		return i == len(fields)-1
	}
	return false
}

func createsToken(flat, tok string) bool {
	for _, m := range reCreatedToken.FindAllStringSubmatch(flat, -1) {
		for _, t := range m[1:] {
			if t == tok {
				return true
			}
		}
	}
	return false
}

// outputFlags name a flag whose value is a path the command writes.
var outputFlags = map[string]bool{
	"-o": true, "--out": true, "--output": true, "--outfile": true,
	"--out-dir": true, "--output-dir": true, "--dest": true,
	"--destination": true, "--to": true, "--target": true, "--log": true,
}

// hasBareStdinDash reports whether a line passes a bare - argument with no
// pipe feeding it, meaning it would block reading the session's empty stdin.
func hasBareStdinDash(flat string) bool {
	if shell.HasPipe(flat) {
		return false
	}
	for _, tok := range shell.Operands(flat) {
		if tok == "-" {
			return true
		}
	}
	return false
}

// repoTree returns the set of repo-relative file and directory paths of the
// local checkout that a session receives, capped so a huge repo cannot stall
// planning. The .git directory is ignored.
func repoTree(co *checkout.Listing) map[string]bool {
	tree := map[string]bool{}
	dir := co.Dir
	if dir == "" {
		return tree
	}
	count := 0
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil || rel == "." {
			return nil
		}
		if !co.Carries(filepath.ToSlash(rel), d.IsDir()) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		tree[filepath.ToSlash(rel)] = true
		if count++; count > 20000 {
			return filepath.SkipAll
		}
		return nil
	})
	return tree
}

// rootEntries returns the names directly inside the checkout that a session
// receives, sorted, with .git left out. Like rootGoFiles it reads the directory on its own, since
// repoTree's cap can stop before the walk returns to the top.
func rootEntries(co *checkout.Listing) []string {
	if co.Dir == "" {
		return nil
	}
	entries, err := os.ReadDir(co.Dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.Name() != ".git" && co.Carries(e.Name(), e.IsDir()) {
			out = append(out, e.Name())
		}
	}
	return out
}

// rootGoFiles returns the names of the Go files directly inside the checkout
// that a session receives, sorted. The directory is read on its own instead of taken from repoTree,
// whose cap can stop before the walk returns to the top of a large checkout.
// A link to a file counts, since the Go tool compiles it like any other.
func rootGoFiles(co *checkout.Listing) []string {
	dir := co.Dir
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".go") || !co.Carries(e.Name(), false) {
			continue
		}
		regular := e.Type().IsRegular()
		if e.Type()&os.ModeSymlink != 0 {
			info, err := os.Stat(filepath.Join(dir, e.Name()))
			regular = err == nil && info.Mode().IsRegular()
		}
		if regular {
			out = append(out, e.Name())
		}
	}
	return out
}

// reSettingMention matches an environment setting named anywhere in the
// document. Readers are commonly told about a variable in a table or a
// sentence rather than in a runnable line, and a document that names one has
// told the reader what to supply.
var reSettingMention = regexp.MustCompile(`\b[A-Z][A-Z0-9]{2,}(_[A-Z0-9*]+)+\b`)

// reConfigKeyMention matches a configuration file key the document writes as
// one, at the start of a line and followed by a colon or an equals sign, as a
// YAML, TOML, or INI file sets it, commented out or not. Only a name joined by
// a hyphen or an underscore counts, so a prose label such as "Note:" does not.
// ntfy sets auth-file in server.yml, and its user commands refuse to run until
// the reader has.
var reConfigKeyMention = regexp.MustCompile(
	`(?m)^[ \t]*(?:#[ \t]*)?([a-z][a-z0-9]*(?:[-_][a-z0-9]+)+)[ \t]*[:=](?:[ \t]|$)`)

// DocumentedSettingNames collects every environment setting the document
// mentions, in any context, and every configuration key it writes as a
// configuration file sets one.
func DocumentedSettingNames(markdown string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(m string) {
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	for _, m := range reSettingMention.FindAllString(markdown, -1) {
		add(m)
	}
	for _, m := range reConfigKeyMention.FindAllStringSubmatch(markdown, -1) {
		add(m[1])
	}
	sort.Strings(out)
	return out
}

// moduledPath returns the repository's own Go module path, or empty when the
// directory has no go.mod.
func moduledPath(dir string) string {
	if dir == "" {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

// getsOwnModule reports whether a line asks Go to fetch the repository's own
// module. A library documents `go get <its own path>` for the reader to run
// inside their project; run inside the repository it would add the module to
// itself, which Go refuses. The document is right and the session is simply
// standing in the wrong directory.
func (pl *planner) getsOwnModule(flat string) bool {
	if pl.module == "" {
		return false
	}
	fields := shell.WordsOrFields(docblock.StripComment(flat))
	if len(fields) < 3 || fields[0] != "go" {
		return false
	}
	if fields[1] != "get" && fields[1] != "install" {
		return false
	}
	for _, tok := range fields[2:] {
		path, _, _ := strings.Cut(tok, "@")
		if path == pl.module || strings.HasPrefix(path, pl.module+"/") {
			return true
		}
	}
	return false
}

// missingHomePath returns the first path under the reader's home directory
// that no documented step creates. A document naming ~/src/project is telling
// the reader where their own work lives, not describing a file it ships.
func (pl *planner) missingHomePath(flat string) string {
	fields := shell.WordsOrFields(docblock.StripComment(flat))
	for i, tok := range fields {
		if i == 0 || isOutputArg(fields, i) {
			continue
		}
		// A path given to an output flag is one the line writes, not one the
		// reader must already have, and the container's home can hold it.
		if i > 0 && outputFlags[strings.TrimSuffix(fields[i-1], "=")] {
			continue
		}
		if !reHomePathArg.MatchString(tok) || pl.created[tok] {
			continue
		}
		return tok
	}
	return ""
}
