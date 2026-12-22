package docblock

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/dcadolph/kibble/internal/shell"
)

// Square brackets in a document mean two things. In `tool [options]` they mark
// a slot the reader fills or drops. In `pipx install "pipx[uv]"` they are part
// of the package request, and the reader types them. This file tells the two
// apart by where the word sits and what it says.

// placeholderWords are bare words docs conventionally use where the reader
// supplies a real value, as in `fd pattern path`.
var placeholderWords = map[string]bool{
	"pattern": true, "path": true, "file": true, "filename": true, "dirname": true,
	"query": true, "regex": true, "searchterm": true, "yourfile": true, "files": true,
}

// IsPlaceholderWord reports whether a token is a bare word docs use where the
// reader supplies a real value. Only the exact word counts, so a real file
// named pattern.txt is unaffected.
func IsPlaceholderWord(tok string) bool {
	return placeholderWords[tok]
}

// reReaderNamed matches an operand docs use as a stand-in name the reader
// replaces: a my-prefixed name such as my-project, a your-prefixed one such
// as your-pod, or a noun with a number such as repo1. Each is a naming
// convention that says "yours goes here".
// Words such as foo are not in the class, since docs use them as real example
// values, and a token with an extension is not either.
var reReaderNamed = regexp.MustCompile(
	`^(my[-_]?[\w-]+|your[-_][\w-]+|(repo|file|dir|group|project|plugin|package|app)\d+)$`)

// reRealMyName matches the published names that start with my and are not
// stand-ins: mypy, mysql, and myst with their own programs and packages, such
// as mypy-extensions and mysql-connector-python.
var reRealMyName = regexp.MustCompile(
	`^(mypyc?|mysql(d|dump|admin|import|check|sh|client)?|myst|(mypy|mysql|myst)[-_][\w-]+)$`)

// IsReaderNamed reports whether a token is a stand-in name by convention, such
// as my-project, your-pod, or repo1.
func IsReaderNamed(tok string) bool {
	return !reRealMyName.MatchString(tok) && reReaderNamed.MatchString(tok)
}

// reRequirement matches a Python package request that names extras, capturing
// what it installs, the extras, and what follows them. Only a version that can
// be typed as written or a URL may follow, so black[d]==VERSION does not match.
var reRequirement = regexp.MustCompile(`^([^\s\[\]@=<>~!;,]+)` +
	`\[([A-Za-z0-9][\w.-]*(?:\s*,\s*[A-Za-z0-9][\w.-]*)*)\]` +
	`(\s*(?:` + versionClause + `(?:\s*,\s*` + versionClause + `)*|@\s*\S+://\S+|@(?:latest|` + versionNumber + `)))?$`)

const (
	// versionNumber matches a Python version, with a wildcard allowed.
	versionNumber = `v?\d+(?:\.(?:\d+|\*))*(?:[-_.]?(?:a|b|rc|post|dev)\d*)*(?:\+[\w.]+)?`
	// versionClause matches one comparison against a version.
	versionClause = `(?:===?|>=|<=|~=|!=|>|<)\s*` + versionNumber
)

// rePackageName matches a Python distribution name.
var rePackageName = regexp.MustCompile(`^[A-Za-z0-9](?:[\w.-]*[A-Za-z0-9])?$`)

// reArchiveName matches the file name of a Python distribution archive, which
// is a path rather than a package name.
var reArchiveName = regexp.MustCompile(`\.(whl|zip|tar\.gz|tgz|tar\.bz2)$`)

// reStandInExtra matches an extra that names the slot rather than an extra,
// numbered or not, as in name[extra] and name[extra1,extra2].
var reStandInExtra = regexp.MustCompile(`(?i)^(extras?|options?|optional|features?)\d*$`)

// allCaps reports whether a name is written only in capitals, the convention
// for a value the reader supplies.
func allCaps(name string) bool {
	return strings.ToUpper(name) == name && strings.ToLower(name) != name
}

// literalExtras reports whether a package argument is a request whose square
// brackets a reader types as written: a real name with real extras. A stand-in
// for either half makes the word a slot. exists reports whether a path is in
// the checkout, and a nil exists knows no path but the current directory.
func literalExtras(arg string, exists func(string) bool) bool {
	m := reRequirement.FindStringSubmatch(arg)
	if m == nil {
		return false
	}
	for _, extra := range strings.Split(m[2], ",") {
		extra = strings.TrimSpace(extra)
		if reStandInExtra.MatchString(extra) || allCaps(extra) {
			return false
		}
	}
	name := m[1]
	if name == "." || exists != nil && exists(path.Clean(name)) {
		return true
	}
	return rePackageName.MatchString(name) && !reArchiveName.MatchString(name) &&
		!IsPlaceholderWord(name) && !IsReaderNamed(name) && !allCaps(name)
}

// packageCommand is a command that takes Python packages as arguments.
type packageCommand struct {
	// words are the command words that identify it.
	words []string
	// skip is how many operands come before the packages.
	skip int
	// runs marks a command that runs a program. Its first operand is the
	// package, and every word after that belongs to the program.
	runs bool
}

// packageCommands are the install and run commands of pip, pipx, uv, and uvx.
// The operand of uv run is a script and not a package, so it is skipped and
// only the flags before it are read.
var packageCommands = []packageCommand{
	{words: []string{"pip", "install"}},
	{words: []string{"python", "-m", "pip", "install"}},
	{words: []string{"pipx", "install"}},
	{words: []string{"pipx", "inject"}, skip: 1},
	{words: []string{"pipx", "run"}, runs: true},
	{words: []string{"uv", "add"}},
	{words: []string{"uv", "pip", "install"}},
	{words: []string{"uv", "tool", "install"}},
	{words: []string{"uv", "tool", "run"}, runs: true},
	{words: []string{"uv", "run"}, skip: 1, runs: true},
	{words: []string{"uvx"}, runs: true},
}

// packageFlags are the flags of those commands whose value is a package.
var packageFlags = map[string]bool{
	"--spec": true, "--from": true, "--with": true, "-w": true, "--preinstall": true,
	"-e": true, "--editable": true, "--with-editable": true,
}

// runValueFlags are the flags of the run commands that take some other value,
// which must not be read as the program being run.
var runValueFlags = map[string]bool{
	"--python": true, "-p": true, "--index-url": true, "-i": true, "--pip-args": true,
	"--index": true, "--default-index": true, "--backend": true, "--with-requirements": true,
}

// reVersionedPython matches pip and python under the names that carry a
// version, such as pip3 and python3.13.
var reVersionedPython = regexp.MustCompile(`^(pip|python)3(\.\d+)?$`)

// packageArg is one package argument of a command.
type packageArg struct {
	// word is the index of the shell word that holds the argument.
	word int
	// text is the package request, without the flag it may be attached to.
	text string
}

// packageArgs returns the package arguments of a command given as its words,
// or nil when the command is not one that takes Python packages.
func packageArgs(words []string) []packageArg {
	if len(words) == 0 {
		return nil
	}
	named := slices.Clone(words)
	named[0] = reVersionedPython.ReplaceAllString(named[0], "$1")
	i := slices.IndexFunc(packageCommands, func(pc packageCommand) bool {
		return len(named) > len(pc.words) && slices.Equal(named[:len(pc.words)], pc.words)
	})
	if i < 0 {
		return nil
	}
	pc := packageCommands[i]
	var out []packageArg
	skip := pc.skip
	for i := len(pc.words); i < len(words); i++ {
		w := words[i]
		flag, value, attached := strings.Cut(w, "=")
		switch {
		case strings.HasPrefix(w, "-") && attached:
			if packageFlags[flag] {
				out = append(out, packageArg{word: i, text: value})
			}
		case packageFlags[w]:
			if i++; i < len(words) {
				out = append(out, packageArg{word: i, text: words[i]})
			}
		case pc.runs && runValueFlags[w]:
			i++
		case strings.HasPrefix(w, "-"):
		case skip > 0:
			if skip--; pc.runs {
				return out
			}
		default:
			out = append(out, packageArg{word: i, text: w})
			if pc.runs {
				return out
			}
		}
	}
	return out
}

// withoutLiteralExtras blanks the square brackets of every package request a
// reader types as written, so what is left of the line can be searched for
// placeholders. A line no shell parser accepts is returned unchanged.
func withoutLiteralExtras(line string, exists func(string) bool) string {
	if !strings.Contains(line, "[") {
		return line
	}
	parsed, ok := shell.Parse(line)
	if !ok {
		return line
	}
	b := []byte(line)
	for _, c := range parsed.Cmds {
		if c.Name() == "$" {
			c.Words, c.Spans = c.Words[1:], c.Spans[1:]
		}
		c = shell.Invoked(c)
		for _, arg := range packageArgs(c.Words) {
			if arg.word >= len(c.Spans) || !literalExtras(arg.text, exists) {
				continue
			}
			span := c.Spans[arg.word]
			from := strings.IndexByte(line[span.Start:span.End], '[')
			to := strings.IndexByte(line[span.Start:span.End], ']')
			for i := span.Start + from; from >= 0 && i <= span.Start+to; i++ {
				b[i] = ' '
			}
		}
	}
	return string(b)
}
