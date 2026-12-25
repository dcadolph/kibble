package main

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/dcadolph/kibble/internal/checkout"
	kplan "github.com/dcadolph/kibble/internal/plan"
)

// reSaysMissing matches the words a tool uses for a file it could not find or
// open. A line of output that only mentions a path does not say it is absent.
var reSaysMissing = regexp.MustCompile(`(?i)no such file|not found|does ?n[o\x27]t exist|` +
	`(can ?not|can\x27t|could not|couldn\x27t|unable to|failed to) (find|open|read|load|access|stat|resolve)|ENOENT`)

// withheldFile says that a line needs a file of the checkout that kibble did
// not send, or returns empty when the name is not one. A relative name is read
// from the directory the line ran in.
func withheldFile(name string, o lineOutcome) string {
	if o.withheld == nil {
		return ""
	}
	name = strings.Trim(name, "\x27\"\x60")
	full := name
	if !path.IsAbs(full) {
		cwd := o.cwd
		if cwd == "" {
			cwd = sessionRepoDir
		}
		full = path.Join(cwd, full)
	}
	rel, ok := strings.CutPrefix(path.Clean(full), sessionRepoDir+"/")
	if !ok {
		return ""
	}
	why := o.withheld.Withheld(rel)
	if why == "" {
		return ""
	}
	return fmt.Sprintf("needs %s, which %s", rel, why)
}

// withheldInOutput returns what withheldFile says of the first path that said,
// the line's output without any help screen, reports missing in any wording, or empty when it reports none kibble left
// out.
func withheldInOutput(o lineOutcome, said string) string {
	if o.withheld == nil {
		return ""
	}
	for _, line := range strings.Split(said, "\n") {
		if !reSaysMissing.MatchString(line) {
			continue
		}
		for _, word := range strings.FieldsFunc(line, func(r rune) bool {
			return strings.ContainsRune(" \t\r:;,=()[]<>\"\x27\x60", r)
		}) {
			if why := withheldFile(strings.TrimRight(word, "."), o); why != "" {
				return why
			}
		}
	}
	return ""
}

// crashedBesideWithheld reports whether a line that names a file kibble left
// out crashed without a word about it. That crash is the tool's own, while one
// that reports the file missing is kibble's doing.
func crashedBesideWithheld(name string, o lineOutcome) bool {
	return withheldFile(name, o) != "" && crashed(o.output) && withheldInOutput(o, withoutHelp("", o.output)) == ""
}

// withheldResult reads a line that failed for a file kibble left out. The line
// was not tested as written, and the file is one a fresh clone lacks too.
func withheldResult(lr lineResult, why, tail string) lineResult {
	lr.Status = StatusBlocked
	lr.Reason = ReasonMissingFixture
	lr.Detail = why
	if tail != "" {
		lr.Detail += ": " + tail
	}
	return lr
}

// planNotes says what of a plan's checkout the session was not sent. A source
// build is sent the commit and nothing else, so no file the configuration names
// reaches it.
func planNotes(p *kplan.Plan) []string {
	if p == nil {
		return nil
	}
	if !sourceBuilt(p) {
		return checkoutNotes(p.Checkout)
	}
	if len(p.LeftOut)+len(p.Included) == 0 {
		return nil
	}
	return []string{"A source build is sent only what is committed, so no ignored, untracked, " +
		"or included file was sent."}
}

// sentIncludes returns the files the configuration named that the session was
// sent.
func sentIncludes(p *kplan.Plan) []string {
	if p == nil || sourceBuilt(p) {
		return nil
	}
	return p.Included
}

// checkoutNotes says what of a checkout was kept from the session and what the
// configuration sent all the same, one sentence each. Ignored files are named
// when there are few, and files left out for their names always are, since
// their owner may not know git would have taken them.
func checkoutNotes(l *checkout.Listing) []string {
	if l == nil || l.Err != nil {
		return nil
	}
	var out []string
	switch {
	case l.TrackedOnly:
		out = append(out, "Git would not list this checkout, so only the files its index tracks were sent.")
	case !l.Git && l.Dir != "":
		out = append(out, "This is not a git checkout, so git could not be asked which files it ignores.")
	}
	if n := len(l.Ignored); n > 0 {
		note := fmt.Sprintf("Left out %d %s git ignores", n, plural(n, "file", "files"))
		if n <= maxNamedFiles {
			note += ": " + fileNames(l.Ignored)
		}
		out = append(out, note+".")
	}
	if n := len(l.Secrets); n > 0 {
		out = append(out, fmt.Sprintf("Left out %d %s named like a secret: %s.",
			n, plural(n, "file", "files"), fileNames(l.Secrets)))
	}
	if len(l.Unlisted) > 0 {
		out = append(out, fmt.Sprintf("Left out %s, whose files git could not list.", fileNames(l.Unlisted)))
	}
	if n := len(l.Included); n > 0 {
		out = append(out, fmt.Sprintf("Sent %d %s that .kibble.yml includes: %s.",
			n, plural(n, "file", "files"), fileNames(l.Included)))
	}
	for _, name := range l.Refused {
		out = append(out, refusedNote(l, name, "sent"))
	}
	if len(l.Absent) > 0 {
		out = append(out, fmt.Sprintf("Did not send %s, which .kibble.yml includes and "+
			"which is not a plain file in the checkout.", fileNames(l.Absent)))
	}
	return out
}

// maxNamedFiles is how many ignored files a report names before it only counts
// them.
const maxNamedFiles = 5

// fileNames joins file names for a sentence, quoting one that holds a control
// character so it cannot break the line it is printed on.
func fileNames(names []string) string {
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = n
		if strings.ContainsFunc(n, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
			out[i] = fmt.Sprintf("%q", n)
		}
	}
	return strings.Join(out, ", ")
}

// leftOutLines returns the checkout and document notes of every repository in
// results, each under the repository's name.
func leftOutLines(results []Result) []string {
	var out []string
	for _, r := range results {
		for _, note := range slices.Concat(planNotes(r.Step.plan), r.Step.gateNotes) {
			out = append(out, r.Step.Repo+": "+note)
		}
	}
	return out
}
