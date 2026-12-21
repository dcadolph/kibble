package plan

import (
	"regexp"
	"slices"
	"strings"
)

// The install routes a session can take, named as a document names them.
const (
	// RouteGoInstall is go install.
	RouteGoInstall = "go install"
	// RouteCargo is cargo install.
	RouteCargo = "cargo"
	// RouteNpm is a global npm, pnpm, or yarn install.
	RouteNpm = "npm"
	// RoutePip is pip install.
	RoutePip = "pip"
	// RoutePipx is pipx install.
	RoutePipx = "pipx"
	// RouteUv is uv tool install.
	RouteUv = "uv"
	// RouteClone is a git clone or checkout of the repository.
	RouteClone = "git clone"
	// RouteRelease is a downloaded release archive or binary.
	RouteRelease = "release download"
	// RouteSource is a build from the source tree.
	RouteSource = "source build"
)

// routeWords are the words a document names each install route by. Brew, apt,
// and an installer script are routes a document can name though no session
// takes them, so a block addressed to their readers never runs.
var routeWords = []struct {
	// Route is the route the words name.
	Route string
	// RX matches the words.
	RX *regexp.Regexp
}{
	{"brew", regexp.MustCompile(`(?i)\b(?:Homebrew|brew)\b`)},
	{"apt", regexp.MustCompile(`(?i)\bapt(?:-get)?\b`)},
	{RoutePipx, regexp.MustCompile(`(?i)\bpipx\b`)},
	{RoutePip, regexp.MustCompile(`(?i)\bpip3?\b`)},
	{RouteNpm, regexp.MustCompile(`(?i)\b(?:npm|pnpm|yarn)\b`)},
	{RouteCargo, regexp.MustCompile(`(?i)\bcargo\b`)},
	{RouteUv, regexp.MustCompile(`(?i)\buv\b`)},
	{RouteGoInstall, regexp.MustCompile(`(?i)\bgo install\b`)},
	{RouteClone, regexp.MustCompile(`(?i)\b(?:git clone|(?:git(?:hub)? )?checkout` +
		`|clon(?:e|ed|ing))\b`)},
	{RouteRelease, regexp.MustCompile(`(?i)\b(?:release (?:download|binary|binaries|archive)s?` +
		`|pre-?built binar(?:y|ies)|binary releases?)\b`)},
	{"installer", regexp.MustCompile(`(?i)[\w.-]*\binstaller\b|\binstall(?:ation)? script\b`)},
	{RouteSource, regexp.MustCompile(`(?i)\bsource(?: build)?\b`)},
}

var (
	// reRouteClause matches the words that open a condition on how the reader
	// installed the tool, before the clause naming the route: "If you've
	// installed Pyenv with Pyenv-installer", "if you used the installer",
	// "installed via Homebrew", and a heading such as "Upgrading with
	// Installer or Git checkout". An imperative "Install with pip" is an
	// instruction to everyone, not a condition, so it does not match.
	reRouteClause = regexp.MustCompile(`(?i)` +
		`\bif you(?:'ve| have)? (?:installed|install|used|chose)\b` +
		`|\binstalled (?:\S+ )?(?:with|via|using|through|from|by)\b` +
		`|\b(?:upgrad|updat|uninstall)\w* (?:\S+ )?(?:with|via|using|through|from|by)\b`)
	// reRouteUsers matches a route word addressed to its users, as in
	// "Homebrew users".
	reRouteUsers = regexp.MustCompile(`(?i)([\w.-]+) users\b`)
	// reClauseEnd ends the clause that names a condition's routes.
	reClauseEnd = regexp.MustCompile(`[,:;.!?(]|\s-\s`)
)

// routeCondition reads the install routes a block is addressed to, from the
// paragraph introducing it or else its heading. The nearest condition wins:
// the last sentence of the paragraph that names one decides, and only a
// paragraph that names none leaves it to the heading. pyenv's heading
// "Upgrading with Installer or Git checkout" names two routes, but the
// sentence above `pyenv update` says "If you've installed Pyenv with
// Pyenv-installer", so that block is the installer's alone. It returns the
// routes and, for each, the words the document wrote.
func routeCondition(intro, heading string) (routes, written []string) {
	sentences := strings.Split(strings.TrimSpace(intro), ". ")
	for i := len(sentences) - 1; i >= 0; i-- {
		if routes, written = conditionRoutes(sentences[i]); len(routes) > 0 {
			return routes, written
		}
	}
	return conditionRoutes(heading)
}

// conditionRoutes returns the routes one sentence conditions on, read only
// from the clause after its condition words, so a route the sentence mentions
// for another reason does not count.
func conditionRoutes(sentence string) (routes, written []string) {
	add := func(clause string) {
		for _, rw := range routeWords {
			if w := rw.RX.FindString(clause); w != "" && !slices.Contains(routes, rw.Route) {
				routes = append(routes, rw.Route)
				written = append(written, w)
			}
		}
	}
	for _, loc := range reRouteClause.FindAllStringIndex(sentence, -1) {
		clause := sentence[loc[1]:]
		if end := reClauseEnd.FindStringIndex(clause); end != nil {
			clause = clause[:end[0]]
		}
		add(clause)
	}
	for _, m := range reRouteUsers.FindAllStringSubmatch(sentence, -1) {
		add(m[1])
	}
	return routes, written
}

// otherRoute returns the route a block is addressed to when the session took
// none of the routes it names, and empty when the block is for this session's
// reader. A session with no route of its own skips nothing, since nothing says
// which reader it is.
func otherRoute(intro, heading string, session []string) string {
	if len(session) == 0 {
		return ""
	}
	routes, written := routeCondition(intro, heading)
	if len(routes) == 0 {
		return ""
	}
	for _, r := range routes {
		if slices.Contains(session, r) {
			return ""
		}
	}
	return written[0]
}

// sessionRoutes returns the routes the session's installs took.
func sessionRoutes(installs []PlanInstall) []string {
	var out []string
	for _, in := range installs {
		if in.Route != "" && !slices.Contains(out, in.Route) {
			out = append(out, in.Route)
		}
	}
	return out
}
