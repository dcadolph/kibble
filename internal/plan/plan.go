package plan

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/dcadolph/kibble/internal/checkout"
	"github.com/dcadolph/kibble/internal/config"
	"github.com/dcadolph/kibble/internal/docblock"
	"github.com/dcadolph/kibble/internal/shell"
	"github.com/dcadolph/kibble/internal/verdict"
)

// Plan describes what kibble will replay for one repository and how it decided:
// the types the plan is made of, the walk that builds it, and the block-level
// judgment about which code fences are recipes at all.

// Plan describes how kibble replays one repo's documented examples: which
// code blocks run, the lines inside them, and the fixtures, packages, and
// environment the session needs. Every judgment call lives in the plan, so
// the executor stays deterministic and the plan can be inspected with -plan.
type Plan struct {
	// Repo is the repository directory name.
	Repo string `json:"repo"`
	// Installs are the documented installs run to put the binaries on PATH.
	Installs []PlanInstall `json:"installs,omitempty"`
	// Binaries are the documented binaries the session installs.
	Binaries []string `json:"binaries,omitempty"`
	// Packages are Debian packages installed before any step runs.
	Packages []string `json:"packages,omitempty"`
	// Uv reports that a document calls uv or uvx, so the session installs the
	// pinned uv before anything runs and those commands count as known.
	Uv bool `json:"uv,omitempty"`
	// ShellRC are the quoted lines the documents append to a shell startup
	// file to set the environment. The session applies them when it reads
	// PATH after the installs, as a reader's next shell would.
	ShellRC []string `json:"shellRC,omitempty"`
	// Env is extra environment exported for the whole session.
	Env map[string]string `json:"env,omitempty"`
	// Fixtures are files written into the workdir before any step runs.
	Fixtures []config.Fixture `json:"fixtures,omitempty"`
	// Steps are the example blocks in documented order.
	Steps []PlanStep `json:"steps,omitempty"`
	// Settings are environment names the document mentions anywhere, prose
	// and tables included, and configuration keys it writes as a file sets
	// them. A tool that fails asking for one of these is asking the reader
	// for something the document already told them about.
	Settings []string `json:"settings,omitempty"`
	// Excluded counts code blocks that are not shell recipes.
	Excluded int `json:"excluded,omitempty"`
	// NotFoundCodes are the exit codes the documents say mean a lookup found
	// nothing, such as witr's "2 not found". A documented binary exiting with
	// one of them reports an empty result rather than a broken command.
	NotFoundCodes []int `json:"notFoundCodes,omitempty"`
	// Unrun are the commands of code blocks the plan leaves out, of two words
	// or more. A failure that tells the reader to run one of them first, as
	// headscale's Makefile says to run `nix develop`, failed for want of a
	// step the documents give and the session could not take.
	Unrun []string `json:"unrun,omitempty"`
	// RootGoFiles are the Go files at the top of the checkout before the
	// session starts. A Go build that finds a document's file beside one of
	// them met the repository's own package, which the document never wrote.
	RootGoFiles []string `json:"rootGoFiles,omitempty"`
	// Roots are the names at the top of the checkout, .git aside. A path a
	// line names that starts with one of them points into the repository, so
	// its absence is the document's gap. A path that starts nowhere in the
	// checkout is the reader's own input, such as the chart or the parameters
	// file a flag example scans.
	Roots []string `json:"roots,omitempty"`
	// Dir is the checkout on the host, which no session changes. A failure
	// that may come from the repository's own files is judged against it.
	Dir string `json:"-"`
	// Checkout says which of the checkout's files the session receives.
	Checkout *checkout.Listing `json:"-"`
	// LeftOut are the files of the checkout the session is not sent, because
	// git ignores them or their names look like a secret's.
	LeftOut []string `json:"leftOut,omitempty"`
	// Included are the files .kibble.yml named that are sent all the same.
	Included []string `json:"included,omitempty"`
}

// PlanInstall is one documented install the session runs before replaying
// examples, so the binary the examples call is on PATH.
type PlanInstall struct {
	// Cmd is the shell command that performs the install.
	Cmd string `json:"cmd"`
	// Ecosystem is the toolchain the command needs, empty when it is Go and
	// the configured default image already provides it.
	Ecosystem string `json:"ecosystem,omitempty"`
	// Dir is the directory the install runs from, empty for the session's
	// copy of the repository.
	Dir string `json:"dir,omitempty"`
	// binary is the tool this install is expected to provide. It exists to
	// drop alternative installs of the same tool and is not part of output.
	Binary string
	// Bootstrap installs the package manager itself when the image lacks it.
	Bootstrap string
	// FromCheckout marks an install kibble made up because no documented one
	// gave the session a binary: the tool built from the checkout. Examples
	// run against it say so, and the documented install stays untested.
	FromCheckout bool `json:"fromCheckout,omitempty"`
	// Release is the release asset URL a documented download fetched, set when
	// that download is the session's install because no other documented
	// install puts the tool on PATH. Examples run against it say so.
	Release string `json:"release,omitempty"`
	// Emulated marks a release download built only for amd64 that the
	// session runs under emulation on a machine of another architecture.
	Emulated bool `json:"emulated,omitempty"`
	// Source marks a documented source build used as the session's install
	// because no other documented route puts the tool on PATH. Examples run
	// against it say so, and count only when the source build itself verified.
	Source bool `json:"source,omitempty"`
	// Route is the install route the session took, such as git clone or pip,
	// in the words a document names it by. A block the document addresses to
	// readers of another route is not run.
	Route string `json:"route,omitempty"`
}

// PlanStep is one documented code block prepared for execution.
type PlanStep struct {
	// ID names the step by its order in the plan, such as b3.
	ID string `json:"id"`
	// Doc is the document the block came from, relative to the repository
	// root. One session now replays every document a repository has, because
	// installing the tool once per document made a documentation tree of any
	// size unverifiable: mise carries 421 of them and three could not finish.
	// The step has to carry its own provenance, since the session no longer
	// belongs to a single page.
	Doc string `json:"doc,omitempty"`
	// Heading is the section heading the block appears under.
	Heading string `json:"heading,omitempty"`
	// Details numbers the outermost HTML details element the block sits in,
	// 0 outside one. Collapsed details under one heading are separate
	// sections, often alternative setups.
	Details int `json:"details,omitempty"`
	// Lines are the logical shell lines of the block.
	Lines []PlanLine `json:"lines"`
	// Background runs the step behind the session and kills it at the end.
	Background bool `json:"background,omitempty"`
	// Includes marks a step of a document that pulls code into its page
	// through an include directive, which kibble does not render.
	Includes bool `json:"includes,omitempty"`
	// CloudShell marks a step of a tutorial made for Google Cloud Shell, a
	// machine that already has the programs such a page calls.
	CloudShell bool `json:"cloudShell,omitempty"`
	// Fresh marks a step of a document whose first runnable block creates a
	// project. Such a document runs in an empty directory rather than in the
	// checkout, as its reader would, with the tools still installed.
	Fresh bool `json:"fresh,omitempty"`
	// AssumesRepo marks a step of a fresh project whose document expects the
	// reader's own repository, so the project starts as one.
	AssumesRepo bool `json:"assumesRepo,omitempty"`
	// ClonedSelf marks a step after a line of its document that clones this
	// repository, so the checkout is the project the reader stands in.
	ClonedSelf bool `json:"clonedSelf,omitempty"`
	// ReadyLog is output that marks a background step ready.
	ReadyLog string `json:"readyLog,omitempty"`
}

// PlanLine is one logical command from a block: a single documented line, or
// several physical lines joined by a continuation or a heredoc.
type PlanLine struct {
	// Cmd is the command exactly as the session will run it.
	Cmd string `json:"cmd"`
	// Note is a remark the report carries on the line whatever its verdict,
	// such as that the page showed it without a prompt.
	Note string `json:"note,omitempty"`
	// Skip is why the line does not run; empty means it runs.
	Skip string `json:"skip,omitempty"`
	// SkipReason is the machine-readable code for Skip, so a consumer can
	// filter and audit skip reasons without parsing the human-facing string.
	SkipReason verdict.Reason `json:"skipReason,omitempty"`
	// Gap marks a Skip whose cause is the document rather than the
	// container: the line names something no documented step creates.
	Gap bool `json:"gap,omitempty"`
	// Withheld marks a Skip whose cause is a file kibble left out of the
	// session, which is neither the document's fault nor a choice about the
	// line.
	Withheld bool `json:"withheld,omitempty"`
	// Need is a file the line reads that the planner saw no earlier line
	// create. The session reports whether it exists just before the line
	// runs, so a missing file is judged at run time rather than guessed.
	Need string `json:"need,omitempty"`
	// Restricted marks a line that writes a URL where the document introduces
	// it as open only to some readers, so a host that hides a repository from
	// the session is not proof the document is wrong.
	Restricted bool `json:"restricted,omitempty"`
	// Unplanned is the location of a code block earlier in the document that
	// the plan leaves out, set only alongside Need. That block never runs,
	// so it may be what creates the needed file, and a missing file after it
	// is not proof of the document's gap.
	Unplanned string `json:"unplanned,omitempty"`
	// NonzeroOK accepts a nonzero exit as documented behavior.
	NonzeroOK bool `json:"nonzeroOk,omitempty"`
	// NonzeroShown marks a nonzero exit the document or the configuration
	// states for this very line, rather than one inferred from check mode or
	// from a note on another line of the same subcommand.
	NonzeroShown bool `json:"nonzeroShown,omitempty"`
	// Shown is the output the document shows for this line, as the comment
	// lines directly under it in its block, without the leading #. The verdict
	// accepts a nonzero exit only when the tool printed one of them.
	Shown []string `json:"shown,omitempty"`
	// Synthetic names the files kibble fabricated so this line had something
	// to read. The document referenced them and never created them, so a pass
	// here proves the command accepts kibble's invented input, which is a
	// weaker claim than the documented example working.
	Synthetic []string `json:"synthetic,omitempty"`
	// Line is the 1-based README line the command sits on, 0 when unknown.
	Line int `json:"line,omitempty"`
	// Supplied marks a line kibble adds that the document does not write. It
	// runs as setup and is never credited to the document.
	Supplied bool `json:"supplied,omitempty"`
	// File is the path a titled code block names when this line writes the
	// block's content to it. Documentation sites show a file the reader is to
	// create as a block titled with its name, and a later line that reads it
	// was never missing it.
	File string `json:"file,omitempty"`
	// Creates names the paths this line writes, as the planner reads them. A
	// later line that finds one missing after this line failed may be missing
	// it for that reason alone, which is not the document's gap.
	Creates []string `json:"creates,omitempty"`
}

// Runnable reports whether any line of the step actually runs.
func (s PlanStep) Runnable() bool {
	for _, l := range s.Lines {
		if l.Skip == "" {
			return true
		}
	}
	return false
}

// BuildPlan turns a README's code blocks into an execution plan for one
// repo. binaries and modules come from the repo's go-install steps, dir is
// the local checkout used to resolve file references, and cfg carries the
// repo's .kibble.yml overrides, if any.
// Recognizer answers what a documented line is, so the planner can leave
// install recipes to whatever installs them instead of replaying them as
// examples. The planner used to hold the patterns itself, which meant the
// layer deciding what to run also had to know what every ecosystem's install
// looks like. Asking instead of knowing keeps that knowledge in one place.
type Recognizer struct {
	// Clones reports whether a line clones a repository. A block containing
	// one is a build recipe, not an example, so the whole block is dropped.
	Clones func(flat string) bool
	// ClonesSelf reports whether a line clones the repository being checked.
	ClonesSelf func(flat string) bool
	// Installs reports whether a line installs the documented tool. Such a
	// line is skipped on its own; the rest of the block may still be examples.
	Installs func(flat string) bool
	// Provides returns the binary a line installs when that binary is some
	// other tool an example uses, such as ruff after `uv tool install ruff`
	// in uv's README. Later lines calling it are examples, not unknown
	// commands. It returns empty for every other line.
	Provides func(flat string) string
}

// clones and installs answer false when no recognizer was supplied, which is
// the honest default: a caller that says nothing about install lines gets a
// planner that treats every line as a candidate example.
func (r *Recognizer) clones(flat string) bool {
	return r != nil && r.Clones != nil && r.Clones(flat)
}

// clonesSelf reports whether any line of a block clones the repository being
// checked.
func (r *Recognizer) clonesSelf(lines []string) bool {
	return r != nil && r.ClonesSelf != nil && slices.ContainsFunc(lines, r.ClonesSelf)
}

func (r *Recognizer) installs(flat string) bool {
	return r != nil && r.Installs != nil && r.Installs(flat)
}

// provides answers empty when no recognizer was supplied.
func (r *Recognizer) provides(flat string) string {
	if r == nil || r.Provides == nil {
		return ""
	}
	return r.Provides(flat)
}

func BuildPlan(repo, dir, markdown string, binaries []string, installs []PlanInstall, cfg *config.ExamplesConfig, rec *Recognizer) *Plan {
	var include []string
	if cfg != nil {
		include = cfg.Include
	}
	return BuildCheckoutPlan(repo, checkout.List(dir, checkout.Options{Include: include}), markdown, binaries, installs, cfg, rec)
}

// BuildCheckoutPlan is [BuildPlan] for a checkout already listed, so a
// repository with many documents asks git once.
func BuildCheckoutPlan(repo string, co *checkout.Listing, markdown string, binaries []string,
	installs []PlanInstall, cfg *config.ExamplesConfig, rec *Recognizer) *Plan {
	dir := co.Dir
	p := &Plan{Repo: repo, Installs: installs, Binaries: binaries,
		NotFoundCodes: docblock.NotFoundCodes(markdown), RootGoFiles: rootGoFiles(co), Roots: rootEntries(co),
		Dir: dir, Checkout: co, LeftOut: co.LeftOut(), Included: co.Included}
	fresh := startsProject(markdown, rec)
	tree, module := repoTree(co), moduledPath(dir)
	if fresh {
		tree, module = map[string]bool{}, ""
	}
	pl := &planner{
		rec:      rec,
		plan:     p,
		dir:      dir,
		binaries: map[string]bool{},
		provided: map[string]bool{},
		tree:     tree,
		module:   module,
		created:  map[string]bool{},
		badVars:  map[string]bool{},
		setVars:  map[string]bool{},
		packages: map[string]bool{},
		fixed:    map[string]bool{},
		cfg:      cfg,
		routes:   sessionRoutes(installs),
	}
	pl.fresh, pl.assumesRepo = fresh, fresh && assumesRepo(markdown)
	for _, b := range binaries {
		pl.binaries[b] = true
	}
	if len(installs) > 0 {
		if b := documentedBinary(markdown, pl.binaries); b != "" {
			pl.binaries[b] = true
			p.Binaries = append(p.Binaries, b)
		}
	}
	if cfg != nil {
		p.Env = cfg.Env
		for k := range cfg.Env {
			pl.setVars[k] = true
		}
		p.Fixtures = append(p.Fixtures, cfg.Fixtures...)
		for _, f := range cfg.Fixtures {
			pl.created[f.Path] = true
		}
		for _, pkg := range cfg.Packages {
			pl.packages[pkg] = true
		}
	}
	pl.plan.Settings = DocumentedSettingNames(markdown)
	p.Uv = callsUv(markdown)
	p.ShellRC = shellRCLines(markdown)
	pl.findingSubs = maps.Clone(findingSubs)
	for _, sub := range describedAsLinter(markdown) {
		pl.findingSubs[sub] = true
	}
	pl.findingFlags = maps.Clone(findingFlags)
	for _, f := range impliedFindingFlags(markdown) {
		pl.findingFlags[f] = true
	}
	for b := range pl.binaries {
		if describedAsWatcher(markdown, b) {
			pl.watcher = true
			break
		}
	}
	// cloned is how many steps came before the document cloned the repository.
	cloned := -1
	for _, block := range docblock.CodeBlocks(markdown) {
		if cloned < 0 && rec.clonesSelf(block.Lines) {
			cloned = len(p.Steps)
		}
		if path := fileTitle(block.Title); path != "" && !block.Span {
			pl.addFileBlock(block, path)
			continue
		}
		if path := proseFile(block); path != "" && !block.Span {
			pl.addFileBlock(block, path)
			continue
		}
		if block.Span || !docblock.ShellLangs[block.Lang] {
			continue
		}
		if path, body := fileBodyBlock(block); path != "" {
			block.Lines = body
			pl.addFileBlock(block, path)
			continue
		}
		if path, body, rest := catTranscript(block); path != "" && !pl.tree[path] && !pl.created[path] &&
			pl.toolBlock != block.Heading+"\x00"+block.Intro {
			shown := block
			shown.Lines = body
			pl.addFileBlock(shown, path)
			if len(rest.Lines) == 0 {
				continue
			}
			block = rest
		}
		pl.addBlock(block)
	}
	for pkg := range pl.packages {
		p.Packages = append(p.Packages, pkg)
	}
	sort.Strings(p.Packages)
	pl.spreadNonzeroOK()
	pl.flagNonzeroOK()
	includes := docblock.HasIncludes(markdown)
	cloudShell := reCloudShell.MatchString(markdown)
	for i := range p.Steps {
		p.Steps[i].Fresh = fresh
		p.Steps[i].AssumesRepo = pl.assumesRepo
		p.Steps[i].Includes = includes
		p.Steps[i].CloudShell = cloudShell
		p.Steps[i].ClonedSelf = cloned >= 0 && i >= cloned
	}
	return p
}

// flagNonzeroOK marks every line that invokes a documented binary with a
// check-mode flag. It runs after spreadNonzeroOK on purpose: a flag describes
// its own invocation, so the mark must not spread to plain lines of the same
// command.
func (pl *planner) flagNonzeroOK() {
	for si := range pl.plan.Steps {
		for li := range pl.plan.Steps[si].Lines {
			l := &pl.plan.Steps[si].Lines[li]
			flat := docblock.Flatten(l.Cmd)
			if bin, _ := InvokedBinary(flat, pl.binaries); bin != "" && pl.findingFlagged(flat) {
				l.NonzeroOK = true
			}
		}
	}
}

// spreadNonzeroOK propagates a documented nonzero exit to every line that
// invokes the same binary and subcommand. A note like "exits non-zero if it
// finds any" describes the command, not the one line it sits on.
func (pl *planner) spreadNonzeroOK() {
	ok := map[string]bool{}
	for _, s := range pl.plan.Steps {
		for _, l := range s.Lines {
			if l.NonzeroOK {
				if bin, sub := InvokedBinary(docblock.Flatten(l.Cmd), pl.binaries); bin != "" {
					ok[bin+"|"+sub] = true
				}
			}
		}
	}
	if len(ok) == 0 {
		return
	}
	for si := range pl.plan.Steps {
		for li := range pl.plan.Steps[si].Lines {
			l := &pl.plan.Steps[si].Lines[li]
			if bin, sub := InvokedBinary(docblock.Flatten(l.Cmd), pl.binaries); ok[bin+"|"+sub] {
				l.NonzeroOK = true
			}
		}
	}
}

// reCloudShell matches the tags only a Cloud Shell tutorial is written with.
var reCloudShell = regexp.MustCompile(`<walkthrough-[a-z-]+[\s>]`)

// planner accumulates plan state as blocks are processed in document order.
type planner struct {
	// toolBlock holds the heading and intro of the last planned block when
	// that block ran a documented binary, and is empty otherwise. A cat
	// transcript right after it, under the same intro, shows what the tool
	// wrote: katana's README runs `katana -store-response` and then shows
	// `$ cat katana_response/index.txt`.
	toolBlock string
	// rec answers whether a line clones or installs, so the planner does not
	// have to carry every ecosystem's install patterns itself.
	rec *Recognizer
	// plan is the plan being built.
	plan *Plan
	// dir is the local checkout, or empty when there is none.
	dir string
	// sourceNames holds the names in the project's source that carry its own
	// prefix. It is nil until a line needs it, since filling it reads every
	// source file.
	sourceNames map[string]bool
	// binaries is the set of documented binary names.
	binaries map[string]bool
	// provided is the set of other tools earlier example lines installed, so
	// a later line calling one of them still qualifies as an example.
	provided map[string]bool
	// tree is the set of repo-relative paths in the local checkout.
	tree map[string]bool
	// created is the set of paths earlier lines or fixtures produce.
	created map[string]bool
	// module is the repository's own Go module path, empty when it has none.
	module string
	// watcher marks a documented binary the document describes as watching,
	// serving, or restarting, so its invocations never return on their own.
	watcher bool
	// badVars holds variables assigned by skipped lines; later lines that
	// expand them skip instead of running with an empty value.
	badVars map[string]bool
	// setVars holds variables the session provides: those the config exports
	// and those an earlier line assigned. A line expanding anything else is
	// relying on a shell the container is not.
	setVars map[string]bool
	// packages collects Debian packages the session must install.
	packages map[string]bool
	// fixed tracks fixture paths already fabricated, to avoid duplicates.
	fixed map[string]bool
	// findingSubs holds the subcommands whose nonzero exit is a finding for
	// this document: the package-level ones and those its prose introduces as
	// linting.
	findingSubs map[string]bool
	// findingFlags holds the flags that put a line in check mode for this
	// document: the fixed set plus any the document says imply one of them.
	findingFlags map[string]bool
	// staged marks a document that has run git add on a line that is not
	// skipped. It is the only repository state the planner tracks, because a
	// commit is the only allowed git form that needs any.
	staged bool
	// moved marks a document that has run a cd, after which a relative path
	// is read from a directory the planner does not track.
	moved bool
	// lostDir marks a section whose last cd was skipped. The document keeps
	// one shell, so every later line in the section would run in the wrong
	// directory until a cd the session can make runs.
	lostDir bool
	// lostDirHeading is the heading of the block whose skipped cd set
	// lostDir. A block under another heading starts a new procedure, so the
	// lost directory ends there.
	lostDirHeading string
	// synthetic collects the fixtures fabricated while classifying the line
	// currently being planned, and is drained onto that line. A line that
	// reads a file kibble invented was not tested against the document's own
	// example, and the verdict has to be able to say so.
	synthetic []string
	// need is the file the line being planned reads and the planner saw no
	// earlier line create, drained onto that line when it runs.
	need string
	// withheld is set when the line being planned is skipped for a file kibble
	// left out of the session.
	withheld bool
	// unplanned is the location of the first block in this document the plan
	// leaves out because it does not qualify.
	unplanned string
	// cfg is the repo's .kibble.yml overrides, or nil.
	cfg *config.ExamplesConfig
	// routes are the install routes the session took.
	routes []string
	// fresh is set for a document that starts a project of its own.
	fresh bool
	// assumesRepo is set for a fresh project whose document expects the
	// reader's own repository.
	assumesRepo bool
	// committed is set once the existing-work commit is planned.
	committed bool
}

// addBlock processes one shell-looking code block into a plan step. Blocks
// that do not qualify as recipes are counted and dropped. A block with a
// git clone line is the install recipe the clone check already runs, so the
// whole block is left to it; a lone go install or brew line is dropped and
// the rest of its block still runs, since the session installs on its own.
func (pl *planner) addBlock(block docblock.Block) {
	block.Lines = pl.resolvedToolPaths(block.Lines)
	lines := docblock.LogicalLines(docblock.PrepareLines(block.Lines))
	if len(lines) == 0 {
		return
	}
	kept := lines[:0]
	for _, ln := range lines {
		flat := docblock.Flatten(ln)
		if pl.rec.clones(flat) {
			return
		}
		if pl.rec.installs(flat) {
			continue
		}
		kept = append(kept, ln)
	}
	lines = kept
	if len(lines) == 0 || !hasCommandLine(lines) {
		return
	}
	if !pl.qualifies(lines) {
		pl.plan.Excluded++
		pl.noteUnrun(lines)
		if pl.unplanned == "" && !packageManagerOnly(lines) {
			pl.unplanned = blockLocation(block)
		}
		return
	}
	step := PlanStep{
		ID:      fmt.Sprintf("b%d", len(pl.plan.Steps)+1),
		Heading: block.Heading,
		Details: block.Details,
	}
	scopedTo := otherPlatform(block.Intro)
	if scopedTo == "" {
		scopedTo = platformHeading(block.Heading)
	}
	route := otherRoute(block.Intro, block.Heading, pl.routes)
	project := pl.otherProject(block.Lead)
	lineIn := docblock.SourceLineIndex(block)
	cds := docblock.UnpromptedCds(block.Lines)
	shownErr := docblock.ShownFailures(block)
	nonzero := false
	lostHere := false
	showing := false
	if pl.lostDir && block.Heading != pl.lostDirHeading {
		pl.lostDir = false
	}
	for _, ln := range lines {
		ln = pl.substituted(ln)
		flat := docblock.Flatten(ln)
		if trimmed := strings.TrimSpace(flat); trimmed == "" || strings.HasPrefix(trimmed, "#") {
			if reNonzeroNote.MatchString(trimmed) {
				nonzero = true
			} else if trimmed != "" {
				nonzero = false
			}
			showing = showing && trimmed != ""
			if showing {
				last := &step.Lines[len(step.Lines)-1]
				last.Shown = append(last.Shown, strings.TrimSpace(strings.TrimLeft(trimmed, "#")))
			}
			continue
		}
		line := PlanLine{Cmd: ln, Line: lineIn(ln)}
		line.Restricted = strings.Contains(flat, "://") &&
			docblock.AccessLimited(block, max(0, line.Line-block.Line))
		if reNonzeroNote.MatchString(docblock.TrailingComment(flat)) {
			line.NonzeroOK, line.NonzeroShown = true, true
		} else if nonzero {
			line.NonzeroOK, line.NonzeroShown = true, true
			nonzero = false
		}
		if _, sub := InvokedBinary(flat, pl.binaries); pl.findingSubs[sub] {
			line.NonzeroOK = true
		}
		if shownErr[strings.TrimSpace(flat)] {
			line.NonzeroOK, line.NonzeroShown = true, true
		}
		pl.synthetic, pl.need, pl.withheld = nil, "", false
		line.Skip, line.SkipReason, line.Gap = pl.skipReason(ln, flat)
		if opensEditor(flat) {
			line.Skip, line.SkipReason, line.Gap = "opens an editor", verdict.ReasonInteractive, false
		}
		if cds[strings.TrimSpace(flat)] {
			line.Note = docblock.UnpromptedCdNote
		}
		line.Withheld = pl.withheld && line.Skip != ""
		line.Synthetic = pl.synthetic
		if line.Skip == "" {
			line.Need = pl.need
		}
		if line.Skip == "" && project != "" {
			line.Skip = fmt.Sprintf("runs in %s, another repository the docs link to", project)
			line.SkipReason = verdict.ReasonMissingFixture
		}
		if line.Skip == "" && scopedTo != "" {
			line.Skip = fmt.Sprintf("documented for %s rather than this container", scopedTo)
			line.SkipReason = verdict.ReasonOtherPlatform
		}
		if line.Skip == "" && route != "" {
			line.Skip = fmt.Sprintf("documented for readers who installed with %s, "+
				"and the session installed by %s", route, strings.Join(pl.routes, " and "))
			line.SkipReason = verdict.ReasonRouteConditional
		}
		if line.Skip == "" && (lostHere || pl.lostDir && !pl.restoresDir(flat)) {
			line.Skip = "follows a skipped cd, so it would run in the wrong directory"
			line.SkipReason = verdict.ReasonDependsOnSkipped
		}
		pl.applyRules(&line, &step, flat)
		if line.Skip != "" {
			line.Need = ""
		}
		if line.Need != "" {
			line.Unplanned = pl.unplanned
		}
		if reRunsCd.MatchString(flat) {
			pl.lostDir = line.Skip != ""
			pl.lostDirHeading = block.Heading
			lostHere = lostHere || pl.lostDir
		}
		if m := reAssignPrefix.FindStringSubmatch(flat); m != nil {
			if line.Skip == "" {
				pl.setVars[m[1]] = true
			} else {
				pl.badVars[m[1]] = true
			}
		}
		if line.Skip == "" {
			line.Creates = pl.recordCreated(flat)
			if gitStages(flat) {
				pl.staged = true
			}
			if reRunsCd.MatchString(flat) {
				pl.moved = true
			}
		}
		if pl.assumesRepo && !pl.committed && line.Skip == "" && needsHistory(flat) {
			commit := PlanLine{Cmd: ExistingWorkCommit, Note: ExistingWorkNote, Supplied: true}
			step.Lines = append(step.Lines, commit)
			pl.committed = true
		}
		step.Lines = append(step.Lines, line)
		showing = true
	}
	if len(step.Lines) == 0 {
		return
	}
	if step.Background {
		// A background step's output goes to a log, where the session cannot
		// read a check made before a line, so its missing files keep the
		// plan-time gap.
		for i := range step.Lines {
			if l := &step.Lines[i]; l.Need != "" && pl.withholds(l.Need) != "" {
				l.Skip = pl.withholds(l.Need)
				l.SkipReason, l.Withheld, l.Need, l.Unplanned = verdict.ReasonMissingFixture, true, "", ""
			} else if l.Need != "" {
				l.Skip = fmt.Sprintf("references %s, which the docs never create", l.Need)
				l.SkipReason, l.Gap, l.Need, l.Unplanned = verdict.ReasonMissingFixture, true, "", ""
			}
		}
	}
	pl.plan.Steps = append(pl.plan.Steps, step)
	pl.toolBlock = ""
	for _, l := range step.Lines {
		if bin, _ := InvokedBinary(docblock.Flatten(l.Cmd), pl.binaries); bin != "" {
			pl.toolBlock = block.Heading + "\x00" + block.Intro
			break
		}
	}
}

// restoresDir reports whether a line in a later block than a skipped cd opens
// with a cd the session can make without the lost directory: home, an absolute
// path, or a directory the checkout holds while no earlier cd has moved the
// session. Within the skipped cd's own block a relative cd reads from the lost
// directory, so the block stays lost.
func (pl *planner) restoresDir(flat string) bool {
	fields := strings.Fields(flat)
	if len(fields) == 0 || fields[0] != "cd" {
		return false
	}
	if len(fields) == 1 || fields[1] == "&&" || fields[1] == ";" {
		return true
	}
	target := strings.TrimSuffix(fields[1], ";")
	switch {
	case target == "~" || target == "$HOME" || strings.HasPrefix(target, "/"):
		return true
	case pl.moved:
		return false
	}
	target = strings.TrimSuffix(strings.TrimPrefix(target, "./"), "/")
	return target != "" && pl.tree[target]
}

// blockLocation names a code block by its line and heading, for a block the
// plan leaves out.
func blockLocation(block docblock.Block) string {
	if block.Line <= 0 {
		return "an earlier code block"
	}
	loc := fmt.Sprintf("the code block at line %d", block.Line)
	if block.Heading != "" {
		loc += fmt.Sprintf(" under %q", block.Heading)
	}
	return loc
}

// reFilePath matches a relative path made only of characters that need no
// quoting, which also keeps a title listing several names from reading as one.
var reFilePath = regexp.MustCompile(`^[A-Za-z0-9._/+@-]+$`)

// fileTitle returns a block title as the path of the file the block holds, or
// empty when the title is not shaped like a file path. A path needs a dot or a
// slash, so a title such as Terminal is a caption rather than a file. A path
// that leaves the working directory, is absolute, names a directory, or lands
// inside a .git directory is not one the session may write.
func fileTitle(title string) string {
	if !reFilePath.MatchString(title) || !strings.ContainsAny(title, "./") ||
		strings.HasPrefix(title, "/") || strings.HasSuffix(title, "/") ||
		strings.Contains(title, "..") {
		return ""
	}
	for _, seg := range strings.Split(title, "/") {
		if seg == ".git" {
			return ""
		}
	}
	return strings.TrimPrefix(title, "./")
}

// proseExts maps a fence language to the file extensions a block in it can
// hold. A named file has to agree with its fence, which is what separates the
// tutorial's "save this as `app.py`" from a paragraph that mentions a file in
// passing above an unrelated example.
var proseExts = map[string][]string{
	"py": {"py"}, "python": {"py"}, "go": {"go"},
	"yaml": {"yaml", "yml"}, "yml": {"yaml", "yml"}, "toml": {"toml"}, "json": {"json"},
	"js": {"js", "mjs", "cjs"}, "javascript": {"js", "mjs", "cjs"},
	"ts": {"ts", "mts"}, "typescript": {"ts", "mts"}, "rs": {"rs"}, "rust": {"rs"},
	"sql": {"sql"}, "api": {"api"}, "ini": {"ini", "cfg"},
}

var (
	// reBacktickPath matches a backticked token shaped like a file path with
	// an extension, and captures the path and the extension.
	reBacktickPath = regexp.MustCompile("`([\\w./-]*[\\w-]\\.([A-Za-z0-9]{1,8}))`")
	// reFileVerb matches the words a sentence uses to tell the reader to put
	// a block into a file.
	reFileVerb = regexp.MustCompile(`(?i)\b(create|creating|save|write|add|put|name|named|called|open|edit|file|into)\b`)
)

// proseFile returns the path a fenced block's lead paragraph tells the reader
// to put it in, or empty when the paragraph does not. gin, flask, sqlc, and
// typer show a file in one block and run it in the next, naming it only in the
// sentence above: "create a file `app.py`". The block needs a language other
// than a shell, no title, and a body. The paragraph must name exactly one
// file, backticked, with an extension the fence language allows, in a sentence
// that tells the reader to create, save, or edit it. A placeholder path or one
// fileTitle rejects is never written, and addFileBlock still refuses a path
// the checkout holds.
func proseFile(block docblock.Block) string {
	exts := proseExts[strings.ToLower(block.Lang)]
	if block.Title != "" || exts == nil || !hasCommandLine(block.Lines) {
		return ""
	}
	if path := namedFile(block.Lead, exts); path != "" {
		return path
	}
	// flask names the file in the block's own first line instead, as a
	// comment: "# save this as app.py".
	for _, ln := range block.Lines {
		t := strings.TrimSpace(ln)
		if t == "" {
			continue
		}
		if c, ok := strings.CutPrefix(t, "#"); ok {
			return namedFile(markBareFiles(c, exts), exts)
		}
		if c, ok := strings.CutPrefix(t, "//"); ok {
			return namedFile(markBareFiles(c, exts), exts)
		}
		return ""
	}
	return ""
}

// markBareFiles backticks the bare words of a code comment that end in one
// of exts, so a comment is read by the same rule as prose, where file names
// are marked.
func markBareFiles(comment string, exts []string) string {
	words := strings.Fields(comment)
	for i, w := range words {
		trimmed := strings.TrimRight(w, ".,:;")
		if j := strings.LastIndex(trimmed, "."); j > 0 && slices.Contains(exts, strings.ToLower(trimmed[j+1:])) {
			words[i] = "`" + trimmed + "`" + w[len(trimmed):]
		}
	}
	return strings.Join(words, " ")
}

// namedFile returns the one file text tells the reader to put a block in: a
// single backticked path whose extension is among exts, in a sentence with a
// verb such as create or save. Two different paths, a placeholder, or a path
// fileTitle rejects name nothing.
func namedFile(text string, exts []string) string {
	if text == "" {
		return ""
	}
	var path string
	at := 0
	for _, m := range reBacktickPath.FindAllStringSubmatchIndex(text, -1) {
		p, ext := text[m[2]:m[3]], strings.ToLower(text[m[4]:m[5]])
		if !slices.Contains(exts, ext) {
			continue
		}
		if path != "" && path != p {
			return ""
		}
		path, at = p, m[0]
	}
	if path == "" || docblock.HasPlaceholder(path) || !reFileVerb.MatchString(sentenceAt(text, at)) {
		return ""
	}
	return fileTitle(path)
}

// sentenceAt returns the sentence of text that holds the byte offset at.
func sentenceAt(text string, at int) string {
	start := 0
	for _, sep := range []string{". ", "! ", "? "} {
		if i := strings.LastIndex(text[:at], sep); i >= 0 && i+len(sep) > start {
			start = i + len(sep)
		}
	}
	end := len(text)
	for _, sep := range []string{". ", "! ", "? "} {
		if i := strings.Index(text[at:], sep); i >= 0 && at+i < end {
			end = at + i
		}
	}
	return text[start:end]
}

// reFileComment matches a comment line that is nothing but a file path with
// an extension, the way a document captions a block holding a file's body.
var reFileComment = regexp.MustCompile(`^#\s*([\w./-]+\.[A-Za-z]{1,8})\s*$`)

// fileBodyBlock returns the path and body of a shell block whose first line
// is a comment naming one file, such as asdf's "# test/some_tests.bats" above
// the test it shows. The body is the lines after that comment, without the
// blank lines that follow it. A block with nothing after the comment, a path
// that is a placeholder, or a path fileTitle rejects is not a file body, and
// the result is empty.
func fileBodyBlock(block docblock.Block) (string, []string) {
	first := -1
	for i, ln := range block.Lines {
		if strings.TrimSpace(ln) != "" {
			first = i
			break
		}
	}
	if first < 0 {
		return "", nil
	}
	m := reFileComment.FindStringSubmatch(strings.TrimSpace(block.Lines[first]))
	if m == nil || docblock.HasPlaceholder(m[1]) {
		return "", nil
	}
	path := fileTitle(m[1])
	if path == "" {
		return "", nil
	}
	body := block.Lines[first+1:]
	for len(body) > 0 && strings.TrimSpace(body[0]) == "" {
		body = body[1:]
	}
	if len(body) == 0 {
		return "", nil
	}
	return path, body
}

// catTranscript reads a prompted block that opens by showing a file, as
// trivy's filtering guide does with `$ cat .trivyignore` and the file's lines
// under it, and returns the file's path, its body, and what the block holds
// after the body. The document is showing the reader a file to make, so the
// plan writes it as it would a titled block, and a later line that reads it
// runs against what the document showed. Only a block's first command
// counts: a cat after another command shows what that command made. The cat
// must name one file and do nothing else, and the body must not be empty.
func catTranscript(block docblock.Block) (string, []string, docblock.Block) {
	first := -1
	for i, ln := range block.Lines {
		if strings.TrimSpace(ln) != "" {
			first = i
			break
		}
	}
	if first < 0 {
		return "", nil, block
	}
	cmd, ok := strings.CutPrefix(strings.TrimSpace(block.Lines[first]), "$ ")
	if !ok {
		return "", nil, block
	}
	cmd = strings.TrimSpace(docblock.StripComment(cmd))
	words, parsed := shell.Words(cmd)
	if !parsed || len(words) != 2 || words[0] != "cat" || strings.ContainsAny(cmd, "|<>;&$`") ||
		docblock.HasPlaceholder(words[1]) {
		return "", nil, block
	}
	path := fileTitle(words[1])
	if path == "" {
		return "", nil, block
	}
	end := len(block.Lines)
	for i := first + 1; i < len(block.Lines); i++ {
		if strings.HasPrefix(strings.TrimSpace(block.Lines[i]), "$ ") {
			end = i
			break
		}
	}
	body := block.Lines[first+1 : end]
	for len(body) > 0 && strings.TrimSpace(body[len(body)-1]) == "" {
		body = body[:len(body)-1]
	}
	if len(body) == 0 {
		return "", nil, block
	}
	rest := block
	rest.Lines = block.Lines[end:]
	rest.Line = block.Line + end
	return path, body, rest
}

// addFileBlock plans a titled block as the document writing the file it names.
// A path the checkout already holds is never written, since overwriting the
// repository's own file would test kibble's copy rather than the project's.
// Neither is a block holding an include directive, since the reader sees the
// included text and kibble would write the directive: textual's worker guide
// gives weather04.py as one --8<-- line, which Python then crashed on.
func (pl *planner) addFileBlock(block docblock.Block, path string) {
	if pl.tree[path] || docblock.HasIncludeLine(block.Lines) {
		return
	}
	lines := block.Lines
	if n := len(lines); n > 0 && lines[n-1] == "" {
		lines = lines[:n-1]
	}
	term := "KIBBLE_FILE_END"
	for i := 1; slices.Contains(lines, term); i++ {
		term = fmt.Sprintf("KIBBLE_FILE_END_%d", i)
	}
	cmd := fmt.Sprintf("cat > '%s' <<'%s'", path, term)
	if i := strings.LastIndex(path, "/"); i > 0 {
		cmd = fmt.Sprintf("mkdir -p '%s' && %s", path[:i], cmd)
	}
	cmd += "\n" + strings.Join(append(append([]string(nil), lines...), term), "\n")
	pl.plan.Steps = append(pl.plan.Steps, PlanStep{
		ID:      fmt.Sprintf("b%d", len(pl.plan.Steps)+1),
		Heading: block.Heading,
		Lines:   []PlanLine{{Cmd: cmd, File: path, Line: block.Line}},
	})
	pl.toolBlock = ""
	pl.created[path] = true
}

// maxUnrun bounds the commands recorded from blocks the plan leaves out.
const maxUnrun = 200

// noteUnrun records the commands of a block the plan leaves out. A one-word
// command is not recorded, since a bare name such as make turns up in a
// tool's output for reasons that have nothing to do with a missing step, and
// neither is a line holding a placeholder.
func (pl *planner) noteUnrun(lines []string) {
	for _, ln := range lines {
		if len(pl.plan.Unrun) >= maxUnrun {
			return
		}
		flat := strings.TrimSpace(docblock.StripComment(docblock.Flatten(ln)))
		if !strings.Contains(flat, " ") || len(flat) > 80 || docblock.HasPlaceholder(flat) ||
			slices.Contains(pl.plan.Unrun, flat) {
			continue
		}
		pl.plan.Unrun = append(pl.plan.Unrun, flat)
	}
}

// resolvedToolPaths returns a block's raw lines with a stand-in path to a
// documented binary in command position replaced by the binary, so
// `path/to/pyenv --install bash` plans as the pyenv line it documents. The
// raw lines are rewritten, not the logical ones, so line numbers still map.
// The input is never modified, since other readers share it.
func (pl *planner) resolvedToolPaths(raw []string) []string {
	owned := func(name string) bool { return pl.binaries[name] }
	var out []string
	for i, l := range raw {
		r := docblock.ResolveToolPath(l, owned)
		if r == l {
			continue
		}
		if out == nil {
			out = slices.Clone(raw)
		}
		out[i] = r
	}
	if out == nil {
		return raw
	}
	return out
}

// qualifies reports whether every command line of a block starts with a
// known command, a documented binary, a tool an earlier line installed, a
// package tool, or an assignment. A tool installed by a block that does not
// qualify is not recorded, since that install never runs.
func (pl *planner) qualifies(lines []string) bool {
	commands := 0
	provided := map[string]bool{}
	for _, ln := range lines {
		flat := strings.TrimSpace(docblock.Flatten(ln))
		if flat == "" || strings.HasPrefix(flat, "#") {
			continue
		}
		if arrowNotation(flat) {
			return false
		}
		first := ""
		if parsed, ok := shell.Parse(flat); ok && len(parsed.Cmds) > 0 {
			first = parsed.Cmds[0].Name()
		}
		hasProgram := first != ""
		if !hasProgram {
			first = shell.FirstWord(flat)
		}
		switch {
		case knownCommands[first], pl.binaries[first], pl.provided[first], provided[first]:
		case opensEditor(flat):
		case pl.plan.Uv && uvCommands[first]:
		case packageTools[first] != "":
			pl.packages[packageTools[first]] = true
		case !hasProgram && reAssignPrefix.MatchString(flat) &&
			reSimpleWord.MatchString(strings.SplitN(first, "=", 2)[0]):
		default:
			return false
		}
		if b := pl.rec.provides(flat); b != "" {
			provided[b] = true
		}
		commands++
	}
	if commands == 0 {
		return false
	}
	for b := range provided {
		pl.provided[b] = true
	}
	return true
}

// reQuoted matches a single- or double-quoted span of a shell line.
var reQuoted = regexp.MustCompile(`'[^']*'|"(?:[^"\\]|\\.)*"`)

// reArrow matches => standing alone as a word.
var reArrow = regexp.MustCompile(`(^|\s)=>(\s|$)`)

// arrowNotation reports whether a line shows an input and its result joined
// by a bare =>, as a reference page lists a function's calls and what each
// returns. No shell line writes => unquoted as a word: bash would read it as an
// argument "=" and a redirect into a file named by the result. ntfy lists its
// template function seq that way in an unlabeled block, and each line ran as
// the shell's seq and failed.
func arrowNotation(flat string) bool {
	return reArrow.MatchString(reQuoted.ReplaceAllString(flat, "''"))
}

// CommandEcosystem maps a build command to the ecosystem that provides it.
// Commands present in every image, such as make and cc, are deliberately
// absent: they say nothing about which toolchain a recipe needs.
// CommandEcosystem maps a command to the ecosystem that provides it. Both the
// planner and the toolchain chooser need this answer, so it has one home.
var CommandEcosystem = map[string]string{
	"cargo":  "rust",
	"rustc":  "rust",
	"rustup": "rust",
	"npm":    "node",
	"npx":    "node",
	"pnpm":   "node",
	"yarn":   "node",
	"node":   "node",
	"pip":    "python",
	"pip3":   "python",
	"poetry": "python",
	"uv":     "python",
	"python": "python",
	"go":     "go",
	"gofmt":  "go",
}

// Merge folds another document's plan into this one, so a repository's whole
// documentation tree is replayed in a single session.
//
// Installing the documented tool once per document is what made a large tree
// unverifiable: the install dominates a session, and multiplying it by the
// number of pages meant mise could not finish three of its 421. Everything a
// session needs that is the same for every page, the installs, the binaries,
// the packages and the environment, is therefore kept once, and only the steps
// accumulate. Step identifiers are renumbered as they arrive, since each
// document numbered its own blocks from one and merging them would otherwise
// produce several b1s in the same session.
func (p *Plan) Merge(doc string, other *Plan) {
	if other == nil {
		return
	}
	if len(p.Installs) == 0 {
		p.Installs = other.Installs
	}
	p.Binaries = mergeUnique(p.Binaries, other.Binaries)
	p.Packages = mergeUnique(p.Packages, other.Packages)
	p.Uv = p.Uv || other.Uv
	for _, l := range other.ShellRC {
		if !slices.Contains(p.ShellRC, l) {
			p.ShellRC = append(p.ShellRC, l)
		}
	}
	p.Settings = mergeUnique(p.Settings, other.Settings)
	for _, c := range other.NotFoundCodes {
		if !slices.Contains(p.NotFoundCodes, c) {
			p.NotFoundCodes = append(p.NotFoundCodes, c)
		}
	}
	slices.Sort(p.NotFoundCodes)
	p.RootGoFiles = mergeUnique(p.RootGoFiles, other.RootGoFiles)
	p.Roots = mergeUnique(p.Roots, other.Roots)
	if p.Dir == "" {
		p.Dir = other.Dir
	}
	if p.Checkout == nil {
		p.Checkout, p.LeftOut, p.Included = other.Checkout, other.LeftOut, other.Included
	}
	if p.Unrun = mergeUnique(p.Unrun, other.Unrun); len(p.Unrun) > maxUnrun {
		p.Unrun = p.Unrun[:maxUnrun]
	}
	if p.Env == nil && len(other.Env) > 0 {
		p.Env = map[string]string{}
	}
	for k, v := range other.Env {
		if _, seen := p.Env[k]; !seen {
			p.Env[k] = v
		}
	}
	for _, f := range other.Fixtures {
		if !hasFixture(p.Fixtures, f.Path) {
			p.Fixtures = append(p.Fixtures, f)
		}
	}
	for _, st := range other.Steps {
		st.Doc = doc
		st.ID = fmt.Sprintf("b%d", len(p.Steps)+1)
		p.Steps = append(p.Steps, st)
	}
}

// mergeUnique appends the values of b that a does not already hold, keeping
// first-seen order so a session's binaries and packages read the way the
// documents introduced them.
func mergeUnique(a, b []string) []string {
	seen := map[string]bool{}
	for _, v := range a {
		seen[v] = true
	}
	for _, v := range b {
		if !seen[v] {
			seen[v] = true
			a = append(a, v)
		}
	}
	return a
}

// hasFixture reports whether a path is already fabricated for this session.
func hasFixture(fs []config.Fixture, path string) bool {
	for _, f := range fs {
		if f.Path == path {
			return true
		}
	}
	return false
}

// hasCommandLine reports whether any line is a command rather than a comment
// or blank, which is what remains of an install block once its installs are
// set aside.
func hasCommandLine(lines []string) bool {
	for _, ln := range lines {
		t := strings.TrimSpace(docblock.Flatten(ln))
		if t != "" && !strings.HasPrefix(t, "#") {
			return true
		}
	}
	return false
}

// packageManagers maps each command that installs into the system or a
// managed environment to the verbs that make it install. A verb that is a word
// is the first word after the options, and one that is an option prefixes the
// first word. An empty list means the command itself installs. Other verbs,
// such as pipx run, brew bundle, or apt-get source, can write into the working
// directory and are not installs.
var packageManagers = map[string][]string{
	"apt": {"install"}, "apt-get": {"install"}, "dnf": {"install"}, "yum": {"install"},
	"zypper": {"install", "in"}, "apk": {"add"}, "pacman": {"-S"}, "emerge": {},
	"xbps-install": {}, "eopkg": {"install", "it"}, "pkg": {"install"}, "brew": {"install"},
	"port": {"install"}, "snap": {"install"}, "flatpak": {"install"},
	"nix-env": {"-i", "--install"}, "choco": {"install"}, "scoop": {"install"},
	"winget": {"install"}, "pipx": {"install"}, "conda": {"install"}, "mamba": {"install"},
	"micromamba": {"install"},
}

// installWritesHere are package-manager options that name a directory or
// file the install writes, which can be under the working directory.
var installWritesHere = map[string]bool{
	"-p": true, "--prefix": true, "-t": true, "--target": true, "--root": true,
	"-o": true, "--output": true,
}

// pipFromIndex are the pip install options that change neither where pip
// writes nor what it reads. Any other option keeps the install from counting
// as one that writes nothing into the working directory.
var pipFromIndex = map[string]bool{
	"-U": true, "--upgrade": true, "--user": true, "-q": true, "--quiet": true, "-v": true,
	"--verbose": true, "--pre": true, "--no-deps": true, "--no-cache-dir": true,
	"--force-reinstall": true, "-I": true, "--ignore-installed": true,
	"--break-system-packages": true, "--no-warn-script-location": true,
	"--disable-pip-version-check": true,
}

// packageManagerOnly reports whether every command line of a block is a
// single package-manager install with no pipe or redirect, so the block can
// create no file in the working directory. Such a block left out of the plan
// is not a possible creator of a file a later line reads.
func packageManagerOnly(lines []string) bool {
	for _, ln := range lines {
		flat := strings.TrimSpace(docblock.Flatten(ln))
		if flat == "" || strings.HasPrefix(flat, "#") {
			continue
		}
		if strings.ContainsAny(flat, "|<>") {
			return false
		}
		parsed, ok := shell.Parse(flat)
		if !ok || parsed.Structured || len(parsed.Cmds) != 1 {
			return false
		}
		c := shell.Invoked(parsed.Cmds[0])
		if !managerInstall(c) && !pipInstallFromIndex(c) {
			return false
		}
	}
	return true
}

// managerInstall reports whether a command is a package manager's install
// verb with no option that names where the install writes.
func managerInstall(c shell.Cmd) bool {
	verbs, ok := packageManagers[c.Name()]
	if !ok {
		return false
	}
	args := c.Words[1:]
	for _, w := range args {
		opt, _, _ := strings.Cut(w, "=")
		if installWritesHere[opt] {
			return false
		}
	}
	if len(verbs) == 0 {
		return true
	}
	for _, v := range verbs {
		if strings.HasPrefix(v, "-") {
			if len(args) > 0 && strings.HasPrefix(args[0], v) {
				return true
			}
			continue
		}
		for _, w := range args {
			if !strings.HasPrefix(w, "-") {
				if w == v {
					return true
				}
				break
			}
		}
	}
	return false
}

// pipInstallFromIndex reports whether a command is pip installing named
// distributions from an index, which writes nothing into the working
// directory. A local path or any option outside pipFromIndex makes it
// something else.
func pipInstallFromIndex(c shell.Cmd) bool {
	words := c.Words
	switch c.Name() {
	case "pip", "pip3":
		words = words[1:]
	case "python", "python3":
		if len(words) < 3 || words[1] != "-m" || words[2] != "pip" {
			return false
		}
		words = words[3:]
	default:
		return false
	}
	if len(words) == 0 || words[0] != "install" {
		return false
	}
	for _, w := range words[1:] {
		if strings.HasPrefix(w, "-") && !pipFromIndex[w] {
			return false
		}
		if w == "." || w == ".." || strings.Contains(w, "/") {
			return false
		}
	}
	return true
}
