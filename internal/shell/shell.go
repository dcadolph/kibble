package shell

import (
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// The planner used to read documented commands with strings.Fields and a
// quote counter. That model cannot tell `tool --name "hello world"` from
// `tool --name hello world`, and every rule built on top of it inherited the
// mistake: a quoted path looked like two arguments, a filename inside a
// substitution looked like a bare word, and a configuration rule matched a
// substring of a command it was never written for.
//
// This file is the boundary where that stops. A documented line is parsed by
// a real bash parser, and everything downstream asks the parse rather than
// the string. What the parser cannot read is reported as unreadable instead
// of guessed at, since a verifier that guesses at syntax has no business
// claiming what the command did.

// Cmd is one simple command from a documented line, with its words as
// the shell would split them.
type Cmd struct {
	// Assigns are the NAME=value prefixes attached to this command.
	Assigns []string
	// Words are the command and its arguments, one word per argument, with
	// quoting resolved. A word whose value depends on an expansion keeps the
	// expansion's source text, since its real value is unknown until it runs.
	Words []string
	// Spans are where each of Words sits in the line as written, quotes
	// included. A declaration such as export has none.
	Spans []Span
	// Expanded marks a command holding a substitution or expansion whose
	// value kibble cannot know without running it, in an argument or in an
	// assignment prefixing the command.
	Expanded bool
	// Globbed marks a command with an unquoted pattern in an argument, which
	// the shell replaces with however many files match it.
	Globbed bool
	// Discarded marks a command whose failure the line throws away: one that
	// another command follows after a semicolon or a newline, or one with only
	// `true`, `:`, `exit 0`, `echo`, or `printf` after its `||`.
	Discarded bool
}

// Span is the byte range one word covers in a line.
type Span struct {
	// Start is the offset of the word's first byte.
	Start int
	// End is the offset just past the word's last byte.
	End int
}

// Name returns the command's program name, or empty when it has none.
func (c Cmd) Name() string {
	if len(c.Words) == 0 {
		return ""
	}
	return c.Words[0]
}

// Arg returns the nth argument after the program name, or empty when the
// command has no such argument.
func (c Cmd) Arg(n int) string {
	if n+1 >= len(c.Words) {
		return ""
	}
	return c.Words[n+1]
}

// Line is a parsed documented line.
type Line struct {
	// Cmds are the simple commands the line runs, in source order, including
	// those inside pipelines, lists, subshells, and compound statements.
	Cmds []Cmd
	// Structured marks a line that is more than one simple command: a
	// pipeline, a list, a redirect, a subshell, a loop, or a conditional.
	Structured bool
	// StateChanging marks a line whose effect is on the shell itself, so
	// running it anywhere but the session's own shell would lose that effect.
	// A bare assignment, a cd, an export, a source, and their relatives all
	// qualify, wherever they appear in the line.
	StateChanging bool
	// Heredoc marks a line carrying a here-document body.
	Heredoc bool
	// Background marks a line the document itself puts in the background.
	Background bool
}

// shellBuiltins are the commands whose whole purpose is to change the shell
// running them. A line containing one cannot be moved into a subshell
// without discarding what it was documented to do.
var shellBuiltins = map[string]bool{
	"cd": true, "export": true, "source": true, ".": true, "eval": true,
	"unset": true, "alias": true, "set": true, "shopt": true, "trap": true,
	"exec": true, "pushd": true, "popd": true, "declare": true, "typeset": true,
	"readonly": true, "local": true, "umask": true, "ulimit": true,
}

// Parse Parses one documented logical line. The second result is false
// when the line is not something a bash parser accepts, which is a fact
// about the line worth reporting rather than a reason to fall back to
// splitting on spaces.
func Parse(cmd string) (Line, bool) {
	parser := syntax.NewParser(syntax.KeepComments(false), syntax.Variant(syntax.LangBash))
	file, err := parser.Parse(strings.NewReader(cmd), "")
	if err != nil {
		return Line{}, false
	}
	var line Line
	for _, stmt := range file.Stmts {
		if stmt.Background {
			line.Background = true
		}
		if len(stmt.Redirs) > 0 {
			line.Structured = true
		}
		for _, r := range stmt.Redirs {
			if r.Hdoc != nil {
				line.Heredoc = true
			}
		}
	}
	simple := 0
	thrown := map[*syntax.CallExpr]bool{}
	markDiscarded(file.Stmts, false, thrown)
	syntax.Walk(file, func(node syntax.Node) bool {
		switch n := node.(type) {
		case *syntax.BinaryCmd, *syntax.Subshell, *syntax.IfClause, *syntax.ForClause,
			*syntax.WhileClause, *syntax.CaseClause, *syntax.Block,
			*syntax.LetClause, *syntax.TimeClause, *syntax.ArithmCmd, *syntax.TestClause:
			line.Structured = true
		case *syntax.FuncDecl:
			// Defining a function changes the shell exactly as cd and export do,
			// and a definition made in a subshell is gone when it exits. Marked
			// only as structured, such a line was isolated for its timeout, and
			// the next documented line failed: hyperfine's README defines
			// my_function and then exports it, and the export reported that no
			// such function existed. The document was right and the session had
			// thrown the definition away.
			line.Structured = true
			line.StateChanging = true
		case *syntax.DeclClause:
			// export, declare, local, readonly, and typeset are their own node
			// rather than ordinary calls, so a line changing the environment
			// through one would otherwise look like it changed nothing.
			simple++
			line.StateChanging = true
			c := Cmd{Words: []string{n.Variant.Value}}
			for _, a := range n.Args {
				if a.Name != nil {
					c.Assigns = append(c.Assigns, a.Name.Value)
				}
			}
			line.Cmds = append(line.Cmds, c)
		case *syntax.CallExpr:
			simple++
			c := Cmd{Discarded: thrown[n]}
			for _, a := range n.Assigns {
				if a.Name != nil {
					c.Assigns = append(c.Assigns, a.Name.Value)
				}
				if a.Value != nil {
					if _, literal := wordText(a.Value); !literal {
						c.Expanded = true
					}
				}
			}
			for _, w := range n.Args {
				text, literal := wordText(w)
				if !literal {
					c.Expanded = true
				}
				c.Globbed = c.Globbed || globbed(w)
				c.Words = append(c.Words, text)
				c.Spans = append(c.Spans, Span{Start: int(w.Pos().Offset()), End: int(w.End().Offset())})
			}
			// A CallExpr with assignments and no words is a bare assignment,
			// which is the shell's own state and nothing else's.
			if len(c.Words) == 0 && len(c.Assigns) > 0 {
				line.StateChanging = true
			}
			if shellBuiltins[c.Name()] {
				line.StateChanging = true
			}
			line.Cmds = append(line.Cmds, c)
		}
		return true
	})
	if simple > 1 {
		line.Structured = true
	}
	return line, true
}

// markDiscarded records in out every simple command of a list whose failure
// the line throws away. last says whether the failure of the list's final
// statement is thrown away by what encloses it. A command inside a loop or a
// conditional is never recorded.
func markDiscarded(stmts []*syntax.Stmt, last bool, out map[*syntax.CallExpr]bool) {
	for i, s := range stmts {
		markStmt(s, i < len(stmts)-1 && !s.Background || i == len(stmts)-1 && last, out)
	}
}

// markStmt records the simple commands of one statement whose failure is
// thrown away, where discarded says whether the statement's own failure is.
func markStmt(s *syntax.Stmt, discarded bool, out map[*syntax.CallExpr]bool) {
	switch c := s.Cmd.(type) {
	case *syntax.CallExpr:
		out[c] = discarded
	case *syntax.Subshell:
		markDiscarded(c.Stmts, discarded, out)
	case *syntax.Block:
		markDiscarded(c.Stmts, discarded, out)
	case *syntax.BinaryCmd:
		left := discarded
		if c.Op == syntax.OrStmt {
			// A real command after || is the document handling the failure
			// itself, whatever follows the pair.
			left = onlySucceeds(c.Y)
		}
		markStmt(c.X, left, out)
		markStmt(c.Y, discarded, out)
	}
}

// onlySucceeds reports whether a statement does nothing but succeed, so its
// place after || throws a failure away rather than answering it.
func onlySucceeds(s *syntax.Stmt) bool {
	c, ok := s.Cmd.(*syntax.CallExpr)
	if !ok || len(c.Args) == 0 {
		return false
	}
	name, _ := wordText(c.Args[0])
	switch name {
	case "true", ":", "echo", "printf":
		return true
	case "exit":
		if len(c.Args) != 2 {
			return false
		}
		code, _ := wordText(c.Args[1])
		return code == "0"
	}
	return false
}

// reGlob matches a pattern character no backslash escapes.
var reGlob = regexp.MustCompile(`(?:^|[^\\])[*?\[]`)

// globbed reports whether a word holds an unquoted file pattern.
func globbed(w *syntax.Word) bool {
	for _, part := range w.Parts {
		if lit, ok := part.(*syntax.Lit); ok && reGlob.MatchString(lit.Value) {
			return true
		}
	}
	return false
}

// wordText renders one shell word as the value it will have, and reports
// whether that value is known without running anything. A literal, a quoted
// literal, and a concatenation of both are known. An expansion is not, so
// its source text is returned and the word is marked unknown, which lets a
// caller see the shape of the argument without pretending to know its value.
func wordText(w *syntax.Word) (string, bool) {
	var b strings.Builder
	literal := true
	for _, part := range w.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			// The parser keeps escapes in a literal's text, so `some\ path`
			// arrives with its backslash. Resolving it here is what makes the
			// word equal the filename the command will actually receive.
			b.WriteString(unescapeLit(p.Value))
		case *syntax.SglQuoted:
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			for _, inner := range p.Parts {
				switch q := inner.(type) {
				case *syntax.Lit:
					b.WriteString(q.Value)
				default:
					literal = false
					b.WriteString(nodeText(q))
				}
			}
		default:
			literal = false
			b.WriteString(nodeText(part))
		}
	}
	return b.String(), literal
}

// unescapeLit resolves the backslash escapes of an unquoted literal, so a
// word's text is the value the command receives rather than its source. A
// trailing backslash is left alone, since it escapes nothing.
func unescapeLit(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) {
			i++
			if s[i] == '\n' {
				continue
			}
			b.WriteByte(s[i])
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// nodeText returns a node's original source text, for the parts of a word
// whose value cannot be known without running the line.
func nodeText(node syntax.Node) string {
	var b strings.Builder
	if err := syntax.NewPrinter().Print(&b, node); err != nil {
		return ""
	}
	return b.String()
}

// Words returns the words of the first simple command in a line, with
// quoting resolved, and reports whether the line parsed. It is the honest
// replacement for strings.Fields: a quoted argument comes back as one word.
func Words(cmd string) ([]string, bool) {
	line, ok := Parse(cmd)
	if !ok || len(line.Cmds) == 0 {
		return nil, ok
	}
	return line.Cmds[0].Words, true
}

// ArgWords returns every word of every simple command in a line, which
// is what a rule about the line's arguments needs to consider. Assignment
// prefixes are not words and are not included.
func ArgWords(cmd string) ([]string, bool) {
	line, ok := Parse(cmd)
	if !ok {
		return nil, false
	}
	var out []string
	for _, c := range line.Cmds {
		out = append(out, c.Words...)
	}
	return out, true
}

// Writes returns the files a line redirects output into, as written, wherever
// in the line the redirect sits. A target whose name depends on an expansion
// is left out, since its real value is unknown until it runs.
func Writes(cmd string) []string {
	parser := syntax.NewParser(syntax.KeepComments(false), syntax.Variant(syntax.LangBash))
	file, err := parser.Parse(strings.NewReader(cmd), "")
	if err != nil {
		return nil
	}
	var out []string
	syntax.Walk(file, func(node syntax.Node) bool {
		stmt, ok := node.(*syntax.Stmt)
		if !ok {
			return true
		}
		for _, r := range stmt.Redirs {
			switch r.Op {
			case syntax.RdrOut, syntax.AppOut, syntax.RdrAll, syntax.AppAll, syntax.RdrClob:
			default:
				continue
			}
			if r.Word == nil {
				continue
			}
			if text, literal := wordText(r.Word); literal && text != "" {
				out = append(out, text)
			}
		}
		return true
	})
	return out
}

// HidesErrors reports whether a line sends any command's error output somewhere
// a reader of the session would not see it: into a file, or into standard
// output that itself goes to a file or another program. A line the parser cannot
// read counts as hiding them, since nothing about it can be claimed.
func HidesErrors(cmd string) bool {
	parser := syntax.NewParser(syntax.KeepComments(false), syntax.Variant(syntax.LangBash))
	file, err := parser.Parse(strings.NewReader(cmd), "")
	if err != nil {
		return true
	}
	hidden, joined, outMoved := false, false, false
	syntax.Walk(file, func(node syntax.Node) bool {
		switch n := node.(type) {
		case *syntax.BinaryCmd:
			outMoved = outMoved || n.Op == syntax.Pipe
			hidden = hidden || n.Op == syntax.PipeAll
		case *syntax.Redirect:
			fd := "1"
			if n.N != nil {
				fd = n.N.Value
			}
			target, _ := wordText(n.Word)
			switch n.Op {
			case syntax.RdrAll, syntax.AppAll:
				hidden = true
			case syntax.DplOut:
				switch {
				case fd == "2" && target == "1":
					joined = true
				case fd == "2" && target != "2":
					hidden = true
				case n.N == nil && target != "1" && target != "2":
					hidden = true
				}
			case syntax.RdrOut, syntax.AppOut, syntax.RdrClob:
				hidden = hidden || fd == "2"
				outMoved = outMoved || fd == "1"
			}
		}
		return true
	})
	return hidden || joined && outMoved
}

// Operands returns every word of a line that is not a command name, so
// a rule about a line's arguments never trips over the program itself. A
// tool named `pattern` is the command in `pattern build` and a placeholder in
// `tool build pattern`, and only the position separates them.
func Operands(cmd string) []string {
	line, ok := Parse(cmd)
	if !ok {
		return nil
	}
	var out []string
	for _, c := range line.Cmds {
		if len(c.Words) > 1 {
			out = append(out, c.Words[1:]...)
		}
	}
	return out
}

// HasPipe reports whether a line joins commands with a pipe, which is
// what decides whether a bare `-` argument is fed by an upstream command or
// would sit reading the session's empty stdin. A pipe character inside a
// quoted argument is not one, which is the reason this asks the parse rather
// than the string.
func HasPipe(cmd string) bool {
	parser := syntax.NewParser(syntax.Variant(syntax.LangBash))
	file, err := parser.Parse(strings.NewReader(cmd), "")
	if err != nil {
		return false
	}
	piped := false
	syntax.Walk(file, func(node syntax.Node) bool {
		if b, ok := node.(*syntax.BinaryCmd); ok && b.Op == syntax.Pipe {
			piped = true
		}
		return true
	})
	return piped
}

// MatchesWords reports whether a line contains the match text as a run of
// consecutive whole words. Both sides are read as shell, so quoting is
// resolved the same way on each and a match written the way the document
// writes it selects the same line. When either side does not parse, the
// comparison falls back to a substring, which is the old behavior and the
// only thing left to do with text no parser can read.
func MatchesWords(line, match string) bool {
	hay, hayOK := ArgWords(line)
	needle, needleOK := ArgWords(match)
	if !hayOK || !needleOK || len(needle) == 0 {
		return strings.Contains(line, match)
	}
	for i := 0; i+len(needle) <= len(hay); i++ {
		found := true
		for j, w := range needle {
			if hay[i+j] != w {
				found = false
				break
			}
		}
		if found {
			return true
		}
	}
	return false
}

// Parses reports whether a string is something a bash parser accepts. It
// replaces a quote counter that called `echo "it's fine"` unbalanced and
// `echo "a" "b` balanced, being wrong in both directions.
func Parses(s string) bool {
	_, ok := Parse(s)
	return ok
}

// ArgWordsOrFields returns a line's words, falling back to whitespace
// splitting only when the line does not parse. A line reaching here has
// already run, so it came from a document kibble could read; the fallback
// exists so a parse kibble did not anticipate degrades to the old answer
// rather than to no answer.
func ArgWordsOrFields(cmd string) []string {
	if words, ok := ArgWords(cmd); ok {
		return words
	}
	return fieldsFallback(cmd)
}

// WordsOrFields returns the words of a line's first command, the program name
// first, falling back to whitespace splitting only when the line does not
// parse. Planner rules that index by position need this rather than
// [ArgWordsOrFields]: a rule asking what the line runs, or reading its second
// argument, means the first command's words and not every word in a pipeline.
func WordsOrFields(cmd string) []string {
	if words, ok := Words(cmd); ok {
		return words
	}
	return fieldsFallback(cmd)
}

// FirstWord returns the program a line runs, or empty when it runs
// nothing. It never panics on a blank line, which indexing the split did.
func FirstWord(cmd string) string {
	words := WordsOrFields(cmd)
	if len(words) == 0 {
		return ""
	}
	return words[0]
}

// fieldsFallback splits on whitespace and strips the quote characters the
// parser would have resolved. It is the old behavior, kept for lines no bash
// parser accepts, where the choice is a rough answer or none.
func fieldsFallback(cmd string) []string {
	out := strings.Fields(cmd)
	for i, tok := range out {
		out[i] = strings.Trim(tok, "'\"\x60")
	}
	return out
}

// reSubName is the shape of a subcommand token: a lowercase word, possibly
// hyphenated. It lives here rather than in either caller because the planner
// and the flag checker both have to agree on what counts as a subcommand, and
// two copies of that answer would eventually disagree.
var reSubName = regexp.MustCompile(`^[a-z][a-z0-9_-]+$`)

// IsSubcommandName reports whether a word is shaped like a subcommand.
func IsSubcommandName(s string) bool { return reSubName.MatchString(s) }

// setupNames are the commands that only arrange the shell or the file tree
// for what a document does next. Running one proves nothing about the tool
// the document is about.
var setupNames = map[string]bool{
	"cd": true, "export": true, "unset": true, "alias": true, "set": true, "shopt": true,
	"pushd": true, "popd": true, "declare": true, "typeset": true, "readonly": true,
	"local": true, "umask": true, "mkdir": true, "touch": true, "true": true, ":": true,
}

// writerNames are the commands that write a file when their output is
// redirected into one, as `cat > config.yaml <<EOF` does.
var writerNames = map[string]bool{"cat": true, "echo": true, "printf": true}

// SetupOnly reports whether a line does nothing but arrange the shell or
// write files: a cd, an export, a mkdir, an assignment, or a heredoc or echo
// redirected into a file. Such a line passing is not a documented claim
// settled, since it would pass whatever the tool did. A line holding a
// command or process substitution runs something else and is never setup,
// and neither is a line that does not parse.
func SetupOnly(cmd string) bool {
	parser := syntax.NewParser(syntax.KeepComments(false), syntax.Variant(syntax.LangBash))
	file, err := parser.Parse(strings.NewReader(cmd), "")
	if err != nil || len(file.Stmts) == 0 {
		return false
	}
	setup := true
	syntax.Walk(file, func(node syntax.Node) bool {
		if !setup {
			return false
		}
		switch n := node.(type) {
		case *syntax.CmdSubst, *syntax.ProcSubst, *syntax.FuncDecl:
			setup = false
		case *syntax.Stmt:
			if n.Cmd == nil {
				return true
			}
			switch c := n.Cmd.(type) {
			case *syntax.CallExpr:
				setup = setupCall(c, n.Redirs)
			case *syntax.DeclClause:
				setup = setupNames[c.Variant.Value]
			case *syntax.BinaryCmd:
				// A list of setup commands is setup, and Walk visits each side.
				// A pipe feeds one command into another, which is work.
				setup = c.Op == syntax.AndStmt || c.Op == syntax.OrStmt
			default:
				setup = false
			}
		}
		return true
	})
	return setup
}

// setupCall reports whether one simple command, with its statement's
// redirects, is setup.
func setupCall(c *syntax.CallExpr, redirs []*syntax.Redirect) bool {
	if len(c.Args) == 0 {
		return len(c.Assigns) > 0
	}
	name, literal := wordText(c.Args[0])
	if !literal {
		return false
	}
	if setupNames[name] {
		return true
	}
	if !writerNames[name] {
		return false
	}
	for _, r := range redirs {
		switch r.Op {
		case syntax.RdrOut, syntax.AppOut, syntax.RdrClob:
			return true
		}
	}
	return false
}
