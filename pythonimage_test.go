package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/dcadolph/kibble/internal/sandbox"
)

// testPythons is a registry whose python:3 image holds latest and that has a
// tag for each of the given minor releases and no other.
func testPythons(latest int, tags ...int) PythonReader {
	return PythonReaderFunc(func(_ context.Context, image string) (int, error) {
		var minor int
		if image == "python:3" {
			return latest, nil
		}
		if _, err := fmt.Sscanf(image, "python:3.%d", &minor); err != nil || !slices.Contains(tags, minor) {
			return 0, fmt.Errorf("%w: %s", sandbox.ErrNoTag, image)
		}
		return minor, nil
	})
}

// TestAvailablePython checks what a step runs on when the tag its range picks
// does not exist, and that an unreachable registry changes nothing.
func TestAvailablePython(t *testing.T) {
	t.Parallel()
	down := PythonReaderFunc(func(context.Context, string) (int, error) {
		return 0, errors.New("toomanyrequests")
	})
	tests := []struct {
		Checkout string
		Release  string
		Reader   PythonReader
		Want     imagePick
	}{{ // Test 0: a limit above the newest release falls back with no note.
		Checkout: ">=3.8,<3.20", Reader: testPythons(15, 14, 15), Want: imagePick{Name: "python:3"},
	}, { // Test 1: a limit older than any image blocks.
		Checkout: "<3.1", Reader: testPythons(15, 14, 15),
		Want: imagePick{Blocked: "the project states Python <3.1, and no image for it exists"},
	}, { // Test 2: a registry that gives no answer keeps the pick.
		Checkout: ">=3.8,<3.20", Reader: down, Want: imagePick{Name: "python:3.19"},
	}, { // Test 3: a tag that exists is used as before.
		Checkout: ">=3.8,<3.15", Reader: testPythons(15, 14, 15), Want: imagePick{Name: "python:3.14"},
	}, { // Test 4: the release's limit is the missing one, and its note goes too.
		Checkout: ">=3.8", Release: "<3.20", Reader: testPythons(15, 14, 15), Want: imagePick{Name: "python:3"},
	}, { // Test 5: the default is older than the range's lower bound.
		Checkout: ">=3.16,<3.18", Reader: testPythons(15, 14, 15),
		Want: imagePick{Blocked: "the project states Python >=3.16,<3.18, and no image for it exists"},
	}}
	for testNum, test := range tests {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			d := &DockerRunner{Pythons: test.Reader}
			var published []publishedRelease
			if test.Release != "" {
				published = append(published, publishedRelease{Name: "tool", Version: "1", Python: test.Release})
			}
			got := d.availablePython(t.Context(), newPythonCheckout(t, test.Checkout), published...)
			if diff := cmp.Diff(test.Want, got); diff != "" {
				t.Errorf("pick mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// TestPythonImagesRemembers checks that an answer is asked for once and that a
// failure to reach the registry is not kept.
func TestPythonImagesRemembers(t *testing.T) {
	t.Parallel()
	for testNum, test := range []struct {
		Err       error
		WantAsked int
	}{
		{Err: nil, WantAsked: 1},                   // Test 0: A version.
		{Err: sandbox.ErrNoTag, WantAsked: 1},      // Test 1: No such tag.
		{Err: errors.New("timeout"), WantAsked: 2}, // Test 2: No answer.
	} {
		t.Run(fmt.Sprintf("test %d", testNum), func(t *testing.T) {
			t.Parallel()
			asked := 0
			reader := PythonReaderFunc(func(context.Context, string) (int, error) {
				asked++
				return 14, test.Err
			})
			var images pythonImages
			for range 2 {
				if _, err := images.minor(t.Context(), reader, "python:3.14"); !errors.Is(err, test.Err) {
					t.Errorf("err = %v, want %v", err, test.Err)
				}
			}
			if asked != test.WantAsked {
				t.Errorf("asked %d times, want %d", asked, test.WantAsked)
			}
		})
	}
}
