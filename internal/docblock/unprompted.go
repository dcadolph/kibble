package docblock

import (
	"path"
	"regexp"
	"slices"
	"strings"
)

var (
	// reBareCd matches a cd into one relative directory and nothing else.
	reBareCd = regexp.MustCompile(`^cd\s+(\./)?([\w][\w.-]*)/?$`)
	// reInclude matches an include directive a documentation site renders
	// into the page: mkdocs' {* path *} and the snippets extension's --8<--.
	reInclude = regexp.MustCompile(`\{\*\s*\S+.*\*\}|--8<--`)
	// reIncludeLine matches a line that is an include directive and nothing
	// else, so the site puts another file's text in its place.
	reIncludeLine = regexp.MustCompile(`^\s*(?:\{\*\s*\S+.*\*\}|--8<--(?:\s.*)?)\s*$`)
)

// scaffoldNames are the commands whose new project directory is named by the
// first word after the verb.
var scaffoldNames = map[string][]string{
	"uv": {"init"}, "cargo": {"new"}, "poetry": {"new"},
}

// UnpromptedCdNote is the note a cd run under the unprompted-cd rule carries.
const UnpromptedCdNote = "cd shown without a prompt; kibble ran it because the comment tells the reader to"

// unpromptedCd returns the cd an unprompted line makes, when the prompted
// block may run it: a bare cd into a relative directory an earlier prompted
// line of the block just created, right after a // or # comment telling the
// reader to. typer's packaging tutorial shows `$ uv init --package
// rick-portal-gun`, then "// Enter the new project directory" and
// `cd ./rick-portal-gun` with no prompt, so the page renders the cd as output
// and every later line ran one directory too high. Nothing else unprompted
// runs.
func unpromptedCd(line, before string, created map[string]bool) string {
	m := reBareCd.FindStringSubmatch(strings.TrimSpace(line))
	if m == nil {
		return ""
	}
	prev := strings.TrimSpace(before)
	if !strings.HasPrefix(prev, "//") && !strings.HasPrefix(prev, "#") {
		return ""
	}
	if !created[m[2]] {
		return ""
	}
	return strings.TrimSpace(line)
}

// createdDirs returns the directories a prompted command creates in the
// working directory: those mkdir names, and the project a scaffold names.
func createdDirs(cmd string) []string {
	words := strings.Fields(cmd)
	if len(words) < 2 {
		return nil
	}
	var out []string
	if words[0] == "mkdir" {
		for _, w := range words[1:] {
			if !strings.HasPrefix(w, "-") {
				out = append(out, path.Clean(strings.TrimPrefix(w, "./")))
			}
		}
		return out
	}
	verbs, ok := scaffoldNames[words[0]]
	if !ok {
		return nil
	}
	verb := ""
	for _, w := range words[1:] {
		switch {
		case strings.HasPrefix(w, "-"):
		case verb == "":
			for _, v := range verbs {
				if w == v {
					verb = w
				}
			}
			if verb == "" {
				return nil
			}
		default:
			return []string{path.Clean(strings.TrimPrefix(w, "./"))}
		}
	}
	return nil
}

// UnpromptedCds returns the unprompted cd lines a prompted block runs under
// the unprompted-cd rule, so the plan can note them.
func UnpromptedCds(raw []string) map[string]bool {
	out := map[string]bool{}
	created := map[string]bool{}
	for i, l := range raw {
		t := strings.TrimSpace(l)
		if c, ok := strings.CutPrefix(t, "$ "); ok {
			for _, d := range createdDirs(c) {
				created[d] = true
			}
			continue
		}
		if i > 0 {
			if cd := unpromptedCd(t, raw[i-1], created); cd != "" {
				out[cd] = true
			}
		}
	}
	return out
}

// HasIncludes reports whether a document pulls code into the page through an
// include directive its site renders, which kibble does not.
func HasIncludes(markdown string) bool {
	return reInclude.MatchString(markdown)
}

// HasIncludeLine reports whether a block's lines hold an include directive
// where the site shows the reader another file's text.
func HasIncludeLine(lines []string) bool {
	return slices.ContainsFunc(lines, reIncludeLine.MatchString)
}
