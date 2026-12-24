package main

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dcadolph/kibble/internal/sandbox"
)

// Python images that do not exist. A project can allow a Python newer than any
// released, as "<3.20" does, and one older than any image, and the tag its
// range picks is missing either way.

// PythonReader reads which Python an image holds. It exists so tests can stand
// in for the registry.
type PythonReader interface {
	// PythonMinor returns the Python 3 minor release image holds, or an error
	// wrapping sandbox.ErrNoTag when the registry has no such image.
	PythonMinor(ctx context.Context, image string) (int, error)
}

// PythonReaderFunc adapts a function to the PythonReader interface.
type PythonReaderFunc func(ctx context.Context, image string) (int, error)

// PythonMinor calls f.
func (f PythonReaderFunc) PythonMinor(ctx context.Context, image string) (int, error) {
	return f(ctx, image)
}

// pythonPullTimeout bounds fetching one image, which the step would otherwise
// fetch itself.
const pythonPullTimeout = 5 * time.Minute

// readPythonMinor fetches image when it is not local and reads the version the
// official Python images set in their environment.
func readPythonMinor(ctx context.Context, image string) (int, error) {
	ctx, cancel := context.WithTimeout(ctx, pythonPullTimeout)
	defer cancel()
	if err := sandbox.Pull(ctx, image); err != nil {
		return 0, err
	}
	version, err := sandbox.ImageEnv(ctx, image, "PYTHON_VERSION")
	if err != nil {
		return 0, err
	}
	parts := strings.Split(version, ".")
	if len(parts) < 2 || parts[0] != "3" {
		return 0, fmt.Errorf("python version: %s states %q", image, version)
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		return 0, fmt.Errorf("python version: %s states %q: %w", image, version, err)
	}
	return minor, nil
}

// pythonAnswer is what was read of one image.
type pythonAnswer struct {
	// minor is the Python 3 minor release the image holds.
	minor int
	// err wraps sandbox.ErrNoTag when the image does not exist, nil otherwise.
	err error
}

// pythonImages remembers what a run read of each Python image. Only an answer
// is kept, so a registry that could not be reached is asked again.
type pythonImages struct {
	// mu guards read.
	mu sync.Mutex
	// read holds the answer for each image.
	read map[string]pythonAnswer
}

// minor returns what reader says of image, asking until it answers once.
func (p *pythonImages) minor(ctx context.Context, reader PythonReader, image string) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if a, ok := p.read[image]; ok {
		return a.minor, a.err
	}
	minor, err := reader.PythonMinor(ctx, image)
	if err != nil && !errors.Is(err, sandbox.ErrNoTag) {
		return 0, err
	}
	if p.read == nil {
		p.read = map[string]pythonAnswer{}
	}
	p.read[image] = pythonAnswer{minor: minor, err: err}
	return minor, err
}

// availablePython returns the image pythonImage picks, or the default image
// when the registry has no such tag and the default's Python is inside the
// stated range. Outside the range the pick is blocked, since the default would
// break the project's own limit. A registry that gives no answer leaves the
// pick alone, and the step then reports the container client's own error.
func (d *DockerRunner) availablePython(ctx context.Context, dir string, published ...publishedRelease) imagePick {
	pick, def := pythonImage(dir, published...), toolchains["python"].Image
	if pick.Blocked != "" || pick.Name == def {
		return pick
	}
	reader := d.Pythons
	if reader == nil {
		reader = PythonReaderFunc(readPythonMinor)
	}
	if _, err := d.images.minor(ctx, reader, pick.Name); !errors.Is(err, sandbox.ErrNoTag) {
		return pick
	}
	minor, err := d.images.minor(ctx, reader, def)
	if err != nil {
		return pick
	}
	all, stated, _ := supportedPython(dir, published...)
	if minor < all.Min || minor > all.Max {
		return imagePick{Blocked: stated + ", and no image for it exists"}
	}
	return imagePick{Name: def}
}
