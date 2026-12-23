package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// What PyPI says about the release a documented install would fetch. A
// checkout states the Python range of the code in it, and the release a reader
// gets can state a narrower one: aider's checkout allows 3.14 while its newest
// release stops at 3.12, so pip on 3.14 fell back to a release years old.

// publishedRelease is one release of a package as PyPI lists it.
type publishedRelease struct {
	// Name is the package's name as PyPI spells it.
	Name string
	// Version is the release.
	Version string
	// Python is the Python range the release states, empty when it states none.
	Python string
}

// ReleaseFinder looks up a published release. It exists so tests can stand in
// for the network.
type ReleaseFinder interface {
	// Release returns the release of name at version, or its newest release
	// when version is empty.
	Release(ctx context.Context, name, version string) (publishedRelease, error)
}

// ReleaseFinderFunc adapts a function to the ReleaseFinder interface.
type ReleaseFinderFunc func(ctx context.Context, name, version string) (publishedRelease, error)

// Release calls f.
func (f ReleaseFinderFunc) Release(ctx context.Context, name, version string) (publishedRelease, error) {
	return f(ctx, name, version)
}

const (
	// pypiURL is the index a plain pip, pipx, or uv install reads.
	pypiURL = "https://pypi.org"
	// pypiTimeout bounds one lookup, since a failed one costs only the
	// published bound.
	pypiTimeout = 10 * time.Second
	// pypiMaxBytes bounds the answer read, which lists every release's files.
	pypiMaxBytes = 64 << 20
)

// pypiFinder returns a ReleaseFinder that reads the JSON API of the index at
// base.
func pypiFinder(base string) ReleaseFinder {
	client := &http.Client{Timeout: pypiTimeout}
	return ReleaseFinderFunc(func(ctx context.Context, name, version string) (publishedRelease, error) {
		target := base + "/pypi/" + url.PathEscape(name)
		if version != "" {
			target += "/" + url.PathEscape(version)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target+"/json", nil)
		if err != nil {
			return publishedRelease{}, fmt.Errorf("pypi request: %w", err)
		}
		resp, err := client.Do(req)
		if err != nil {
			return publishedRelease{}, fmt.Errorf("pypi lookup: %w", err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			return publishedRelease{}, fmt.Errorf("pypi lookup: %s answered %s", name, resp.Status)
		}
		var body struct {
			Info struct {
				Name           string `json:"name"`
				Version        string `json:"version"`
				RequiresPython string `json:"requires_python"`
			} `json:"info"`
		}
		if err := json.NewDecoder(io.LimitReader(resp.Body, pypiMaxBytes)).Decode(&body); err != nil {
			return publishedRelease{}, fmt.Errorf("pypi answer: %w", err)
		}
		return publishedRelease{
			Name: body.Info.Name, Version: body.Info.Version, Python: body.Info.RequiresPython,
		}, nil
	})
}

// releaseLookups remembers each lookup of a run, so the install step and the
// example session of one tool ask PyPI once between them.
type releaseLookups struct {
	// mu guards asked.
	mu sync.Mutex
	// asked holds the one lookup of each package and version.
	asked map[string]func() (publishedRelease, error)
}

// release returns what finder says of a release, asking it once per run.
func (r *releaseLookups) release(ctx context.Context, finder ReleaseFinder, name, version string) (
	publishedRelease, error) {
	key := normalizeName(name) + "==" + version
	r.mu.Lock()
	ask, ok := r.asked[key]
	if !ok {
		if r.asked == nil {
			r.asked = map[string]func() (publishedRelease, error){}
		}
		ask = sync.OnceValues(func() (publishedRelease, error) { return finder.Release(ctx, name, version) })
		r.asked[key] = ask
	}
	r.mu.Unlock()
	return ask()
}

// publishedReleases returns the releases the given install commands fetch from
// PyPI that state a Python range. A command that names no plain PyPI package
// makes no lookup, and a lookup that fails adds nothing, which leaves the
// checkout's own range to decide.
func (d *DockerRunner) publishedReleases(ctx context.Context, cmds ...string) []publishedRelease {
	finder := d.PyPI
	if finder == nil {
		finder = pypiFinder(pypiURL)
	}
	var out []publishedRelease
	for _, cmd := range cmds {
		name, version, ok := pypiRequest(cmd)
		if !ok {
			continue
		}
		if rel, err := d.lookups.release(ctx, finder, name, version); err == nil && rel.Python != "" {
			out = append(out, rel)
		}
	}
	return out
}

// rePyPIRequest parses a plain package request into its name and the version
// it asks for. A path, a URL, a wildcard, and a request with an upper bound all
// fail it, since none of them says which release is installed.
var rePyPIRequest = regexp.MustCompile(
	`^([A-Za-z0-9](?:[\w.-]*[A-Za-z0-9])?)(?:\[[^\[\]]*\])?(?:(==|@|>=|>)([\w.+!-]+))?$`)

// rePackageFile matches the name of a package archive, which is a path however
// it is written.
var rePackageFile = regexp.MustCompile(`\.(whl|zip|tar\.\w+|tgz)$`)

// reInstallerSetting matches an assignment that configures an installer, such
// as PIP_INDEX_URL or UV_PYTHON.
var reInstallerSetting = regexp.MustCompile(`^(PIP|PIPX|UV)_\w+=`)

// ownSourceFlags are the install flags that choose the Python, the index, or
// the release themselves, so the newest release on PyPI says nothing of what
// the line installs.
var ownSourceFlags = map[string]bool{
	"--python": true, "-p": true, "--fetch-missing-python": true,
	"--index-url": true, "-i": true, "--extra-index-url": true, "--index": true,
	"--default-index": true, "--no-index": true, "--find-links": true, "-f": true,
	"--pip-args": true, "--from": true, "--spec": true, "--pre": true, "--prerelease": true,
}

// pypiRequest returns the package a pip, pipx, or uv tool install fetches from
// PyPI and the version it pins, empty when it takes the newest. It reports
// false for a line that installs from a path, a URL, a git source, or another
// index, and for one that picks its own Python.
func pypiRequest(line string) (name, version string, ok bool) {
	segs := splitSegments(shellCommand(line))
	if len(segs) == 0 {
		return "", "", false
	}
	cmd := strings.TrimSpace(segs[0])
	if strings.Contains(cmd, "://") || strings.Contains(cmd, "git+") {
		return "", "", false
	}
	for _, f := range strings.Fields(cmd) {
		flag, _, _ := strings.Cut(f, "=")
		if ownSourceFlags[flag] || reInstallerSetting.MatchString(f) {
			return "", "", false
		}
	}
	for _, inv := range pkgInvocations {
		if pkgKinds[inv.Kind].Ecosystem != "python" {
			continue
		}
		target := unquote(installTarget(cmd, inv.Words...))
		if target == "" {
			continue
		}
		m := rePyPIRequest.FindStringSubmatch(target)
		if m == nil || rePackageFile.MatchString(target) {
			return "", "", false
		}
		if m[2] == "==" || m[2] == "@" && m[3] != "latest" {
			version = m[3]
		}
		return m[1], version, true
	}
	return "", "", false
}
