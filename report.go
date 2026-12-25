package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/dcadolph/kibble/internal/docblock"
	"github.com/dcadolph/kibble/internal/util"
)

// report writes results to w, as a table or JSON. The triage listing follows
// the table only, since the JSON already carries every field it prints.
func report(w io.Writer, results []Result, asJSON, triage bool) {
	sort.SliceStable(results, func(i, j int) bool {
		if results[i].Step.Repo != results[j].Step.Repo {
			return results[i].Step.Repo < results[j].Step.Repo
		}
		return results[i].Step.Kind < results[j].Step.Kind
	})
	if asJSON {
		reportJSON(w, results)
		return
	}
	shown := printable(results)
	reportTable(w, shown)
	if triage {
		reportTriage(w, shown)
	}
}

// reportTriage writes one block per result whose bucket is not works, with
// the full detail and every example line that is not VERIFIED. Shared causes
// are not collapsed.
func reportTriage(w io.Writer, results []Result) {
	c := newPalette(w)
	for _, r := range results {
		if r.Status.Bucket() == BucketWorks {
			continue
		}
		_, _ = fmt.Fprintf(w, "\n%s %s\n", c.statusWord(r.Status), c.dim(string(r.Reason)))
		_, _ = fmt.Fprintf(w, "  repo:     %s\n", r.Step.Repo)
		_, _ = fmt.Fprintf(w, "  kind:     %s\n", r.Step.Kind)
		_, _ = fmt.Fprintf(w, "  document: %s\n", r.Step.doc)
		detail := r.Detail
		if detail == "" {
			detail = r.SmokeLine
		}
		_, _ = fmt.Fprintf(w, "  detail:   %s\n", detail)
		if r.example == nil {
			continue
		}
		for _, s := range r.example.Steps {
			for _, l := range s.Lines {
				if l.Status == StatusVerified {
					continue
				}
				_, _ = fmt.Fprintf(w, "  %s:%d: %s\n", s.Doc, l.Line, docblock.Flatten(l.Cmd))
				_, _ = fmt.Fprintf(w, "    status: %s\n", l.Status)
				_, _ = fmt.Fprintf(w, "    reason: %s\n", l.Reason)
				_, _ = fmt.Fprintf(w, "    detail: %s\n", l.Detail)
			}
		}
	}
}

// reportJSON writes results as an indented JSON array. Example rows carry
// their per-line outcomes, so CI logs show exactly which documented line
// failed or why one was skipped.
func reportJSON(w io.Writer, results []Result) {
	type lineRow struct {
		Cmd    string `json:"cmd"`
		Status string `json:"status"`
		Reason string `json:"reason,omitempty"`
		Code   int    `json:"code"`
		Detail string `json:"detail,omitempty"`
		Note   string `json:"note,omitempty"`
		// Synthetic names the files kibble fabricated for this line, so a
		// consumer can tell a pass against the document's own inputs from a
		// pass against inputs kibble invented.
		Synthetic []string `json:"synthetic,omitempty"`
		// Setup marks a line that only arranged the session, whose pass is
		// not a tested claim.
		Setup bool `json:"setup,omitempty"`
	}
	type stepRow struct {
		ID      string    `json:"id"`
		Doc     string    `json:"doc,omitempty"`
		Heading string    `json:"heading,omitempty"`
		Session string    `json:"session,omitempty"`
		Lines   []lineRow `json:"lines"`
	}
	// evidenceRow records what the verdict was established against. A status
	// on its own invites the reader to hear "this documentation works", when
	// what was shown is narrower: these commands, in this container, on this
	// platform, with a network, without credentials, and against these inputs.
	// Saying so is what makes a verdict auditable rather than trusted.
	type evidenceRow struct {
		Platform    string   `json:"platform"`
		Emulated    bool     `json:"emulated,omitempty"`
		Image       string   `json:"image,omitempty"`
		Uv          string   `json:"uv,omitempty"`
		Network     string   `json:"network"`
		Credentials string   `json:"credentials"`
		Synthetic   []string `json:"synthetic_inputs,omitempty"`
		// LeftOut and Included are the checkout's files the session was not
		// sent, and the ones it was sent because the configuration named them.
		LeftOut  []string `json:"left_out,omitempty"`
		Included []string `json:"included,omitempty"`
		// Checkout holds the same facts as the report's sentences.
		Checkout []string `json:"checkout,omitempty"`
		RanAt    string   `json:"ran_at"`
	}
	type row struct {
		Repo     string      `json:"repo"`
		Kind     string      `json:"kind"`
		Status   string      `json:"status"`
		Bucket   string      `json:"bucket"`
		Reason   string      `json:"reason,omitempty"`
		Seconds  int         `json:"seconds"`
		Module   string      `json:"module,omitempty"`
		Image    string      `json:"image,omitempty"`
		Smoke    string      `json:"smoke,omitempty"`
		Version  string      `json:"version,omitempty"`
		Latest   string      `json:"latest,omitempty"`
		Detail   string      `json:"detail,omitempty"`
		Evidence evidenceRow `json:"evidence"`
		Steps    []stepRow   `json:"steps,omitempty"`
	}
	// One stamp for the whole report: every row came out of the same run, and
	// a per-row clock would imply they did not.
	ranAt := time.Now().UTC().Format(time.RFC3339)
	rows := make([]row, 0, len(results))
	for _, r := range results {
		out := row{
			Repo: r.Step.Repo, Kind: r.Step.Kind, Status: string(r.Status),
			Bucket: string(r.Status.Bucket()), Reason: string(r.Reason),
			Seconds: int(r.Duration.Round(time.Second).Seconds()),
			Module:  r.Step.Module, Image: r.Image,
			Smoke: r.SmokeLine, Detail: r.Detail,
			Version: r.Version, Latest: r.Latest,
		}
		var synthetic []string
		if r.example != nil {
			for _, s := range r.example.Steps {
				sr := stepRow{ID: s.ID, Doc: s.Doc, Heading: s.Heading}
				if s.Fresh {
					sr.Session = freshLabel
				}
				for _, l := range s.Lines {
					sr.Lines = append(sr.Lines, lineRow{
						Cmd: l.Cmd, Status: string(l.Status), Reason: string(l.Reason),
						Code: l.Code, Detail: l.Detail, Note: l.Note, Synthetic: l.Synthetic, Setup: l.Setup,
					})
					synthetic = append(synthetic, l.Synthetic...)
				}
				out.Steps = append(out.Steps, sr)
			}
		}
		out.Evidence = evidenceRow{
			Platform: r.platform.Name(), Emulated: r.platform.Emulated(), Image: r.Image,
			Uv: r.Uv, Network: "enabled", Credentials: "none",
			Synthetic: dedupe(synthetic), RanAt: ranAt,
		}
		out.Evidence.Checkout = r.Step.gateNotes
		if p := r.Step.plan; p != nil {
			out.Evidence.LeftOut, out.Evidence.Included = p.LeftOut, sentIncludes(p)
			out.Evidence.Checkout = slices.Concat(planNotes(p), r.Step.gateNotes)
			if len(out.Evidence.Included) > 0 {
				out.Evidence.Credentials = "included files only"
			}
		}
		rows = append(rows, out)
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(rows)
}

// reportTable writes a compact aligned table and a summary line.
func reportTable(w io.Writer, results []Result) {
	c := newPalette(w)
	var pass, fail, gap, other, blocked, skipped int
	var total time.Duration
	repo := ""
	// One cause can produce one row per document, and a repository with a
	// documentation tree has a lot of documents. mise returned 224 rows saying
	// the same thing, which reads as a catastrophe rather than as the single
	// problem it was. Identical rows are counted here and printed once. The
	// JSON keeps every document, since a consumer asking which documents were
	// affected deserves the list rather than a summary.
	shared := sharedCauseCounts(results)
	printed := map[string]bool{}
	nameFrom := map[string]string{}
	for _, r := range results {
		if r.Step.nameFrom != "" && nameFrom[r.Step.Repo] == "" {
			nameFrom[r.Step.Repo] = r.Step.nameFrom
		}
	}
	for _, r := range results {
		if r.Step.Repo != repo {
			repo = r.Step.Repo
			_, _ = fmt.Fprintf(w, "\n%s%s\n", c.bold(repo), c.dim(nameLine(nameFrom[repo])))
		}
		key := sharedCauseKey(r)
		if n := shared[key]; n > 1 {
			if printed[key] {
				blocked += countLines(r, StatusBlocked)
				skipped += countLines(r, StatusSkipped)
				total += r.Duration
				countVerdict(r.Status, &pass, &fail, &gap, &other)
				continue
			}
			printed[key] = true
		}
		detail := r.SmokeLine
		if r.Detail != "" {
			detail = r.Detail
		}
		detail = strings.TrimPrefix(detail, r.Step.doc+": ")
		detail = truncate(detail, 62)
		// Appended after truncation: the count is the reason the row reads as
		// one finding instead of many, so it must not be the part cut off.
		if n := shared[sharedCauseKey(r)]; n > 1 {
			detail = fmt.Sprintf("%s %s", detail, c.dim(fmt.Sprintf("[%d documents]", n)))
		}
		if note := versionNote(r); note != "" {
			detail = fmt.Sprintf("%s %s", detail, c.dim(note))
		}
		if r.Image != "" {
			detail += c.dim(fmt.Sprintf("  (%s)", r.Image))
		}
		total += r.Duration
		_, _ = fmt.Fprintf(w, "  %s %s %s  %s%s\n",
			c.mark(r.Status), c.blue(fmt.Sprintf("%-13s", r.Step.Kind)),
			c.dim(fmt.Sprintf("%5s", r.Duration.Round(time.Second))),
			c.statusWord(r.Status), detail)
		writeFailure(w, c, r)
		blocked += countLines(r, StatusBlocked)
		skipped += countLines(r, StatusSkipped)
		countVerdict(r.Status, &pass, &fail, &gap, &other)
	}
	_, _ = fmt.Fprintf(w, "\n%s\n", verdictLine(c, fail, gap, other+blocked, skipped))
	if len(results) > 0 && !anyTested(results) {
		_, _ = fmt.Fprintf(w, "%s\n", c.yellow(untestedLine(results)))
	}
	for _, line := range routeConditionalLines(results) {
		_, _ = fmt.Fprintf(w, "%s\n", c.yellow(line))
	}
	actions := os.Getenv("GITHUB_ACTIONS") == "true"
	for _, line := range leftOutLines(results) {
		_, _ = fmt.Fprintf(w, "%s\n", c.dim(printableText(line, actions)))
	}
	_, _ = fmt.Fprintf(w, "%s\n", summaryLine(c, pass, fail, gap, other, len(results), total))
	_, _ = fmt.Fprintf(w, "%s\n", evidenceLine(c, results))
}

// nameLine says where a repository's name came from, so a run that named a
// tool after the directory holding it rather than the tool is easy to spot.
// It is empty when the source is unknown.
func nameLine(from string) string {
	if from == "" {
		return ""
	}
	return "  name from " + from
}

// evidenceLine names what the verdicts above were established against. Read
// without it, a column of green invites "this documentation works", which is
// wider than one Linux container with a network and no credentials can show.
// The reader who needs the narrower claim should not have to open the JSON.
func evidenceLine(c palette, results []Result) string {
	var synthetic, included []string
	for _, r := range results {
		included = append(included, sentIncludes(r.Step.plan)...)
		if r.example == nil {
			continue
		}
		for _, s := range r.example.Steps {
			for _, l := range s.Lines {
				synthetic = append(synthetic, l.Synthetic...)
			}
		}
	}
	line := fmt.Sprintf("established on %s, network enabled, no credentials", platformList(results))
	if len(included) > 0 {
		line += " but the files .kibble.yml includes"
	}
	if n := len(dedupe(synthetic)); n > 0 {
		line += fmt.Sprintf(", %s", pluralFiles(n))
	}
	return c.dim(line)
}

// platformList names each distinct platform the results ran on, in the order
// first met. A run can use several images, and one emulated among native ones
// is the one a reader most needs named.
func platformList(results []Result) string {
	var names []string
	seen := map[string]bool{}
	for _, r := range results {
		name := r.platform.String()
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	switch len(names) {
	case 0:
		return "linux"
	case 1:
		return names[0]
	case 2:
		return names[0] + " and " + names[1]
	}
	return strings.Join(names[:len(names)-1], ", ") + ", and " + names[len(names)-1]
}

// pluralFiles renders the fabricated-input count as a phrase, since a verdict
// that stood on invented files is a narrower claim than one that did not.
func pluralFiles(n int) string {
	if n == 1 {
		return "1 fabricated input"
	}
	return fmt.Sprintf("%d fabricated inputs", n)
}

// verdictLine states what the run established, which is not the same as what
// it counted. A run with no failures can still be a run that could not check
// several documented lines, and printing only green counts invites a reader to
// hear "your docs are fine" when kibble said "nothing I could execute broke".
// VERIFIED is claimed only when every check reached a verdict, and says how many
// lines were skipped, since a skipped line never ran.
func verdictLine(c palette, fail, gap, other, skipped int) string {
	switch {
	case fail > 0:
		return c.strong(ansiRed, "FAILED") + c.dim("  a documented line ran and did not work")
	case gap > 0 || other > 0:
		return c.strong(ansiYellow, "INCOMPLETE") +
			c.dim("  nothing broke, and some documented lines were not settled")
	case skipped > 0:
		return c.strong(ansiGreen, "VERIFIED") + c.dim(fmt.Sprintf(
			"  every line kibble ran worked, and %d documented %s skipped",
			skipped, plural(skipped, "line was", "lines were")))
	default:
		return c.strong(ansiGreen, "VERIFIED") + c.dim("  every documented line ran and worked")
	}
}

// untestedLine says that a run tested nothing and why, naming up to three
// distinct causes from the row details. Install rows come first, since an
// example skipped for want of a binary is the consequence of an install that
// did not run. Each cause is cut at its first semicolon so the causes can be
// joined on one line without running together.
func untestedLine(results []Result) string {
	var installs, examples []string
	for _, r := range results {
		cause := r.Detail
		if r.Step.doc != "" {
			cause = strings.TrimPrefix(cause, r.Step.doc+": ")
		}
		cause, _, _ = strings.Cut(cause, ";")
		cause = strings.TrimSpace(cause)
		if cause == "" {
			cause = strings.ToLower(string(r.Status)) + " " + r.Step.Kind
		}
		if r.Step.Kind == "example" {
			examples = append(examples, cause)
		} else {
			installs = append(installs, cause)
		}
	}
	causes := dedupe(append(installs, examples...))
	if len(causes) > 3 {
		causes = causes[:3]
	}
	return "Nothing was tested: " + strings.Join(causes, "; ") + "."
}

// routeConditionalLines names each document with more lines addressed to
// readers of another install route than lines that ran. Skipping a block
// written for another route is right, but a document that tests nothing on
// the session's route must not pass quietly behind the skips.
func routeConditionalLines(results []Result) []string {
	type count struct{ other, ran int }
	var docs []string
	counts := map[string]*count{}
	for _, r := range results {
		if r.example == nil {
			continue
		}
		for _, s := range r.example.Steps {
			doc := s.Doc
			if doc == "" {
				doc = r.Step.doc
			}
			key := r.Step.Repo + "\x00" + doc
			n := counts[key]
			if n == nil {
				n = &count{}
				counts[key] = n
				docs = append(docs, key)
			}
			for _, l := range s.Lines {
				switch {
				case l.Reason == ReasonRouteConditional:
					n.other++
				case l.Status != StatusSkipped:
					n.ran++
				}
			}
		}
	}
	var out []string
	for _, key := range docs {
		n := counts[key]
		if n.other <= n.ran {
			continue
		}
		repo, doc, _ := strings.Cut(key, "\x00")
		if doc == "" {
			doc = repo
		}
		out = append(out, fmt.Sprintf("%s: %d %s for readers of another install route, "+
			"more than the %d %s, so little of it was tested on the route the session took.",
			doc, n.other, plural(n.other, "line is", "lines are"),
			n.ran, plural(n.ran, "line that ran", "lines that ran")))
	}
	return out
}

// countLines counts the documented lines of a result that hold status. Lines
// that ran without settling, and lines that never ran, are counted apart from the result's own status because a
// session that verified some lines is reported as verified, and the lines it
// could not read would otherwise vanish behind that green: a run that settled
// five lines of twenty has not verified the document, and the reader has to
// be told so on the verdict line rather than in a detail string.
func countLines(r Result, status Status) int {
	if r.example == nil {
		return 0
	}
	n := 0
	for _, s := range r.example.Steps {
		for _, l := range s.Lines {
			if l.Status == status {
				n++
			}
		}
	}
	return n
}

// writeFailure prints the documented line that broke, where it is written,
// and what the tool said. A verdict a reader has to go find in a log is a
// verdict that costs them a search: the file, the line number, and the command
// are what turns a red row into an edit, and kibble already knows all three
// because the CI annotation is built from them. Nothing is printed for a
// result that is not a failure.
func writeFailure(w io.Writer, c palette, r Result) {
	type broken struct {
		file string
		line int
		cmd  string
		why  string
	}
	var found []broken
	switch {
	case r.example != nil:
		for _, s := range r.example.Steps {
			for _, l := range s.Lines {
				if l.Status == StatusFail {
					found = append(found, broken{documentPath(r.Step, s.Doc), l.Line, docblock.Flatten(l.Cmd), l.Detail})
				}
			}
		}
	case r.Status == StatusFail:
		found = append(found, broken{documentPath(r.Step, ""), r.Step.Line, strings.TrimSpace(r.Step.Raw), r.Detail})
	}
	if len(found) == 0 {
		return
	}
	for _, b := range found {
		where := b.file
		if b.line > 0 {
			where = fmt.Sprintf("%s:%d", b.file, b.line)
		}
		_, _ = fmt.Fprintf(w, "      %s\n", c.dim(where))
		if b.cmd != "" {
			_, _ = fmt.Fprintf(w, "      %s %s\n", c.dim("$"), b.cmd)
		}
		for _, ln := range wrapDetail(b.why, 66) {
			_, _ = fmt.Fprintf(w, "        %s\n", c.red(ln))
		}
	}
}

// wrapDetail breaks an error across lines at width, so a long message stays
// readable under the command it belongs to instead of running off the screen
// or being truncated into uselessness.
func wrapDetail(s string, width int) []string {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	var out []string
	cur := ""
	for _, word := range strings.Fields(s) {
		switch {
		case cur == "":
			cur = word
		case len(cur)+1+len(word) <= width:
			cur += " " + word
		default:
			out = append(out, cur)
			cur = word
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	// Four lines is enough to say what broke. A long tail is elided rather
	// than printed whole, since the full output is what -json is for.
	if len(out) > 4 {
		out = out[:4]
		out[3] += " …"
	}
	return out
}

// summaryLine counts the run. A failure or a gap is colored so the eye lands
// on it, and a count of zero stays plain so nothing shouts about nothing.
func summaryLine(c palette, pass, fail, gap, other, checks int, total time.Duration) string {
	parts := []string{c.green(fmt.Sprintf("%d passed", pass))}
	if fail > 0 {
		parts = append(parts, c.red(fmt.Sprintf("%d failed", fail)))
	}
	if gap > 0 {
		parts = append(parts, c.yellow(fmt.Sprintf("%d gap", gap)))
	}
	if other > 0 {
		parts = append(parts, c.dim(fmt.Sprintf("%d other", other)))
	}
	return fmt.Sprintf("%s  %s", strings.Join(parts, "  "),
		c.dim(fmt.Sprintf("%d checks in %s", checks, total.Round(time.Second))))
}

// truncate shortens s to n runes, adding an ellipsis when it cuts.
func truncate(s string, n int) string { return util.Truncate(s, n) }

// dedupe returns the unique values of a list in first-seen order. The same
// fabricated fixture can serve several lines, and listing it once per line
// would overstate how much of the run stood on invented input.
func dedupe(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(in))
	for _, v := range in {
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

// sharedCauseKey identifies a result by everything except which document it
// came from, so rows that say the same thing about different documents group
// together. The document prefix is stripped from the detail, since that is the
// only part of an otherwise identical message that differs. A local npm
// install keeps its own key, since it and a global install of the same package
// are two commands and often share a document.
func sharedCauseKey(r Result) string {
	detail := r.Detail
	if r.Step.doc != "" {
		detail = strings.TrimPrefix(detail, r.Step.doc+": ")
	}
	kind := r.Step.Kind
	if localNpmRoute(r.Step) {
		kind += "|local"
	}
	parts := []string{r.Step.Repo, kind, string(r.Status), string(r.Reason), detail}
	return strings.Join(parts, "\x00")
}

// versionNote returns "behind <Latest>" when the installed version is older than the
// repository's newest release tag, and the empty string otherwise.
func versionNote(r Result) string {
	if r.Latest == "" {
		return ""
	}
	if compareParts(parts(r.Version), parts(strings.TrimPrefix(r.Latest, "v"))) < 0 {
		return "behind " + r.Latest
	}
	return ""
}

// sharedCauseCounts counts how many results share each cause.
func sharedCauseCounts(results []Result) map[string]int {
	out := map[string]int{}
	for _, r := range results {
		out[sharedCauseKey(r)]++
	}
	return out
}

// countVerdict tallies a status into the summary buckets.
func countVerdict(s Status, pass, fail, gap, other *int) {
	switch s {
	case StatusVerified:
		*pass++
	case StatusFail:
		*fail++
	case StatusGap:
		*gap++
	default:
		*other++
	}
}
