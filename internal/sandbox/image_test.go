package sandbox

import (
	"errors"
	"fmt"
	"testing"
)

// TestPullError checks which failed pulls say the tag does not exist.
func TestPullError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Out         string
		WantMissing bool
	}{{ // Test 0: the classic image store.
		Out: "Error response from daemon: manifest for python:3.19 not found: " +
			"manifest unknown: manifest unknown", WantMissing: true,
	}, { // Test 1: the containerd image store.
		Out: `Error response from daemon: failed to resolve reference "docker.io/library/python:3.19": ` +
			"docker.io/library/python:3.19: not found", WantMissing: true,
	}, { // Test 2: a rate limit.
		Out: "Error response from daemon: toomanyrequests: You have reached your pull rate limit.",
	}, { // Test 3: a registry that cannot be reached.
		Out: `Get "https://registry-1.docker.io/v2/": dial tcp: lookup registry-1.docker.io: no such host`,
	}, { // Test 4: another thing that was not found.
		Out: "docker: credential helper not found",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			err := pullError("python:3.19", test.Out, errors.New("exit status 1"))
			if got := errors.Is(err, ErrNoTag); got != test.WantMissing {
				t.Errorf("missing = %v, want %v: %v", got, test.WantMissing, err)
			}
		})
	}
}
