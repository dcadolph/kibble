package main

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dcadolph/kibble/internal/checkout"
	"github.com/dcadolph/kibble/internal/docblock"
	"github.com/dcadolph/kibble/internal/evidence"
	kplan "github.com/dcadolph/kibble/internal/plan"
	"github.com/dcadolph/kibble/internal/shell"
	"github.com/dcadolph/kibble/internal/util"
)

// Reading the session's output back into per-line outcomes. The marker
// protocol is fragile by nature, since documented commands print whatever
// they like, so the parsing is deliberately tolerant about where a marker sits
// and strict about what counts as one.

// lineOutcome is one parsed KIBBLE-LINE marker with the output that
// preceded it.
type lineOutcome struct {
	// code is the exit code, or -1 for a planned skip marker.
	code int
	// output is the text the line printed before its marker.
	output string
	// background marks a line still running when its step was judged, so it
	// never produced an exit code and ready carries what is known instead.
	background bool
	// ready reports whether the step reached its documented readiness signal.
	ready bool
	// logged marks a line whose step redirected its output to a file, which a
	// background step does for the whole block. Kibble records such a line's
	// exit code and never sees its words, so an empty output here means the
	// output went somewhere else and not that the command was quiet.
	logged bool
	// cwd is the directory the line ran in, empty when the marker carried none.
	cwd string
	// inherited marks a line that ran in a directory an earlier section of its
	// document entered, which its own section never did.
	inherited bool
	// ownProject marks a line that invoked a project manager, whose commands
	// read the project in the directory they run in.
	ownProject bool
	// resolver marks a line that invoked a package resolver, a project manager or
	// an installer such as pipx, whose nonzero exit is never a query that ran and
	// found nothing.
	resolver bool
	// roots holds the names at the top of the checkout, from the plan.
	roots map[string]bool
	// missing marks a line whose needed file did not exist just before it ran.
	missing bool
	// withheld says which of the checkout's files kibble did not send, nil for
	// a line that did not start in the checkout.
	withheld *checkout.Listing
	// notFound marks a line that invoked a documented binary and exited with a
	// code the documents say means nothing was found.
	notFound bool
	// member marks a line that ran in a directory an earlier line's own words
	// declared a member of the checkout's workspace.
	member bool
	// truncated marks a line that printed more than the session keeps, so the
	// end of output is not the end of what the line said.
	truncated bool
	// given holds the programs the documented install put on the PATH. One
	// install step can bring several, and the plan names only the tool's own.
	given map[string]bool
	// creators maps each path an earlier line of the same document was to
	// create, and did not pass, to that line's command.
	creators map[string]string
	// toolGone marks a line after which the documented binary it ran failed
	// its `--version` probe, though the probe passed when the session began.
	toolGone bool
	// fullHistory marks a line that exited 128 in a clone the document made
	// that holds its whole history, where every earlier line of the
	// document passed, so a ref missing there is missing from the repository.
	fullHistory bool
	// origin is the checkout's own GitHub repository, set only when a clone
	// found none at its URL.
	origin string
	// tools holds the documented binaries the session installs.
	tools []string
}

// sessionRepoDir is the checkout, where a document's shell starts unless the
// document creates a project.
const sessionRepoDir = "/work/repo"

// freshProjectDir is the empty directory a document that creates a project
// starts in.
const freshProjectDir = "/work/fresh"

// freshLabel names a session run in freshProjectDir wherever a result is
// reported, so a reader knows the checkout was not where it ran.
const freshLabel = "fresh project"

// startDir returns the directory a step's document started in.
func startDir(s kplan.PlanStep) string {
	if s.Fresh {
		return freshProjectDir
	}
	return sessionRepoDir
}

var (
	// reWorkspaceMember matches the line uv prints when a new project joins a
	// workspace, capturing the project name and the workspace root.
	reWorkspaceMember = regexp.MustCompile("Adding `([^`]+)` as member of workspace `([^`]+)`")
	// reInitializedAt matches the line uv prints for a new project, capturing
	// the project name and the directory it was created in.
	reInitializedAt = regexp.MustCompile("Initialized project `([^`]+)` at `([^`]+)`")
	// reProbeMarker parses a KIBBLE-PROBE marker into step ID, line index, and
	// the exit code of the `--version` probe that followed the line.
	reProbeMarker = regexp.MustCompile(`KIBBLE-PROBE (\S+):(\d+) CODE=(-?\d+)$`)
	// reHistoryMarker parses a KIBBLE-HISTORY marker, printed after a line that
	// exited 128 in a clone with its whole history, into step ID and line index.
	reHistoryMarker = regexp.MustCompile(`KIBBLE-HISTORY (\S+):(\d+) FULL$`)
)

// markerTail splits a line on a session marker, returning the output that
// preceded the marker, the text that followed it, and whether the marker is
// present. Markers are found anywhere in a line rather than only at its
// start, so a documented command whose output ends without a newline cannot
// hide the marker the session printed next.
func markerTail(line, marker string) (before, after string, ok bool) {
	i := strings.Index(line, marker)
	if i < 0 {
		return "", "", false
	}
	return line[:i], line[i+len(marker):], true
}

// sessionEnd records how the session's container stopped, which the output
// alone cannot say. A session that ends early with budget left was ended by
// the container rather than by a document, since the outer script only stops
// at its done marker.
type sessionEnd struct {
	// expired reports whether the session's budget ran out.
	expired bool
	// err is the container client's exit error, nil when it exited cleanly.
	err error
}

// keptEnd is how many lines of a long output are read at each end.
const keptEnd = 100

// bothEnds joins the lines one command printed. A long output keeps its first
// and its last lines, since a refusal stands at one end or the other, and a
// build log between them holds words of other programs. It reports whether it
// left any out. A blank line stands where they were, so that no rule reads the
// two ends as one passage.
func bothEnds(lines []string) (string, bool) {
	if len(lines) <= 2*keptEnd {
		return strings.Join(lines, "\n"), false
	}
	return strings.Join(lines[:keptEnd], "\n") + "\n\n" +
		strings.Join(lines[len(lines)-keptEnd:], "\n"), true
}

// classifyExample parses session output into a Result: per-line outcomes
// feed step results, and the worst outcome names the repo's example status.
func classifyExample(step InstallStep, plan *kplan.Plan, out string, wrapped map[string]bool,
	dur, lineBudget time.Duration, end sessionEnd) Result {
	res := Result{Step: step, Duration: dur}
	outcomes := map[string]lineOutcome{}
	have := map[string]bool{}
	given := map[string]bool{}
	// absent holds the lines whose needed file did not exist when they started.
	absent := map[string]bool{}
	var chunk []string
	aborted, done, noBin := false, false, false
	pkgCode, buildCode, uvCode := 0, 0, 0
	var buildTail []string
	keep := func(s string) {
		switch {
		case strings.TrimSpace(s) == "":
		default:
			chunk = append(chunk, s)
		}
	}
	for _, line := range strings.Split(out, "\n") {
		switch pre, rest, ok := markerTail(line, "KIBBLE-HAVE "); {
		case strings.Contains(line, "KIBBLE-NOBIN"):
			noBin = true
		case ok:
			keep(pre)
			have[strings.TrimSpace(rest)] = true
		case strings.Contains(line, "KIBBLE-GIVES "):
			_, rest, _ := markerTail(line, "KIBBLE-GIVES ")
			for _, name := range strings.Fields(rest) {
				given[name] = true
			}
		case strings.Contains(line, "KIBBLE-NEED "):
			pre, rest, _ := markerTail(line, "KIBBLE-NEED ")
			keep(pre)
			if f := strings.Fields(rest); len(f) == 2 && f[1] == "0" {
				absent[f[0]] = true
			}
		case strings.Contains(line, "KIBBLE-PKGS CODE="):
			_, code, _ := markerTail(line, "KIBBLE-PKGS CODE=")
			pkgCode, _ = strconv.Atoi(strings.TrimSpace(code))
			chunk = nil
		case strings.Contains(line, "KIBBLE-UV CODE="):
			_, code, _ := markerTail(line, "KIBBLE-UV CODE=")
			uvCode, _ = strconv.Atoi(strings.TrimSpace(code))
			chunk = nil
		case strings.Contains(line, "KIBBLE-BUILD CODE="):
			_, code, _ := markerTail(line, "KIBBLE-BUILD CODE=")
			buildCode, _ = strconv.Atoi(strings.TrimSpace(code))
			chunk = nil
		case strings.Contains(line, "KIBBLE-ABORT"):
			aborted = true
			buildTail = chunk
		case strings.Contains(line, "KIBBLE-STEP "):
			chunk = nil
		case strings.Contains(line, "KIBBLE-DONE"):
			done = true
		case reProbeMarker.MatchString(line):
			m := reProbeMarker.FindStringSubmatch(line)
			keep(line[:len(line)-len(m[0])])
			if o, ok := outcomes[m[1]+":"+m[2]]; ok {
				o.toolGone = m[3] != "0"
				outcomes[m[1]+":"+m[2]] = o
			}
			chunk = nil
		case reHistoryMarker.MatchString(line):
			m := reHistoryMarker.FindStringSubmatch(line)
			if o, ok := outcomes[m[1]+":"+m[2]]; ok {
				o.fullHistory = true
				outcomes[m[1]+":"+m[2]] = o
			}
			chunk = nil
		case reLineMarker.MatchString(line):
			m := reLineMarker.FindStringSubmatch(line)
			keep(line[:len(line)-len(m[0])])
			o := lineOutcome{code: -1, missing: absent[m[1]+":"+m[2]], given: given}
			o.output, o.truncated = bothEnds(chunk)
			switch {
			case m[3] != "":
				o.code, _ = strconv.Atoi(m[3])
				o.cwd = m[4]
			case m[5] != "":
				ready, _ := strconv.Atoi(m[5])
				o.background = true
				o.ready = ready == 0
			}
			outcomes[m[1]+":"+m[2]] = o
			chunk = nil
		default:
			keep(line)
		}
	}
	built := fromCheckout(plan)
	asset := releaseAsset(plan)
	source := sourceBuilt(plan)
	switch {
	case aborted && source:
		// The standalone source-build row carries the verdict on the recipe,
		// so a failure here leaves the examples without one.
		res.Status = StatusBlocked
		res.Reason = ReasonMissingDependency
		res.Detail = "the documented source build failed in the session, so the examples did not run"
		switch {
		case buildCode == 124:
			res.Detail += ": the build timed out"
		case len(buildTail) > 0:
			res.Detail += ": " + util.Truncate(buildFailLine(buildTail), 160)
		}
		return res
	case aborted && built:
		// The build is kibble's stand-in for an install the docs never let it
		// run, so its failure says nothing about the document.
		res.Status = StatusBlocked
		res.Reason = ReasonMissingDependency
		res.Detail = "building the tool from the checkout failed, so the examples did not run; " + checkoutNote
		switch {
		case buildCode == 124:
			res.Detail += ": the build timed out"
		case len(buildTail) > 0:
			res.Detail += ": " + util.Truncate(buildFailLine(buildTail), 160)
		}
		return res
	case aborted && asset != "":
		res.Status = StatusSkipped
		res.Detail = "documented release download failed in the session; examples not run; " +
			releaseNote(asset)
		return res
	case aborted:
		res.Status = StatusSkipped
		res.Detail = "documented install failed in the session; examples not run"
		return res
	case noBin && source:
		res.Status = StatusSkipped
		res.Detail = "the tool the documented source build installed is not on PATH under the expected name; " +
			"examples not run"
		return res
	case noBin && built:
		res.Status = StatusSkipped
		res.Detail = "the tool built from the checkout is not on PATH under the expected name; examples not run"
		return res
	case noBin:
		res.Status = StatusSkipped
		res.Detail = "installed tool is not on PATH under any documented name; examples not run"
		return res
	}
	run, worst, detail := buildOutcomes(plan, outcomes, wrapped, done, end.expired, have, lineBudget)
	if emulated(plan) && emulatedTimeouts(run) {
		worst, detail = summarize(run)
	}
	res.example = run
	res.Status = worst
	res.Detail = detail
	if pkgCode != 0 && res.Status == StatusVerified {
		res.Detail += "; package install failed"
	}
	if plan.Uv {
		res.Uv = uvVersion
	}
	if n := includeDocuments(plan); n > 0 && res.Status != StatusError {
		noun := "documents give"
		if n == 1 {
			noun = "document gives"
		}
		res.Detail = strings.TrimPrefix(fmt.Sprintf("%s; %d %s code through includes kibble does not render",
			res.Detail, n, noun), "; ")
	}
	if uvCode != 0 {
		// The lines still carry what ran, for the triage listing. A document
		// that calls uv was run without it, so what its lines did says
		// nothing about the document.
		res.Status = StatusError
		res.Detail = fmt.Sprintf("kibble could not install uv %s, which the documents call, "+
			"so the examples have no verdict", uvVersion)
		return res
	}
	if !done && !end.expired && unsettled(plan, outcomes) {
		// The lines still carry what ran, for the triage listing, but the
		// session as a whole has no verdict: a container that dies with budget
		// left says nothing about the document it was running.
		res.Status = StatusError
		res.Detail = "the container ended before the session finished, so the examples have no verdict"
		if end.err != nil {
			first, _, _ := strings.Cut(end.err.Error(), "\n")
			res.Detail += ": " + util.Truncate(first, 120)
		}
	}
	if built && res.Status != StatusError {
		res.Detail = strings.TrimSuffix(checkoutNote+"; "+res.Detail, "; ")
	}
	if asset != "" && res.Status != StatusError {
		res.Detail = strings.TrimSuffix(releaseNote(asset)+"; "+res.Detail, "; ")
	}
	if emulated(plan) && res.Status != StatusError {
		res.Detail = strings.TrimSuffix(emulatedNote+"; "+res.Detail, "; ")
	}
	if source && res.Status != StatusError {
		res.Detail = strings.TrimSuffix(sourceNote+"; "+res.Detail, "; ")
	}
	return res
}

// unsettled reports whether any runnable plan line printed no marker.
func unsettled(plan *kplan.Plan, outcomes map[string]lineOutcome) bool {
	for _, s := range plan.Steps {
		for i, l := range s.Lines {
			if _, seen := outcomes[fmt.Sprintf("%s:%d", s.ID, i)]; l.Skip == "" && !seen {
				return true
			}
		}
	}
	return false
}

// buildOutcomes walks the plan against the recorded markers, resolves
// failures that only depend on skipped lines, and returns the per-step
// outcomes with the aggregate status and its summary detail.
func buildOutcomes(plan *kplan.Plan, outcomes map[string]lineOutcome, wrapped map[string]bool,
	done, expired bool, have map[string]bool, lineBudget time.Duration) (*exampleRun, Status, string) {
	run := &exampleRun{}
	documented := documentedSettings(plan)
	ended := false
	bins := map[string]bool{}
	for _, b := range plan.Binaries {
		bins[b] = true
	}
	// entered holds the sections, by document, heading, and details element,
	// that ran a cd. A document keeps one shell, so a directory one section
	// enters is where every later section of that document runs. Collapsed
	// details under one heading are sections of their own: glance's README
	// offers a template setup that enters a directory and a manual setup
	// beside it, and the manual one then ran inside the template's.
	entered := map[string]bool{}
	// pending holds, per document, the paths earlier lines were to create and
	// did not, each with the first such line's command.
	pending := map[string]map[string]string{}
	// members holds the directories earlier lines declared members of the
	// checkout's workspace.
	members := map[string]bool{}
	roots := map[string]bool{}
	for _, r := range plan.Roots {
		roots[r] = true
	}
	for _, s := range plan.Steps {
		es := exampleStep{ID: s.ID, Doc: s.Doc, Heading: s.Heading, Fresh: s.Fresh,
			Includes: s.Includes, CloudShell: s.CloudShell}
		section := fmt.Sprintf("%s\x00%s\x00%d", s.Doc, s.Heading, s.Details)
		for i, l := range s.Lines {
			key := fmt.Sprintf("%s:%d", s.ID, i)
			lr := lineResult{Cmd: docblock.Flatten(l.Cmd), Code: -1, Line: l.Line, Synthetic: l.Synthetic,
				Setup: l.File != "" || l.Supplied || shell.SetupOnly(l.Cmd), Note: l.Note}
			o, seen := outcomes[key]
			o.roots = roots
			o.creators = pending[s.Doc]
			o.tools = plan.Binaries
			o.inherited = o.cwd != "" && o.cwd != startDir(s) && !entered[section]
			if !s.Fresh {
				o.withheld = plan.Checkout
			}
			_, refused := rejection(lr.Cmd, l, o)
			switch {
			case l.Skip != "" && l.Withheld:
				lr = withheldResult(lr, l.Skip, "")
			case l.Skip != "":
				lr.Status = StatusSkipped
				if l.Gap {
					lr.Status = StatusGap
					lr.missingFile = l.SkipReason == ReasonMissingFixture
				}
				lr.Reason = l.SkipReason
				lr.Detail = l.Skip
			case !seen && (ended || done):
				// The session stopped before reaching this line. Kibble chose
				// nothing here, so the line is unestablished rather than
				// skipped: a run that spent its budget early must not report
				// the lines it never reached as deliberate.
				lr.Status = StatusBlocked
				lr.Reason = ReasonDependsOnSkipped
				lr.Detail = "not run: the session ended before reaching it"
				if !ended {
					// The session finished, so the shell that stopped short
					// was this document's own, ended by this line or one
					// before it, and later documents still ran.
					lr.Detail = "not established: the document's shell exited at or before this line"
				}
			case !seen && expired:
				lr.Status = StatusTimeout
				lr.Detail = "session ended while this line ran"
				ended = true
			case l.Need != "" && o.missing && o.code != 0 && !o.background && !refused &&
				!crashedBesideWithheld(l.Need, o):
				// The file was absent when the line started and the line did not
				// pass. Whether that is the document's gap depends on whether
				// everything before it in the document ran: a line kibble did
				// not run may be what creates the file. A line that passed
				// without the file never needed it, and one whose words the tool
				// refused failed before the file mattered, so both are classified
				// as usual.
				blocker, unplanned := earlierNotPassed(run, es, s.Doc, l.Unplanned)
				lr = settleNeed(lr, l, o, blocker, unplanned)
			case !seen:
				// The session stopped with budget left, so the container ended
				// rather than this line hanging. What the line would have done
				// is not known.
				lr.Status = StatusBlocked
				lr.Reason = ReasonNotExecuted
				lr.Detail = "not established: the container ended before this line settled"
				ended = true
			default:
				// A background step sends the whole block's output to a log, so
				// silence from one of its lines is kibble's blind spot rather
				// than the command's.
				o.logged = s.Background
				if bin, _ := kplan.InvokedBinary(docblock.Flatten(l.Cmd), bins); bin != "" {
					o.ownProject = kplan.CommandEcosystem[bin] != ""
					o.resolver = o.ownProject || resolverTools[bin]
					o.notFound = slices.Contains(plan.NotFoundCodes, o.code)
				}
				o.member = members[o.cwd]
				if o.fullHistory {
					// An earlier line that did not pass may be what makes the ref.
					blocker, _ := earlierNotPassed(run, es, s.Doc, "")
					o.fullHistory = blocker == "" && !o.inherited
				}
				if plan.Dir != "" && (hasSignature(lr.Cmd, o, evidence.MissingRepository) ||
					refusedCloneLine(lr.Cmd, o) != "") {
					o.origin = originRepo(plan.Dir)
				}
				recordMembers(members, o)
				lr = classifyLineResult(lr, l, o, wrapped[key], documented, lineBudget)
				if s.CloudShell && lr.Status == StatusFail && lr.sig == evidence.MissingTool {
					lr.Status, lr.Reason, lr.sig = StatusBlocked, ReasonMissingDependency, ""
					lr.Detail = "the page is a tutorial for Google Cloud Shell, which has programs the container lacks: " +
						lr.sigLine
				}
			}
			if changesDir(l.Cmd) {
				entered[section] = true
			}
			trackCreators(pending, s.Doc, l, lr)
			es.Lines = append(es.Lines, lr)
		}
		run.Steps = append(run.Steps, es)
	}
	resolveMissingBinaries(run, plan, have)
	resolveDependentFailures(run, plan)
	status, detail := summarize(run)
	return run, status, detail
}

// recordMembers adds to members each directory the line's output declared a
// member of the checkout's workspace, or of a workspace rooted in a directory
// already recorded as a member. The directory is the path uv reports
// initializing, or the project name under the line's directory when it
// reports none.
func recordMembers(members map[string]bool, o lineOutcome) {
	initialized := map[string]string{}
	for _, m := range reInitializedAt.FindAllStringSubmatch(o.output, -1) {
		initialized[m[1]] = m[2]
	}
	for _, m := range reWorkspaceMember.FindAllStringSubmatch(o.output, -1) {
		if m[2] != sessionRepoDir && !members[m[2]] {
			continue
		}
		dir, ok := initialized[m[1]]
		if !ok {
			dir = path.Join(o.cwd, m[1])
		}
		members[dir] = true
	}
}

// trackCreators records the paths a line was to create under its document. A
// line that passed made them, so they are dropped. A line that did not pass
// may not have, and the first such line stays the one named.
func trackCreators(pending map[string]map[string]string, doc string, l kplan.PlanLine, lr lineResult) {
	names := l.Creates
	if l.File != "" {
		names = append(append([]string(nil), names...), l.File)
	}
	if len(names) == 0 {
		return
	}
	if pending[doc] == nil {
		pending[doc] = map[string]string{}
	}
	for _, name := range names {
		name = normName(name)
		switch {
		case lr.Status == StatusVerified:
			delete(pending[doc], name)
		case pending[doc][name] == "":
			pending[doc][name] = lr.Cmd
		}
	}
}

// settleNeed settles a line that started without a file it reads and did not
// pass. With every earlier line of the document passed, the document never
// creates the file and the line is its gap. Otherwise blocker names the first
// earlier line that did not pass, which may be the one meant to create it, or
// when unplanned is set the code block kibble did not run.
func settleNeed(lr lineResult, l kplan.PlanLine, o lineOutcome, blocker string, unplanned bool) lineResult {
	lr.Code = o.code
	lr.output, lr.cwd = o.output, o.cwd
	if why := withheldFile(l.Need, o); why != "" {
		return withheldResult(lr, why, "")
	}
	if blocker == "" && readerSupplied(l.Need, o.cwd, o.roots) {
		return readerSuppliedResult(lr, l.Need, "")
	}
	if blocker == "" {
		lr.Status = StatusGap
		lr.missingFile = true
		lr.Reason = ReasonMissingFixture
		lr.Detail = fmt.Sprintf("references %s, which no documented step creates", l.Need)
		return lr
	}
	lr.Status = StatusBlocked
	lr.Reason = ReasonDependsOnSkipped
	if unplanned {
		lr.Detail = fmt.Sprintf("references %s, which an earlier code block kibble did not run may create: %s",
			l.Need, blocker)
		return lr
	}
	lr.Detail = fmt.Sprintf("references %s, which an earlier line that did not pass may create: %s",
		l.Need, blocker)
	return lr
}

// earlierNotPassed returns the first earlier line of the document that did not
// pass, or empty when every one did. unplanned is the location of a block the
// plan left out of the document, which never ran and so comes first; the second
// result reports that the blocker is such a block.
func earlierNotPassed(run *exampleRun, current exampleStep, doc, unplanned string) (string, bool) {
	if unplanned != "" {
		return unplanned, true
	}
	steps := append(append([]exampleStep(nil), run.Steps...), current)
	for _, s := range steps {
		if s.Doc != doc {
			continue
		}
		for _, l := range s.Lines {
			if l.Status != StatusVerified {
				return l.Cmd, false
			}
		}
	}
	return "", false
}

// changesDir reports whether a line moves the shell to another directory.
func changesDir(cmd string) bool {
	line, ok := shell.Parse(docblock.Flatten(cmd))
	if !ok {
		return false
	}
	for _, c := range line.Cmds {
		switch c.Name() {
		case "cd", "pushd", "popd":
			return true
		}
	}
	return false
}

// summarize reduces per-line outcomes to the aggregate status and detail:
// the first failure names the broken line, a timeout names the hang, a pass
// counts coverage, and a run with nothing to do says why. Blocked lines are
// counted and reported but do not outrank a pass, since a session that
// verified lines did verify them; what they must never do is disappear, so
// the count travels with every summary that has one.
func summarize(run *exampleRun) (Status, string) {
	ran, skipped, gaps, blocked, synthetic, setup := 0, 0, 0, 0, 0, 0
	var firstFail, firstTimeout, firstSkip, firstGap, firstBlocked string
	for _, s := range run.Steps {
		for _, l := range s.Lines {
			switch l.Status {
			case StatusVerified:
				if l.Setup {
					// A cd or a written file passing proves nothing about the
					// document's claims, so it is counted apart from them.
					setup++
					continue
				}
				ran++
				if len(l.Synthetic) > 0 {
					synthetic++
				}
			case StatusSkipped:
				skipped++
				if firstSkip == "" {
					firstSkip = l.Detail
				}
			case StatusBlocked:
				blocked++
				if firstBlocked == "" {
					firstBlocked = fmt.Sprintf("%s %q %s", stepName(s), l.Cmd, l.Detail)
				}
			case StatusGap:
				gaps++
				if firstGap == "" {
					firstGap = fmt.Sprintf("%s %q %s", stepName(s), l.Cmd, l.Detail)
				}
			case StatusTimeout:
				if firstTimeout == "" {
					firstTimeout = fmt.Sprintf("%s %q %s", stepName(s), l.Cmd, l.Detail)
				}
			case StatusFail:
				if firstFail == "" {
					firstFail = fmt.Sprintf("%s %q %s", stepName(s), l.Cmd, l.Detail)
				}
			}
		}
	}
	tally := fmt.Sprintf("%d lines ran, %d skipped", ran, skipped)
	if blocked > 0 {
		tally += fmt.Sprintf(", %d blocked", blocked)
	}
	if setup > 0 {
		tally += fmt.Sprintf(", %d only set up the session", setup)
	}
	if synthetic > 0 {
		// Named on the summary line rather than only in the JSON, since the
		// summary is what a reader actually reads before believing the green.
		tally += fmt.Sprintf(" (%d against fabricated files)", synthetic)
	}
	switch {
	case firstFail != "":
		return StatusFail, firstFail
	case firstTimeout != "":
		return StatusTimeout, firstTimeout
	case gaps > 0:
		return StatusGap, fmt.Sprintf("%d %s, first: %s",
			gaps, plural(gaps, "documentation gap", "documentation gaps"), firstGap)
	case ran > 0:
		return StatusVerified, tally
	case blocked > 0:
		// Nothing was verified and something was tried without settling. The
		// session has no verdict on this document and must not imply one.
		return StatusBlocked, fmt.Sprintf("%s, first: %s", tally, firstBlocked)
	case setup > 0:
		detail := fmt.Sprintf("%s, and no line tested a claim", tally)
		if firstSkip != "" {
			detail += ": " + firstSkip
		}
		return StatusSkipped, detail
	default:
		detail := "no lines runnable"
		if firstSkip != "" {
			detail += ": " + firstSkip
		}
		return StatusSkipped, detail
	}
}

// plural picks the singular or plural word for n.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// stepName identifies a step to a reader. A session now replays every document
// a repository has, so a bare block identifier no longer says where to look:
// b41 is a different block in every document. The document leads when the step
// carries one.
func stepName(s exampleStep) string {
	name := s.ID
	if s.Doc != "" {
		name = s.Doc + " " + s.ID
	}
	if s.Fresh {
		name += " (" + freshLabel + ")"
	}
	return name
}
