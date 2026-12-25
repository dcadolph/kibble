package main

import (
	"os"
	"regexp"
	"strings"
)

// reWorkflowCommand matches the start of a word that GitHub's runner reads as
// a workflow command once a line is wrapped or trimmed to begin with it.
var reWorkflowCommand = regexp.MustCompile(`(^|\s)::`)

// printable returns a copy of results whose text is safe to print. A document
// and the output of the tool it runs are both untrusted, and either can hold
// sequences that retitle, clear or rewrite the terminal the report is read in.
// JSON needs none of this, because its encoder escapes control characters.
func printable(results []Result) []Result {
	actions := os.Getenv("GITHUB_ACTIONS") == "true"
	clean := func(s string) string { return printableText(s, actions) }
	out := make([]Result, len(results))
	for i, r := range results {
		r.Detail, r.SmokeLine = clean(r.Detail), clean(r.SmokeLine)
		r.Version, r.Latest = clean(r.Version), clean(r.Latest)
		r.Step.Repo, r.Step.Raw = clean(r.Step.Repo), clean(r.Step.Raw)
		r.Step.doc, r.Step.readme = clean(r.Step.doc), clean(r.Step.readme)
		if r.example != nil {
			run := *r.example
			run.Steps = make([]exampleStep, len(r.example.Steps))
			for j, s := range r.example.Steps {
				s.Doc, s.Heading = clean(s.Doc), clean(s.Heading)
				lines := make([]lineResult, len(s.Lines))
				for k, l := range s.Lines {
					l.Cmd, l.Detail = clean(l.Cmd), clean(l.Detail)
					lines[k] = l
				}
				s.Lines = lines
				run.Steps[j] = s
			}
			r.example = &run
		}
		out[i] = r
	}
	return out
}

// printableText drops terminal control sequences and every control character
// but newline and tab. Under GitHub Actions it also breaks the two prefixes
// the runner reads commands from, since the report shares its output stream
// with kibble's own annotations.
func printableText(s string, actions bool) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\t':
			return r
		case r < 0x20 || (r >= 0x7f && r < 0xa0):
			return -1
		}
		return r
	}, strings.ToValidUTF8(stripANSI(s), "\uFFFD"))
	if actions {
		s = reWorkflowCommand.ReplaceAllString(s, "$1: :")
		s = strings.ReplaceAll(s, "##[", "## [")
	}
	return s
}
