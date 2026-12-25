package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/dcadolph/kibble/internal/checkout"
	kplan "github.com/dcadolph/kibble/internal/plan"
)

// toolchain is a language ecosystem and the container image that provides it.
type toolchain struct {
	// Name is the ecosystem identifier, such as rust or node.
	Name string
	// Image is the container image providing the ecosystem's tools.
	Image string
}

// toolchains are the ecosystems kibble can provide an image for. A recipe
// whose commands map to none of these runs in the configured default image,
// and a missing command is reported as a skip rather than a failed install.
var toolchains = map[string]toolchain{
	"rust":   {Name: "rust", Image: "rust:1"},
	"node":   {Name: "node", Image: "node:22"},
	"python": {Name: "python", Image: "python:3"},
	"go":     {Name: "go", Image: ""},
}

// sourceBuildImage is the image a source build runs in. It is Debian's own
// build image, with a C and C++ compiler, make, autoconf, automake, libtool,
// pkg-config, git, and the common development libraries, which is the machine
// a configure-and-make README assumes its reader has.
const sourceBuildImage = "buildpack-deps:stable"

// emulatedImage is the linux/amd64 build of sourceBuildImage, named by its
// digest. A release asset built only for amd64 runs in it under emulation on
// a machine of another architecture. The digest, never the tag, is what gets
// pulled, so the native image the tag names stays the one every other step
// runs in.
const emulatedImage = "buildpack-deps@sha256:12b4d0a69e0002629fb1cafcbee44d46724901150c1c48730c80a7c3fc301032"

// emulatedPlatform is the platform an emulated run asks Docker for.
const emulatedPlatform = "linux/amd64"

// emulatedNote labels every result reached under emulation.
const emulatedNote = "emulated amd64"

// pkgKind describes how one package manager installs a documented tool and
// where the binaries it produces land.
type pkgKind struct {
	// Ecosystem is the toolchain whose image provides the package manager.
	Ecosystem string
	// BinDir is the shell expression for the directory installs write to.
	BinDir string
	// Bootstrap is a command that must run before the install, for a manager
	// the base image does not ship.
	Bootstrap string
	// OwnedBins is a shell template that sets own to the absolute paths of the
	// binaries the installed package itself provides, one per line, and sets
	// ownknown to 1 when the manager answered. An answer is authoritative: it
	// covers binaries written outside BinDir, as a user install does, and an
	// empty one means the package owns no binary. Without one, whatever the
	// bin diff finds is taken as the package's.
	OwnedBins string
	// Route is the install route the manager is, in a document's words.
	Route string
}

// pkgKinds are the package managers kibble installs from, keyed by step kind.
// Each runs the documented command verbatim in the image for its ecosystem.
var pkgKinds = map[string]pkgKind{
	"cargo-install": {
		Route:     kplan.RouteCargo,
		Ecosystem: "rust",
		BinDir:    `"${CARGO_HOME:-$HOME/.cargo}/bin"`,
	},
	"npm-install": {
		Route:     kplan.RouteNpm,
		Ecosystem: "node",
		BinDir:    `"$(npm prefix -g)/bin"`,
	},
	"pip-install": {
		Route:     kplan.RoutePip,
		Ecosystem: "python",
		BinDir:    `"/usr/local/bin"`,
		OwnedBins: `if info=$(pip show -f '%s' 2>/dev/null); then
  ownknown=1
  own=$(printf '%%s\n' "$info" |
    awk '/^Location: /{loc=substr($0,11)} /^  .*\/bin\/[^\/]+$/{sub(/^ +/,""); print loc "/" $0}' |
    while IFS= read -r p; do readlink -f "$p"; done)
fi`,
	},
	"pipx-install": {
		Route:     kplan.RoutePipx,
		Ecosystem: "python",
		BinDir:    `"$HOME/.local/bin"`,
		Bootstrap: "pip install --quiet --root-user-action=ignore pipx",
	},
	"uv-install": {
		Route:     kplan.RouteUv,
		Ecosystem: "python",
		BinDir:    `"$HOME/.local/bin"`,
		Bootstrap: uvInstall,
	},
}

// manifestEcosystem maps a repository manifest to the ecosystem it declares.
// It is the fallback signal when a recipe's own commands are inconclusive,
// such as a bare `make install`.
var manifestEcosystem = map[string]string{
	"Cargo.toml":       "rust",
	"package.json":     "node",
	"pyproject.toml":   "python",
	"setup.py":         "python",
	"requirements.txt": "python",
	"go.mod":           "go",
}

// detectToolchain returns the ecosystem a recipe needs, preferring the
// commands the recipe actually runs and falling back to the repository's
// manifests. It reports false when nothing identifies an ecosystem, leaving
// the caller on its configured default image.
func detectToolchain(lines []string, dir string) (toolchain, bool) {
	if name, ok := ecosystemFromCommands(lines); ok {
		return toolchains[name], true
	}
	if name, ok := ecosystemFromManifests(dir); ok {
		return toolchains[name], true
	}
	return toolchain{}, false
}

// ecosystemFromCommands returns the ecosystem most often named by the recipe's
// commands. Ties go to whichever appeared first, so the result does not depend
// on map iteration order.
func ecosystemFromCommands(lines []string) (string, bool) {
	counts := map[string]int{}
	order := map[string]int{}
	seen := 0
	for _, line := range lines {
		for _, cmd := range commandWords(line) {
			name, ok := kplan.CommandEcosystem[cmd]
			if !ok {
				continue
			}
			counts[name]++
			if _, dup := order[name]; !dup {
				order[name] = seen
				seen++
			}
		}
	}
	best, bestCount := "", 0
	for name, n := range counts {
		if n > bestCount || (n == bestCount && order[name] < order[best]) {
			best, bestCount = name, n
		}
	}
	return best, best != ""
}

// ecosystemFromManifests returns the ecosystem declared by the repository's
// manifests, and reports false when they disagree. A Go project carrying a
// package.json for its docs site names two ecosystems and settles neither, so
// the run keeps its default image and the missing tool, if any, is reported
// honestly rather than guessed at.
func ecosystemFromManifests(dir string) (string, bool) {
	if dir == "" {
		return "", false
	}
	found := ""
	for name, eco := range manifestEcosystem {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			continue
		}
		if found != "" && found != eco {
			return "", false
		}
		found = eco
	}
	return found, found != ""
}

// shellOperators separate one simple command from the next.
var shellOperators = []string{"&&", "||", "|", ";", "&"}

// commandWords returns the command name that starts each simple command on a
// line, so `sudo cargo build && npm ci` yields cargo and npm. Leading sudo and
// environment assignments are stripped, since neither names the tool.
func commandWords(line string) []string {
	line = stripComment(line)
	for _, op := range shellOperators {
		line = strings.ReplaceAll(line, op, "\n")
	}
	var out []string
	for _, seg := range strings.Split(line, "\n") {
		fields := strings.Fields(strings.TrimPrefix(strings.TrimSpace(seg), "$ "))
		for len(fields) > 0 {
			word := fields[0]
			if strings.HasPrefix(word, "#") {
				break
			}
			if word == "sudo" || strings.Contains(word, "=") {
				fields = fields[1:]
				continue
			}
			out = append(out, filepath.Base(word))
			break
		}
	}
	return out
}

// missingCommand returns the command name a container reported as missing,
// and whether the output names one. A recipe that fails because the image
// lacks its toolchain is kibble's limitation, not a broken document, so the
// caller reports a skip instead of a failed install.
func missingCommand(out string) (string, bool) {
	for _, line := range strings.Split(out, "\n") {
		// Go's toolchain reports a tool a `go generate` or build directive needs
		// as `exec: "easyjson": executable file not found in $PATH`. That is a
		// missing build tool, not a broken document, the same as a shell's
		// command-not-found.
		if m := reExecNotFound.FindStringSubmatch(line); m != nil {
			return m[1], true
		}
		// A package's own install script may name what it needs rather than
		// letting the shell say it, as fd-find does with "Missing required
		// commands: wget." The shell wording below never appears, so without
		// this the container's gap was reported as the document being broken.
		if m := reRequiredCommand.FindStringSubmatch(line); m != nil {
			// A dot belongs inside a name like python3.11 and not on the end
			// of one, where it is the sentence finishing.
			if name := strings.TrimRight(m[1], "."); name != "" {
				return name, true
			}
		}
		// acme.sh refuses to install without cron and says so as an offer:
		// "Please add '--force' and try install again to go without crontab."
		if m := reWithoutCommand.FindStringSubmatch(line); m != nil {
			return m[1], true
		}
		for _, marker := range []string{": command not found", ": not found"} {
			idx := strings.Index(line, marker)
			if idx < 0 {
				continue
			}
			head := line[:idx]
			if cut := strings.LastIndex(head, ": "); cut >= 0 {
				head = head[cut+2:]
			}
			if name := strings.TrimSpace(head); name != "" {
				return name, true
			}
		}
	}
	return "", false
}

// reExecNotFound matches the Go toolchain reporting a program it tried to run
// is not installed, such as `exec: "easyjson": executable file not found`.
var reExecNotFound = regexp.MustCompile(`exec: "?([^":]+)"?: executable file not found`)

// reRequiredCommand matches an install script naming a program it needs and
// could not find, such as `Missing required commands: wget.` The wording is an
// explicit statement rather than a resemblance, which is what separates it
// from the phrases a tool also uses about its own optional pieces.
var reRequiredCommand = regexp.MustCompile(
	`(?i)missing required commands?:\s*([A-Za-z0-9._+-]+)`)

// reWithoutCommand matches an installer offering to go on without a system
// program the image lacks, which names that program as plainly as a missing
// command list does.
var reWithoutCommand = regexp.MustCompile(`(?i)--force.{0,40}\bwithout (crontab|cron)\b`)

// imagePick is the container image chosen for a step or a session.
type imagePick struct {
	// Name is the image, empty when none can serve the step.
	Name string
	// Blocked says why no image can, and is empty otherwise.
	Blocked string
	// Note says why the image is older than the checkout alone would pick, and
	// is empty otherwise.
	Note string
}

// noted returns res with the pick's note after its detail. A run that never
// reached a result has nothing for the note to explain.
func (p imagePick) noted(res Result) Result {
	if p.Note == "" || res.Status == StatusError {
		return res
	}
	res.Detail = strings.TrimPrefix(res.Detail+"; "+p.Note, "; ")
	return res
}

// supportedPython returns the Python range the checkout at dir and the
// published releases a step installs share, what each of them states, and why
// a published release narrows the pick, empty when none does.
func supportedPython(dir string, published ...publishedRelease) (all pythonRange, stated, note string) {
	all = statedPython(dir)
	var says []string
	if all.Stated != "" {
		says = append(says, "the project states Python "+all.Stated)
	}
	for _, rel := range published {
		r := readPythonRange(rel.Python)
		says = append(says, fmt.Sprintf("%s %s on PyPI states Python %s", rel.Name, rel.Version, r.Stated))
		all.Min = max(all.Min, r.Min)
		if r.Bounded && (!all.Bounded || r.Max < all.Max) {
			all.Max, all.Bounded = r.Max, true
			note = fmt.Sprintf("ran on python:3.%d, the newest Python %s %s supports", r.Max, rel.Name, rel.Version)
		}
	}
	return all, strings.Join(says, " and "), note
}

// pythonImage returns the image a Python step in the checkout at dir runs in.
// A project that states an upper bound on Python, such as aider's
// requires-python ">=3.10,<3.15", gets the newest image the bound allows,
// since the default python:3 tag moves past a supported release and a reader
// on a supported Python would install fine. With no bound it returns the
// default image. When the stated range allows no Python 3 release at all, the
// pick is blocked. published are the releases the step installs from PyPI,
// whose ranges count beside the checkout's: the lowest upper bound wins, and
// ranges with no release in common block the pick.
func pythonImage(dir string, published ...publishedRelease) imagePick {
	if own := statedPython(dir); own.Bounded && own.Max < 0 {
		return imagePick{Blocked: fmt.Sprintf(
			"the project states Python %s, which no Python 3 image satisfies", own.Stated)}
	}
	all, stated, note := supportedPython(dir, published...)
	switch {
	case !all.Bounded:
		return imagePick{Name: toolchains["python"].Image}
	case len(published) > 0 && all.Max < all.Min:
		return imagePick{Blocked: stated + ", which no one Python 3 image satisfies"}
	}
	return imagePick{Name: fmt.Sprintf("python:3.%d", all.Max), Note: note}
}

var (
	// rePyprojectPython matches the requires-python setting of a pyproject.toml.
	rePyprojectPython = regexp.MustCompile(`(?m)^\s*requires-python\s*=\s*["']([^"']+)["']`)
	// reSetupCfgPython matches the python_requires setting of a setup.cfg.
	reSetupCfgPython = regexp.MustCompile(`(?m)^\s*python_requires\s*=\s*(\S[^\n]*)$`)
	// reReadmePython matches a README sentence such as markitdown's "requires
	// Python 3.10 through 3.14".
	reReadmePython = regexp.MustCompile(`(?i)\bPython (3\.\d+) through 3\.(\d+)\b`)
	// rePythonSpec parses one version specifier into its operator and version.
	rePythonSpec = regexp.MustCompile(`^(<=|<|==|~=|>=|>|!=)\s*(\d+)(?:\.(\d+|\*))?(?:\.(\d+|\*))?$`)
)

// pythonRange is a stated range of Python 3 releases.
type pythonRange struct {
	// Stated is the range as written, empty when none is.
	Stated string
	// Min is the lowest Python 3 minor release allowed, 0 when unbounded.
	Min int
	// Max is the highest, meaningful only when Bounded. It is -1 when the
	// range excludes every Python 3 release.
	Max int
	// Bounded reports whether the range has an upper bound.
	Bounded bool
}

// readPythonRange reads a PEP 440 specifier list.
func readPythonRange(spec string) pythonRange {
	r := pythonRange{Stated: strings.TrimSpace(spec), Min: pythonLowerBound(spec)}
	r.Max, r.Bounded = pythonUpperBound(spec)
	return r
}

// statedPython returns the Python range a checkout states. The project's own
// metadata wins over prose: the root pyproject.toml, then setup.cfg, then a
// README sentence naming a first and last release.
func statedPython(dir string) pythonRange {
	if dir == "" {
		return pythonRange{}
	}
	for _, src := range []struct {
		file string
		re   *regexp.Regexp
	}{{"pyproject.toml", rePyprojectPython}, {"setup.cfg", reSetupCfgPython}} {
		b, err := checkout.ReadFile(dir, src.file)
		if err != nil {
			continue
		}
		if m := src.re.FindStringSubmatch(string(b)); m != nil {
			return readPythonRange(m[1])
		}
	}
	text, _, err := readREADME(dir, nil)
	if err != nil {
		return pythonRange{}
	}
	if m := reReadmePython.FindStringSubmatch(text); m != nil {
		last, _ := strconv.Atoi(m[2])
		return pythonRange{
			Stated: m[1] + " through 3." + m[2], Min: pythonLowerBound(">=" + m[1]), Max: last, Bounded: true,
		}
	}
	return pythonRange{}
}

// pythonLowerBound reads a PEP 440 specifier list and returns the lowest
// Python 3 minor release it allows, 0 when it sets none.
func pythonLowerBound(spec string) int {
	low := 0
	for _, part := range strings.Split(spec, ",") {
		m := rePythonSpec.FindStringSubmatch(strings.TrimSpace(part))
		if m == nil || m[2] != "3" {
			continue
		}
		switch m[1] {
		case ">=", ">", "~=", "==":
			if minor, err := strconv.Atoi(m[3]); err == nil {
				low = max(low, minor)
			}
		}
	}
	return low
}

// pythonUpperBound reads a PEP 440 specifier list and returns the highest
// Python 3 minor release it allows, and whether it bounds Python 3 at all.
// The compatible-release form ~=3.12 allows every later 3.x and so bounds
// nothing, while ~=3.12.0 stops at 3.12. Lower bounds and exclusions are
// ignored: the newest allowed image is the one picked, and python:3.N for an
// allowed N always exists.
func pythonUpperBound(spec string) (int, bool) {
	maxMinor, bounded := 0, false
	limit := func(n int) {
		if !bounded || n < maxMinor {
			maxMinor = n
		}
		bounded = true
	}
	for _, part := range strings.Split(spec, ",") {
		m := rePythonSpec.FindStringSubmatch(strings.TrimSpace(part))
		if m == nil {
			continue
		}
		op := m[1]
		major, _ := strconv.Atoi(m[2])
		minor, minorErr := strconv.Atoi(m[3])
		patch, patchErr := strconv.Atoi(m[4])
		hasMinor, hasPatch := minorErr == nil, patchErr == nil
		switch {
		case major < 3:
			if op == "<" || op == "<=" || op == "==" {
				limit(-1)
			}
		case major > 3:
		case op == "<" && !hasMinor:
			limit(-1)
		case op == "<" && hasPatch && patch > 0:
			limit(minor)
		case op == "<":
			limit(minor - 1)
		case (op == "<=" || op == "==") && hasMinor:
			limit(minor)
		case op == "~=" && hasMinor && m[4] != "":
			limit(minor)
		}
	}
	return maxMinor, bounded
}
