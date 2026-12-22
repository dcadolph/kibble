package main

import (
	"regexp"
	"strings"
)

// pip and uv exit 0 when a package does not provide an extra the line asked
// for. They install the package without it and print one warning, so the exit
// says the line worked and the output says part of it did not.

// missingExtraDetail opens the detail of a line that installed its package
// without an extra it named.
const missingExtraDetail = "installed the package without an extra the line asks for: "

// reMissingExtra matches the warning pip and uv print for an extra a package
// does not provide, capturing the package and the extra. pip says
// `pycowsay 0.0.0.2 does not provide the extra 'nope'`, and uv says that the
// package `pycowsay==0.0.0.2` does not have an extra named `nope`.
var reMissingExtra = regexp.MustCompile("(?i)([a-z0-9][\\w.-]*)(?:==| )\\d[^\\s`]*`? does not " +
	"(?:provide the extra|have an extra named) ['`\"]([\\w.-]+)['`\"]")

// reNamedExtras matches a package request with extras in a line, capturing the
// package and the extras.
var reNamedExtras = regexp.MustCompile(`([\w./-]+)\[([^\[\]]+)\]`)

// missingExtra returns the warning in a line's output that says a package does
// not provide an extra the line itself names, or empty when there is none. A
// warning about another package is that package's dependency metadata and says
// nothing about the line. A local project is named by its path, so for one the
// extra alone decides.
func missingExtra(cmd, output string) string {
	for _, line := range strings.Split(output, "\n") {
		m := reMissingExtra.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		for _, req := range reNamedExtras.FindAllStringSubmatch(cmd, -1) {
			local := strings.HasPrefix(req[1], ".") || strings.Contains(req[1], "/")
			if !local && normalizeName(req[1]) != normalizeName(m[1]) {
				continue
			}
			for _, extra := range strings.Split(req[2], ",") {
				if normalizeName(extra) == normalizeName(m[2]) {
					return strings.TrimSpace(line)
				}
			}
		}
	}
	return ""
}
