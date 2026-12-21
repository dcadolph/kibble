package plan

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/kibble/internal/docblock"
	"github.com/dcadolph/kibble/internal/verdict"
)

// TestOtherRoute checks which introductions and headings address a block to
// readers of an install route the session did not take.
func TestOtherRoute(t *testing.T) {
	t.Parallel()
	clone := []string{RouteClone}
	tests := []struct {
		Intro     string
		Heading   string
		Session   []string
		WantRoute string
	}{{ // Test 0: pyenv's sentence names the installer, nearer than the heading naming both.
		Intro: "If you've installed Pyenv with Pyenv-installer, you likely have the Pyenv-Update " +
			"plugin that would upgrade Pyenv and all installed plugins:",
		Heading: "Upgrading with Installer or Git checkout", Session: clone,
		WantRoute: "Pyenv-installer",
	}, { // Test 1: a heading naming the session's route among others runs.
		Heading: "Upgrading with Installer or Git checkout", Session: clone,
	}, { // Test 2: a heading naming only another route skips.
		Heading: "Upgrading with Installer", Session: clone, WantRoute: "Installer",
	}, { // Test 3: a route's users are addressed as such.
		Intro: "Homebrew users can upgrade with:", Session: []string{RoutePip},
		WantRoute: "Homebrew",
	}, { // Test 4: a condition naming the session's route runs.
		Intro: "If you installed it with pip, upgrade with:", Session: []string{RoutePip},
	}, { // Test 5: an instruction to install is for everyone, not a condition.
		Intro: "Install with pip, then run:", Session: []string{RouteCargo},
	}, { // Test 6: using a tool is not a route the reader installed by.
		Intro: "If you use uv, run:", Session: []string{RoutePip},
	}, { // Test 7: a session with no route of its own skips nothing.
		Intro: "Homebrew users can upgrade with:",
	}, { // Test 8: the nearer sentence names the session's route, so the heading's does not skip.
		Intro:   "If you installed by git clone, update with:",
		Heading: "Homebrew users", Session: clone,
	}, { // Test 9: a route named outside the condition's clause does not count.
		Intro: "If you installed the plugin, run cargo build:", Session: clone,
	}, { // Test 10: a later sentence's condition decides over an earlier plain one.
		Intro:     "Upgrades are quick. If you installed via Homebrew, run:",
		Session:   []string{RouteGoInstall},
		WantRoute: "Homebrew",
	}, { // Test 11: no introduction and no heading runs.
		Session: clone,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			got := otherRoute(test.Intro, test.Heading, test.Session)
			if diff := cmp.Diff(test.WantRoute, got); diff != "" {
				t.Errorf("route mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestRouteConditionalPlan checks pyenv's case through the planner: the block
// its sentence addresses to the installer's readers is skipped for a session
// that cloned, and the next block under the same heading still runs, since a
// condition covers only the block it introduces.
func TestRouteConditionalPlan(t *testing.T) {
	t.Parallel()
	md := "### Upgrading with Installer or Git checkout\n\n" +
		"If you've installed Pyenv with Pyenv-installer, you likely have the " +
		"Pyenv-Update plugin:\n\n" +
		"```sh\ntool update\n```\n\n" +
		"Then check the version:\n\n```sh\ntool --version\n```\n"
	clone := []PlanInstall{{Cmd: "git clone https://example.com/tool ~/.tool", Route: RouteClone}}
	plan := BuildPlan("repo", "", md, []string{"tool"}, clone, nil, testRecognizer())
	got := map[string]PlanLine{}
	for _, s := range plan.Steps {
		for _, l := range s.Lines {
			got[docblock.Flatten(l.Cmd)] = l
		}
	}
	update, version := got["tool update"], got["tool --version"]
	if update.SkipReason != verdict.ReasonRouteConditional {
		t.Errorf("tool update reason = %q, want %q",
			update.SkipReason, verdict.ReasonRouteConditional)
	}
	want := "documented for readers who installed with Pyenv-installer, " +
		"and the session installed by git clone"
	if update.Skip != want {
		t.Errorf("tool update skip = %q, want %q", update.Skip, want)
	}
	if version.Skip != "" {
		t.Errorf("tool --version skipped %q, want it to run", version.Skip)
	}
}

// TestSessionRoutes checks that the session's routes are read once each from
// its installs, and that an install with no route adds none.
func TestSessionRoutes(t *testing.T) {
	t.Parallel()
	installs := []PlanInstall{{Route: RoutePip}, {}, {Route: RoutePip}, {Route: RouteCargo}}
	got := sessionRoutes(installs)
	if diff := cmp.Diff([]string{RoutePip, RouteCargo}, got); diff != "" {
		t.Errorf("routes mismatch (-want +got):\n%s", diff)
	}
	if got := sessionRoutes(nil); len(got) != 0 {
		t.Errorf("routes = %q, want none", strings.Join(got, ","))
	}
}
