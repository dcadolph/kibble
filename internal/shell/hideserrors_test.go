package shell

import (
	"fmt"
	"testing"
)

// TestHidesErrors checks which redirects keep a command's errors from a reader.
func TestHidesErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		In         string
		WantResult bool
	}{{ // Test 0: No redirect hides nothing.
		In: "tool run", WantResult: false,
	}, { // Test 1: Standard output alone leaves errors in view.
		In: "tool run > out.txt", WantResult: false,
	}, { // Test 2: Errors dropped.
		In: "tool run 2>/dev/null", WantResult: true,
	}, { // Test 3: Errors appended to a file.
		In: "tool run 2>> err.log", WantResult: true,
	}, { // Test 4: Both streams to a file.
		In: "tool run &> all.log", WantResult: true,
	}, { // Test 5: The older spelling of the same.
		In: "tool run >& all.log", WantResult: true,
	}, { // Test 6: Errors joined to output that goes to a file.
		In: "tool run > all.log 2>&1", WantResult: true,
	}, { // Test 7: Errors joined to output that stays in view.
		In: "tool run 2>&1", WantResult: false,
	}, { // Test 8: Errors joined to output another program reads.
		In: "tool run 2>&1 | grep -q ok", WantResult: true,
	}, { // Test 9: The short form of the same.
		In: "tool run |& grep -q ok", WantResult: true,
	}, { // Test 10: A plain pipe carries only standard output.
		In: "tool run | head", WantResult: false,
	}, { // Test 11: A redirect inside a group counts.
		In: "(cd src && tool run 2>/dev/null)", WantResult: true,
	}, { // Test 12: Output sent to the error stream stays in view.
		In: "echo hi >&2", WantResult: false,
	}, { // Test 13: Errors closed.
		In: "tool run 2>&-", WantResult: true,
	}, { // Test 14: Quoted text is not a redirect.
		In: `echo "2>/dev/null"`, WantResult: false,
	}, { // Test 15: A line the parser cannot read claims nothing.
		In: "tool run (", WantResult: true,
	}}

	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			if got := HidesErrors(test.In); got != test.WantResult {
				t.Errorf("HidesErrors(%q) = %v, want %v", test.In, got, test.WantResult)
			}
		})
	}
}
