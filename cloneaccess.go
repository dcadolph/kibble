package main

import (
	"regexp"
	"strings"

	"github.com/dcadolph/kibble/internal/evidence"
	kplan "github.com/dcadolph/kibble/internal/plan"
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
)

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
	m := reSignInAsked.FindStringSubmatch(out)
	if step.Kind != "git-clone" || m == nil || reLaterClone.MatchString(out) ||
		strings.Count(out, "Cloning into ") > 1 {
		return res, false
	}
	host := m[1]
	if strings.EqualFold(host, "github.com") {
		host = "GitHub"
	}
	line := firstLineMatching(tail, reSignInAsked)
	res.Status, res.Reason = StatusBlocked, ReasonNeedsCredentials
	switch {
	case step.restricted:
		res.Detail = "the docs say this repository has restricted access, and " + host +
			" asked for a sign-in: " + line
	case clonesOrigin(step):
		res.Detail = "this is the repository being checked, and " + host +
			" asked for a sign-in, so it is likely private: " + line
	default:
		res.Status, res.Reason = StatusFail, ""
		res.Detail = host + " asks for a sign-in, so the repository is private or gone, " +
			"and the docs do not say access is needed"
	}
	return res, true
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
