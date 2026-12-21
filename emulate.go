package main

import (
	"strings"

	kplan "github.com/dcadolph/kibble/internal/plan"
)

// emulatedTimeoutNote opens the detail of a timeout reached under emulation.
const emulatedTimeoutNote = "timed out under emulated amd64, which can be the emulation's slowness " +
	"rather than the document: "

// emulated reports whether a plan's session runs a release download under
// emulation.
func emulated(plan *kplan.Plan) bool {
	for _, in := range plan.Installs {
		if in.Emulated {
			return true
		}
	}
	return false
}

// emulatedResult labels a step run under emulation and turns its timeout into
// BLOCKED, since the emulation can be what ran out of time.
func emulatedResult(res Result) Result {
	if res.Status == StatusTimeout {
		res.Status = StatusBlocked
		res.Reason = ReasonEmulated
		res.Detail = emulatedTimeoutNote + res.Detail
		return res
	}
	if res.Status != StatusError {
		res.Detail = strings.TrimSuffix(emulatedNote+"; "+res.Detail, "; ")
	}
	return res
}

// emulatedTimeouts turns every timed-out line of an emulated session into
// BLOCKED and reports whether any was.
func emulatedTimeouts(run *exampleRun) bool {
	if run == nil {
		return false
	}
	changed := false
	for i := range run.Steps {
		for j := range run.Steps[i].Lines {
			l := &run.Steps[i].Lines[j]
			if l.Status != StatusTimeout {
				continue
			}
			l.Status = StatusBlocked
			l.Reason = ReasonEmulated
			l.Detail = emulatedTimeoutNote + l.Detail
			changed = true
		}
	}
	return changed
}

// nativeReleaseWins puts an emulated release download back to its
// other-platform skip when the documents also offer a release asset the
// machine runs natively, as ntfy offers one tab per architecture. Emulation is
// only for a project whose sole Linux asset is built for amd64.
func nativeReleaseWins(steps []InstallStep) {
	native := false
	for _, s := range steps {
		if s.Kind == "release-binary" && s.Run && !s.emulate {
			native = true
		}
	}
	if !native {
		return
	}
	for i := range steps {
		if steps[i].emulate {
			steps[i].Run, steps[i].emulate = false, false
		}
	}
}
