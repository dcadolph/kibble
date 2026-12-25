package evidence

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/dcadolph/kibble/internal/shell"
)

// recipeDir is the directory a recipe's commands start in. Only whether one
// path lies under another is ever asked of it.
const recipeDir = "/work"

var (
	// reNoSuchPath matches a program that places files, or the shell's own cd,
	// failing to find a path, capturing the program and the path.
	reNoSuchPath = regexp.MustCompile(
		`^(mv|cp|install|chmod): cannot (?:stat|access) '([^']+)': No such file or directory` +
			`|^bash: line \d+: (cd): ([^:]+): No such file or directory`)
	// reFetchTrouble matches a download or an unpacking program reporting
	// anything, after which the archive may not be whole.
	reFetchTrouble = regexp.MustCompile(`^(?:curl|wget|tar|bsdtar|gzip|gunzip|xz|bzip2|unzip): `)
	// reTarExtract matches tar's first argument asking it to extract.
	reTarExtract = regexp.MustCompile(`^(?:-?[A-Za-z]*x[A-Za-z]*|--extract|--get)$`)
	// reNotLiteral matches a word the shell expands.
	reNotLiteral = regexp.MustCompile("[$`*?\\[{~]")
)

// missingFromArchive convicts when a release recipe downloads and unpacks an
// archive without trouble and then names a literal path under the directory it
// unpacked into that is not there. wait4x's README moves
// /tmp/wait4x-linux-amd64/wait4x, and the archive holds wait4x at its root.
func missingFromArchive(lines []string, _ string, doc Context) (string, bool) {
	if len(doc.Recipe) == 0 {
		return "", false
	}
	if _, trouble := firstMatch(lines, reFetchTrouble); trouble {
		return "", false
	}
	for _, l := range lines {
		m := reNoSuchPath.FindStringSubmatch(l)
		if m != nil && absentAfterUnpack(doc.Recipe, m[1]+m[3], m[2]+m[4]) {
			return l, true
		}
	}
	return "", false
}

// absentAfterUnpack reports whether the recipe writes missing out as an
// argument of prog, under a directory an earlier command unpacked a download
// into, with no command in between that took it away.
func absentAfterUnpack(recipe []string, prog, missing string) bool {
	if reNotLiteral.MatchString(missing) {
		return false
	}
	line, ok := shell.Parse(strings.Join(recipe, "\n"))
	if !ok {
		return false
	}
	cwd, fetched := recipeDir, false
	var unpacked []string
	for _, c := range line.Cmds {
		c = shell.Invoked(c)
		if len(c.Words) == 0 {
			continue
		}
		args := c.Words[1:]
		if c.Name() == prog && slices.Contains(args, missing) {
			full := resolve(cwd, missing)
			return full != "" && slices.ContainsFunc(unpacked, func(dir string) bool {
				return strings.HasPrefix(full, strings.TrimSuffix(dir, "/")+"/")
			})
		}
		switch c.Name() {
		case "curl", "wget":
			fetched = true
		case "tar", "bsdtar", "unzip":
			if dir := unpackDir(c.Name(), args, cwd); fetched && dir != "" {
				unpacked = append(unpacked, dir)
			}
		case "mv", "rm":
			if slices.Contains(args, missing) {
				return false
			}
		case "cd":
			cwd = resolve(cwd, c.Arg(0))
		case "pushd", "popd":
			cwd = ""
		}
	}
	return false
}

// unpackDir returns the directory an unpacking command writes into, or empty
// when it does not unpack or the directory is not one the recipe writes out.
func unpackDir(prog string, args []string, cwd string) string {
	short, long := "-C", "--directory"
	if prog == "unzip" {
		short, long = "-d", "--directory"
	} else if !slices.ContainsFunc(args, reTarExtract.MatchString) {
		return ""
	}
	for i, a := range args {
		switch {
		case (a == short || a == long) && i+1 < len(args):
			return resolve(cwd, args[i+1])
		case strings.HasPrefix(a, long+"="):
			return resolve(cwd, strings.TrimPrefix(a, long+"="))
		}
	}
	return cwd
}

// resolve returns target read from cwd, or empty when either is not known.
func resolve(cwd, target string) string {
	switch {
	case target == "" || reNotLiteral.MatchString(target):
		return ""
	case path.IsAbs(target):
		return path.Clean(target)
	case cwd == "":
		return ""
	}
	return path.Join(cwd, target)
}
