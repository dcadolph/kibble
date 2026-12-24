package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/google/go-cmp/cmp"

	kplan "github.com/dcadolph/kibble/internal/plan"
)

// testIndex is a stand-in for PyPI that records what it was asked.
type testIndex struct {
	// mu guards asked.
	mu sync.Mutex
	// asked are the lookups made, as name==version.
	asked []string
	// ranges maps a lookup to the Python range its release states.
	ranges map[string]string
}

// Release answers from ranges and fails for a release it does not hold.
func (x *testIndex) Release(_ context.Context, name, version string) (publishedRelease, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	key := name + "==" + version
	x.asked = append(x.asked, key)
	python, ok := x.ranges[key]
	if !ok {
		return publishedRelease{}, errors.New("no answer")
	}
	if version == "" {
		version = "0.86.2"
	}
	return publishedRelease{Name: name, Version: version, Python: python}, nil
}

// newPythonCheckout returns a checkout whose pyproject.toml states spec, or
// one that states no range when spec is empty.
func newPythonCheckout(t *testing.T, spec string) string {
	t.Helper()
	dir := t.TempDir()
	if spec == "" {
		return dir
	}
	body := fmt.Sprintf("[project]\nrequires-python = %q\n", spec)
	if err := os.WriteFile(filepath.Join(dir, "pyproject.toml"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestPublishedPythonBound checks that an install from PyPI runs on the newest
// Python both the checkout and the published release support, that the example
// session after it runs on the same one, and that PyPI is asked once at most.
func TestPublishedPythonBound(t *testing.T) {
	t.Parallel()
	const aider = ">=3.10,<3.15"
	tests := []struct {
		Kind, Raw   string
		Checkout    string
		Ranges      map[string]string
		WantImage   string
		WantBlocked string
		WantNote    string
		WantAsked   []string
	}{{ // Test 0: aider's release stops at 3.12 and its checkout at 3.14.
		Kind: "pipx-install", Raw: "$ pipx install aider-chat  # isolated", Checkout: aider,
		Ranges:    map[string]string{"aider-chat==": "<3.13,>=3.10"},
		WantImage: "python:3.12", WantAsked: []string{"aider-chat=="},
		WantNote: "ran on python:3.12, the newest Python aider-chat 0.86.2 supports",
	}, { // Test 1: a release with no upper bound leaves the checkout's.
		Kind: "pip-install", Raw: "pip install tool", Checkout: aider,
		Ranges: map[string]string{"tool==": ">=3.8"}, WantImage: "python:3.14", WantAsked: []string{"tool=="},
	}, { // Test 2: a release that states no range leaves the checkout's.
		Kind: "pip-install", Raw: "pip install tool", Checkout: aider,
		Ranges: map[string]string{"tool==": ""}, WantImage: "python:3.14", WantAsked: []string{"tool=="},
	}, { // Test 3: a failed lookup leaves the checkout's.
		Kind: "pip-install", Raw: "pip install tool", Checkout: aider,
		WantImage: "python:3.14", WantAsked: []string{"tool=="},
	}, { // Test 4: a pinned version reads that version.
		Kind: "pip-install", Raw: "pip install 'tool[all]==1.2.3'", Checkout: aider,
		Ranges:    map[string]string{"tool==": "<3.13", "tool==1.2.3": "<3.11"},
		WantImage: "python:3.10", WantAsked: []string{"tool==1.2.3"},
		WantNote: "ran on python:3.10, the newest Python tool 1.2.3 supports",
	}, { // Test 5: uv writes a pin with an at sign.
		Kind: "uv-install", Raw: "uv tool install tool@1.2.3",
		Ranges: map[string]string{"tool==1.2.3": "<3.13"}, WantImage: "python:3.12",
		WantAsked: []string{"tool==1.2.3"}, WantNote: "ran on python:3.12, the newest Python tool 1.2.3 supports",
	}, { // Test 6: the pinned Black of pipx#2181, from a git URL, asks nothing and keeps its image.
		Kind: "pipx-install", Raw: "pipx install git+https://github.com/psf/black.git@ce14fa8b497bae2b50ec48b3bd7022573a59cdb1",
		Checkout: ">=3.10", Ranges: map[string]string{"black==": "<3.13"}, WantImage: "python:3",
	}, { // Test 7: ranges with no release in common are blocked, naming both.
		Kind: "pip-install", Raw: "pip install tool", Checkout: ">=3.14",
		Ranges: map[string]string{"tool==": "<3.13,>=3.10"}, WantAsked: []string{"tool=="},
		WantBlocked: "the project states Python >=3.14 and tool 0.86.2 on PyPI states Python <3.13,>=3.10, " +
			"which no one Python 3 image satisfies",
	}, { // Test 8: a release above the checkout's upper bound has none in common either.
		Kind: "pip-install", Raw: "pip install tool", Checkout: "<3.12",
		Ranges: map[string]string{"tool==": ">=3.13"}, WantAsked: []string{"tool=="},
		WantBlocked: "the project states Python <3.12 and tool 0.86.2 on PyPI states Python >=3.13, " +
			"which no one Python 3 image satisfies",
	}, { // Test 9: the checkout's lower bound wins with nothing to say about the release.
		Kind: "pip-install", Raw: "pip install tool", Checkout: "<3.12",
		Ranges: map[string]string{"tool==": "<3.14"}, WantImage: "python:3.11", WantAsked: []string{"tool=="},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			index := &testIndex{ranges: test.Ranges}
			d := &DockerRunner{Image: "golang:1", PyPI: index, Pythons: testPythons(14, 10, 11, 12, 13, 14)}
			dir := newPythonCheckout(t, test.Checkout)
			want := imagePick{Name: test.WantImage, Blocked: test.WantBlocked, Note: test.WantNote}
			step := InstallStep{Kind: test.Kind, Raw: test.Raw, dir: dir}
			if diff := cmp.Diff(want, d.imageFor(t.Context(), step)); diff != "" {
				t.Errorf("install image mismatch (-want +got):\n%s", diff)
			}
			plan := &kplan.Plan{Installs: []kplan.PlanInstall{
				{Cmd: shellCommand(test.Raw), Ecosystem: "python"}}}
			got, ok := d.exampleImage(t.Context(), plan, dir)
			if !ok {
				t.Error("no session image")
			}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("session image mismatch (-want +got):\n%s", diff)
			}
			if diff := cmp.Diff(test.WantAsked, index.asked); diff != "" {
				t.Errorf("lookups mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestPyPIRequest checks which install lines name a release on PyPI.
func TestPyPIRequest(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Line              string
		WantName, WantVer string
		WantOK            bool
	}{
		{Line: "pip install tool", WantName: "tool", WantOK: true},                            // Test 0: Plain.
		{Line: "python -m pip install -U tool", WantName: "tool", WantOK: true},               // Test 1: Module.
		{Line: `uv tool install "tool[x]>=1.0"`, WantName: "tool", WantOK: true},              // Test 2: Lower bound.
		{Line: "uv tool install tool@latest", WantName: "tool", WantOK: true},                 // Test 3: Latest.
		{Line: "pipx install tool==2", WantName: "tool", WantVer: "2", WantOK: true},          // Test 4: Pin.
		{Line: "pip install tool && tool -p x", WantName: "tool", WantOK: true},               // Test 5: Later flags.
		{Line: "pip install 'tool<2'"},                                                        // Test 6: Upper bound.
		{Line: "pip install tool==1.*"},                                                       // Test 7: Wildcard.
		{Line: "pip install ."},                                                               // Test 8: The checkout.
		{Line: "pip install ./dist/tool"},                                                     // Test 9: A path.
		{Line: "pip install dist/tool"},                                                       // Test 10: A bare path.
		{Line: "pip install tool-1.0-py3-none-any.whl"},                                       // Test 11: A wheel.
		{Line: "pip install https://example.com/tool.tar.gz"},                                 // Test 12: A URL.
		{Line: `pip install "tool @ git+https://github.com/a/tool"`},                          // Test 13: Git.
		{Line: "pip install --index-url https://test.pypi.org/simple tool"},                   // Test 14: An index.
		{Line: "pip install -i mirror tool"},                                                  // Test 15: Its short form.
		{Line: "PIP_INDEX_URL=mirror pip install tool"},                                       // Test 16: By setting.
		{Line: "uv tool install --force --python python3.12 tool@latest"},                     // Test 17: Own Python.
		{Line: "pipx install --python=3.12 tool"},                                             // Test 18: Glued.
		{Line: "pip install --pre tool"},                                                      // Test 19: Prereleases.
		{Line: "npm install -g tool"},                                                         // Test 20: Not Python.
		{Line: "python3 -m venv /v && /v/bin/pip install --quiet . && ln -s /v/bin/t /usr/t"}, // Test 21: Checkout.
		{Line: "git clone https://github.com/a/tool\ncd tool\npip install tool"},              // Test 22: Clone.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			name, version, ok := pypiRequest(test.Line)
			if diff := cmp.Diff([]any{test.WantName, test.WantVer, test.WantOK}, []any{name, version, ok}); diff != "" {
				t.Errorf("request mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestPyPIFinder checks the paths asked of the index and how its answers read.
func TestPyPIFinder(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/pypi/tool/json":
			_, _ = fmt.Fprint(w, `{"info":{"name":"tool","version":"2.0","requires_python":"<3.13"}}`)
		case "/pypi/tool/1.0/json":
			_, _ = fmt.Fprint(w, `{"info":{"name":"tool","version":"1.0","requires_python":null}}`)
		case "/pypi/garbled/json":
			_, _ = fmt.Fprint(w, `<html>`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	tests := []struct {
		Name, Version string
		WantRelease   publishedRelease
		WantErr       bool
	}{{ // Test 0: the newest release and its range.
		Name: "tool", WantRelease: publishedRelease{Name: "tool", Version: "2.0", Python: "<3.13"},
	}, { // Test 1: a pinned release that states no range.
		Name: "tool", Version: "1.0", WantRelease: publishedRelease{Name: "tool", Version: "1.0"},
	}, { // Test 2: a package the index does not have.
		Name: "absent", WantErr: true,
	}, { // Test 3: an answer that is not JSON.
		Name: "garbled", WantErr: true,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got, err := pypiFinder(srv.URL).Release(t.Context(), test.Name, test.Version)
			if (err != nil) != test.WantErr {
				t.Fatalf("err = %v, want error %v", err, test.WantErr)
			}
			if diff := cmp.Diff(test.WantRelease, got); diff != "" {
				t.Errorf("release mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestPickNoted checks where the reason for an older Python lands in a result.
func TestPickNoted(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Note, Detail string
		Status       Status
		WantDetail   string
	}{
		{Note: "ran on x", Status: StatusVerified, WantDetail: "ran on x"},                          // Test 0: Alone.
		{Note: "ran on x", Detail: "broke", Status: StatusFail, WantDetail: "broke; ran on x"},      // Test 1: After.
		{Note: "ran on x", Detail: "no container", Status: StatusError, WantDetail: "no container"}, // Test 2: Error.
		{Detail: "broke", Status: StatusFail, WantDetail: "broke"},                                  // Test 3: None.
	}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := imagePick{Note: test.Note}.noted(Result{Status: test.Status, Detail: test.Detail})
			if diff := cmp.Diff(test.WantDetail, got.Detail); diff != "" {
				t.Errorf("detail mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
