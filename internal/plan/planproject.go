package plan

import (
	"strings"

	"github.com/dcadolph/kibble/internal/docblock"
	"github.com/dcadolph/kibble/internal/shell"
)

// projectCreators maps each command that scaffolds a new project to the verbs
// that make it do so. A document that opens on one of them is a tutorial for a
// reader starting from an empty directory, not one working in this checkout.
var projectCreators = map[string][]string{
	"uv": {"init"}, "cargo": {"new", "init"}, "poetry": {"new", "init"},
	"npm": {"init", "create"}, "pnpm": {"init", "create"}, "yarn": {"init", "create"},
	"bun": {"init", "create"},
}

// createsProject reports whether a command scaffolds a new project: a
// projectCreators verb, `go mod init`, or an npx create- package.
func createsProject(c shell.Cmd) bool {
	words := c.Words
	if len(words) < 2 {
		return false
	}
	name, args := words[0], words[1:]
	switch name {
	case "go":
		return len(args) >= 2 && args[0] == "mod" && args[1] == "init"
	case "npx":
		for _, w := range args {
			if !strings.HasPrefix(w, "-") {
				return strings.HasPrefix(w, "create-")
			}
		}
		return false
	}
	verbs, ok := projectCreators[name]
	if !ok {
		return false
	}
	for _, w := range args {
		if !strings.HasPrefix(w, "-") {
			for _, v := range verbs {
				if w == v {
					return true
				}
			}
			return false
		}
	}
	return false
}

// startsProject reports whether the document's first runnable block creates a
// project. The block is found the way the planner walks blocks: shell blocks
// only, file blocks and clone recipes passed over, install lines removed. A
// block that only installs packages is passed over too, since it does nothing
// to the working directory. A document like that runs in an empty directory.
// Run in the checkout, typer's packaging tutorial and goreleaser's quick start
// each met the repository's own project instead of the one they create.
func startsProject(markdown string, rec *Recognizer) bool {
	for _, block := range docblock.CodeBlocks(markdown) {
		if block.Span || !docblock.ShellLangs[block.Lang] {
			continue
		}
		if fileTitle(block.Title) != "" || proseFile(block) != "" {
			continue
		}
		if path, _ := fileBodyBlock(block); path != "" {
			continue
		}
		lines := docblock.LogicalLines(docblock.PrepareLines(block.Lines))
		var kept []string
		clones := false
		for _, ln := range lines {
			flat := strings.TrimSpace(docblock.Flatten(ln))
			if rec.clones(flat) {
				clones = true
				break
			}
			if flat == "" || strings.HasPrefix(flat, "#") || rec.installs(flat) {
				continue
			}
			kept = append(kept, flat)
		}
		if clones || len(kept) == 0 || packageManagerOnly(kept) {
			continue
		}
		for _, flat := range kept {
			parsed, ok := shell.Parse(flat)
			if !ok {
				continue
			}
			for _, c := range parsed.Cmds {
				if createsProject(shell.Invoked(c)) {
					return true
				}
			}
		}
		return false
	}
	return false
}
