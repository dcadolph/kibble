package main

import (
	"strings"

	kplan "github.com/dcadolph/kibble/internal/plan"
)

// gateSourceBuilt sets aside the example results that ran on a documented
// source build when that build's own row did not verify. The session runs the
// recipe again for itself, so it can get a binary where the standalone build
// failed its smoke test, as jq's did when the installed binary could not find
// its library. Examples judged on that binary would charge the documents with
// the install's fault, so they are reported as not run.
func gateSourceBuilt(results []Result) {
	verified := map[string]bool{}
	for _, r := range results {
		if r.Step.Kind == "source-build" && r.Status == StatusVerified {
			verified[r.Step.dir+"\x00"+strings.Join(r.Step.Block, "\n")] = true
		}
	}
	for i := range results {
		r := &results[i]
		if r.Step.Kind != "example" || r.Step.plan == nil || r.Status == StatusError {
			continue
		}
		recipe, ok := sourceRecipe(r.Step.plan.Installs)
		if !ok || verified[r.Step.dir+"\x00"+recipe] {
			continue
		}
		// A build that failed in the session already reads as not run.
		if r.Status == StatusBlocked && r.example == nil {
			continue
		}
		r.Status = StatusSkipped
		r.Reason = ReasonMissingDependency
		r.Detail = sourceNote + "; the documented source build did not verify, so the examples that ran on it " +
			"are not judged"
		r.example = nil
	}
}

// sourceRecipe returns the recipe of the documented source build among a
// session's installs.
func sourceRecipe(installs []kplan.PlanInstall) (string, bool) {
	for _, in := range installs {
		if in.Source {
			return in.Cmd, true
		}
	}
	return "", false
}
