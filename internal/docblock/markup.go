package docblock

import (
	"regexp"
	"slices"
	"strings"

	"github.com/dcadolph/kibble/internal/shell"
)

// Console markup, as in `rich "Hello [b]World[/b]!"`, writes styles in square
// brackets the reader types as written. The closing tag tells it apart from a
// slot, which has none.

// reMarkupTag matches one square-bracketed tag, capturing the slash of a
// closing tag and the style it names.
var reMarkupTag = regexp.MustCompile(`\[(/?)([^\[\]]*)\]`)

// standInStyles are words that name the slot for a style rather than a style.
var standInStyles = map[string]bool{
	"style": true, "color": true, "colour": true, "tag": true, "name": true,
}

// markupTag is one tag of console markup.
type markupTag struct {
	// style is the text between the brackets, without a closing slash.
	style string
	// start is the offset of the opening bracket.
	start int
	// end is the offset of the closing bracket.
	end int
}

// literal reports whether the tag names a real style rather than a slot.
func (m markupTag) literal() bool {
	return !allCaps(m.style) && !standInStyles[strings.ToLower(m.style)]
}

// withoutMarkup blanks the square brackets of every matched pair of markup
// tags inside a quoted argument, so what is left of the line can be searched
// for placeholders. A line no shell parser accepts is returned unchanged.
func withoutMarkup(line string) string {
	if !strings.Contains(line, "[/") {
		return line
	}
	parsed, ok := shell.Parse(line)
	if !ok {
		return line
	}
	b := []byte(line)
	for _, c := range parsed.Cmds {
		for _, span := range c.Spans {
			for _, tag := range pairedTags(line[span.Start:span.End]) {
				b[span.Start+tag.start], b[span.Start+tag.end] = ' ', ' '
			}
		}
	}
	return string(b)
}

// pairedTags returns the opening and closing tags of every matched markup pair
// in a shell word as written. A closing tag matches the latest open tag of the
// same style, and `[/]` matches the latest open tag of any style.
func pairedTags(word string) []markupTag {
	quoted := quotedBytes(word)
	var open, paired []markupTag
	for _, m := range reMarkupTag.FindAllStringSubmatchIndex(word, -1) {
		tag := markupTag{style: word[m[4]:m[5]], start: m[0], end: m[1] - 1}
		if !quoted[tag.start] || !quoted[tag.end] {
			continue
		}
		if closing := m[3] > m[2]; !closing {
			if tag.style != "" {
				open = append(open, tag)
			}
			continue
		}
		at := len(open) - 1
		for tag.style != "" && at >= 0 && open[at].style != tag.style {
			at--
		}
		if at < 0 {
			continue
		}
		if open[at].literal() {
			paired = append(paired, open[at], tag)
		}
		open = slices.Delete(open, at, at+1)
	}
	return paired
}

// quotedBytes reports, for each byte of a shell word as written, whether it
// sits between quotes.
func quotedBytes(word string) []bool {
	out := make([]bool, len(word))
	var quote byte
	for i := 0; i < len(word); i++ {
		c := word[i]
		out[i] = quote != 0
		switch {
		case c == '\\' && quote != '\'':
			if i++; i < len(word) {
				out[i] = quote != 0
			}
		case quote == 0 && (c == '\'' || c == '"'):
			quote = c
		case c == quote:
			quote, out[i] = 0, false
		}
	}
	return out
}
