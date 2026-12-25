package main

import (
	"regexp"
	"slices"
	"strings"

	"github.com/dcadolph/kibble/internal/docblock"
	"github.com/dcadolph/kibble/internal/evidence"
	kplan "github.com/dcadolph/kibble/internal/plan"
	"github.com/dcadolph/kibble/internal/shell"
)

// A clone the host refuses without a sign-in. Git answers a private repository
// and a repository that does not exist in the same words, so its answer alone
// cannot tell a reader without access from a dead link. The document has to
// give the reason, or the repository has to be the one being checked.

var (
	// reSignInAsked matches git finding no way to ask for the sign-in a host
	// wants, capturing the host.
	reSignInAsked = regexp.MustCompile(`could not read Username for '(?:https?://)?([^'/]+)`)
	// reLaterClone matches a recipe's output reaching a submodule, whose
	// refusal says nothing of the repository the recipe cloned.
	reLaterClone = regexp.MustCompile(`(?i)\bsubmodule\b`)
	// reFailedSubmodule matches git naming the submodule it gave up on.
	reFailedSubmodule = regexp.MustCompile(`^Failed to clone '([^']+)'`)
	// reSubmodulePath matches git naming where the submodule goes.
	reSubmodulePath = regexp.MustCompile(`\bin(?:to)? submodule path '([^']+)'`)
)

// hostName returns a host as a reader knows it.
func hostName(host string) string {
	if strings.EqualFold(host, "github.com") {
		return "GitHub"
	}
	return host
}

// refusedSubmodule settles a recipe that stopped where a host refused a
// submodule without a sign-in, and reports false for any other failure. The
// address is in the .gitmodules of the repository and not in the document, so
// the refusal convicts nothing the document says.
func refusedSubmodule(res Result, step InstallStep, tail []string) (Result, bool) {
	at := -1
	for i, l := range tail {
		if reSignInAsked.MatchString(l) {
			at = i
		}
	}
	// Git names the submodule on every line it prints after the refusal, so a
	// line that names none is something the recipe ran afterward.
	if at < 0 || at == len(tail)-1 {
		return res, false
	}
	name, where := "", ""
	for _, l := range tail[at+1:] {
		if m := reFailedSubmodule.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
			name = m[1]
		} else if m := reSubmodulePath.FindStringSubmatch(l); m != nil {
			where = m[1]
		} else {
			return res, false
		}
	}
	if name == "" {
		name = where
	}
	host := hostName(reSignInAsked.FindStringSubmatch(tail[at])[1])
	res.Status, res.Reason = StatusBlocked, ReasonNeedsCredentials
	asked := " asked for a sign-in for the submodule "
	if step.Kind == "git-clone" {
		host, asked = "the repository cloned, and "+host, " asked for a sign-in for its submodule "
	}
	res.Detail = host + asked + name + ": " + strings.TrimSpace(tail[at])
	return res, true
}

// refusedClone settles a clone the host refused without a sign-in, and reports
// false for any other failure. The refusal blocks the step when the document
// says access is limited, or when the repository is the checkout's own origin,
// which a public repository would have let through. Without either it is a dead
// link to every reader the document addresses, and stands as a failure.
func refusedClone(res Result, step InstallStep, tail []string) (Result, bool) {
	out := strings.Join(tail, "\n")
	if line, ok := evidence.MissingRepo(tail, httpRemote(step.Module)); ok && step.Kind == "git-clone" {
		res.Status, res.Reason, res.Detail = missingRepository(line, step.restricted, clonesOrigin(step))
		return res, true
	}
	if refused, ok := refusedSubmodule(res, step, tail); ok {
		return refused, true
	}
	m := reSignInAsked.FindStringSubmatch(out)
	if step.Kind != "git-clone" || m == nil || reLaterClone.MatchString(out) ||
		strings.Count(out, "Cloning into ") > 1 {
		return res, false
	}
	host := hostName(m[1])
	line := firstLineMatching(tail, reSignInAsked)
	res.Status, res.Reason, res.Detail = refusedSignIn(host, line, step.restricted, clonesOrigin(step))
	return res, true
}

// refusedSignIn settles a clone whose host asked for a sign-in no one gave.
func refusedSignIn(host, line string, restricted, own bool) (Status, Reason, string) {
	switch {
	case restricted:
		return StatusBlocked, ReasonNeedsCredentials, "the docs say this repository has restricted access, and " + host +
			" asked for a sign-in: " + line
	case own:
		return StatusBlocked, ReasonNeedsCredentials, "this is the repository being checked, and " + host +
			" asked for a sign-in, so it is likely private: " + line
	}
	return StatusFail, "", host + " asks for a sign-in, so the repository is private or gone, " +
		"and the docs do not say access is needed"
}

// refusedCloneLine returns the URL of the one repository a documented line
// clones when the host refused it without a sign-in, or empty. A push, a
// submodule, and an address the reader fills in are not that.
func refusedCloneLine(cmd string, o lineOutcome) string {
	out := stripANSI(o.output)
	if o.code == 0 || !reSignInAsked.MatchString(out) || reLaterClone.MatchString(out) ||
		strings.Count(out, "Cloning into ") > 1 {
		return ""
	}
	line, ok := shell.Parse(cmd)
	if !ok {
		return ""
	}
	found := ""
	for _, c := range line.Cmds {
		c = shell.Invoked(c)
		if c.Name() != "git" || !slices.Contains(c.Words, "clone") {
			continue
		}
		urls, _ := evidence.Literals(strings.Join(c.Words, " "))
		if found != "" || len(urls) != 1 || c.Expanded || docblock.HasPlaceholder(urls[0]) {
			return ""
		}
		found = urls[0]
	}
	return found
}

// refusedSignInLine settles a documented line whose clone the host refused
// without a sign-in, by the same rule as an install's.
func refusedSignInLine(lr lineResult, l kplan.PlanLine, o lineOutcome) lineResult {
	lines := strings.Split(o.output, "\n")
	line := firstLineMatching(lines, reSignInAsked)
	own := o.origin != "" && strings.EqualFold(githubRepo(refusedCloneLine(lr.Cmd, o)), o.origin)
	lr.Status, lr.Reason, lr.Detail = refusedSignIn(
		hostName(reSignInAsked.FindStringSubmatch(line)[1]), line, l.Restricted, own)
	return lr
}

// missingRepository settles a clone of a repository the host says does not
// exist. A host answers a private repository in the same words, so the reasons
// that excuse a refused sign-in excuse this too: the document says access is
// limited, or the repository is the one being checked.
func missingRepository(line string, restricted, own bool) (Status, Reason, string) {
	switch {
	case restricted:
		return StatusBlocked, ReasonNeedsCredentials,
			"the docs say this repository has restricted access, and the host says it does not exist, " +
				"as it does to anyone without access: " + line
	case own:
		return StatusBlocked, ReasonNeedsCredentials,
			"this is the repository being checked, and the host says it does not exist, " +
				"so it is likely private: " + line
	}
	return StatusFail, "", evidence.MissingRepository.Meaning() + ": " + line
}

// missingRepositoryLine settles a documented line whose clone the host says
// does not exist, by the same rule as an install's.
func missingRepositoryLine(lr lineResult, l kplan.PlanLine, o lineOutcome) lineResult {
	sig, line, _ := findSignature(lr.Cmd, o)
	urls, _ := evidence.Literals(lr.Cmd)
	own := false
	for _, u := range urls {
		if _, named := evidence.MissingRepo([]string{line}, u); named && o.origin != "" {
			own = own || strings.EqualFold(githubRepo(u), o.origin)
		}
	}
	lr.Status, lr.Reason, lr.Detail = missingRepository(line, l.Restricted, own)
	if lr.Status == StatusFail {
		lr.sig, lr.sigLine = sig, line
	}
	return lr
}

// clonesOrigin reports whether a clone step names the checkout's own GitHub
// origin, by owner and name.
func clonesOrigin(step InstallStep) bool {
	target := githubRepo(httpRemote(step.Module))
	return target != "" && strings.EqualFold(target, originRepo(step.dir))
}

// firstLineMatching returns the first line rx matches, trimmed, or empty when
// it matches none.
func firstLineMatching(lines []string, rx *regexp.Regexp) string {
	for _, l := range lines {
		if rx.MatchString(l) {
			return strings.TrimSpace(l)
		}
	}
	return ""
}
