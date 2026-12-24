package sandbox

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

// ErrNoTag means the registry answered that it has no such image.
var ErrNoTag = errors.New("no such image tag")

// Pull fetches image unless it is already local. The error wraps ErrNoTag only
// when the registry says the tag does not exist.
func Pull(ctx context.Context, image string) error {
	if exec.CommandContext(ctx, Bin(), "image", "inspect", image).Run() == nil {
		return nil
	}
	out, err := exec.CommandContext(ctx, Bin(), "pull", "-q", image).CombinedOutput()
	if err != nil {
		return pullError(image, string(out), err)
	}
	return nil
}

// pullError reads a failed pull. Docker says a tag is missing as "manifest
// unknown" or as the image's own reference followed by "not found". Any other
// failure, a rate limit or an unreachable registry among them, says nothing of
// the tag.
func pullError(image, out string, err error) error {
	out = strings.TrimSpace(out)
	missing := regexp.MustCompile(`manifest unknown|` + regexp.QuoteMeta(image) + `"?:? not found`)
	if missing.MatchString(out) {
		return fmt.Errorf("%w: %s: %s", ErrNoTag, image, out)
	}
	return fmt.Errorf("pull %s: %w: %s", image, err, out)
}

// ImageEnv returns the value a local image sets for an environment variable,
// or an error when it sets none.
func ImageEnv(ctx context.Context, image, name string) (string, error) {
	out, err := exec.CommandContext(ctx, Bin(), "image", "inspect", "--format",
		"{{range .Config.Env}}{{println .}}{{end}}", image).Output()
	if err != nil {
		return "", fmt.Errorf("inspect %s: %w", image, err)
	}
	for _, l := range strings.Split(string(out), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(l), name+"="); ok {
			return v, nil
		}
	}
	return "", fmt.Errorf("inspect %s: %s is not set", image, name)
}
