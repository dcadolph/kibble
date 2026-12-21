package plan

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/dcadolph/kibble/internal/docblock"
	"github.com/dcadolph/kibble/internal/shell"
	"github.com/dcadolph/kibble/internal/verdict"
)

// Why a documented line does not run. Every rule here is a decision kibble
// makes before executing anything, on evidence it already holds: a
// placeholder, another platform, a shell the container is not, a command that
// serves rather than returns.

// reExampleHost matches a reserved example host in host position: after the
// start of a token, a URL scheme, or a userinfo at sign.
var reExampleHost = regexp.MustCompile(
	`(?i)(^|://|@)([a-z0-9-]+\.)*(example\.(com|net|org)|[a-z0-9-]+\.(example|test|invalid))(:\d+)?(/|$|[?#])`)

// reservedExampleHost returns the first operand holding a reserved example
// host in host position, or empty when none does.
func reservedExampleHost(flat string) string {
	for _, op := range shell.Operands(flat) {
		if reExampleHost.MatchString(op) {
			return op
		}
	}
	return ""
}

// skipReason returns why a line cannot run in a clean container, or empty
// when it can. The checks run in order of how specific their reason is.
// Substitutions have already been applied, so a placeholder that survives
// here is one the reader was meant to fill in.
func (pl *planner) skipReason(cmd, flat string) (string, verdict.Reason, bool) {
	if docblock.HasPlaceholder(docblock.CommandHead(flat)) {
		return "docs use a placeholder the reader must fill in", verdict.ReasonPlaceholder, false
	}
	if host := reservedExampleHost(flat); host != "" {
		return fmt.Sprintf("docs use the reserved example host %q, which the reader replaces", host),
			verdict.ReasonPlaceholder, false
	}
	// Asked before the rules that read the line as shell, and after the
	// placeholder rule, since `--key <YOUR-KEY>` is an unparseable line whose
	// real reason is the placeholder. The parse is of the line as written,
	// never the flattened form: flattening truncates a heredoc to its opening
	// word, which no parser accepts and which the session never runs. A line
	// left over here is one kibble cannot claim to understand, and running it
	// to see what happens would be executing something whose meaning nobody
	// established.
	if !shell.Parses(cmd) {
		return "is not something a shell parser accepts, so kibble did not guess at it",
			verdict.ReasonUnparseable, false
	}
	if reLocalhost.MatchString(flat) {
		return "needs a local service the docs assume is running", verdict.ReasonMissingDependency, false
	}
	if pl.getsOwnModule(flat) {
		return "adds this module to the reader's own project, not to itself", verdict.ReasonMissingFixture, false
	}
	bin, sub := InvokedBinary(flat, pl.binaries)
	if bin != "" && reLogin.MatchString(flat) {
		return "needs an interactive sign-in", verdict.ReasonInteractive, false
	}
	if bin != "" && sub == "audio" {
		return "records audio, which the container cannot", verdict.ReasonInteractive, false
	}
	if bin != "" && interactiveSubs[sub] {
		return "starts an interactive or long-running session the container cannot judge",
			verdict.ReasonLongRunning, false
	}
	// A documented binary invoked bare is "run the tool", which the smoke test
	// already settled. For a watcher or a server it never returns, and waiting
	// out the timeout buys nothing the install step did not already prove.
	if bin != "" && len(shell.WordsOrFields(docblock.StripComment(flat))) == 1 {
		return "runs the tool with no arguments, which the install already proved",
			verdict.ReasonAlreadyProven, false
	}
	// A tool the document introduces as watching or serving does not return,
	// but only an invocation that actually reaches for the watching or serving
	// mode is skipped, so a one-shot subcommand of the same tool still runs.
	if bin != "" && pl.watcher && watcherInvocation(sub, flat) {
		return "the docs describe a tool that watches or serves, and this invocation does not return",
			verdict.ReasonLongRunning, false
	}
	if bin != "" && interactiveFlag(flat) {
		return "asks for an interactive session the container cannot hold", verdict.ReasonInteractive, false
	}
	if hasBareStdinDash(flat) {
		return "reads stdin, which the session does not provide", verdict.ReasonInteractive, false
	}
	if pl.assumesRepo && gitNeedsRemote(flat) {
		return "needs a remote the reader owns", verdict.ReasonMissingFixture, false
	}
	if !pl.assumesRepo && gitReadsRepo(flat, pl.staged) {
		return "reads the git repository, which in the session is one kibble made rather than the reader's",
			verdict.ReasonMissingFixture, false
	}
	if namesRemoteRef(flat) {
		return "names a remote ref, and the session's repository is one kibble made with no remotes",
			verdict.ReasonMissingFixture, false
	}
	if dir := systemCd(flat); dir != "" {
		return fmt.Sprintf("changes into %s, which only the reader's system has", dir),
			verdict.ReasonMissingFixture, false
	}
	// After a cd the document's ../ is relative to where it went, which may
	// still be inside the checkout, so the rule holds only before one.
	for _, op := range shell.Operands(flat) {
		if !pl.moved && strings.HasPrefix(op, "../") {
			return fmt.Sprintf("reads %s, which lies outside the repository checkout and only the reader has", op),
				verdict.ReasonMissingFixture, false
		}
	}
	if reFishSource.MatchString(flat) {
		return "written for the fish shell, and the session runs bash", verdict.ReasonOtherPlatform, false
	}
	if reForeignShellFile.MatchString(flat) {
		return "written for another shell, and the session runs bash", verdict.ReasonOtherPlatform, false
	}
	if reForeignShellGen.MatchString(flat) {
		return "sources another shell's completions, and the session runs bash",
			verdict.ReasonOtherPlatform, false
	}
	if sh := foreignShellFlag(flat); sh != "" {
		return fmt.Sprintf("asks for the %s shell, which the container does not have", sh),
			verdict.ReasonOtherPlatform, false
	}
	if reKernelPath.MatchString(flat) {
		return "touches kernel interfaces the container does not expose", verdict.ReasonOtherPlatform, false
	}
	if miss := pl.missingGlob(flat); miss != "" {
		return fmt.Sprintf("globs %s, which the docs never create", miss), verdict.ReasonMissingFixture, true
	}
	if bin != "" && bareWordPlaceholder(flat) != "" {
		return fmt.Sprintf("docs use %q as a placeholder the reader must fill in",
			bareWordPlaceholder(flat)), verdict.ReasonPlaceholder, false
	}
	if bin != "" || readsPathCommands[firstWord(flat)] {
		if op := pl.readerNamedOperand(flat); op != "" {
			return fmt.Sprintf("docs use %q as a placeholder the reader must fill in", op),
				verdict.ReasonPlaceholder, false
		}
	}
	expandable := withoutSingleQuoted(flat)
	for v := range pl.badVars {
		if strings.Contains(expandable, "$"+v) || strings.Contains(expandable, "${"+v+"}") {
			return fmt.Sprintf("expands $%s, which a skipped line was to set", v),
				verdict.ReasonDependsOnSkipped, false
		}
	}
	if v := pl.unsetVar(flat); v != "" {
		return fmt.Sprintf("expands $%s, which the docs never set", v), verdict.ReasonMissingFixture, false
	}
	// A file the planner cannot see created is not proof the docs never
	// create it: a scaffold such as `uv init` writes files no list of verbs
	// names. The line runs, and the session checks for the file just before
	// it, where the claim can be proven.
	if path := pl.missingRedirectIn(flat); path != "" {
		pl.need = path
	} else if path := pl.missingFile(flat); path != "" {
		pl.need = path
	}
	if p := pl.missingHomePath(flat); p != "" && p != pl.need {
		return fmt.Sprintf("reads %s, which only the reader's machine has", p), verdict.ReasonMissingFixture, false
	}
	return "", "", false
}

// reAbsoluteCd captures the target of a cd into an absolute directory.
var reAbsoluteCd = regexp.MustCompile(`(?:^|&&|;)\s*cd\s+(/\S*)`)

// reRunsCd matches a line that changes directory, alone or in a chain.
var reRunsCd = regexp.MustCompile(`(^|&&|;|\|\|)\s*cd(\s|$)`)

// systemCd returns the absolute directory a line changes into when that
// directory is one the docs assume exists on the reader's system, such as a
// BSD ports tree. The session's own directories are exempt.
func systemCd(flat string) string {
	m := reAbsoluteCd.FindStringSubmatch(flat)
	if m == nil {
		return ""
	}
	for _, ok := range []string{"/work", "/tmp", "/root"} {
		if m[1] == ok || strings.HasPrefix(m[1], ok+"/") {
			return ""
		}
	}
	return m[1]
}

// reVarExpansion matches a shell variable expansion such as $HOME or ${HOME}.
// Command substitution and positional parameters do not match, since neither
// starts with a letter or underscore.
var reVarExpansion = regexp.MustCompile(`\$\{?([A-Za-z_][A-Za-z0-9_]*)\}?`)

// containerVars are the variables the session provides, so expanding one is
// honest even though no documented line assigns it: the container's own
// environment, plus the editor and git variables the session script exports.
var containerVars = map[string]bool{
	"HOME": true, "PATH": true, "PWD": true, "OLDPWD": true, "SHLVL": true,
	"HOSTNAME": true, "TERM": true, "LANG": true, "TMPDIR": true, "USER": true,
	"GOPATH": true, "GOBIN": true, "GOROOT": true,
	"CARGO_HOME": true, "RUSTUP_HOME": true,
	"EDITOR": true, "VISUAL": true, "GIT_EDITOR": true, "GIT_TERMINAL_PROMPT": true,
	"DEBIAN_FRONTEND": true,
}

// unsetVar returns the first variable a line expands that nothing in the
// session sets, or empty when every expansion resolves. A README written for
// an interactive shell cites variables such as HISTFILE that no documented
// line assigns and no container provides, so the line is skipped rather than
// failed: the document is right, the container is simply not that shell.
func (pl *planner) unsetVar(flat string) string {
	local := localAssignments(flat)
	for _, m := range reVarExpansion.FindAllStringSubmatch(withoutSingleQuoted(flat), -1) {
		name := m[1]
		if pl.setVars[name] || containerVars[name] || local[name] {
			continue
		}
		return name
	}
	return ""
}

// withoutSingleQuoted blanks the contents of single-quoted spans, since a
// shell expands nothing inside them. It keeps an awk or sed program such as
// `awk '{print $NF}'` from reading as a line that expands a variable the
// session never sets, which would skip a working documented line. Quotes
// inside a double-quoted span are literal text and do not open one.
func withoutSingleQuoted(flat string) string {
	b := []byte(flat)
	inSingle, inDouble := false, false
	for i := range b {
		switch {
		case b[i] == '"' && !inSingle:
			inDouble = !inDouble
		case b[i] == '\'' && !inDouble:
			inSingle = !inSingle
			b[i] = ' '
		case inSingle:
			b[i] = ' '
		}
	}
	return string(b)
}

// localAssignments returns the variables a line assigns before its command,
// as in `FOO=bar cmd`, since a line may expand what it just set.
func localAssignments(flat string) map[string]bool {
	out := map[string]bool{}
	line, ok := shell.Parse(flat)
	if !ok {
		return out
	}
	// The parser separates assignment prefixes from words, so this no longer
	// has to scan tokens and stop at the first one that does not look like an
	// assignment. It also sees the ones a list puts later in the line, which
	// scanning from the front could never reach.
	for _, c := range line.Cmds {
		for _, a := range c.Assigns {
			out[a] = true
		}
	}
	return out
}

// reFishSource matches piping into a bare `source`, fish's idiom for loading
// shell integration, which bash cannot run.
var reFishSource = regexp.MustCompile(`\|\s*source\s*$`)

// reForeignShellFile matches loading a file whose extension names another
// shell: nushell, fish, PowerShell, xonsh, tcsh, csh, elvish. bash cannot
// execute any of them.
var reForeignShellFile = regexp.MustCompile(`(^|\s)(source|\.)\s+\S+\.(nu|fish|ps1|xsh|tcsh|csh|elv)\b`)

// reForeignShellGen matches sourcing completions generated for another shell,
// as in source <(rg --generate complete-zsh). The generator runs fine; it is
// the sourcing of another shell's syntax that the session cannot do.
var reForeignShellGen = regexp.MustCompile(
	`(^|\s)(source|\.)\s[^\n]*\b(zsh|fish|ksh|csh|tcsh|elvish|nushell|powershell|pwsh)\b`)

// foreignShells are shells a documented `--shell NAME` flag can name that the
// session's bash image does not provide, as in a benchmark run under zsh.
var foreignShells = map[string]bool{
	"zsh": true, "fish": true, "tcsh": true, "csh": true, "ksh": true,
	"elvish": true, "nu": true, "nushell": true, "pwsh": true, "powershell": true,
}

// reShellFlag captures the argument of a documented --shell flag.
var reShellFlag = regexp.MustCompile(`--shell[= ]([A-Za-z]+)`)

// foreignShellFlag returns the shell a line asks for through --shell when that
// shell is not the bash the session provides, or empty otherwise.
func foreignShellFlag(flat string) string {
	if m := reShellFlag.FindStringSubmatch(flat); m != nil && foreignShells[m[1]] {
		return m[1]
	}
	return ""
}

// reKernelPath matches a reference to /proc or /sys, kernel interfaces a
// container cannot honestly provide, as in a benchmark dropping page caches.
var reKernelPath = regexp.MustCompile(`(^|[\s'"=])/(proc|sys)/`)

// placeholderWords are bare words docs conventionally use where the reader
// supplies a real value, as in `fd pattern path`. Only exact, unquoted
// positional tokens count, so a real file named pattern.txt is unaffected.
var placeholderWords = map[string]bool{
	"pattern": true, "path": true, "file": true, "filename": true, "dirname": true,
	"query": true, "regex": true, "searchterm": true, "yourfile": true, "files": true,
}

// upperPlaceholderWords are all-caps stand-ins docs use for a value the reader
// supplies, beyond the ones the noun-suffix rule already catches.
var upperPlaceholderWords = map[string]bool{
	"INPUT": true, "OUTPUT": true, "SRC": true, "DEST": true, "URL": true,
	"PATTERN": true, "QUERY": true, "TARGET": true, "SOURCE": true, "ARG": true,
}

// literalUpperWords are all-caps tokens that are real values in the protocols
// docs quote, such as a DNS record type or an HTTP method, so they are never
// read as a stand-in the reader replaces.
var literalUpperWords = map[string]bool{
	"A": true, "AAAA": true, "CNAME": true, "MX": true, "NS": true, "TXT": true,
	"SRV": true, "PTR": true, "SOA": true, "GET": true, "POST": true, "PUT": true,
	"PATCH": true, "DELETE": true, "HEAD": true, "OPTIONS": true, "TCP": true,
	"UDP": true, "HTTP": true, "HTTPS": true, "JSON": true, "YAML": true,
	"CSV": true, "TOML": true, "XML": true, "UTF8": true, "UTF-8": true,
}

// reUpperPlaceholder matches an all-caps token ending in a placeholder noun,
// the SOMEFILE, MYDIR, CONFIGPATH convention docs use for a reader-supplied
// value. Acronyms such as GET or TCP do not end in these nouns, so they are
// left to run.
var reUpperPlaceholder = regexp.MustCompile(`^[A-Z][A-Z0-9_]*(FILE|DIR|DIRECTORY|PATH|NAME)$`)

// reUpperArg matches an all-caps positional argument such as TOPIC or SUBJECT.
// A reference page prints a synopsis rather than a command a reader copies
// whole, and the capitals are the convention that says so.
var reUpperArg = regexp.MustCompile(`^[A-Z][A-Z0-9_]+$`)

// bareWordPlaceholder returns the first positional token that is a
// conventional placeholder word, or empty when none is. The command word
// itself is exempt, since a tool could be named pattern.
func bareWordPlaceholder(flat string) string {
	for _, tok := range shell.Operands(flat) {
		if strings.HasPrefix(tok, "-") {
			continue
		}
		if literalUpperWords[tok] {
			continue
		}
		if placeholderWords[tok] || upperPlaceholderWords[tok] ||
			reUpperPlaceholder.MatchString(tok) || reUpperArg.MatchString(tok) {
			return tok
		}
	}
	return ""
}

// readsPathCommands are the commands whose operands name paths they read, so
// a reader-named operand of one is a path the reader must supply.
var readsPathCommands = map[string]bool{"cd": true, "ls": true, "tree": true, "cat": true}

// firstWord returns the first whitespace-separated word of a line.
func firstWord(flat string) string {
	fields := strings.Fields(flat)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
}

// reReaderNamed matches an operand docs use as a stand-in name the reader
// replaces: a my-prefixed name such as my-project, a your-prefixed one such
// as your-pod, or a noun with a number such as repo1. Each is a naming
// convention that says "yours goes here".
// Words such as foo are not in the class, since docs use them as real example
// values, and a token with an extension is not either.
var reReaderNamed = regexp.MustCompile(
	`^(my[-_]?[\w-]+|your[-_][\w-]+|(repo|file|dir|group|project|plugin|package|app)\d+)$`)

// readerNamedOperand returns the first operand of a line that reads as a
// name the reader supplies, or empty when none does. A name the repo or an
// earlier line provides is real, and a value given to an output flag is one
// the line writes. A file-shaped token never matches, since reReaderNamed
// allows no dot, so missingFile decides file names. A --flag=value value is
// never an operand. A value written after a space cannot be told from an
// operand without the flag's arity, so it is read as one.
func (pl *planner) readerNamedOperand(flat string) string {
	ops := shell.Operands(flat)
	for i, tok := range ops {
		if strings.HasPrefix(tok, "-") || (i > 0 && outputFlags[ops[i-1]]) {
			continue
		}
		for _, part := range strings.Split(tok, ",") {
			part = strings.TrimSuffix(part, "/")
			if !reReaderNamed.MatchString(part) || pl.tree[part] || pl.created[part] {
				continue
			}
			return part
		}
	}
	return ""
}

// interactiveSubs are subcommands that open an interactive session or serve
// until interrupted. The container cannot show or judge one, so invoking a
// documented binary with one of these is skipped rather than left to hang.
var interactiveSubs = map[string]bool{
	"demo": true, "serve": true, "server": true, "daemon": true,
	"tui": true, "dashboard": true, "repl": true, "console": true,
	"record": true, "watch": true, "attach": true, "shell": true, "top": true,
	"listen": true, "proxy": true, "gateway": true,
}

// findingSubs are subcommands whose documented behavior is to exit nonzero
// when they find something, the way a linter fails a run it flags. A nonzero
// exit from these is the tool working, not the docs breaking.
var findingSubs = map[string]bool{
	"check": true, "lint": true, "audit": true, "vet": true, "diff": true,
	"format": true, "fmt": true,
}

// findingFlags are flags that put a tool in check mode, where the documented
// behavior is to exit nonzero when it finds something to change. A nonzero
// exit from a line carrying one is the tool working, not the docs breaking.
var findingFlags = map[string]bool{
	"--fix=false": true, "--no-fix": true, "--check": true,
	"--dry-run": true, "--diff": true,
}

// findingFlagged reports whether a line carries a check-mode flag, one of the
// fixed set or one the document says implies a member of it. A flag written
// with a separate value, such as --format sarif, is read as that pair, and an
// explicit --fix beside an implied flag turns fixing back on.
func (pl *planner) findingFlagged(flat string) bool {
	words := shell.WordsOrFields(docblock.StripComment(flat))
	implied := false
	for i, f := range words {
		if findingFlags[f] {
			return true
		}
		next := ""
		if i+1 < len(words) {
			next = words[i+1]
		}
		if setsFindingExit(f, next) {
			return true
		}
		if fixFlags[f] {
			return false
		}
		switch {
		case pl.findingFlags[strings.Replace(f, "=", " ", 1)]:
			implied = true
		case i+1 < len(words) && pl.findingFlags[f+" "+words[i+1]]:
			implied = true
		}
	}
	return implied
}

// reExitFlag matches a flag that sets the code a tool exits with when it finds
// something, such as trivy's --exit-code and --exit-on-eol, and captures a
// value written after an equals sign.
var reExitFlag = regexp.MustCompile(`^--exit-[a-z][a-z-]*(?:=(\d+))?$`)

// setsFindingExit reports whether a flag, with the word after it, tells the
// tool to exit with a nonzero code on a finding. `trivy image --exit-code 1`
// asks for exit 1 when it finds a vulnerability, so that exit is the line
// working. A flag of the same family with no number, or with zero, asks for
// nothing of the kind.
func setsFindingExit(flag, next string) bool {
	m := reExitFlag.FindStringSubmatch(flag)
	if m == nil {
		return false
	}
	value := m[1]
	if value == "" && !strings.Contains(flag, "=") {
		value = next
	}
	return value != "" && strings.Trim(value, "0123456789") == "" && strings.Trim(value, "0") != ""
}

// fixFlags are flags that turn fixing back on, so a line carrying one next to
// a flag the document says implies check mode is not check mode after all.
var fixFlags = map[string]bool{"--fix": true, "--fix=true": true}

// reImpliesFinding matches a sentence that says one flag implies a check-mode
// flag, as in "`--format sarif` implies `--fix=false`, so files are not
// modified". The implied flag must be one of the fixed set, so the document
// extends check mode only by naming a flag kibble already reads that way.
var reImpliesFinding = regexp.MustCompile(
	"`(--[a-z][\\w-]*(?:[= ][\\w.-]+)?)`[^.\\n]{0,40}\\bimplies\\b[^.\\n]{0,40}" +
		"`(--fix=false|--no-fix|--check|--dry-run|--diff)`")

// impliedFindingFlags returns the flags a document says imply a check-mode
// flag, so a line carrying one is check mode for that document.
func impliedFindingFlags(markdown string) []string {
	var flags []string
	for _, m := range reImpliesFinding.FindAllStringSubmatch(docblock.ProseOnly(markdown), -1) {
		if f := strings.ReplaceAll(m[1], "=", " "); !slices.Contains(flags, f) {
			flags = append(flags, f)
		}
	}
	return flags
}

// interactiveFlag reports whether a line asks a binary to run interactively.
// Only the long form counts: bare -i means in-place to sed, ignore-case to
// grep, and interactive to git rebase, so reading it as a prompt skips working
// lines and breaks the ones that follow them. A repo whose -i does mean
// interactive says so in .kibble.yml.
func interactiveFlag(flat string) bool {
	for _, f := range shell.WordsOrFields(docblock.StripComment(flat)) {
		if f == "--interactive" {
			return true
		}
	}
	return false
}

// reWatcherWord matches how a document describes a tool that keeps running:
// it watches files, restarts something, serves, or listens.
var reWatcherWord = regexp.MustCompile(
	`(?i)\b(watch(es|ing)?|restart(s|ing)?|monitor(s|ing)?|serv(e|es|ing|er)|` +
		`daemon|listen(s|ing)?|live[- ]reload|hot[- ]reload|file changes)\b`)

// reWatcherSub matches a subcommand name that names a watching or serving mode
// that does not return. Ambiguous names such as run and start are left out, so
// a one-shot invocation is run and, if it hangs anyway, settled by the line
// timeout rather than skipped in advance.
var reWatcherSub = regexp.MustCompile(`(?i)^(watch|serve|server|dev|preview|monitor|daemon|listen)$`)

// reWatcherFlag matches a flag that puts a command into a watching or serving
// mode, chiefly a dev server's address or an explicit watch.
var reWatcherFlag = regexp.MustCompile(
	`(?i)(^|\s)(--watch|--serve|--server|--daemon|--reload|--hot|--live|` +
		`--port|--address|--listen|--host)(\b|=)`)

// watcherInvocation reports whether an invocation of a tool the document
// describes as a watcher actually reaches its watching or serving mode. An
// info query such as --help returns and is never a watcher, and a one-shot
// subcommand of the same tool is left to run rather than skipped alongside the
// long-running one.
func watcherInvocation(sub, flat string) bool {
	if isInfoInvocation(flat) {
		return false
	}
	if sub != "" && reWatcherSub.MatchString(sub) {
		return true
	}
	return reWatcherFlag.MatchString(flat)
}

// reLinterSub matches prose that introduces a subcommand as one that lints or
// checks for problems, capturing the subcommand's name.
var reLinterSub = regexp.MustCompile("(?i)\\b`?([a-z][a-z0-9-]+)`? (?:sub)?command " +
	"(?:lints?|checks?|validates?|audits?)\\b[^.\\n]{0,60}\\b(?:for|finds?|reports?|flags?)\\b" +
	"[^.\\n]{0,40}\\b(?:problems|errors|issues|violations|warnings|findings)\\b")

// describedAsLinter returns the subcommands a document introduces as linting
// for problems, which exit nonzero when they find some. Only the subcommand is
// the claim: a linter binary exits nonzero on a configuration error too, so
// blessing the binary would turn that into a pass.
func describedAsLinter(markdown string) []string {
	head := docblock.ProseOnly(markdown)
	if len(head) > 1500 {
		head = head[:1500]
	}
	var subs []string
	for _, m := range reLinterSub.FindAllStringSubmatch(head, -1) {
		if sub := strings.ToLower(m[1]); !slices.Contains(subs, sub) {
			subs = append(subs, sub)
		}
	}
	return subs
}

// reOtherPlatform matches the operating systems a Linux container cannot
// stand in for. BSD sed counts because the FreeBSD and macOS sed shares a
// name with GNU sed and nothing else, which is exactly why docs call it out.
var reOtherPlatform = regexp.MustCompile(`(?i)\b(macOS|OS X|FreeBSD|OpenBSD|NetBSD|Windows|BSD sed)\b`)

// reThisPlatform matches the prose that names the container's own world. A
// sentence naming both worlds is contrasting them, not scoping the block.
var reThisPlatform = regexp.MustCompile(`(?i)\b(Linux|GNU)\b`)

// otherPlatform returns the platform a block's introducing sentence scopes it
// to, or empty when the block is for everyone. Only the last sentence counts:
// the FAQ that documents the GNU form, then says "if you are using BSD sed
// (the default on macOS) use the following", scopes only the second block,
// and the sentence before that one mentions GNU without scoping anything.
// Running a macOS command on Linux convicts a document that told the reader
// exactly what to run where, the same false positive as installing a cask.
func otherPlatform(intro string) string {
	intro = strings.TrimSpace(intro)
	if intro == "" {
		return ""
	}
	sentences := strings.Split(intro, ". ")
	last := sentences[len(sentences)-1]
	m := reOtherPlatform.FindString(last)
	if m == "" || reThisPlatform.MatchString(last) {
		return ""
	}
	return m
}

// reOtherRepo matches a link to a GitHub repository placed after on, in,
// inside, or from, as in "running the command on [trivy-checks
// project](https://github.com/aquasecurity/trivy-checks)", and captures the
// repository's name.
var reOtherRepo = regexp.MustCompile(`(?i)\b(?:on|in|inside|from)\s+(?:the\s+)?\[[^\]]+\]\(https?://github\.com/[\w.-]+/([\w.-]+?)(?:\.git)?/?(?:[#?][^)]*)?\)`)

// reRunWord matches the word a sentence uses to tell the reader to run
// something.
var reRunWord = regexp.MustCompile(`(?i)\brun(s|ning)?\b`)

// otherProject returns the name of another repository the paragraph directly
// above a block tells the reader to run it in, or empty. trivy's compliance
// guide says to find the next command ID "by running the command on
// [trivy-checks project](...)", and `make command-id` failed in trivy's own
// checkout, where no such target exists. The sentence must tell the reader to
// run something and put the link after on, in, inside, or from. A link to
// this repository, by its directory name or its Go module path, is not
// another project.
func (pl *planner) otherProject(lead string) string {
	for _, sentence := range strings.Split(lead, ". ") {
		m := reOtherRepo.FindStringSubmatch(sentence)
		if m == nil || !reRunWord.MatchString(sentence) {
			continue
		}
		name := m[1]
		if strings.EqualFold(name, pl.plan.Repo) ||
			pl.module != "" && strings.EqualFold(path.Base(pl.module), name) {
			continue
		}
		return name
	}
	return ""
}

// rePlatformHeading matches a section heading that is nothing but the name of
// an operating system a Linux container cannot stand in for.
var rePlatformHeading = regexp.MustCompile(`(?i)^\s*(macOS|OS X|FreeBSD|OpenBSD|NetBSD|Windows)\s*$`)

// platformHeading returns the platform a block's section heading scopes it to,
// or empty when the heading is anything other than a bare platform name. A
// heading such as "Building on macOS" is left to the prose rule, since the
// section under it often covers every platform.
func platformHeading(heading string) string {
	m := rePlatformHeading.FindStringSubmatch(heading)
	if m == nil {
		return ""
	}
	return m[1]
}

// describedAsWatcher reports whether a document introduces a binary as a tool
// that keeps running. The words have to sit near the tool's name, since a
// document can mention watching for reasons that say nothing about the
// command, and being wrong here costs a check that would have run.
func describedAsWatcher(markdown, bin string) bool {
	if bin == "" {
		return false
	}
	// Only prose describes what a tool is. A code block containing `tool serve`
	// says the tool has a serve subcommand, which is a different fact and one
	// the interactive-subcommand rule already covers.
	head := docblock.ProseOnly(markdown)
	if len(head) > 1500 {
		head = head[:1500]
	}
	re, err := regexp.Compile(`(?i)\b` + regexp.QuoteMeta(bin) + `\b`)
	if err != nil {
		return false
	}
	for _, loc := range re.FindAllStringIndex(head, -1) {
		start := max(0, loc[0]-40)
		end := min(len(head), loc[1]+160)
		if reWatcherWord.MatchString(head[start:end]) {
			return true
		}
	}
	return false
}

// isInfoInvocation reports whether a line only asks a binary about itself,
// which returns even when running the tool would not.
func isInfoInvocation(flat string) bool {
	f := docblock.StripComment(flat)
	return strings.Contains(f, "--help") || strings.Contains(f, "--version") ||
		strings.Contains(f, " version") || strings.Contains(f, " help")
}
