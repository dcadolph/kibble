package plan

import (
	"bytes"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/dcadolph/kibble/internal/checkout"
)

// Whether an all-caps word is a real name is a question the project's own
// source answers. `pipx environment --value PIPX_HOME` asks for a variable
// pipx reads, and the source that reads it spells the same name.

// sourceExtensions are the extensions of files that hold program source.
var sourceExtensions = map[string]bool{
	".py": true, ".pyi": true, ".go": true, ".rs": true, ".js": true, ".mjs": true, ".cjs": true,
	".jsx": true, ".ts": true, ".mts": true, ".cts": true, ".tsx": true, ".c": true, ".h": true,
	".cc": true, ".cpp": true, ".cxx": true, ".hpp": true, ".java": true, ".kt": true,
	".scala": true, ".swift": true, ".rb": true, ".php": true, ".pl": true, ".pm": true,
	".lua": true, ".cs": true, ".fs": true, ".zig": true, ".ex": true, ".exs": true, ".hs": true,
	".ml": true, ".nim": true, ".cr": true, ".dart": true, ".sh": true, ".bash": true,
	".zsh": true, ".fish": true, ".ps1": true,
}

// nonSourceDirs are directories whose files are not the program: its history,
// its documents, its tests, and other projects' code.
var nonSourceDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "third_party": true,
	"doc": true, "docs": true, "docs_src": true, "documentation": true, "website": true,
	"example": true, "examples": true, "test": true, "tests": true, "testing": true,
	"testdata": true, "__tests__": true, "spec": true, "specs": true, "e2e": true,
	"fixtures": true,
}

// reTestFile matches a test's file name by the conventions of the languages
// that keep tests beside the source.
var reTestFile = regexp.MustCompile(`^(test_.*|conftest)\.py$|[_.-](test|tests|spec)\.[a-z]+$|Tests?\.[a-z]+$`)

const (
	// maxSourceFiles caps how many files one scan reads.
	maxSourceFiles = 20000
	// maxSourceBytes caps the size of a file worth reading, since a larger one
	// is generated or bundled.
	maxSourceBytes = 2 << 20
)

// isSource reports whether a file holds program source: by its extension, or
// for a file with none, by a line naming its interpreter.
func isSource(name string, body []byte) bool {
	if ext := strings.ToLower(filepath.Ext(name)); ext != "" {
		return sourceExtensions[ext]
	}
	return bytes.HasPrefix(body, []byte("#!"))
}

// sourceNames returns every whole word in a checkout's source that starts with
// one of the prefixes, leaving out documents and tests.
func sourceNames(dir string, prefixes []string) map[string]bool {
	names := map[string]bool{}
	if dir == "" || len(prefixes) == 0 {
		return names
	}
	quoted := make([]string, len(prefixes))
	for i, p := range prefixes {
		quoted[i] = regexp.QuoteMeta(p)
	}
	re := regexp.MustCompile(`\b(?:` + strings.Join(quoted, "|") + `)\w+\b`)
	count := 0
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != dir && nonSourceDirs[strings.ToLower(d.Name())] {
				return filepath.SkipDir
			}
			return nil
		}
		ext := strings.ToLower(filepath.Ext(d.Name()))
		if !d.Type().IsRegular() || ext != "" && !sourceExtensions[ext] || reTestFile.MatchString(d.Name()) {
			return nil
		}
		if info, ierr := d.Info(); ierr != nil || info.Size() > maxSourceBytes {
			return nil
		}
		if count++; count > maxSourceFiles {
			return filepath.SkipAll
		}
		rel, rerr := filepath.Rel(dir, path)
		if rerr != nil {
			return nil
		}
		body, rerr := checkout.ReadFile(dir, rel)
		if rerr != nil || !isSource(d.Name(), body) {
			return nil
		}
		for _, name := range re.FindAll(body, -1) {
			names[string(name)] = true
		}
		return nil
	})
	return names
}

// settingPrefix returns the prefix a tool's own variables carry: its name in
// capitals and an underscore, as PIPX_ is for pipx.
func settingPrefix(tool string) string {
	if tool == "" {
		return ""
	}
	return strings.NewReplacer("-", "_", ".", "_").Replace(strings.ToUpper(tool)) + "_"
}

// namesOwnSetting reports whether an all-caps word is a name the project
// itself defines rather than a slot: it carries the tool's own prefix, and the
// project's source spells it exactly. Both are needed. The prefix alone would
// pass a synopsis such as PIPX_PACKAGE, and the source alone would pass a
// common word such as PACKAGE.
func (pl *planner) namesOwnSetting(tok string) bool {
	tools := append([]string{pl.plan.Repo}, pl.plan.Binaries...)
	var prefixes []string
	own := false
	for _, tool := range tools {
		if p := settingPrefix(tool); p != "" {
			prefixes = append(prefixes, p)
			own = own || strings.HasPrefix(tok, p) && tok != p
		}
	}
	if !own {
		return false
	}
	if pl.sourceNames == nil {
		pl.sourceNames = sourceNames(pl.dir, prefixes)
	}
	return pl.sourceNames[tok]
}
