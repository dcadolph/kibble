package main

import (
	"strings"
	"testing"
)

// TestInstallWantsTerminal checks that a program that panics for want of a
// terminal does not convict its install, and that any other panic does.
func TestInstallWantsTerminal(t *testing.T) {
	t.Parallel()
	const panicked = "thread 'main' panicked at src/io.rs:117:9:\n"
	step := InstallStep{Kind: "source-build", Raw: "cargo run --release"}
	for _, test := range []struct {
		Says string
		Want Status
	}{
		{"Couldn't get terminal width. Is an interactive terminal attached?", StatusBlocked},
		{"index out of bounds: the len is 0 but the index is 0", StatusFail},
	} {
		got := convictOutput(Result{Step: step}, step, strings.Split(panicked+test.Says, "\n"), 101)
		if got.Status != test.Want {
			t.Errorf("%q: got %s, want %s: %s", test.Says, got.Status, test.Want, got.Detail)
		}
	}
}
