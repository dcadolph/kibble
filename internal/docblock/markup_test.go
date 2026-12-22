package docblock

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
)

// TestHasPlaceholderMarkup checks that the brackets of paired console markup
// read as written, and that a bracket with no closing tag stays a slot.
func TestHasPlaceholderMarkup(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Line       string
		WantResult bool
	}{ // Test 0: Lines from a README that documents markup.
		{Line: `rich "Hello [b]World[/b]!" --rule`},
		{Line: `rich "Hello [b]World[/b]!" --rule --rule-style "red"`},
		{Line: `rich "Hello [b]World[/b]!" --rule --rule-style "red" --rule-char "="`},
		{Line: `rich "Hello, [bold magenta]World[/]!" --print`},
		{Line: `rich "Hello, [b]World[/b]!" --print --style "on blue"`},
		// Test 5: The rest of them.
		{Line: `rich "Hello [b]World[/b]!" --print --center`},
		{Line: `rich "Hello [b]World[/b]!" -p -c --padding 3 --style "on blue"`},
		{Line: `rich "Hello, [b]World[/b]!" -p -a heavy`},
		// Test 8: Nested tags, single quotes, and any command.
		{Line: `rich "[bold][red]x[/red][/bold]"`},
		{Line: `rich "[bold][red]x[/][/]"`},
		{Line: `tool --text='[b]x[/b]'`},
		// Test 11: A bracket with no closing tag is a slot.
		{Line: `rich "Hello [name]!"`, WantResult: true},
		{Line: `rich "[b]World"`, WantResult: true},
		{Line: `rich "World[/b] [b]"`, WantResult: true},
		{Line: `rich "[b]Hello [name][/b]"`, WantResult: true},
		{Line: `rich "[b]Hello[/i]"`, WantResult: true},
		// Test 16: A stand-in style is a slot even when it is closed.
		{Line: `rich "[STYLE]text[/STYLE]"`, WantResult: true},
		{Line: `rich "[style]text[/style]"`, WantResult: true},
		{Line: `rich "[b]Hello [name][/]"`, WantResult: true},
		// Test 19: Tags outside quotes, or in two words, are not markup.
		{Line: `rich [b]World[/b]`, WantResult: true},
		{Line: `rich "[b]World" "x[/b]"`, WantResult: true},
		{Line: `rich [b]"World"[/b]`, WantResult: true},
		{Line: `tool [options]`, WantResult: true},
		// Test 23: The rest of a line with markup is still searched.
		{Line: `rich "[b]x[/b]" <file>`, WantResult: true},
		{Line: `rich "[b]x[/b]`, WantResult: true},
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if diff := cmp.Diff(test.WantResult, HasPlaceholder(test.Line)); diff != "" {
				t.Errorf("HasPlaceholder(%q) mismatch (-want +got):\n%s", test.Line, diff)
			}
		})
	}
}
