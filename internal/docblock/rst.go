package docblock

import (
	"path/filepath"
	"regexp"
	"strings"
)

var (
	// reRSTDirective matches a directive line, its indent, name, and argument.
	reRSTDirective = regexp.MustCompile(`^(\s*)\.\.\s+([A-Za-z0-9_:-]+)::(?:\s+(.*))?$`)
	// reRSTMarkup matches the other explicit markup lines: comments, link
	// targets, and substitution definitions.
	reRSTMarkup = regexp.MustCompile(`^(\s*)\.\.(?:\s|$)`)
	// reRSTOption matches a directive option line such as ":caption: Setup".
	reRSTOption = regexp.MustCompile(`^\s*:[A-Za-z0-9_-]+:`)
)

// rstCodeDirectives are the directive names that hold a code block.
var rstCodeDirectives = map[string]bool{"code-block": true, "code": true, "sourcecode": true}

// IsRST reports whether a document name is reStructuredText.
func IsRST(name string) bool {
	return strings.EqualFold(filepath.Ext(name), ".rst")
}

// FromRST rewrites a reStructuredText document as Markdown that CodeBlocks
// reads by the same rules as a Markdown page. A code-block directive becomes a
// fence in its language, a literal block (a paragraph ending in "::") becomes
// a console fence when its first line is a "$" prompt, and section titles
// become headings. Any other literal block and every comment is blanked, and
// other indented text is dedented into prose, so that nothing reStructuredText
// indents reads as a Markdown code block. Each source line keeps its line
// number, so a result still points at the line a reader sees. The one
// exception is a block with no blank line after it, whose closing fence is
// inserted and moves the lines after it down by one.
func FromRST(src string) string {
	return fromRST(src, false)
}

// FromRSTWithLiterals is FromRST with every literal block kept. One with no
// prompt becomes a fence in LiteralLang, for a caller that reads a page's code
// and runs none of it.
func FromRSTWithLiterals(src string) string {
	return fromRST(src, true)
}

// fromRST rewrites a document for FromRST and FromRSTWithLiterals.
func fromRST(src string, literals bool) string {
	r := rstDoc{lines: strings.Split(src, "\n"), literals: literals}
	r.out = make([]string, len(r.lines))
	r.after = map[int]string{}
	r.before = map[int]string{}
	for i := 0; i < len(r.lines); {
		i = r.convert(i)
	}
	var b strings.Builder
	for i, l := range r.out {
		if i > 0 {
			b.WriteByte('\n')
		}
		if s, ok := r.before[i]; ok {
			b.WriteString(s + "\n")
		}
		b.WriteString(l)
		if s, ok := r.after[i]; ok {
			b.WriteString("\n" + s)
		}
	}
	return b.String()
}

// rstDoc holds a reStructuredText document while FromRST rewrites it.
type rstDoc struct {
	// lines are the source lines.
	lines []string
	// out holds the rewritten line for each source line.
	out []string
	// before holds a line inserted ahead of a source line.
	before map[int]string
	// after holds a line inserted behind a source line.
	after map[int]string
	// literals keeps a literal block with no prompt as a fence of its own.
	literals bool
}

// LiteralLang is the fence language FromRSTWithLiterals gives a literal block
// that opens with no prompt.
const LiteralLang = "rst-literal"

// convert rewrites the construct starting at line i and returns the index of
// the first line after it.
func (r *rstDoc) convert(i int) int {
	line := r.lines[i]
	if m := reRSTDirective.FindStringSubmatch(line); m != nil {
		end := r.bodyEnd(i, len(m[1]))
		if rstCodeDirectives[m[2]] {
			lang, _, _ := strings.Cut(strings.TrimSpace(m[3]), " ")
			r.fence(i, i, end, lang, true)
			return end
		}
		// The body of any other directive is prose or nested directives, so
		// it is read line by line. Its argument, such as a tab's label, is
		// kept as text, since it often names the platform the body is for.
		r.out[i] = strings.TrimSpace(m[3])
		j := i + 1
		for j < end && reRSTOption.MatchString(r.lines[j]) {
			j++
		}
		return j
	}
	if m := reRSTMarkup.FindStringSubmatch(line); m != nil {
		return r.bodyEnd(i, len(m[1]))
	}
	trimmed := strings.TrimSpace(line)
	if strings.HasSuffix(trimmed, "::") && r.opensLiteral(i) {
		switch {
		case trimmed == "::":
		case strings.HasSuffix(trimmed, " ::"):
			r.out[i] = prose(strings.TrimSuffix(trimmed, " ::"))
		default:
			r.out[i] = prose(strings.TrimSuffix(trimmed, ":"))
		}
		end := r.bodyEnd(i, indentOf(line))
		r.fence(i, i+1, end, "console", false)
		return end
	}
	if adornment(trimmed) {
		return r.title(i)
	}
	r.out[i] = prose(trimmed)
	return i + 1
}

// title rewrites a section adornment at line i, with the title it marks, and
// returns the index of the first line after them. An adornment that marks no
// title is a transition and becomes a blank line.
func (r *rstDoc) title(i int) int {
	mark := strings.TrimSpace(r.lines[i])
	// An overline: the title follows and the same adornment closes it.
	if i+2 < len(r.lines) && strings.TrimSpace(r.lines[i+2]) == mark &&
		strings.TrimSpace(r.lines[i+1]) != "" && !adornment(strings.TrimSpace(r.lines[i+1])) {
		r.out[i+1] = "## " + strings.TrimSpace(r.lines[i+1])
		return i + 3
	}
	// An underline: the title is the line above, at the left margin.
	if i > 0 && indentOf(r.lines[i-1]) == 0 && indentOf(r.lines[i]) == 0 {
		above := strings.TrimSpace(r.lines[i-1])
		if above != "" && !adornment(above) && (len(mark) >= len(above) || len(mark) >= 3) {
			r.out[i-1] = "## " + above
		}
	}
	return i + 1
}

// opensLiteral reports whether the paragraph line at i, which ends in "::",
// is followed by an indented literal block.
func (r *rstDoc) opensLiteral(i int) bool {
	if reRSTDirective.MatchString(r.lines[i]) {
		return false
	}
	for k := i + 1; k < len(r.lines); k++ {
		if strings.TrimSpace(r.lines[k]) == "" {
			continue
		}
		return indentOf(r.lines[k]) > indentOf(r.lines[i])
	}
	return false
}

// bodyEnd returns the index of the first line after the indented body of the
// construct at line i, whose own indent is indent.
func (r *rstDoc) bodyEnd(i, indent int) int {
	j := i + 1
	for j < len(r.lines) && (strings.TrimSpace(r.lines[j]) == "" || indentOf(r.lines[j]) > indent) {
		j++
	}
	return j
}

// fence rewrites the block whose construct starts at line start and whose
// body ends before end. Lines from first on may be overwritten, since the
// construct's own line is a heading for a directive and a paragraph for a
// literal block. A directive's block becomes a fence in its language. A
// literal block becomes one only when its first line is a "$" prompt, since
// a literal block with no prompt is as likely output or a file as a command.
func (r *rstDoc) fence(start, first, end int, lang string, directive bool) {
	k := start + 1
	if directive {
		for k < end && reRSTOption.MatchString(r.lines[k]) {
			k++
		}
	}
	f, l := -1, -1
	for j := k; j < end; j++ {
		if strings.TrimSpace(r.lines[j]) != "" {
			if f < 0 {
				f = j
			}
			l = j
		}
	}
	if f < 0 {
		return
	}
	if !directive {
		head := strings.TrimSpace(r.lines[f])
		if head != "$" && !strings.HasPrefix(head, "$ ") {
			if !r.literals {
				return
			}
			lang = LiteralLang
		}
	}
	ci := -1
	for j := f; j <= l; j++ {
		if strings.TrimSpace(r.lines[j]) == "" {
			continue
		}
		if n := indentOf(r.lines[j]); ci < 0 || n < ci {
			ci = n
		}
	}
	open := "```" + lang
	if f-1 >= first {
		r.out[f-1] = open
	} else {
		r.before[f] = open
	}
	for j := f; j <= l; j++ {
		if len(r.lines[j]) > ci {
			r.out[j] = r.lines[j][ci:]
		}
	}
	if l+1 < end {
		r.out[l+1] = "```"
	} else {
		r.after[l] = "```"
	}
}

// adornment reports whether s is a section adornment or transition: one
// punctuation character repeated at least twice.
func adornment(s string) bool {
	if len(s) < 2 {
		return false
	}
	c := s[0]
	if !strings.ContainsRune("!\"#$%&'()*+,-./:;<=>?@[\\]^_`{|}~", rune(c)) {
		return false
	}
	return strings.Count(s, string(c)) == len(s)
}

// prose returns a dedented text line that Markdown reads as text: a line
// opening with a fence or a hash would otherwise open a code block or a
// heading the document never had.
func prose(s string) string {
	if strings.HasPrefix(s, "```") || strings.HasPrefix(s, "~~~") || strings.HasPrefix(s, "#") {
		return `\` + s
	}
	return s
}

// indentOf returns the number of leading spaces and tabs in s.
func indentOf(s string) int {
	return len(s) - len(strings.TrimLeft(s, " \t"))
}
