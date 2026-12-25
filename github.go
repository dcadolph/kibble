package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// githubOutput emits GitHub Actions workflow commands for the run: an error
// annotation pinned to the README line of every failed step, a warning for
// every drift or error, and a results table appended to the job's step
// summary. The annotations put a broken doc line inline in the pull request
// the way a failing test would appear.
func githubOutput(w io.Writer, results []Result) {
	for _, r := range printable(results) {
		file := documentPath(r.Step, "")
		switch r.Status {
		case StatusFail:
			if r.example != nil {
				annotateExample(w, r.Step, r.example)
				continue
			}
			annotate(w, "error", file, r.Step.Line,
				fmt.Sprintf("kibble: documented %s failed: %s: %s", r.Step.Kind, r.Step.Raw, r.Detail))
		case StatusDrift:
			annotate(w, "warning", file, r.Step.Line,
				fmt.Sprintf("kibble: docs drifted from the Binary: %s", r.Detail))
		case StatusError:
			annotate(w, "warning", file, 0, fmt.Sprintf("kibble: %s", r.Detail))
		}
	}
	writeStepSummary(results)
}

// annotateExample emits one error annotation per failed example line, at the
// line of the document the command sits on.
func annotateExample(w io.Writer, step InstallStep, run *exampleRun) {
	for _, s := range run.Steps {
		for _, l := range s.Lines {
			if l.Status != StatusFail {
				continue
			}
			annotate(w, "error", documentPath(step, s.Doc), l.Line,
				fmt.Sprintf("kibble: documented example failed: %s: %s", l.Cmd, l.Detail))
		}
	}
}

// annotate writes one workflow command. A zero line anchors to the top of the
// file, since an annotation without a line is dropped by some renderers.
func annotate(w io.Writer, level, file string, line int, msg string) {
	if line < 1 {
		line = 1
	}
	_, _ = fmt.Fprintf(w, "::%s file=%s,line=%d::%s\n", level, escapeProperty(file), line, escapeAnnotation(msg))
}

// escapeAnnotation escapes the characters GitHub workflow commands reserve.
func escapeAnnotation(s string) string {
	s = strings.ReplaceAll(s, "%", "%25")
	s = strings.ReplaceAll(s, "\r", "%0D")
	s = strings.ReplaceAll(s, "\n", "%0A")
	return s
}

// escapeProperty escapes a workflow command's property value, where a colon or
// a comma would otherwise end it.
func escapeProperty(s string) string {
	s = escapeAnnotation(s)
	s = strings.ReplaceAll(s, ":", "%3A")
	s = strings.ReplaceAll(s, ",", "%2C")
	return s
}

// documentPath returns the repo-relative path of the document a finding sits
// in: doc when the finding names one, then the document the step came from,
// then the README. A line number means nothing against any other file.
func documentPath(step InstallStep, doc string) string {
	for _, name := range []string{doc, step.doc, step.readme} {
		if name != "" {
			return readmePath(step.dir, name)
		}
	}
	return readmePath(step.dir, "")
}

// readmePath returns the repo-relative README path for annotations, using the
// file name the repository actually has so an annotation is not pinned to a
// README.md that never existed. In a workflow the target is the checkout
// root, so the path is the file name or the subdirectory it sits in.
func readmePath(dir, name string) string {
	if name == "" {
		name = readmeNames[0]
	}
	dir = filepath.ToSlash(filepath.Clean(dir))
	if dir == "." || dir == "" || filepath.IsAbs(dir) {
		return name
	}
	return dir + "/" + name
}

// writeStepSummary appends a markdown results table to the job's step summary
// when the environment provides one, so the run's verdict is readable on the
// workflow page without opening logs.
func writeStepSummary(results []Result) {
	path := os.Getenv("GITHUB_STEP_SUMMARY")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	_, _ = fmt.Fprintln(f, "### kibble: dogfooding your docs")
	_, _ = fmt.Fprintln(f)
	_, _ = fmt.Fprintln(f, "| Repo | Step | Status | Time | Detail |")
	_, _ = fmt.Fprintln(f, "| ---- | ---- | ------ | ---- | ------ |")
	for _, r := range printable(results) {
		detail := r.Detail
		if detail == "" {
			detail = r.SmokeLine
		}
		detail = truncate(detail, 80)
		if note := versionNote(r); note != "" {
			detail += " " + note
		}
		_, _ = fmt.Fprintf(f, "| %s | %s | %s | %s | %s |\n",
			r.Step.Repo, r.Step.Kind, statusBadge(r.Status),
			r.Duration.Round(time.Second), escapeMarkdown(detail))
	}
	_, _ = fmt.Fprintln(f)
	for _, line := range leftOutLines(results) {
		_, _ = fmt.Fprintf(f, "%s\n\n", escapeMarkdown(printableText(line, true)))
	}
}

// escapeMarkdown escapes the characters that would let a tool's output or a
// document's text become a link, an image, markup, or a new table cell in the
// job summary.
func escapeMarkdown(s string) string {
	return markdownEscaper.Replace(s)
}

// markdownEscaper backs [escapeMarkdown].
var markdownEscaper = strings.NewReplacer(
	`\`, `\\`, "`", "\\`", "|", `\|`, "[", `\[`, "]", `\]`, "*", `\*`, "_", `\_`,
	"&", "&amp;", "<", "&lt;", ">", "&gt;", "\r", " ", "\n", " ")

// statusBadge returns a status with the emoji GitHub renders in summaries,
// so the verdict reads at a glance.
func statusBadge(s Status) string {
	switch s {
	case StatusVerified, StatusBuilt:
		return "✅ " + string(s)
	case StatusFail:
		return "❌ " + string(s)
	case StatusDrift, StatusError, StatusTimeout, StatusBlocked:
		return "⚠️ " + string(s)
	default:
		return "⏭️ " + string(s)
	}
}
