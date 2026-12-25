package docblock

import (
	"regexp"
	"strings"
)

var (
	// reAccessLimited matches the words a document uses to say a repository is
	// open only to some readers. The list is closed on purpose.
	reAccessLimited = regexp.MustCompile(`(?i)\b(insiders?|sponsors?|sponsorware|private|members only` +
		`|early access|invited|invite-only|request access|if you have access|enterprise customers)\b`)
	// reNegatedBefore matches text whose end negates the word that follows it: a
	// negated form of "to be" at most three words back with no punctuation
	// between, or a "non" prefix. A "not" further off, as in "this isn't public,
	// it's private", says nothing of the word.
	reNegatedBefore = regexp.MustCompile(`(?i)(?:(?:\b(?:is|are|am|was|were|be)\s+not|['’](?:s|re|m)\s+not` +
		`|\b(?:is|are|was|were)n['’]t)(?:\s+[^\s,;:.–—-][^\s,;:.–—]*){0,3}\s+[^\w\s,;:.–—-]*|\bnon[- ])$`)
	// reEmphasis matches Markdown emphasis marks, leaving an underscore inside a
	// word alone.
	reEmphasis = regexp.MustCompile(`\*+|\b_+|_+\b`)
)

// AccessLimited reports whether the text that introduces the block's line at
// index at says access is limited. The nearest introduction that speaks of
// access decides: the comment above the line inside the block, then the
// paragraph or list item directly above the block, then the heading. A sponsors
// section or badge elsewhere on the page says nothing of the clone.
func AccessLimited(block Block, at int) bool {
	for _, text := range []string{commentAbove(block.Lines[:at]), block.Above, block.Heading} {
		if limited, speaks := readAccess(text); speaks {
			return limited
		}
	}
	return false
}

// readAccess reports whether text says access is limited, and whether it speaks
// of access at all. "If you are not a sponsor" speaks of it and limits nothing.
func readAccess(text string) (limited, speaks bool) {
	text = strings.Join(strings.Fields(reEmphasis.ReplaceAllString(text, "")), " ")
	for _, m := range reAccessLimited.FindAllStringIndex(text, -1) {
		speaks = true
		if !reNegatedBefore.MatchString(text[:m[0]]) {
			return true, true
		}
	}
	return false, speaks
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
