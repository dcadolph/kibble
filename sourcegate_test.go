package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	kplan "github.com/dcadolph/kibble/internal/plan"
)

// jqReadme documents only a build from source, as jq's README does.
const jqReadme = "## Build\n\n```console\ngit submodule update --init\nautoreconf -i\n" +
	"./configure --with-oniguruma=builtin\nmake -j8\nsudo make install\n```\n"

// jqRecipe is the session install jqReadme's source build becomes.
const jqRecipe = "git submodule update --init\nautoreconf -i\n./configure --with-oniguruma=builtin\n" +
	"make -j8\nmake install"

// TestSessionInstallsSource checks that a documented source build is the
// session's install only when no other documented route puts the tool on PATH.
func TestSessionInstallsSource(t *testing.T) {
	t.Parallel()
	source := kplan.PlanInstall{Cmd: jqRecipe, Binary: "jq", Source: true, Route: kplan.RouteSource}
	tests := []struct {
		In           string
		WantInstalls []kplan.PlanInstall
	}{{ // Test 0: the jq shape: the source build is the only route, so it is the install.
		In: jqReadme, WantInstalls: []kplan.PlanInstall{source},
	}, { // Test 1: a Go install is documented too, and it keeps the session.
		In: "```sh\ngo install github.com/acme/jq@latest\n```\n\n" + jqReadme,
		WantInstalls: []kplan.PlanInstall{{
			Cmd: "go install github.com/acme/jq@latest", Ecosystem: "go", Binary: "jq", Route: kplan.RouteGoInstall,
		}},
	}, { // Test 2: a self clone recipe is documented as well, and stays ahead of a source build.
		In: "```sh\ngit clone https://github.com/acme/jq\ncd jq && make install\n```\n\n" + jqReadme,
		WantInstalls: []kplan.PlanInstall{{
			Cmd: "git clone https://github.com/acme/jq\ncd jq && make install", Dir: "/work", Route: kplan.RouteClone,
		}},
	}, { // Test 3: a recipe holding a placeholder is not run, so it is not the install.
		In: "```console\n./configure --prefix=<your-prefix>\nmake install\n```\n",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			steps := extractorFor(repoNames{}, releaseContext{}).Extract("jq", test.In)
			_, got := sessionInstalls(t.TempDir(), steps)
			if diff := cmp.Diff(test.WantInstalls, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("installs mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestSessionScriptSource checks that a source build session restores the
// committed tree before the build and gives the documents a repository with
// no history after it.
func TestSessionScriptSource(t *testing.T) {
	t.Parallel()
	plan := examplePlan()
	plan.Installs = []kplan.PlanInstall{{Cmd: jqRecipe, Binary: "jq", Source: true}}
	script, _ := sessionScript(plan, 60, 10)
	restore := strings.Index(script, "git reset -q --hard HEAD")
	build := strings.Index(script, "./configure --with-oniguruma=builtin")
	fresh := strings.Index(script, "rm -rf .git\n"+sessionRepo)
	if restore < 0 || build < 0 || fresh < 0 || restore >= build || build >= fresh {
		t.Errorf("want restore < build < new repository, got %d, %d, %d:\n%s", restore, build, fresh, script)
	}
	plain := examplePlan()
	plain.Installs = []kplan.PlanInstall{{Cmd: "go install .", Ecosystem: "go", Binary: "tool"}}
	if s, _ := sessionScript(plain, 60, 10); strings.Contains(s, "git reset -q --hard HEAD") {
		t.Errorf("a session with no source build restores history:\n%s", s)
	}
	d := &DockerRunner{Image: "golang:1.26"}
	if pick, ok := d.exampleImage(t.Context(), plan, t.TempDir()); !ok || pick.Name != sourceBuildImage {
		t.Errorf("source session image = %q ok=%v, want %q", pick.Name, ok, sourceBuildImage)
	}
	if spec := sessionSpec(plan, t.TempDir()); spec.sub != gitTree.sub {
		t.Errorf("source session tree = %+v, want the git history", spec)
	}
}

// TestClassifyExampleSource checks how a session on a documented source build
// reads: labeled when it ran, blocked when the build failed in the session.
func TestClassifyExampleSource(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Out        string
		WantStatus Status
		WantDetail string
	}{{ // Test 0: passing examples are labeled with the source build.
		Out: sessionOut("KIBBLE-BUILD CODE=0", "KIBBLE-STEP b1 START", "KIBBLE-LINE b1:0 CODE=0",
			"KIBBLE-LINE b1:1 CODE=0", "KIBBLE-LINE b1:2 CODE=0", "KIBBLE-DONE"),
		WantStatus: StatusVerified, WantDetail: sourceNote,
	}, { // Test 1: a build that fails in the session blocks the examples.
		Out:        sessionOut("KIBBLE-BUILD CODE=2", "configure: error: no acceptable C compiler", "KIBBLE-ABORT"),
		WantStatus: StatusBlocked, WantDetail: "documented source build failed in the session",
	}, { // Test 2: a history that does not restore reads as a failed build.
		Out: sessionOut("KIBBLE-BUILD CODE=1", "kibble could not restore the checkout from its git history",
			"KIBBLE-ABORT"),
		WantStatus: StatusBlocked, WantDetail: "could not restore the checkout",
	}, { // Test 3: a build that leaves no binary under the name skips.
		Out:        sessionOut("KIBBLE-BUILD CODE=0", "KIBBLE-NOBIN"),
		WantStatus: StatusSkipped, WantDetail: "documented source build installed is not on PATH",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			plan := examplePlan()
			plan.Installs = []kplan.PlanInstall{{Cmd: jqRecipe, Binary: "tool", Source: true}}
			step := InstallStep{Repo: "repo", Kind: "example", plan: plan}
			res := classifyExample(step, plan, test.Out, nil, 0, lineTimeout, sessionEnd{})
			if diff := cmp.Diff(test.WantStatus, res.Status); diff != "" {
				t.Errorf("status mismatch (-want +got):\n%s\ndetail: %s", diff, res.Detail)
			}
			if !strings.Contains(res.Detail, test.WantDetail) {
				t.Errorf("detail %q does not contain %q", res.Detail, test.WantDetail)
			}
		})
	}
}

// TestGateSourceBuilt checks that examples run on a documented source build
// count only when the source build's own row verified.
func TestGateSourceBuilt(t *testing.T) {
	t.Parallel()
	block := strings.Split(jqRecipe, "\n")
	tests := []struct {
		Build      Status
		Example    Status
		OtherDir   bool
		WantStatus Status
		WantLines  bool
	}{{ // Test 0: a verified build keeps the example verdict.
		Build: StatusVerified, Example: StatusFail, WantStatus: StatusFail, WantLines: true,
	}, { // Test 1: a failed build sets the examples aside.
		Build: StatusFail, Example: StatusFail, WantStatus: StatusSkipped,
	}, { // Test 2: a build that verified in another repository does not count.
		Build: StatusVerified, Example: StatusVerified, OtherDir: true, WantStatus: StatusSkipped,
	}, { // Test 3: a build blocked in the session keeps its own verdict.
		Build: StatusFail, Example: StatusBlocked, WantStatus: StatusBlocked,
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			plan := examplePlan()
			plan.Installs = []kplan.PlanInstall{{Cmd: jqRecipe, Binary: "jq", Source: true}}
			buildDir := "/src/jq"
			if test.OtherDir {
				buildDir = "/src/other"
			}
			ex := Result{Step: InstallStep{Repo: "jq", Kind: "example", plan: plan, dir: "/src/jq"},
				Status: test.Example}
			if test.Example != StatusBlocked {
				ex.example = &exampleRun{}
			}
			results := []Result{
				{Step: InstallStep{Repo: "jq", Kind: "source-build", Block: block, dir: buildDir}, Status: test.Build},
				ex,
			}
			gateSourceBuilt(results)
			got := results[1]
			if diff := cmp.Diff(test.WantStatus, got.Status); diff != "" {
				t.Errorf("status mismatch (-want +got):\n%s\ndetail: %s", diff, got.Detail)
			}
			if (got.example != nil) != test.WantLines {
				t.Errorf("lines kept = %v, want %v", got.example != nil, test.WantLines)
			}
		})
	}
}
