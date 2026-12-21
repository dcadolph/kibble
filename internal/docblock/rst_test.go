package docblock

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"
)

// rstBlock is the part of a Block the reStructuredText tests check.
type rstBlock struct {
	// Lang is the block's language.
	Lang string
	// Line is the source line the block's content starts on.
	Line int
	// Heading is the section the block sits under.
	Heading string
	// Lines are the block's lines.
	Lines []string
}

// TestFromRST checks that a reStructuredText document reads, through
// CodeBlocks, as the code blocks a reader sees, on the lines they sit on.
func TestFromRST(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Src        string
		WantBlocks []rstBlock
	}{{ // Test 0: a console code-block under an underlined title.
		Src: "Install\n=======\n\n.. code-block:: console\n\n    $ brew install pipx\n" +
			"    $ pipx ensurepath\n\nMore text.\n",
		WantBlocks: []rstBlock{{
			Lang: "console", Line: 6, Heading: "Install",
			Lines: []string{"$ brew install pipx", "$ pipx ensurepath"},
		}},
	}, { // Test 1: options are dropped and an overlined title is read.
		Src: "*******\n Usage\n*******\n\n.. code-block:: bash\n   :caption: Run it\n\n" +
			"   tool run\n",
		WantBlocks: []rstBlock{{Lang: "bash", Line: 8, Heading: "Usage", Lines: []string{"tool run"}}},
	}, { // Test 2: a nested code-block inside a warning keeps its own indent rule.
		Src: ".. warning::\n\n    If that fails, use a venv:\n\n    .. code-block:: console\n\n" +
			"        $ python3 -m venv v\n        $ v/bin/pip install tool\n\nAfter.\n",
		WantBlocks: []rstBlock{{
			Lang: "console", Line: 7,
			Lines: []string{"$ python3 -m venv v", "$ v/bin/pip install tool"},
		}},
	}, { // Test 3: a literal block with a prompt is a console block.
		Src:        "Install it::\n\n    $ pip install tool\n\nDone.\n",
		WantBlocks: []rstBlock{{Lang: "console", Line: 3, Lines: []string{"$ pip install tool"}}},
	}, { // Test 4: a literal block with no prompt is not read.
		Src: "The output looks like this::\n\n    Installed tool 1.0\n    done\n",
	}, { // Test 5: a comment and its body are not read.
		Src: ".. this is a comment\n    rm -rf /\n\nText.\n",
	}, { // Test 6: indented prose is not an indented code block.
		Src: "Term\n    A definition that\n    goes on.\n\n    A block quote.\n",
	}, { // Test 7: a python code-block keeps its language, as a Markdown fence does.
		Src:        ".. code-block:: python\n\n    import tool\n",
		WantBlocks: []rstBlock{{Lang: "python", Line: 3, Lines: []string{"import tool"}}},
	}, { // Test 8: a block at the end of the file with no blank line after it closes.
		Src:        ".. code-block:: console\n\n    $ tool --version",
		WantBlocks: []rstBlock{{Lang: "console", Line: 3, Lines: []string{"$ tool --version"}}},
	}, { // Test 9: a tab's label is kept as the block's intro text.
		Src:        ".. tab:: Linux\n\n    .. code-block:: console\n\n        $ apt install tool\n",
		WantBlocks: []rstBlock{{Lang: "console", Line: 5, Lines: []string{"$ apt install tool"}}},
	}, { // Test 10: prose opening with a fence marker stays prose.
		Src:        "```\n\n.. code-block:: console\n\n    $ tool\n",
		WantBlocks: []rstBlock{{Lang: "console", Line: 5, Lines: []string{"$ tool"}}},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			var got []rstBlock
			for _, b := range CodeBlocks(FromRST(test.Src)) {
				if b.Span {
					continue
				}
				// CodeBlocks can end a fence's lines with an empty one, for
				// Markdown as for converted text, and the planner drops it.
				lines := b.Lines
				for len(lines) > 0 && lines[len(lines)-1] == "" {
					lines = lines[:len(lines)-1]
				}
				got = append(got, rstBlock{Lang: b.Lang, Line: b.Line, Heading: b.Heading, Lines: lines})
			}
			if diff := cmp.Diff(test.WantBlocks, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("blocks mismatch (-want +got):\n%s\nconverted:\n%s", diff, FromRST(test.Src))
			}
		})
	}
}

// TestFromRSTKeepsLines checks that conversion keeps every line where it was
// when each block has a blank line after it.
func TestFromRSTKeepsLines(t *testing.T) {
	t.Parallel()
	src := "Title\n=====\n\n.. code-block:: console\n\n    $ a\n\nText::\n\n    $ b\n\n.. note::\n\n    c\n"
	got := strings.Count(FromRST(src), "\n")
	if want := strings.Count(src, "\n"); got != want {
		t.Errorf("line count %d, want %d:\n%s", got, want, FromRST(src))
	}
}

// TestIsRST checks the reStructuredText name test.
func TestIsRST(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Name string
		Want bool
	}{{ // Test 0: a lowercase extension.
		Name: "docs/install.rst", Want: true,
	}, { // Test 1: an uppercase extension.
		Name: "README.RST", Want: true,
	}, { // Test 2: Markdown.
		Name: "README.md", Want: false,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := IsRST(test.Name); got != test.Want {
				t.Errorf("IsRST(%q) = %v, want %v", test.Name, got, test.Want)
			}
		})
	}
}
