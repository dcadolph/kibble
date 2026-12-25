package main

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/dcadolph/kibble/internal/checkout"
	"github.com/dcadolph/kibble/internal/evidence"
	kplan "github.com/dcadolph/kibble/internal/plan"
	"github.com/dcadolph/kibble/internal/shell"
)

var (
	// reRequireStack captures the files Node lists as having required a module
	// it could not find, nearest first.
	reRequireStack = regexp.MustCompile(`(?m)^\s*Require stack:\s*\n((?:\s*- .+(?:\n|$))+)`)
	// scriptExtensions are the source files whose imports can show that a
	// project itself needs a module.
	scriptExtensions = map[string]bool{".py": true, ".js": true, ".cjs": true, ".mjs": true, ".ts": true}
)

// readsOwnConfig says how a failing line read the checkout's own config, and
// is empty when it did not or when that is not proven. mkdocs' guides tell the
// reader to run `mkdocs build` in their own project. At the top of MkDocs'
// checkout the line builds MkDocs' website instead, whose mkdocs.yml needs
// extensions a plain install does not bring, so the missing module says
// nothing about the document. The proof is either Node's require stack naming
// the config or the config naming the module. The failure stands when the
// document itself named the module or cloned the repository, when the missing
// module is the tool's own package, and, when only the config's text is the
// proof, when the project's source imports the module, since the tool may then
// have shipped without a dependency it needs.
func readsOwnConfig(run *exampleRun, plan *kplan.Plan, step, line int, bins map[string]bool) string {
	l := run.Steps[step].Lines[line]
	if l.sig != evidence.MissingModule || l.cwd != sessionRepoDir || changesDir(l.Cmd) || plan.Dir == "" {
		return ""
	}
	bin, _ := kplan.InvokedBinary(l.Cmd, bins)
	module := evidence.Subject(l.sig, l.sigLine)
	if bin == "" || module == "" || samePackage(module, bin) || samePackage(module, plan.Repo) ||
		namesModule(l.Cmd, module) || step < len(plan.Steps) && plan.Steps[step].ClonedSelf {
		return ""
	}
	wrote, named := documentWrites(run, plan, step, line, module)
	if named {
		return ""
	}
	names, kept := configNames(bin), checkout.Tracked(plan.Dir)
	stack := requireStack(l.output)
	for _, name := range names {
		if !kept.Files[name] || wrote[name] {
			continue
		}
		if stack[path.Join(sessionRepoDir, name)] {
			return fmt.Sprintf("read the checkout's own %s, which loads %s", name, module)
		}
		body, err := os.ReadFile(filepath.Join(plan.Dir, name))
		if err != nil || !namesModule(withoutCommentLines(name, string(body)), module) {
			continue
		}
		if !importsModule(plan.Dir, kept, names, module) {
			return fmt.Sprintf("read the checkout's own %s, which needs %s", name, module)
		}
	}
	return ""
}

// configNames returns the names a tool's own config file goes by.
func configNames(tool string) []string {
	var out []string
	for _, ext := range []string{"yml", "yaml", "toml", "json", "ini", "cfg"} {
		out = append(out, tool+"."+ext, "."+tool+"."+ext)
	}
	for _, ext := range []string{"js", "cjs", "mjs", "ts", "cts", "mts"} {
		out = append(out, tool+".config."+ext)
	}
	out = append(out, "."+tool+"rc")
	for _, ext := range []string{"js", "cjs", "mjs", "json", "yml", "yaml", "toml"} {
		out = append(out, "."+tool+"rc."+ext)
	}
	return out
}

// documentWrite is one line of a document that wrote files.
type documentWrite struct {
	// Cmd is the line in full, with the body of any file it writes.
	Cmd string
	// Files are the absolute paths it wrote.
	Files []string
}

// writtenBefore returns what earlier lines of the same document wrote. Only a
// line that passed counts, since no other is known to have written its file.
func writtenBefore(run *exampleRun, plan *kplan.Plan, step, line int) []documentWrite {
	var out []documentWrite
	for si := 0; si <= step; si++ {
		if run.Steps[si].Doc != run.Steps[step].Doc {
			continue
		}
		for li, l := range run.Steps[si].Lines {
			if si == step && li >= line {
				break
			}
			if l.Status != StatusVerified {
				continue
			}
			// The plan's line holds a heredoc's body, which the result drops.
			full := kplan.PlanLine{Cmd: l.Cmd}
			if si < len(plan.Steps) && li < len(plan.Steps[si].Lines) {
				full = plan.Steps[si].Lines[li]
			}
			files := append(shell.Writes(full.Cmd), full.Creates...)
			if full.File != "" {
				files = append(files, full.File)
			}
			if len(files) == 0 {
				continue
			}
			for i, f := range files {
				if !path.IsAbs(f) {
					f = path.Join(l.cwd, f)
				}
				files[i] = path.Clean(f)
			}
			out = append(out, documentWrite{Cmd: full.Cmd, Files: files})
		}
	}
	return out
}

// documentWrites returns the files at the top of the checkout that earlier
// lines of the same document wrote, and whether anything those lines wrote
// names the module.
func documentWrites(run *exampleRun, plan *kplan.Plan, step, line int, module string) (map[string]bool, bool) {
	wrote := map[string]bool{}
	for _, w := range writtenBefore(run, plan, step, line) {
		if namesModule(w.Cmd, module) {
			return wrote, true
		}
		for _, f := range w.Files {
			if dir, name := path.Split(f); path.Clean(dir) == sessionRepoDir {
				wrote[name] = true
			}
		}
	}
	return wrote, false
}

// requireStack returns the files Node lists under "Require stack:".
func requireStack(output string) map[string]bool {
	files := map[string]bool{}
	for _, m := range reRequireStack.FindAllStringSubmatch(stripANSI(output), -1) {
		for _, ln := range strings.Split(m[1], "\n") {
			files[strings.TrimPrefix(strings.TrimSpace(ln), "- ")] = true
		}
	}
	return files
}

// namesModule reports whether text names a module as a whole token or as the
// start of a dotted or slashed one, so pymdownx.highlight names pymdownx and
// pymdownx2 does not.
func namesModule(text, module string) bool {
	return slices.ContainsFunc(strings.FieldsFunc(text, func(r rune) bool {
		return !strings.ContainsRune("_-@./", r) && (r < '0' || r > '9') && (r < 'A' || r > 'Z') &&
			(r < 'a' || r > 'z')
	}), func(token string) bool {
		rest, ok := strings.CutPrefix(token, module)
		return ok && (rest == "" || rest[0] == '.' || rest[0] == '/')
	})
}

// withoutCommentLines drops the lines of a config that hold only a comment, by
// the marker its format uses.
func withoutCommentLines(name, body string) string {
	marker := "#"
	if ext := path.Ext(name); strings.HasSuffix(ext, "js") || strings.HasSuffix(ext, "ts") || ext == ".json" {
		marker = "//"
	}
	return strings.Join(slices.DeleteFunc(strings.Split(body, "\n"), func(ln string) bool {
		return strings.HasPrefix(strings.TrimSpace(ln), marker)
	}), "\n")
}

// moduleImports returns what matches a Python and a JavaScript import of a
// module, its submodules included.
func moduleImports(module string) (python, node *regexp.Regexp) {
	name := regexp.QuoteMeta(module)
	python = regexp.MustCompile(`(?m)^\s*(?:from\s+` + name + `(?:\.[\w.]+)?\s+import\b|` +
		`import\s+(?:[^#\n]*,\s*)?` + name + `(?:[.,;\s]|$))`)
	node = regexp.MustCompile(`(?:\brequire\s*\(|\bfrom|\bimport\s*\(?)\s*['"]` + name + `(?:/[^'"\n]*)?['"]`)
	return python, node
}

// importsModule reports whether any script the checkout tracks, other than the
// tool's config files at its top, imports or requires a module.
func importsModule(dir string, kept checkout.Set, configs []string, module string) bool {
	python, node := moduleImports(module)
	for f := range kept.Files {
		ext := strings.ToLower(path.Ext(f))
		if !scriptExtensions[ext] || slices.Contains(configs, f) {
			continue
		}
		body, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f)))
		if err != nil {
			continue
		}
		if ext == ".py" && python.Match(body) || ext != ".py" && node.Match(body) {
			return true
		}
	}
	return false
}

// samePackage reports whether two names are one package's, reading case,
// hyphens, underscores, and dots alike as registries do.
func samePackage(a, b string) bool {
	norm := strings.NewReplacer("_", "-", ".", "-")
	return strings.EqualFold(norm.Replace(a), norm.Replace(b))
}
