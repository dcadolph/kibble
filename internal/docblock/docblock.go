// Package docblock reads a markdown document into the regions of it that an
// author marked as code, and into the logical lines those regions contain.
//
// It exists because the layer above it, which decides what a documented line
// means and whether to run it, was living in the same file as the parser that
// produces the lines. Two concerns in one file is why the planner could not be
// separated: anything importing the reader also imported the install model.
// Nothing here knows what an install step is, and nothing here may learn.
package docblock

import (
	"bytes"
	"regexp"
	"sort"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"

	"github.com/dcadolph/kibble/internal/shell"
)

// Block is one region of author-marked code in a README: a fenced block,
// an indented block, or an inline span.
type Block struct {
	// Lang is the fence info language, empty for indented blocks and spans.
	Lang string
	// Heading is the text of the nearest section heading above the block.
	Heading string
	// Intro is the paragraph that introduces the block: the nearest prose
	// above it under the same heading. Docs scope a block in the sentence
	// before it, "on macOS run the following", and a planner that cannot see
	// that sentence convicts commands written for another operating system.
	Intro string
	// Lead is the paragraph that ends directly above a fenced block, within
	// two lines and with no other block between them, empty otherwise. It is
	// where a tutorial names the file a block holds: "create a file named
	// `app.py`" followed by the file's body.
	Lead string
	// Above is the text of the paragraph or list item directly above the
	// block, with no other block between them, and for a span the text it
	// sits in. It is empty when a heading or another block comes first.
	Above string
	// Section numbers the heading the block appears under, in document order
	// from 1, and is 0 above the first. Two sections can share a heading's text.
	Section int
	// Span reports whether this is an inline span rather than a block.
	Span bool
	// Line is the 1-based README line the block's content starts on.
	Line int
	// Lines are the raw code lines.
	Lines []string
	// Title is the title attribute of a fenced block's info string, such as
	// process.py in ```python title="process.py"```, empty when there is none.
	// Documentation sites render it as the name of the file the block holds.
	Title string
	// List numbers the outermost list the block sits in, in document order
	// from 1, and is 0 outside a list. A recipe written as list steps spreads
	// its commands over spans in several items, and nested lists inside an
	// item are the same recipe.
	List int
	// Item is the 1-based index of the outermost list's item the block sits
	// in, and is 0 outside a list.
	Item int
	// Details numbers the outermost HTML details element the block sits in,
	// in document order from 1, and is 0 outside one. A README offers
	// alternative setups as collapsed details under one heading, and each is
	// its own section to a reader who opens only one.
	Details int
}

// reFenceTitle matches a title attribute in a fence's info string, in double
// or single quotes.
var reFenceTitle = regexp.MustCompile(`\btitle=(?:"([^"]*)"|'([^']*)')`)

// reDetailsTag matches an opening or closing HTML details tag and captures
// the slash of a closing one.
var reDetailsTag = regexp.MustCompile(`(?i)<(/?)details\b`)

// admonitionMarker matches the first line of a MkDocs admonition, whose indented
// body is prose that markdown parsers read as an indented code block.
var admonitionMarker = regexp.MustCompile(`^(!!!|\?\?\?\+?)\s`)

// stripFrontMatter blanks a leading YAML or TOML front matter block, keeping the line
// count so line numbers stay right. An unclosed block is returned unchanged.
func stripFrontMatter(src []byte) []byte {
	lines := strings.Split(string(src), "\n")
	fence := strings.TrimRight(lines[0], " \t\r")
	if fence != "---" && fence != "+++" {
		return src
	}
	for i := 1; i < len(lines); i++ {
		if strings.TrimRight(lines[i], " \t\r") != fence {
			continue
		}
		for j := 0; j <= i; j++ {
			lines[j] = ""
		}
		return []byte(strings.Join(lines, "\n"))
	}
	return src
}

// CodeBlocks returns the code the author marked, grouped by block: each
// fenced or indented block is one group of lines, and each inline span is its
// own group.
func CodeBlocks(markdown string) []Block {
	src := stripFrontMatter([]byte(markdown))
	idx := newLineIndex(src)
	doc := goldmark.New().Parser().Parse(text.NewReader(src))
	var blocks []Block
	var heading, intro, lead, above string
	leadEnd, section := 0, 0
	lists, depth, list, item := 0, 0, 0, 0
	detailsSeen, detailsDepth, details := 0, 0, 0
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if h, ok := n.(*ast.HTMLBlock); ok && entering {
			for _, m := range reDetailsTag.FindAllStringSubmatch(htmlBlockText(h, src), -1) {
				switch {
				case m[1] == "":
					if detailsDepth == 0 {
						detailsSeen++
						details = detailsSeen
					}
					detailsDepth++
				case detailsDepth > 0:
					if detailsDepth--; detailsDepth == 0 {
						details = 0
					}
				}
			}
		}
		switch n.(type) {
		case *ast.List:
			if entering {
				if depth == 0 {
					lists++
					list, item = lists, 0
				}
				depth++
			} else if depth--; depth == 0 {
				list, item = 0, 0
			}
		case *ast.ListItem:
			if entering && depth == 1 {
				item++
			}
		}
		if !entering {
			return ast.WalkContinue, nil
		}
		if t, ok := n.(*ast.TextBlock); ok {
			above = spanText(t, src)
			return ast.WalkContinue, nil
		}
		if p, ok := n.(*ast.Paragraph); ok {
			intro = spanText(p, src)
			above = intro
			lead, leadEnd = rawText(p, src), 0
			if ls := p.Lines(); ls.Len() > 0 {
				leadEnd = idx.at(ls.At(ls.Len() - 1).Start)
			}
			return ast.WalkContinue, nil
		}
		b := Block{Heading: heading, Section: section, Intro: intro, Above: above,
			List: list, Item: item, Details: details}
		switch node := n.(type) {
		case *ast.Heading:
			heading = spanText(node, src)
			intro, lead, above = "", "", ""
			section++
			return ast.WalkContinue, nil
		case *ast.FencedCodeBlock:
			b.Lang = string(node.Language(src))
			// The content starts the line after the fence, so a paragraph
			// ending on the line before the fence is two lines up and one
			// with a blank line between is three.
			if lead != "" && leadEnd > 0 && blockLine(node, idx)-leadEnd <= 3 {
				b.Lead = lead
			}
			lead = ""
			if node.Info != nil {
				if m := reFenceTitle.FindStringSubmatch(string(node.Info.Segment.Value(src))); m != nil {
					b.Title = m[1] + m[2]
				}
			}
			b.Lines = strings.Split(BlockText(node, src), "\n")
			if backtickFence(node, src) && transcript(b.Lines) {
				b.Lines = nil
			}
			b.Line = blockLine(node, idx)
		case *ast.CodeBlock:
			lead = ""
			if admonitionMarker.MatchString(intro) {
				nested := admonitionBlocks(node, src, idx, heading, intro)
				for i := range nested {
					nested[i].Details = details
				}
				blocks = append(blocks, nested...)
				return ast.WalkContinue, nil
			}
			b.Lines = strings.Split(BlockText(node, src), "\n")
			b.Line = blockLine(node, idx)
		case *ast.CodeSpan:
			b.Span = true
			b.Lines = strings.Split(spanText(node, src), "\n")
			b.Line = spanLine(node, idx)
		default:
			return ast.WalkContinue, nil
		}
		if !b.Span {
			above = ""
		}
		blocks = append(blocks, b)
		return ast.WalkContinue, nil
	})
	return blocks
}

// htmlBlockText returns the raw text of an HTML block, its closing line
// included.
func htmlBlockText(h *ast.HTMLBlock, src []byte) string {
	var b strings.Builder
	for i := 0; i < h.Lines().Len(); i++ {
		seg := h.Lines().At(i)
		b.Write(seg.Value(src))
	}
	if h.HasClosure() {
		b.Write(h.ClosureLine.Value(src))
	}
	return b.String()
}

// admonitionBlocks parses an admonition body as markdown and returns the code
// blocks nested in it, with lines mapped back to the outer source and the outer
// heading and intro applied where the nested block has none.
func admonitionBlocks(node *ast.CodeBlock, src []byte, idx lineIndex, heading, intro string) []Block {
	start := blockLine(node, idx)
	if start == 0 {
		return nil
	}
	nested := CodeBlocks(BlockText(node, src))
	for i := range nested {
		nested[i].Line += start - 1
		nested[i].Heading = heading
		// The nested parse numbers its own lists, which would collide with
		// the outer document's, so nested blocks count as outside any list.
		nested[i].List, nested[i].Item = 0, 0
		if nested[i].Intro == "" {
			nested[i].Intro = intro
		}
	}
	return nested
}

// CodeLines returns every line the author marked as code, across all blocks.
func CodeLines(markdown string) []string {
	var lines []string
	for _, b := range CodeBlocks(markdown) {
		lines = append(lines, b.Lines...)
	}
	return lines
}

// liner is implemented by code block nodes that expose their raw lines.
type liner interface {
	Lines() *text.Segments
}

// lineIndex holds the offset of every newline in a document, in order.
type lineIndex []int

// newLineIndex indexes the newlines of src.
func newLineIndex(src []byte) lineIndex {
	var idx lineIndex
	for i, c := range src {
		if c == '\n' {
			idx = append(idx, i)
		}
	}
	return idx
}

// at returns the 1-based line number of a byte offset.
func (idx lineIndex) at(offset int) int {
	return 1 + sort.SearchInts(idx, offset)
}

// blockLine returns the README line a code block's content starts on.
func blockLine(l liner, idx lineIndex) int {
	lines := l.Lines()
	if lines.Len() == 0 {
		return 0
	}
	return idx.at(lines.At(0).Start)
}

// spanLine returns the README line an inline code span sits on.
func spanLine(n ast.Node, idx lineIndex) int {
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		if t, ok := c.(*ast.Text); ok {
			return idx.at(t.Segment.Start)
		}
	}
	return 0
}

// BlockText returns the raw text inside a fenced or indented code block.
func BlockText(l liner, src []byte) string {
	var b strings.Builder
	lines := l.Lines()
	for i := 0; i < lines.Len(); i++ {
		seg := lines.At(i)
		b.Write(seg.Value(src))
	}
	return b.String()
}

// spanText returns the text inside an inline code span, so install commands
// written inline in prose are not missed. It descends into nested inline nodes,
// so a heading that mixes prose with code spans keeps both.
func spanText(n ast.Node, src []byte) string {
	var b strings.Builder
	var walk func(ast.Node)
	walk = func(node ast.Node) {
		for c := node.FirstChild(); c != nil; c = c.NextSibling() {
			if t, ok := c.(*ast.Text); ok {
				b.Write(t.Segment.Value(src))
				continue
			}
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

// rawText returns a block node's source lines joined by spaces, markup kept,
// so a backticked file name in a paragraph is still marked as one.
func rawText(l liner, src []byte) string {
	lines := l.Lines()
	parts := make([]string, 0, lines.Len())
	for i := 0; i < lines.Len(); i++ {
		seg := lines.At(i)
		parts = append(parts, strings.TrimSpace(string(seg.Value(src))))
	}
	return strings.Join(parts, " ")
}

// ShownFailures returns the commands of a prompted block whose displayed
// output is an error. Docs sometimes show a command failing on purpose, to
// teach why the corrected form that follows is needed, and the demonstrated
// failure exiting nonzero is the document working as written.
func ShownFailures(block Block) map[string]bool {
	out := map[string]bool{}
	current := ""
	for _, raw := range block.Lines {
		t := strings.TrimSpace(raw)
		if strings.HasPrefix(t, "$ ") {
			current = strings.TrimSpace(strings.TrimPrefix(t, "$ "))
			continue
		}
		if current != "" && reShownError.MatchString(t) {
			out[current] = true
		}
	}
	return out
}

// SourceLineIndex returns a lookup from a prepared logical line back to its
// 1-based README line. The prepared line may have lost a prompt marker or
// gained continuation lines, so the match compares the first physical line
// against each raw block line with the prompt stripped. Unmatched lines fall
// back to the block's first line, and 0 means the block's position is unknown.
func SourceLineIndex(block Block) func(string) int {
	return func(ln string) int {
		if block.Line == 0 {
			return 0
		}
		first := strings.TrimSpace(ln)
		if i := strings.Index(first, "\n"); i >= 0 {
			first = strings.TrimSpace(first[:i])
		}
		for i, raw := range block.Lines {
			raw = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(raw), "$ "))
			if raw == first {
				return block.Line + i
			}
		}
		return block.Line
	}
}

// continues reports whether a line ends in a backslash that continues the
// command onto the next line. A doubled backslash is an escaped backslash and
// ends the command, so only an odd count continues it.
func continues(s string) bool {
	n := 0
	for i := len(s) - 1; i >= 0 && s[i] == '\\'; i-- {
		n++
	}
	return n%2 == 1
}

// backtickFence reports whether a fenced block opens with backticks. A run of
// tildes is also a reStructuredText section underline, and a page read as
// markdown opens a false fence on one: flask's installation page arrives as
// tilde blocks that start on prose and hold its prompted install commands.
func backtickFence(node *ast.FencedCodeBlock, src []byte) bool {
	if node.Lines().Len() == 0 {
		return false
	}
	start := node.Lines().At(0).Start
	if start == 0 {
		return false
	}
	from := bytes.LastIndexByte(src[:start-1], '\n') + 1
	return bytes.HasPrefix(bytes.TrimLeft(src[from:start-1], " \t"), []byte("```"))
}

// transcript reports whether a fenced block shows a session that already ran
// rather than asking the reader to run anything: its first line is output,
// neither a prompted command nor a comment, and a prompted line follows.
// kibble's own README shows its report this way, opening on the repository
// name with the failing command echoed under it after a "$ ", and running
// that echo as an instruction tested a line the document only quotes. Such a
// block keeps no lines. An indented block is left alone: a reStructuredText
// page read as markdown arrives as one indented block that opens on prose
// and still holds the page's prompted commands.
func transcript(raw []string) bool {
	first := ""
	for _, l := range raw {
		if t := strings.TrimSpace(l); t != "" {
			first = t
			break
		}
	}
	if first == "" || strings.HasPrefix(first, "$ ") || strings.HasPrefix(first, "#") ||
		strings.HasPrefix(first, "//") {
		return false
	}
	for _, l := range raw {
		if strings.HasPrefix(strings.TrimSpace(l), "$ ") {
			return true
		}
	}
	return false
}

// PrepareLines normalizes a block's raw lines: prompt-style blocks keep only
// the prompted lines, and two-column usage blocks drop the prose column.
func PrepareLines(raw []string) []string {
	prompted := false
	for _, l := range raw {
		if strings.HasPrefix(strings.TrimSpace(l), "$ ") {
			prompted = true
			break
		}
	}
	if prompted {
		var out []string
		cont := false
		cds := UnpromptedCds(raw)
		for _, l := range raw {
			t := strings.TrimSpace(l)
			switch {
			case cds[t] && !cont:
				out = append(out, t)
			case strings.HasPrefix(t, "$ "):
				c := strings.TrimPrefix(t, "$ ")
				out = append(out, c)
				cont = continues(c)
			case cont:
				// A command split across lines wears the prompt once, so
				// its later lines look like output and were dropped. What
				// survived was the first line still carrying its trailing
				// backslash, which then joined the marker kibble prints
				// after the command and made the script unparseable. The
				// whole session died there, and every document after it
				// went unchecked.
				out = append(out, t)
				cont = continues(t)
			}
		}
		return out
	}
	if twoColumn(raw) {
		var out []string
		for _, l := range raw {
			if m := reTwoColumn.FindStringSubmatch(l); m != nil && commandColumn(m[1]) {
				out = append(out, m[1])
				continue
			}
			out = append(out, l)
		}
		return out
	}
	return raw
}

// twoColumn reports whether a block is a usage table: at least two lines,
// and at least half of the nonempty ones, pair a command with a trailing
// prose description column.
func twoColumn(raw []string) bool {
	total, hits := 0, 0
	for _, l := range raw {
		if strings.TrimSpace(l) == "" {
			continue
		}
		total++
		if m := reTwoColumn.FindStringSubmatch(l); m != nil && commandColumn(m[1]) {
			hits++
		}
	}
	return hits >= 2 && hits*2 >= total
}

// commandColumn reports whether a two-column split left a command the shell
// can actually read, so the split did not cut through a quoted string. It
// used to count quote characters, which called `echo "it's fine"` unbalanced
// for the apostrophe and `echo "a" "b` balanced for the even count.
func commandColumn(s string) bool {
	return shell.Parses(s)
}

// LogicalLines groups physical lines into logical commands: a trailing
// backslash joins the next line, and a heredoc runs to its terminator.
func LogicalLines(raw []string) []string {
	var out []string
	for i := 0; i < len(raw); i++ {
		line := raw[i]
		for strings.HasSuffix(strings.TrimRight(line, " \t"), `\`) && i+1 < len(raw) {
			i++
			line += "\n" + raw[i]
		}
		if m := reHeredoc.FindStringSubmatch(line); m != nil {
			for i+1 < len(raw) {
				i++
				line += "\n" + raw[i]
				if strings.TrimSpace(raw[i]) == m[1] {
					break
				}
			}
		}
		out = append(out, line)
	}
	return out
}

// Flatten renders a logical line as one analyzable string: continuations
// collapse to spaces and only a heredoc's first line is kept, since the
// body is data rather than commands.
func Flatten(logical string) string {
	lines := strings.Split(logical, "\n")
	if reHeredoc.MatchString(lines[0]) {
		return lines[0]
	}
	for i, l := range lines {
		lines[i] = strings.TrimSuffix(strings.TrimRight(l, " \t"), `\`)
	}
	return strings.TrimSpace(strings.Join(lines, " "))
}

// CommandHead returns the command portion of a line, without a trailing
// comment, so placeholder checks ignore prose in comments.
func CommandHead(flat string) string {
	return strings.TrimSpace(StripComment(flat))
}

// TrailingComment returns the trailing shell comment of a line, or empty.
func TrailingComment(flat string) string {
	if i := strings.Index(flat, " #"); i >= 0 {
		return flat[i:]
	}
	return ""
}

// ProseOnly returns a document with its fenced code blocks removed, so a rule
// about what a document says is not answered by what it demonstrates.
func ProseOnly(markdown string) string {
	var b strings.Builder
	fenced := false
	for _, line := range strings.Split(string(stripFrontMatter([]byte(markdown))), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "```") {
			fenced = !fenced
			continue
		}
		if !fenced {
			b.WriteString(line)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// ShellLangs are fence languages treated as shell recipes. The empty string
// covers indented blocks and fences with no info string.
var ShellLangs = map[string]bool{
	"": true, "sh": true, "bash": true, "shell": true, "zsh": true,
	"console": true, "shell-session": true, "text": true, "plain": true,
}

var (
	// reTwoColumn matches a usage line whose command is followed by a prose
	// description column: at least three spaces, then a capitalized sentence.
	reTwoColumn = regexp.MustCompile(`^(.*\S)\s{3,}([A-Z].*)$`)
	// reHeredoc matches a heredoc start and captures its terminator.
	reHeredoc = regexp.MustCompile(`<<-?\s*['"]?(\w+)['"]?`)
)

// rePlaceholder matches tokens a reader must replace before running:
// angle-bracket slots, including a synopsis slot with spaces such as
// <command name>, xxxx runs, path/to/ and /home/user stand-ins,
// double-brace templates such as a config example's {{.Field | quote}}, a
// repository under a stand-in owner such as github.com/example/, a stand-in ref
// such as @fix-something, values that trail off in an ellipsis, an ellipsis
// standing in for a leading path such as .../install.sh, numbered all-caps
// stand-ins such as UTILITY_1, and an all-caps name joined by a hyphen or an
// underscore inside a URL, such as skaffold's http://EXTERNAL_IP:8080 or
// streamlink's refs/pull/PULL-REQUEST-ID. A URL holds such a name only as a
// slot: a value the document sets arrives as $NAME. Outside a URL the same
// shape is usually a real variable name, as in export GITHUB_TOKEN. The
// ellipsis is ignored after a slash so a Go package pattern such as ./... is
// not mistaken for one.
var rePlaceholder = regexp.MustCompile(
	`<[^<>\s]+>|=<[^<>]+>|(^|[^${])\{[A-Za-z][A-Za-z0-9_]*\}|(^|\s)\[[^\[\]\s]+\](\s|$)` +
		`|\{\{[^{}]*\}\}` +
		`|\[[^\[\]]*--[^\[\]]*\]|\[[A-Za-z][^\[\]]*\]` +
		`|\bxxxx\b|\*\*\*|\bpath/to/|/(home|Users)/(user|you|me|username|yourname)\b` +
		`|<[A-Za-z][\w.-]*(?: [\w.-]+)+>` +
		`|(github|gitlab)\.com/(example|your-?(org|user|name)|username|owner|contributor|someone` +
		`|yourusername|your-github-username|my-?org|my-?user)/` +
		`|@(fix-something|my-branch|some-branch|your-branch|feature-branch|abc123def|abc123` +
		`|deadbeef|1234567|123abc)\b` +
		`|(^|[^/])\.\.\.($|[\s'"./])|\b[A-Z][A-Z]+_[0-9]+\b` +
		`|://([^\s'"]*[/@:.=?&])?[A-Z][A-Z0-9]*([_-][A-Z0-9]+)+($|[/:.?&#@'"\s])`)

// ResolveToolPath replaces a stand-in path to a program in command position,
// such as path/to/tool, /path/to/tool, <path/to/tool>, or <path/to/<tool>>,
// with the program's bare name when owned reports that the session installs
// it. pyenv documents its own flag as `<path/to/pyenv> --install`, and reading
// that as a placeholder left the one wrong line of its README untested. A
// stand-in path to anything else, such as path/to/file.txt or a tool the
// session does not install, is returned unchanged and stays a placeholder.
// Leading indentation and a "$ " prompt are kept.
func ResolveToolPath(line string, owned func(string) bool) string {
	body := strings.TrimLeft(line, " \t")
	lead := line[:len(line)-len(body)]
	if strings.HasPrefix(body, "$ ") {
		lead += "$ "
		body = body[2:]
	}
	word, rest, spaced := strings.Cut(body, " ")
	if spaced {
		rest = " " + rest
	}
	if strings.Count(word, "<") != strings.Count(word, ">") {
		return line
	}
	name, ok := strings.CutPrefix(strings.TrimPrefix(strings.NewReplacer("<", "", ">", "").Replace(word), "/"),
		"path/to/")
	if !ok || !reToolName.MatchString(name) || !owned(name) {
		return line
	}
	return lead + name + rest
}

// reToolName matches a program name with no path in it.
var reToolName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*$`)

// HasPlaceholder reports whether s holds a token the reader must replace
// before running it. The planner asks it of an example line and the extractor
// asks it of an install line, so both read placeholders the same way.
func HasPlaceholder(s string) bool {
	return HasPlaceholderIn(s, nil)
}

// HasPlaceholderIn is HasPlaceholder for a line that runs in a checkout, where
// exists reports whether the checkout holds a path. It lets the extras of a
// local project, as in `pip install -e "./plugin[dev]"`, read as written.
func HasPlaceholderIn(s string, exists func(string) bool) bool {
	return rePlaceholder.MatchString(withoutMarkup(withoutLiteralExtras(s, exists))) || hasNumberedSlot(s)
}

// reNumberedSlot matches a whole shell word that is a numbered template slot
// such as {0} or {1}, the shape a tool's own command template leaves for the
// reader to fill.
var reNumberedSlot = regexp.MustCompile(`^\{[0-9]+\}$`)

// hasNumberedSlot reports whether one of the line's shell words is a numbered
// slot. It reads parsed words rather than flat text so that a slot inside a
// quoted argument, which the tool itself fills, is not a placeholder.
func hasNumberedSlot(s string) bool {
	for _, w := range shell.ArgWordsOrFields(s) {
		if reNumberedSlot.MatchString(w) {
			return true
		}
	}
	return false
}

// reShownError matches output a doc displays under a command to demonstrate
// it failing, such as a usage screen or an error message.
var reShownError = regexp.MustCompile(
	`^(USAGE:|usage:|[Ee]rror[: ])` +
		`|\b(is not allowed|not supported|cannot be|could not|unable to|` +
		`failed to|invalid |unknown |no such |must be |not permitted|` +
		`is required|not recognized)`)

// StripComment removes a trailing shell comment from a code line.
func StripComment(line string) string {
	if i := strings.Index(line, " #"); i >= 0 {
		return line[:i]
	}
	return line
}
