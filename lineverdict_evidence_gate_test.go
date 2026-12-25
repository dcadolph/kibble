package main

import (
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"

	kplan "github.com/dcadolph/kibble/internal/plan"
)

// TestEvidenceGate checks that a nonzero exit no other rule explains is FAIL
// only when the output carries a catalog signature, and BLOCKED otherwise.
func TestEvidenceGate(t *testing.T) {
	t.Parallel()
	tests := []struct {
		Cmd        string
		Output     string
		Code       int
		Tools      []string
		Truncated  bool
		WantStatus Status
		WantReason Reason
		WantDetail string
	}{{ // Test 0: An unknown flag convicts, and the detail names the signature and its line.
		Cmd:        "wait4x dns A example.com --expected-ip 1.2.3.4",
		Output:     "Error: unknown flag: --expected-ip\nUsage:\n  wait4x dns A ADDRESS [flags]\n",
		Code:       1,
		WantStatus: StatusFail,
		WantDetail: "exited 1: the docs pass a flag the tool does not define: " +
			"Error: unknown flag: --expected-ip",
	}, { // Test 1: An error the catalog does not know is blocked, not a failure.
		Cmd:        "tool sync",
		Output:     "error: the lock file is out of date\n",
		Code:       2,
		WantStatus: StatusBlocked,
		WantReason: ReasonNoEvidence,
		WantDetail: "exited 2: error: the lock file is out of date, " +
			"and nothing in the output shows the document is wrong",
	}, { // Test 2: A host the line writes that does not resolve convicts.
		Cmd: "xh get Ihttpbin.org/json x-api-key:12345",
		Output: "xh: error: error sending request for url (http://Ihttpbin.org/json)\n\n" +
			"3: failed to lookup address information: Name or service not known\n",
		Code:       1,
		WantStatus: StatusFail,
		WantDetail: "exited 1: a host the docs give does not resolve: " +
			"3: failed to lookup address information: Name or service not known",
	}, { // Test 3: A 404 on a URL the line writes convicts.
		Cmd:        "curl -fsSL https://github.com/o/r/releases/download/v1/r.tar.gz -o r.tar.gz",
		Output:     "curl: (22) The requested URL returned error: 404\n",
		Code:       22,
		WantStatus: StatusFail,
		WantDetail: "exited 22: a URL the docs give does not exist: " +
			"curl: (22) The requested URL returned error: 404",
	}, { // Test 4: A step needing a program the docs never install convicts.
		Cmd:        "vercel build",
		Output:     "Error: The `cargo` binary is not available in the build image\n",
		Code:       1,
		Tools:      []string{"vercel"},
		WantStatus: StatusFail,
		WantDetail: "exited 1: a step needs a program the docs never install: " +
			"Error: The `cargo` binary is not available in the build image",
	}, { // Test 5: The documented tool itself missing is the container, not the docs.
		Cmd:        "vercel build",
		Output:     "Error: The `vercel` binary is not available in the build image\n",
		Code:       1,
		Tools:      []string{"vercel"},
		WantStatus: StatusBlocked,
		WantReason: ReasonNoEvidence,
		WantDetail: "exited 1: Error: The `vercel` binary is not available in the build image, " +
			"and nothing in the output shows the document is wrong",
	}, { // Test 6: A host lookup failing on a host the line never wrote convicts nothing.
		Cmd:        "make deps",
		Output:     "curl: (6) Could not resolve host: mirror.internal.example\n",
		Code:       2,
		WantStatus: StatusBlocked,
		WantReason: ReasonNoEvidence,
		WantDetail: "exited 2: curl: (6) Could not resolve host: mirror.internal.example, " +
			"and nothing in the output shows the document is wrong",
	}, { // Test 7: Output the session cut short is not a ground for a verdict.
		Cmd:        "tool sync",
		Output:     "synced one more record\n",
		Code:       2,
		Truncated:  true,
		WantStatus: StatusBlocked,
		WantReason: ReasonNoEvidence,
		WantDetail: "exited 2: synced one more record, and nothing at the start or the end of its long " +
			"output shows the document is wrong",
	}, { // Test 8: A death by a fatal signal convicts as a crash.
		Cmd:        "tool check",
		Output:     "checking\n",
		Code:       139,
		WantStatus: StatusFail,
		WantDetail: "exited 139: the program crashed: killed by SIGSEGV",
	}, { // Test 9: A kill from outside is no crash, but its code is never expected, so it stands.
		Cmd:        "tool check",
		Output:     "checking\n",
		Code:       137,
		WantStatus: StatusFail,
		WantDetail: "exited 137, a code no document calls expected: checking",
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			lr := classifyLineResult(lineResult{Cmd: test.Cmd}, kplan.PlanLine{},
				lineOutcome{code: test.Code, output: test.Output, tools: test.Tools, truncated: test.Truncated},
				false, nil, lineTimeout)
			got := []any{lr.Status, lr.Reason, lr.Detail}
			want := []any{test.WantStatus, test.WantReason, test.WantDetail}
			if diff := cmp.Diff(want, got); diff != "" {
				t.Errorf("verdict mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
