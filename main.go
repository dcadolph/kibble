// Command kibble verifies that a project's documented install steps actually
// work for a fresh user, by running each in a clean container from zero.
// Eating your own dog food means using what you ship the way a stranger
// would, and kibble is the bowl: it reads your README so your users do not
// have to find out it is stale.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/dcadolph/kibble/internal/checkout"
	"github.com/dcadolph/kibble/internal/sandbox"

	"github.com/dcadolph/kibble/internal/advisor"
	"github.com/dcadolph/kibble/internal/config"
	kplan "github.com/dcadolph/kibble/internal/plan"
)

// runOptions holds the resolved run options.
type runOptions struct {
	// Image is the container image used for clean-room installs.
	Image string
	// Timeout is the per-step build timeout.
	Timeout time.Duration
	// Workers is the maximum number of concurrent installs.
	Workers int
	// JSON reports whether to emit machine-readable output.
	JSON bool
	// Triage reports whether to list every non-working result in full after the table.
	Triage bool
	// Version reports whether to print the version and exit.
	Version bool
	// Strict reports whether timeouts and smoke failures also fail the run.
	Strict bool
	// Examples reports whether to replay README example blocks.
	Examples bool
	// kplan.Plan reports whether to print the example plans and exit.
	Plan bool
	// Suggest reports whether to propose a .kibble.yml and exit.
	Suggest bool
	// MCP reports whether to serve the Model Context Protocol over stdio.
	MCP bool
	// BrewInstall runs documented brew installs instead of checking that the
	// formula exists.
	BrewInstall bool
	// SendIgnored reports whether files and documents .kibble.yml names are
	// used although git ignores them or their names say they hold a secret.
	SendIgnored bool
}

// main parses flags, collects install steps, runs them, and reports.
func main() {
	var cfg runOptions
	flag.StringVar(&cfg.Image, "image", "golang:1.26", "container image for clean-room installs")
	flag.DurationVar(&cfg.Timeout, "timeout", 240*time.Second, "per-step build timeout")
	flag.IntVar(&cfg.Workers, "workers", 3, "max concurrent installs")
	flag.BoolVar(&cfg.JSON, "json", false, "emit results as JSON to stdout")
	flag.BoolVar(&cfg.Triage, "triage", false,
		"after the table, list every result that is not working, in full")
	flag.BoolVar(&cfg.Version, "version", false, "print the version and exit")
	flag.BoolVar(&cfg.Strict, "strict", false,
		"also fail on timeouts, smoke-test failures, drift, and documentation gaps")
	flag.BoolVar(&cfg.Examples, "examples", true, "replay each document's example blocks in the container")
	flag.BoolVar(&cfg.Plan, "plan", false, "print the example plans as JSON and exit")
	flag.BoolVar(&cfg.Suggest, "suggest", false,
		"propose a .kibble.yml using a configured model and exit")
	flag.BoolVar(&cfg.BrewInstall, "brew-install", false,
		"run documented brew installs for real instead of checking the formula exists")
	flag.BoolVar(&cfg.SendIgnored, "send-ignored", false,
		"allow the ignored and secret-named files that .kibble.yml asks for")
	flag.BoolVar(&cfg.MCP, "mcp", false,
		"serve the Model Context Protocol over stdio so an agent can drive kibble")
	flag.Parse()

	if cfg.MCP {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if cfg.SendIgnored {
			fmt.Fprintln(os.Stderr, "kibble: -send-ignored has no effect with -mcp")
		}
		// A client closing the pipe ends the session, which is how a stdio
		// server is meant to finish rather than a failure to report.
		if err := serveMCP(ctx, cfg); err != nil && ctx.Err() == nil &&
			!errors.Is(err, io.EOF) && !strings.Contains(err.Error(), "EOF") {
			fmt.Fprintf(os.Stderr, "kibble: mcp server stopped: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if cfg.Version {
		fmt.Println(kibbleVersion())
		return
	}

	// With no path, check the directory the reader is standing in, the way
	// git and cargo do. A repository is recognized by having a README, since
	// that is the document kibble exists to run. Anywhere else, say how to
	// use it rather than reporting nothing found.
	paths := flag.Args()
	if len(paths) == 0 {
		if _, _, err := readREADME(".", nil); err != nil {
			fmt.Fprintln(os.Stderr, "usage: kibble [flags] [repo-path...]")
			fmt.Fprintln(os.Stderr, "with no path, kibble checks the current directory")
			os.Exit(2)
		}
		paths = []string{"."}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	steps, plans, problems := collect(paths, cfg.Examples || cfg.Plan || cfg.Suggest, cfg.SendIgnored)
	if cfg.Suggest {
		os.Exit(suggestConfigs(ctx, os.Stdout, plans))
	}
	if cfg.Plan {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(plans); err != nil {
			fmt.Fprintf(os.Stderr, "kibble could not write the plan: %v\n", err)
			os.Exit(1)
		}
		if anyFail(problems, false) {
			os.Exit(1)
		}
		return
	}

	runner := &DockerRunner{Image: cfg.Image, Timeout: cfg.Timeout, BrewInstall: cfg.BrewInstall}
	if hasRunnable(steps) {
		if err := sandbox.Available(ctx); err != nil {
			fmt.Fprintf(os.Stderr, "kibble needs Docker to run install steps: %v\n", err)
			os.Exit(2)
		}
		if err := checkFreeSpace(ctx, runner, steps); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
	}

	tags, notes := startTagLookup(ctx, paths, steps)
	for _, n := range notes {
		fmt.Fprintln(os.Stderr, "kibble: "+printableText(n, os.Getenv("GITHUB_ACTIONS") == "true"))
	}
	results := runAll(ctx, runner, steps, cfg.Workers)
	confirmHosts(ctx, results, systemHosts, hostWaits)
	if ctx.Err() != nil {
		fmt.Fprintln(os.Stderr, "kibble: interrupted")
		os.Exit(130)
	}
	gateSourceBuilt(results)
	results = append(results, flagChecks(results)...)
	results = append(results, docCoverageChecks(results)...)
	annotateVersions(results, <-tags)
	results = append(results, problems...)
	fillPlatforms(results, sandbox.HostPlatform(ctx))

	report(os.Stdout, results, cfg.JSON, cfg.Triage)
	if os.Getenv("GITHUB_ACTIONS") == "true" {
		// JSON mode owns stdout. A workflow command printed after the array
		// corrupts the JSON a caller redirected, and a redirected stdout never
		// reaches the runner's command parser anyway, so annotations ride
		// stderr there. The table keeps stdout, where commands are documented
		// to work.
		dst := os.Stdout
		if cfg.JSON {
			dst = os.Stderr
		}
		githubOutput(dst, results)
	}
	if code := exitCode(results, cfg.Strict); code != 0 {
		os.Exit(code)
	}
}

// suggestConfigs proposes a .kibble.yml per repository and returns the exit
// code. The model classifies only the lines the engine could not settle, and
// its answer is written for a human to read and commit, never applied to a
// run. A repository the engine already understands produces no file, which is
// the good outcome.
func suggestConfigs(ctx context.Context, w io.Writer, plans []*kplan.Plan) int {
	model, ok := advisor.NewAdvisor()
	if !ok {
		fmt.Fprintln(os.Stderr, advisor.Help)
		return 2
	}
	wrote := false
	for _, plan := range plans {
		cands := suggestCandidates(plan)
		if len(cands) == 0 {
			fmt.Fprintf(os.Stderr, "%s: nothing to ask about\n", plan.Repo)
			continue
		}
		got, err := askAdvisor(ctx, model, plan.Repo, cands)
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", plan.Repo, err)
			return 1
		}
		if writeSuggestedConfig(w, plan.Repo, cands, got) {
			wrote = true
			continue
		}
		fmt.Fprintf(os.Stderr, "%s: the model agreed with every call kibble made\n", plan.Repo)
	}
	if !wrote {
		fmt.Fprintln(os.Stderr, "no config needed")
	}
	return 0
}

// kibbleVersion reports kibble's own version from the build info, so a binary
// installed with `go install` names its real version instead of dev. kibble
// eats its own dog food: the version bug it catches in others, it avoids.
func kibbleVersion() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		if v := info.Main.Version; v != "" && v != "(devel)" {
			return v
		}
	}
	return "dev"
}

// collect reads each repo's README, extracts its install steps, attaches
// the flag and subcommand usage the README cites for each installed binary,
// and, when examples are on, builds an example plan per repo. It also returns
// a result per repository kibble could not read, so a path with no README and
// a malformed config both reach the report instead of passing as silence.
// sendIgnored lets a .kibble.yml use files git ignores.
func collect(paths []string, examples, sendIgnored bool) ([]InstallStep, []*kplan.Plan, []Result) {
	var out []InstallStep
	var plans []*kplan.Plan
	var problems []Result
	// A release asset is picked for the platform the container runs, which is
	// the daemon's, not the one kibble was built for.
	arch := sandbox.HostPlatform(context.Background()).Arch
	nameFrom := map[string]string{}
	gates := map[string]*docGate{}
	for _, p := range paths {
		origin := originRepo(p)
		repo, from := toolName(p, origin)
		nameFrom[repo] = from
		var cfg *config.ExamplesConfig
		var cfgErr error
		if examples {
			cfg, cfgErr = loadConfig(p)
		}
		opts := checkout.Options{SendIgnored: sendIgnored, Skip: tarSkipDirs}
		var asked []string
		if cfg != nil {
			for _, names := range [][]string{cfg.Include, cfg.Docs, cfg.SkipDocs} {
				for i, name := range names {
					names[i] = checkout.Spell(p, name)
				}
			}
			opts.Include, asked = cfg.Include, cfg.Docs
		}
		co := checkout.List(p, opts)
		if co.Err != nil {
			problems = append(problems, Result{
				Step:   InstallStep{Repo: repo, Kind: "readme", dir: p},
				Status: StatusError,
				Detail: fmt.Sprintf("%v, so nothing says which are ignored and no document was read", co.Err),
			})
			continue
		}
		gate := newDocGate(co, asked, sendIgnored)
		gates[p] = gate
		md, name, err := readREADME(p, gate)
		if err != nil {
			problems = append(problems, Result{
				Step:   InstallStep{Repo: repo, Kind: "readme", dir: p},
				Status: StatusError,
				Detail: fmt.Sprintf("kibble read nothing from %s: %v", p, err),
			})
			continue
		}
		owned := ownedNames(p, repo)
		ex := extractorFor(owned, releaseContext{Origin: origin, Arch: arch})
		steps := ex.Extract(repo, md)
		// Install instructions outlive the README they started in: a docs tree
		// and an INSTALL file are where they go once the front page fills up,
		// and kibble already reads that tree for flags and examples. A step
		// found in another install document is tagged with that document and
		// added once, so a repository whose install lives outside the README is
		// verified rather than reported as having nothing to install.
		installSeen := map[string]bool{}
		for i := range steps {
			installSeen[installKey(steps[i])] = true
		}
		idocs := installDocs(p, name, gate)
		for _, doc := range idocs {
			if doc == name {
				continue
			}
			body, rerr := readDoc(p, doc)
			if rerr != nil {
				continue
			}
			for _, st := range ex.Extract(repo, body) {
				key := installKey(st)
				if installSeen[key] {
					continue
				}
				installSeen[key] = true
				st.doc = doc
				steps = append(steps, st)
			}
		}
		// An install of some other package is an example of using the tool,
		// not a route to it. Kept as an install, it became the tool under test,
		// and uv's report described ruff. Package installs still run as example
		// lines, since the planner only leaves owned installs to the installer.
		nativeReleaseWins(steps)
		seen := installRoutes(steps)
		steps = owned.keep(steps)
		own := slices.DeleteFunc(slices.Clone(steps), func(s InstallStep) bool { return !owned.owns(s) })
		if len(steps) == 0 {
			problems = append(problems, noInstallRoute(repo, p, name, len(idocs)-1, seen))
		}
		bins, installs := sessionInstalls(p, own)
		// Flags and subcommands are cited across the whole documentation set,
		// not only the README, and a reference page drifts faster than a front
		// page because nobody reads it on the way past. A flag cited on a
		// subcommand whose help never arrived is reported as unverified rather
		// than as drift, so reading more documents cannot invent a failure.
		usage := extractUsage(bins, readDocSet(p, name, gate).All)
		for i := range steps {
			steps[i].dir = p
			steps[i].readme = name
			steps[i].gate = gate
			if steps[i].Binary != "" {
				steps[i].Usage = usage[steps[i].Binary]
			}
		}
		out = append(out, steps...)
		if !examples {
			continue
		}
		if cfgErr != nil {
			problems = append(problems, Result{
				Step:   InstallStep{Repo: repo, Kind: "config", dir: p, readme: name},
				Status: StatusError,
				Detail: fmt.Sprintf("bad .kibble.yml, so examples did not run: %v", cfgErr),
			})
			continue
		}
		// Instructions outlive the README they started in. A docs tree is
		// where install and usage steps go once the front page fills up, and
		// it rots faster because nobody reads it on the way past, so every
		// document that walks a reader through commands gets its own session.
		// No documented install gave the session a binary, a release download
		// included, so the tool is built from the checkout and the examples run against that, labeled.
		// Skipping them cost every example in the repository for want of one
		// install route, and the documented install rows keep their own
		// statuses either way.
		if len(installs) == 0 {
			if in, ok := checkoutBuild(p, repo); ok {
				installs = []kplan.PlanInstall{in}
				bins = append(bins, in.Binary)
			}
		}
		sessionBins := sessionBinaries(repo, bins, installs)
		// Settings are documented once for a repository, often in the README,
		// and every document's session inherits them. Reading only the
		// document being replayed would report a key as undocumented because
		// the page citing it is a different page.
		repoSettings := kplan.DocumentedSettingNames(readDocSet(p, name, gate).All)
		docs := replayDocs(p, name, cfg, gate)
		// A documentation tree can be enormous. mise carries 421 markdown files,
		// and replaying every one of them spends the whole run before reaching a
		// verdict, so the repository that most needed checking got none. The
		// budget bounds that, and what it leaves out is reported rather than
		// dropped: a reader told nothing about a document would reasonably
		// assume it passed.
		skippedDocs := 0
		if len(docs) > maxReplayDocs {
			skippedDocs = len(docs) - maxReplayDocs
			docs = docs[:maxReplayDocs]
		}
		if skippedDocs > 0 {
			// Run is what sends a step to the runner, which is where the
			// explanation lives. Without it the row reached the report as
			// "not executed yet", which is the generic message for a step
			// nobody asked to run and says nothing about the coverage the
			// budget dropped.
			out = append(out, InstallStep{
				Repo: repo, Kind: "example", Run: true,
				Raw:         fmt.Sprintf("%d documents", skippedDocs),
				skippedDocs: skippedDocs,
			})
		}
		rec := installRecognizer(repo, owned)
		var merged *kplan.Plan
		for _, doc := range docs {
			text := md
			if doc != name {
				body, rerr := readDoc(p, doc)
				if rerr != nil {
					continue
				}
				text = body
			}
			_, plan, perr := exampleStepFor(repo, co, doc, text, sessionBins, installs, cfg, rec)
			if perr != nil || plan == nil || len(plan.Steps) == 0 {
				continue
			}
			if merged == nil {
				merged = &kplan.Plan{Repo: repo, Settings: repoSettings}
			}
			merged.Merge(doc, plan)
		}
		// One session for the repository rather than one per document. The
		// install is what a session spends its time on, and repeating it per
		// page is what put a large documentation tree out of reach.
		if merged != nil && len(merged.Steps) > 0 {
			plans = append(plans, merged)
			lines := 0
			for _, st := range merged.Steps {
				lines += len(st.Lines)
			}
			out = append(out, InstallStep{
				Repo: repo, Kind: "example", Run: true,
				Raw:  fmt.Sprintf("%d blocks, %d lines across %d documents", len(merged.Steps), lines, len(docs)),
				plan: merged, dir: p, readme: name,
			})
		}
	}
	noteGates(gates, out, problems)
	for i := range out {
		out[i].nameFrom = nameFrom[out[i].Repo]
	}
	for i := range problems {
		problems[i].Step.nameFrom = nameFrom[problems[i].Step.Repo]
	}
	return out, plans, problems
}

// noInstallRoute is the row for a repository whose documents hold no install
// of the tool itself. It names what was read and the routes seen there, so a
// reader can tell a repository kibble could not install from one it passed.
func noInstallRoute(repo, dir, readme string, docs int, routes []string) Result {
	noun := "install documents"
	if docs == 1 {
		noun = "install document"
	}
	seen := "none"
	if len(routes) > 0 {
		seen = strings.Join(routes, ", ")
	}
	return Result{
		Step:   InstallStep{Repo: repo, Kind: "install", dir: dir, readme: readme},
		Status: StatusSkipped,
		Reason: ReasonNoInstallRoute,
		Detail: fmt.Sprintf("no install route kibble runs in %s and %d %s (routes seen: %s)",
			readme, docs, noun, seen),
	}
}

// installRoutes names the install routes the extractor found, in first-seen
// order. A system package names its manager, since "os-package" tells a reader
// less than apt or dnf does.
func installRoutes(steps []InstallStep) []string {
	var out []string
	for _, s := range steps {
		route := s.Kind
		if mgr, _, ok := strings.Cut(s.Module, ":"); ok && s.Kind == "os-package" {
			route = mgr
		}
		if !slices.Contains(out, route) {
			out = append(out, route)
		}
	}
	return out
}

// sessionInstalls returns the documented binaries and the installs that put
// them on PATH. Every install kind counts, not only Go, so a Rust or Node
// project's examples run against the tool its own README installs. A clone
// recipe counts only when nothing else does, as fzf documents only package
// managers kibble does not run and its own clone-and-install script. A release
// download counts only when no clone does either, as ntfy documents its Linux
// install as a release archive and its checkout does not build without
// generated files, so its examples ran on nothing. A documented source build
// counts only when none of those do, as jq documents nothing else.
func sessionInstalls(dir string, steps []InstallStep) ([]string, []kplan.PlanInstall) {
	var bins []string
	var all []kplan.PlanInstall
	var clone, release, source *kplan.PlanInstall
	npmSeen := map[string]bool{}
	for _, s := range steps {
		// A step recorded but not run, such as a clone of a placeholder URL,
		// must not become the session's install either.
		if !s.Run {
			continue
		}
		var in kplan.PlanInstall
		switch {
		case s.Kind == "git-clone":
			if clone == nil && len(s.Block) > 0 && clonesItself(s) {
				clone = cloneInstall(s, dir)
			}
			continue
		case s.Kind == "release-binary":
			// An asset the machine runs natively wins over one it would emulate.
			if (release == nil || release.Emulated && !s.emulate) && len(s.Block) > 0 {
				release = releaseInstall(s)
			}
			continue
		case s.Kind == "source-build":
			if source == nil && len(s.Block) > 0 {
				source = sourceInstall(s)
			}
			continue
		case s.Kind == "go-install":
			in = kplan.PlanInstall{Cmd: "go install " + s.Module, Ecosystem: "go", Binary: s.Binary,
				Route: kplan.RouteGoInstall}
		case pkgKinds[s.Kind].Ecosystem != "":
			// A package whose manifest declares no binary puts no tool on PATH,
			// so its install is verified as a step and opens no session.
			if libraryInstall(s) {
				continue
			}
			// A local and a global install of one node package are two routes
			// to one tool. The package name decides, since the binary a
			// manifest declares need not be the one guessed for a global line.
			if s.Kind == "npm-install" {
				name := npmPackageName(s.Module)
				if npmSeen[name] {
					continue
				}
				npmSeen[name] = true
			}
			pk := pkgKinds[s.Kind]
			in = kplan.PlanInstall{
				Cmd: shellCommand(s.Raw), Ecosystem: pk.Ecosystem,
				Binary: s.Binary, Bootstrap: pk.Bootstrap, Route: pk.Route,
			}
		default:
			continue
		}
		all = append(all, in)
		if s.Binary != "" && !slices.Contains(bins, s.Binary) {
			bins = append(bins, s.Binary)
		}
	}
	if len(all) == 0 && clone != nil {
		return bins, []kplan.PlanInstall{*clone}
	}
	if len(all) == 0 && release != nil {
		return bins, []kplan.PlanInstall{*release}
	}
	if len(all) == 0 && source != nil {
		return bins, []kplan.PlanInstall{*source}
	}
	return bins, oncePerBinary(sameEcosystem(all, dir))
}

// releaseInstall turns a release-binary recipe into a session install. Only a
// recipe the extractor marked runnable reaches it, so an asset for another
// platform or a URL holding a variable the block never sets is never the
// session's install. It runs from /work, as the standalone step does, so the
// archive unpacks beside the repository rather than inside the copy the
// examples run in.
func releaseInstall(s InstallStep) *kplan.PlanInstall {
	in := &kplan.PlanInstall{
		Cmd: strings.Join(s.Block, "\n"), Dir: "/work", Release: s.Module, Emulated: s.emulate,
		Route: kplan.RouteRelease,
	}
	if kplan.IsSimpleWord(s.Repo) {
		in.Binary = s.Repo
	}
	return in
}

// sourceInstall turns a source-build recipe into a session install. It runs
// in the repository the session restores from the checkout's git history, as
// the standalone step does, so the build sees the committed tree and can reach
// its submodules.
func sourceInstall(s InstallStep) *kplan.PlanInstall {
	in := &kplan.PlanInstall{
		Cmd: strings.Join(s.Block, "\n"), Source: true, Route: kplan.RouteSource,
	}
	if kplan.IsSimpleWord(s.Repo) {
		in.Binary = s.Repo
	}
	return in
}

// clonesItself reports whether a clone recipe clones the repository being
// checked, judged by the last element of the clone URL. A README that clones a
// plugin manager or a dependency is not installing its own tool, and running
// that recipe would put nothing the examples call on PATH.
func clonesItself(s InstallStep) bool {
	name := strings.TrimSuffix(path.Base(strings.TrimRight(s.Module, "/")), ".git")
	if i := strings.LastIndex(name, ":"); i >= 0 {
		name = name[i+1:]
	}
	return name != "" && strings.EqualFold(name, s.Repo)
}

// cloneInstall turns a clone recipe into a session install. It runs from
// /work, as the standalone clone step does, because a recipe that clones
// without naming a destination would otherwise put a second copy of the
// repository inside the one the examples run in. Its toolchain is the one the
// standalone step picks its image by, so both run the recipe the same way.
func cloneInstall(s InstallStep, dir string) *kplan.PlanInstall {
	recipe := make([]string, 0, len(s.Block))
	for _, l := range s.Block {
		recipe = append(recipe, rewriteSSH(l))
	}
	in := &kplan.PlanInstall{Cmd: strings.Join(recipe, "\n"), Dir: "/work", Route: kplan.RouteClone}
	if tc, ok := detectToolchain(s.Block, dir); ok {
		in.Ecosystem = tc.Name
	}
	return in
}

// sessionBinaries pads the documented binaries with the repository's own name
// for the example session, because a package rarely names its binary, as
// fd-find provides fd. The padded name is a PATH candidate only; usage
// extraction keeps the unpadded list so a flag table attributes correctly.
func sessionBinaries(repo string, bins []string, installs []kplan.PlanInstall) []string {
	if len(installs) > 0 && kplan.IsSimpleWord(repo) && !slices.Contains(bins, repo) {
		return append(append([]string{}, bins...), repo)
	}
	return bins
}

// oncePerBinary drops installs that provide a tool an earlier install already
// provides. A project documenting uv, pip, and pipx installs of the same tool
// is listing three routes to one binary, and the session needs one.
func oncePerBinary(installs []kplan.PlanInstall) []kplan.PlanInstall {
	seen := map[string]bool{}
	var out []kplan.PlanInstall
	for _, in := range installs {
		if in.Binary != "" && seen[in.Binary] {
			continue
		}
		seen[in.Binary] = true
		out = append(out, in)
	}
	return out
}

// sameEcosystem narrows documented installs to one toolchain, since a README
// offering both a cargo and an npm install is offering alternatives and a
// session needs only one. The repository's own manifests choose, so the tool
// is installed the way the project is built; otherwise the first install wins.
// Several installs of the chosen toolchain are all kept, since a project that
// documents two binaries needs both.
func sameEcosystem(installs []kplan.PlanInstall, dir string) []kplan.PlanInstall {
	if len(installs) == 0 {
		return nil
	}
	want := installs[0].Ecosystem
	if eco, ok := ecosystemFromManifests(dir); ok {
		for _, in := range installs {
			if in.Ecosystem == eco {
				want = eco
				break
			}
		}
	}
	var out []kplan.PlanInstall
	for _, in := range installs {
		if in.Ecosystem == want {
			out = append(out, in)
		}
	}
	return out
}

// exampleStepFor builds a repo's example plan and, when it has steps, the
// install step that runs it. A bad .kibble.yml is returned as an error rather
// than dropped, so a config typo cannot pass as a green check.
func exampleStepFor(repo string, co *checkout.Listing, doc, md string, bins []string, installs []kplan.PlanInstall,
	cfg *config.ExamplesConfig, rec *kplan.Recognizer) (*InstallStep, *kplan.Plan, error) {
	if cfg != nil && cfg.Disable {
		return nil, nil, nil
	}
	plan := kplan.BuildCheckoutPlan(repo, co, md, bins, installs, cfg, rec)
	if len(plan.Steps) == 0 {
		return nil, plan, nil
	}
	lines := 0
	for _, s := range plan.Steps {
		lines += len(s.Lines)
	}
	step := &InstallStep{
		Repo: repo, Kind: "example", Run: true,
		Raw:  fmt.Sprintf("%d blocks, %d lines", len(plan.Steps), lines),
		plan: plan, dir: co.Dir, doc: doc,
	}
	return step, plan, nil
}

// maxReplayDocs bounds how many documents one repository contributes to a run.
// The first documents replayDocs returns are the ones a reader meets first: the
// README, then the named guides, then the tree. Past that the marginal document
// is rarely another install path, and mise showed what the unbounded version
// costs, spending a fifteen minute budget across 421 files and settling nothing.
const maxReplayDocs = 40

// readmeNames are the README file names kibble looks for, in order.
var readmeNames = []string{"README.md", "readme.md", "README.MD"}

// readmeFallbackDirs are searched when a repository keeps no README at its
// root. A project that builds a documentation site often puts its front
// document in the tree the site is generated from, as pipx does with
// docs/README.md, and giving up at the root reported nothing at all for a
// repository whose instructions kibble was otherwise able to read.
var readmeFallbackDirs = []string{"docs", "doc"}

// loadConfig reads a repository's .kibble.yml. A link to a file kept out of the
// session is not followed, since a malformed file is quoted in the report.
func loadConfig(dir string) (*config.ExamplesConfig, error) {
	target, err := checkout.Resolve(dir, config.FileName)
	if err == nil && target != config.FileName {
		if why := checkout.List(dir, checkout.Options{Skip: tarSkipDirs}).Why(target); why != "" {
			return nil, fmt.Errorf("it is a link to %s, which %s", fileNames([]string{target}), why)
		}
	}
	return config.LoadExamplesConfig(dir)
}

// readREADME returns a repo directory's README contents and the file name it
// came from, so an annotation can point at the file the repository has. The
// directory is listed rather than opened by name, because a case-insensitive
// filesystem answers to README.md for a file named readme.md and would have
// kibble annotate a path that does not exist on a case-sensitive host. A README
// gate closes is passed by.
func readREADME(dir string, gate *docGate) (string, string, error) {
	if name, ok := findReadmeName(dir, "", ".md", gate); ok {
		b, err := checkout.ReadFile(dir, name)
		if err != nil {
			return "", "", err
		}
		return string(b), name, nil
	}
	// The same listing rule applies inside the fallback directories, so a
	// case-insensitive filesystem cannot make kibble name a path that a
	// case-sensitive host does not have.
	for _, sub := range readmeFallbackDirs {
		name, ok := findReadmeName(dir, sub, ".md", gate)
		if !ok {
			continue
		}
		rel := filepath.Join(sub, name)
		b, err := checkout.ReadFile(dir, rel)
		if err != nil {
			return "", "", err
		}
		return string(b), filepath.ToSlash(rel), nil
	}
	// Many older Python projects keep a reStructuredText README and no
	// Markdown one, so it is read, converted, when no Markdown README is found.
	for _, sub := range append([]string{""}, readmeFallbackDirs...) {
		name, ok := findReadmeName(dir, sub, ".rst", gate)
		if !ok {
			continue
		}
		rel := filepath.ToSlash(filepath.Join(sub, name))
		text, err := readDoc(dir, rel)
		if err != nil {
			return "", "", err
		}
		return text, rel, nil
	}
	return "", "", fmt.Errorf("no README found")
}

// findReadmeName lists the directory sub of dir and returns the real name of
// the first file named readme with extension ext, without regard to case, that
// gate does not close.
func findReadmeName(dir, sub, ext string, gate *docGate) (string, bool) {
	want := "readme" + ext
	entries, err := checkout.ReadDir(dir, sub)
	if err != nil {
		return "", false
	}
	for _, e := range entries {
		if !e.IsDir() && strings.EqualFold(e.Name(), want) && !gate.closed(filepath.Join(sub, e.Name())) {
			return e.Name(), true
		}
	}
	return "", false
}

// runAll executes steps with bounded concurrency and returns their results.
// A canceled run stops handing out work, so an interrupt does not queue more
// containers behind the ones already being torn down.
func runAll(ctx context.Context, r Runner, steps []InstallStep, workers int) []Result {
	if workers < 1 {
		workers = 1
	}
	results := make([]Result, len(steps))
	sem := make(chan struct{}, workers)
	var wg sync.WaitGroup
	for i, step := range steps {
		if !step.Run {
			results[i] = unrunResult(step)
			continue
		}
		select {
		case sem <- struct{}{}:
		case <-ctx.Done():
			results[i] = Result{
				Step: step, Status: StatusError,
				Detail: "run was interrupted before this step started",
			}
			continue
		}
		wg.Add(1)
		go func(i int, s InstallStep) {
			defer wg.Done()
			defer func() { <-sem }()
			results[i] = r.Run(ctx, s)
		}(i, step)
	}
	wg.Wait()
	return results
}

// fillPlatforms gives every result no container ran for the daemon's own
// platform, so each verdict names where it was reached. A skip decided before
// any run was decided on this host, not in an image.
func fillPlatforms(results []Result, host sandbox.Platform) {
	for i := range results {
		if results[i].platform == (sandbox.Platform{}) {
			results[i].platform = host
		}
	}
}

// unrunResult is the result for a step kibble records but does not run. A
// piped shell installer and a system package are documented install methods
// kibble sees and deliberately declines to execute, so they are skipped with a
// reason a reader can act on rather than passing as if nothing were found. An
// install line holding a placeholder is skipped with the placeholder reason.
func unrunResult(step InstallStep) Result {
	var res Result
	switch {
	case step.Kind == "script-install":
		res = Result{
			Step: step, Status: StatusSkipped, Reason: ReasonUnsupportedMethod,
			Detail: "kibble does not run piped shell installers; verify this one by hand",
		}
	case step.Kind == "os-package":
		res = Result{
			Step: step, Status: StatusSkipped, Reason: ReasonUnsupportedMethod,
			Detail: "kibble does not run system package installs; verify this one by hand",
		}
	case step.skipNote != "":
		// The extractor said why it declined, such as a release asset built
		// for another platform, and that is more use than a generic reason.
		res = Result{Step: step, Status: StatusSkipped, Reason: step.skipReason, Detail: step.skipNote}
	case step.Kind == "git-clone" || step.Kind == "go-install" || step.Kind == "brew" ||
		step.Kind == "source-build" || step.Kind == "release-binary" || pkgKinds[step.Kind].Ecosystem != "":
		// These kinds run unless the line holds a placeholder, which is the
		// only reason one is recorded unrun.
		res = Result{
			Step: step, Status: StatusSkipped, Reason: ReasonPlaceholder,
			Detail: "docs use a placeholder the reader must fill in",
		}
	default:
		res = Result{Step: step, Status: StatusSkipped, Reason: ReasonNotExecuted, Detail: "not executed yet"}
	}
	// A step found outside the README says which document it came from, so a
	// reader knows where to look.
	if step.doc != "" && step.doc != step.readme {
		res.Detail = step.doc + ": " + res.Detail
	}
	return res
}

// hasRunnable reports whether any step will actually be executed. An example
// step whose plan exampleSkip rejects is skipped without a container, so a run
// of only such steps needs no Docker.
func hasRunnable(steps []InstallStep) bool {
	return slices.ContainsFunc(steps, func(s InstallStep) bool {
		return s.Run && (s.Kind != "example" || exampleSkip(s.plan) == "")
	})
}

// checkFreeSpace returns an error when Docker has less free space than a run
// needs. Out of space, installs fail with errors that read like the
// document's fault. The space is measured in the image the first runnable
// step uses, which that step pulls anyway, and is not measured when no image
// can serve that step. A measurement that cannot be taken
// is printed as a warning and the run goes on, since each step then reports
// Docker's own error on its row.
func checkFreeSpace(ctx context.Context, r *DockerRunner, steps []InstallStep) error {
	i := slices.IndexFunc(steps, func(s InstallStep) bool { return s.Run })
	if i < 0 {
		return nil
	}
	pick := r.imageFor(ctx, steps[i])
	if pick.Blocked != "" {
		return nil
	}
	free, err := sandbox.FreeBytes(ctx, pick.Name)
	if err != nil {
		fmt.Fprintf(os.Stderr, "kibble could not measure free space in Docker: %v\n", err)
		return nil
	}
	if free < sandbox.MinFreeBytes {
		return fmt.Errorf("kibble needs at least %s free in Docker, %s free",
			gib(sandbox.MinFreeBytes), gib(free))
	}
	return nil
}

// gib formats a byte count in GiB with one decimal place.
func gib(n int64) string {
	return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
}

// exitCode is the process exit status for a finished run: 1 when anyFail says
// the run failed, 3 when nothing was tested, else 0. Nothing was tested when no
// row and no example line reached a verdict on a documented claim. A brew
// formula lookup, a recipe that ran with no binary to smoke-test, a timeout,
// and a skip each leave every claim unsettled, and a run made only of those
// used to read as a pass. A check that tested nothing
// must not read as a pass, and it is not a failure of the documents either.
func exitCode(results []Result, strict bool) int {
	if anyFail(results, strict) {
		return 1
	}
	if len(results) == 0 || anyTested(results) {
		return 0
	}
	return 3
}

// anyTested reports whether any result, or any example line inside one,
// settled a documented claim.
func anyTested(results []Result) bool {
	for _, r := range results {
		if tested(r.Status) {
			return true
		}
		if r.example == nil {
			continue
		}
		for _, s := range r.example.Steps {
			for _, l := range s.Lines {
				if tested(l.Status) && !l.Setup {
					return true
				}
			}
		}
	}
	return false
}

// tested reports whether a status is a verdict on a documented claim: it
// worked, it failed, the document left a gap, or the document drifted from the
// binary. Every other status says the claim went unsettled.
func tested(s Status) bool {
	switch s {
	case StatusVerified, StatusFail, StatusGap, StatusDrift:
		return true
	}
	return false
}

// anyFail reports whether the run should exit non-zero. A build failure always
// counts, and so does an error, since kibble could not do its job and CI should
// notice. In strict mode every status outside the works and not-attempted
// buckets counts too: an unverified step, doc drift, or an inconclusive run all
// fail when the caller demands proof. By default none of those fail: a checker
// that breaks everyone's build gets uninstalled.
func anyFail(results []Result, strict bool) bool {
	for _, r := range results {
		if r.Status == StatusFail || r.Status == StatusError {
			return true
		}
		if strict && r.Status.FailsUnderStrict() {
			return true
		}
	}
	return false
}

// toolName is the name a report calls the tool a checkout holds, and where
// that name came from. A checkout whose origin is a GitHub repository is named
// for that repository wherever it sits: a workflow that checks pipx out into
// its own workspace root puts it in a directory named for the workflow's
// repository, and the run called pipx by that name. A fork's clone is named
// for the fork, which is the reader's own repository. Anything else keeps its
// directory's name. origin is the checkout's GitHub repository as owner/name,
// or empty.
func toolName(path, origin string) (name, from string) {
	if origin != "" {
		return origin[strings.LastIndex(origin, "/")+1:], "origin github.com/" + origin
	}
	return repoName(path), "directory"
}

// repoName is the name a report calls a repository. A relative path such as
// "." or ".." names nothing a reader recognizes, so it resolves to the
// directory's real name before falling back to the path as given.
func repoName(path string) string {
	clean := filepath.Base(filepath.Clean(path))
	if clean != "." && clean != ".." && clean != string(filepath.Separator) {
		return clean
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return clean
	}
	return filepath.Base(abs)
}

// installRecognizer tells the planner which documented lines are installs, so
// it can leave them to the installer instead of replaying them as examples.
// The patterns live here, beside the extractor that already owns them, rather
// than inside the planner: deciding what to run should not require knowing
// what every ecosystem's install looks like. A go install of another module
// is left to the planner, since it installs something an example then uses.
func installRecognizer(repo string, owned repoNames) *kplan.Recognizer {
	return &kplan.Recognizer{
		Clones: func(flat string) bool { return reGitClone.MatchString(flat) },
		ClonesSelf: func(flat string) bool {
			return reGitClone.MatchString(flat) && clonesItself(InstallStep{Repo: repo, Module: cloneTarget(flat)})
		},
		Installs: func(flat string) bool {
			if reBrew.MatchString(flat) {
				return true
			}
			s, _, ok := classifyLine(repo, flat)
			return ok && s.Kind == "go-install" && owned.owns(s)
		},
		Provides: func(flat string) string {
			s, _, ok := classifyLine(repo, flat)
			if !ok || !s.Run || owned.owns(s) || (s.Kind != "go-install" && pkgKinds[s.Kind].Ecosystem == "") {
				return ""
			}
			return s.Binary
		},
	}
}
