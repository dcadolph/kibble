package plan

import (
	"regexp"
	"slices"
	"strings"

	"github.com/dcadolph/kibble/internal/docblock"
)

var (
	// reRCAppend matches a line that appends one quoted line to a shell
	// startup file in the home directory, capturing the quoted argument.
	reRCAppend = regexp.MustCompile(`^echo\s+('[^']*'|"(?:[^"\\]|\\.)*")\s*>>\s*` +
		`(?:~|\$HOME|\$\{HOME\})/\.(?:bashrc|bash_profile|bash_login|profile|zshrc|zprofile|zshenv)$`)
	// reRCEnv matches appended text that sets the environment: an export of a
	// variable, alone or after a test, or an eval.
	reRCEnv = regexp.MustCompile(`(?:^|[\s;&|])export\s+[A-Za-z_][A-Za-z0-9_]*=|^\s*['"]?\s*eval\s`)
)

// shellRCLines returns the quoted arguments of the lines a document appends
// to a shell startup file to set the environment, such as pyenv's PATH and
// init lines, in document order and once each. A reader's next shell runs
// them, so the session applies them too: without them a tool installed into
// a directory of its own is never on PATH.
func shellRCLines(markdown string) []string {
	var out []string
	for _, block := range docblock.CodeBlocks(markdown) {
		if block.Span || !docblock.ShellLangs[block.Lang] {
			continue
		}
		for _, ln := range docblock.LogicalLines(docblock.PrepareLines(block.Lines)) {
			flat := strings.TrimSpace(docblock.Flatten(ln))
			m := reRCAppend.FindStringSubmatch(flat)
			if m == nil || docblock.HasPlaceholder(flat) || !reRCEnv.MatchString(m[1][1:len(m[1])-1]) {
				continue
			}
			if !slices.Contains(out, m[1]) {
				out = append(out, m[1])
			}
		}
	}
	return out
}
