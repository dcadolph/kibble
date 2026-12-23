package main

import (
	"regexp"
	"strings"

	"github.com/dcadolph/kibble/internal/docblock"
)

// A clone the host refuses without a sign-in. Git answers a private repository
// and a repository that does not exist in the same words, so its answer alone
// cannot tell a reader without access from a dead link. The document has to
// give the reason, or the repository has to be the one being checked.

var (
	// reAccessLimited matches the words a document uses to say a repository is
	// open only to some readers. The list is closed on purpose.
	reAccessLimited = regexp.MustCompile(`(?i)\b(insiders?|sponsors?|sponsorware|private|members only` +
		`|early access|invited|invite-only|request access|if you have access|enterprise customers)\b`)
	// reSignInAsked matches git finding no way to ask for the sign-in a host
	// wants, capturing the host.
	reSignInAsked = regexp.MustCompile(`could not read Username for '(?:https?://)?([^'/]+)`)
	// reLaterClone matches a recipe's output reaching a submodule, whose
	// refusal says nothing of the repository the recipe cloned.
	reLaterClone = regexp.MustCompile(`(?i)\bsubmodule\b`)
)

// accessLimited reports whether the text that introduces the block's line at
// index at says access is limited: the paragraph or list item directly above
// the block, the nearest comment above the line inside it, or the heading. A
// sponsors section or badge elsewhere on the page says nothing of the clone.
func accessLimited(block docblock.Block, at int) bool {
	texts := []string{block.Heading, block.Above, commentAbove(block.Lines[:at])}
	for _, t := range texts {
		if reAccessLimited.MatchString(strings.Join(strings.Fields(t), " ")) {
			return true
		}
	}
	return false
}

// commentAbove returns the last run of comment lines in lines, the comment
// that introduces whatever follows them.
func commentAbove(lines []string) string {
	var run []string
	for i := len(lines) - 1; i >= 0; i-- {
		text, ok := strings.CutPrefix(strings.TrimSpace(lines[i]), "#")
		if ok {
			run = append([]string{text}, run...)
			continue
		}
		if len(run) > 0 {
			break
		}
	}
	return strings.Join(run, " ")
}

// refusedClone settles a clone the host refused without a sign-in, and reports
// false for any other failure. The refusal blocks the step when the document
// says access is limited, or when the repository is the checkout's own origin,
// which a public repository would have let through. Without either it is a dead
// link to every reader the document addresses, and stands as a failure.
func refusedClone(res Result, step InstallStep, tail []string) (Result, bool) {
	out := strings.Join(tail, "\n")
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
