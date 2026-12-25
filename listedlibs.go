package main

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/dcadolph/kibble/internal/docblock"
	"github.com/dcadolph/kibble/internal/evidence"
)

// A build that fails for want of a system library the same page installs. The
// page holds the answer, so the failure is not the document being wrong, though
// a reader who follows only the failing command's own section still meets it.
// hurl's Cargo section never mentions libclang, and its list of packages for
// building from source does.

// packageCommand is one system package install a document shows.
type packageCommand struct {
	// Packages are the package names as the command writes them.
	Packages []string
	// Heading is the text of the nearest heading above the command.
	Heading string
	// Section numbers that heading in document order.
	Section int
}

var (
	// rePackageCommand matches a system package manager's install and captures
	// what follows the verb.
	rePackageCommand = regexp.MustCompile(`\b(?:apt-get|apt|dnf|yum|pacman|apk|zypper|brew)` +
		`(?:\s+-\S+)*\s+(?:install|add|in|-S[a-z]*)\s+(.*)`)
	// reMissingLibrary matches a build naming a library it cannot find:
	// bindgen, the linker in two wordings, and pkg-config in two.
	reMissingLibrary = regexp.MustCompile(`Unable to find (libclang)\b` +
		`|(?:cannot find|unable to find library) -l([\w.+-]+)` +
		`|Package '?([\w.+-]+)'? was not found` +
		`|No package '([\w.+-]+)' found`)
	// reLibraryVersion matches the version digits that end a package name, such
	// as the -14 of libclang-14 or the 2 of libxml2.
	reLibraryVersion = regexp.MustCompile(`[-@.]?\d+(?:\.\d+)*$`)
	// rePackagePin matches the version or architecture a package request adds
	// to the name.
	rePackagePin = regexp.MustCompile(`[=:<>].*$`)
)

// packageCommands returns the system package installs a document's code shows,
// in blocks and in inline spans. Prose alone installs nothing.
func packageCommands(blocks []docblock.Block) []packageCommand {
	var out []packageCommand
	for _, b := range blocks {
		for _, logical := range docblock.LogicalLines(b.Lines) {
			if names := packagesInstalled(docblock.Flatten(logical)); len(names) > 0 {
				out = append(out, packageCommand{Packages: names, Heading: b.Heading, Section: b.Section})
			}
		}
	}
	return out
}

// packagesInstalled returns the packages a line's system package installs name.
func packagesInstalled(line string) []string {
	var out []string
	for _, seg := range splitSegments(stripComment(line)) {
		m := rePackageCommand.FindStringSubmatch(seg)
		if m == nil {
			continue
		}
		for _, f := range strings.Fields(m[1]) {
			f = rePackagePin.ReplaceAllString(strings.Trim(f, "\"'`"), "")
			if f != "" && !strings.HasPrefix(f, "-") {
				out = append(out, f)
			}
		}
	}
	return out
}

// libraryName reduces a library or package name to what the two are compared
// by: lowercase, without a leading lib, a trailing -dev or -devel, or version
// digits. OpenSSL is one project whose two libraries and package go by three
// names, the only alias there is a case for.
func libraryName(name string) string {
	name = strings.TrimPrefix(strings.ToLower(name), "lib")
	name = strings.TrimSuffix(strings.TrimSuffix(name, "-devel"), "-dev")
	name = reLibraryVersion.ReplaceAllString(name, "")
	if name == "ssl" || name == "crypto" {
		return "openssl"
	}
	return name
}

// missingLibraries returns the libraries a build's output says it cannot find,
// each once and in the order named.
func missingLibraries(out string) []string {
	var libs []string
	for _, m := range reMissingLibrary.FindAllStringSubmatch(out, -1) {
		lib := m[1] + m[3] + m[4]
		if m[2] != "" {
			lib = "lib" + m[2]
		}
		if !slices.Contains(libs, lib) {
			libs = append(libs, lib)
		}
	}
	return libs
}

// installsLibrary reports whether any of the packages provides the library.
func installsLibrary(packages []string, lib string) bool {
	want := libraryName(lib)
	return want != "" && slices.ContainsFunc(packages, func(p string) bool { return libraryName(p) == want })
}

// listedLibrary blocks a failed build whose output names a library its own
// document installs with a system package command. Every library the output
// names must be listed, since one the page never mentions is the document's
// own hole. When the recipe itself ran the package command, the listed package
// did not cure the build, and the result stands.
func listedLibrary(res Result, step InstallStep, tail []string) Result {
	switch res.sig {
	case "", evidence.BuildError, evidence.Crash, evidence.Loader:
	default:
		// Any other signature is an error of its own, which a library in the
		// same output does not explain.
		return res
	}
	libs := missingLibraries(strings.Join(tail, "\n"))
	if len(libs) == 0 {
		return res
	}
	var ran []string
	for _, l := range append([]string{step.Raw}, step.Block...) {
		ran = append(ran, packagesInstalled(l)...)
	}
	var from packageCommand
	for i, lib := range libs {
		at := slices.IndexFunc(step.listed, func(c packageCommand) bool { return installsLibrary(c.Packages, lib) })
		if at < 0 || installsLibrary(ran, lib) {
			return res
		}
		if i == 0 {
			from = step.listed[at]
		}
	}
	where := ""
	if from.Heading != "" {
		where = fmt.Sprintf(" under %q", from.Heading)
	}
	if from.Section != step.section {
		where += " and not beside this command"
	}
	res.Status, res.Reason = StatusBlocked, ReasonMissingDependency
	res.Detail = fmt.Sprintf("needs %s, which these docs install%s: %s", libs[0], where, res.Detail)
	return res
}
