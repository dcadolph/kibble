package main

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/dcadolph/kibble/internal/evidence"
	kplan "github.com/dcadolph/kibble/internal/plan"
	"github.com/dcadolph/kibble/internal/sandbox"
)

// Replaying a document's examples in one container session: the per-line
// outcome types, the run itself, and the image and budget it gets.

// exampleRun carries the per-line outcomes of an example session, so the
// JSON report can show every documented line's result.
type exampleRun struct {
	// Steps are the step outcomes in plan order.
	Steps []exampleStep
}

// exampleStep is the outcome of one plan step.
type exampleStep struct {
	// ID is the plan step ID.
	ID string
	// Doc is the document the block came from, carried so a result can say
	// where to look. One session covers a repository's whole documentation
	// tree, so a block identifier alone no longer locates anything.
	Doc string
	// Heading is the section heading the block appears under.
	Heading string
	// Fresh marks a step whose document ran in an empty directory rather
	// than in the checkout.
	Fresh bool
	// Includes marks a step whose document gives code through an include
	// directive kibble does not render.
	Includes bool
	// Lines are the line outcomes in documented order.
	Lines []lineResult
}

// lineResult is the outcome of one plan line.
type lineResult struct {
	// Cmd is the flattened command, for display.
	Cmd string
	// Status classifies the line.
	Status Status
	// Reason is the machine-readable why behind a skip or gap, empty when the
	// status speaks for itself.
	Reason Reason
	// Code is the exit code the line returned, or -1 when it never ran.
	Code int
	// Detail explains a skip, failure, or documented nonzero exit.
	Detail string
	// Line is the 1-based README line the command sits on, 0 when unknown.
	Line int
	// Synthetic names the fabricated files this line read, carried from the
	// plan so a pass can say what it was a pass against.
	Synthetic []string
	// Setup marks a line that only arranges the session, a cd, an export, or a
	// file the document shows being written. It passing settles no claim.
	Setup bool
	// output is what the line printed, kept for dependency analysis.
	output string
	// sig is the signature that convicted the line, empty for any other
	// verdict, and sigLine is the line of output it matched.
	sig     evidence.Signature
	sigLine string
	// missingFile marks a gap that is a file no documented step creates.
	missingFile bool
	// Note is the plan's remark on the line, carried whatever its verdict.
	Note string
	// cwd is the directory the line ran in, empty when the session did not say.
	cwd string
}

// markerLead is printed before every session marker. A documented command
// whose output ends without a trailing newline would otherwise leave the
// marker appended to that output, where the parser cannot see it.
const markerLead = `\n`

// lineTimeout bounds one wrapped example line, so a command that waits for
// input or serves forever cannot eat the whole session budget.
const lineTimeout = 90 * time.Second

// exampleSkip returns why an example plan is skipped before any container
// starts, or "" when it runs.
func exampleSkip(plan *kplan.Plan) string {
	switch {
	case plan == nil || len(plan.Steps) == 0:
		return "no example blocks found"
	case len(plan.Installs) == 0:
		return "no documented install puts a binary on PATH; examples not run"
	}
	return ""
}

// runExample replays a repo's example plan in one clean container: the
// documented binaries are installed, the repo tree is copied in, and every
// plan step runs in documented order in a single shell, so files and
// environment persist between blocks the way they do in a real terminal.
func (d *DockerRunner) runExample(ctx context.Context, step InstallStep) Result {
	plan := step.plan
	res := Result{Step: step}
	if detail := exampleSkip(plan); detail != "" {
		res.Status = StatusSkipped
		res.Detail = detail
		return res
	}
	pick, ok := d.exampleImage(ctx, plan, step.dir)
	if !ok {
		res.Status = StatusSkipped
		res.Detail = "documented installs need more than one toolchain; no single image serves them"
		return res
	}
	if pick.Blocked != "" {
		res.Status = StatusBlocked
		res.Reason = ReasonMissingDependency
		res.Detail = pick.Blocked
		return res
	}
	image := pick.Name

	script, wrapped := sessionScript(plan, int(d.Timeout.Seconds()), int(d.lineBudget().Seconds()))
	ctx, cancel := context.WithTimeout(ctx, sessionBudget(plan, d.Timeout))
	defer cancel()

	if !emulated(plan) {
		warnArch(ctx, image)
	}
	start := time.Now()
	name := sandbox.Name()
	head := []string{"run", "--rm", "-i", "--name", name}
	if emulated(plan) {
		head = append(head, "--platform", emulatedPlatform)
	}
	args := append(head, append(sandbox.Args(), "-e", "GOTOOLCHAIN=auto", image,
		"bash", "-c", sessionLoader(script))...)
	cmd := exec.CommandContext(ctx, sandbox.Bin(), args...)
	cmd.Cancel = sandbox.RemoveFunc(cmd, name)
	// Decided before the container starts, by a stat-only walk, so a repository
	// that cannot be streamed whole never gets a partial one.
	spec := sessionSpec(plan, step.dir)
	if !treeFits(step.dir, spec) {
		return Result{
			Step: step, Status: StatusError, Duration: time.Since(start),
			Detail: fmt.Sprintf("working tree exceeds the %d MB kibble will stream, so the examples have no verdict",
				repoStreamCap>>20),
		}
	}
	// Streamed rather than buffered. Holding the whole archive in memory is what
	// kept the cap small enough to exclude ordinary projects.
	pr, pw := io.Pipe()
	go func() {
		// The loader reads the script off the front, and the script's own tar
		// reads the tree that follows it.
		_, err := io.WriteString(pw, script)
		if err == nil {
			_, err = treeTarTo(pw, step.dir, spec)
		}
		_ = pw.CloseWithError(err)
	}()
	defer func() { _ = pr.Close() }()
	cmd.Stdin = pr
	out, err := cmd.CombinedOutput()
	dumpRun(step.Kind+"-"+name, script, out)
	if ctx.Err() != nil && errors.Is(context.Cause(ctx), context.Canceled) {
		return Result{
			Step: step, Status: StatusError, Duration: time.Since(start),
			Detail: "run was interrupted, so the examples have no verdict",
		}
	}
	end := sessionEnd{expired: errors.Is(ctx.Err(), context.DeadlineExceeded), err: err}
	res = classifyExample(step, plan, string(out), wrapped, time.Since(start), d.lineBudget(), end)
	res.platform = sandbox.ImagePlatform(ctx, image)
	if image != d.Image {
		res.Image = image
	}
	return pick.noted(res)
}

// exampleImage returns the image an example session runs in. Every documented
// install must be servable by one image, since the session is one shell: a
// project installed with both cargo and npm names two toolchains and is
// reported as a skip rather than run in an image missing one of them. A
// Python session runs on the newest release that the checkout at dir and the
// published releases it installs all support, the same image the standalone
// install runs in, so the install and the examples agree.
func (d *DockerRunner) exampleImage(ctx context.Context, plan *kplan.Plan, dir string) (pick imagePick, ok bool) {
	// A release archive unpacks with whatever its extension asks for, so the
	// session runs where the standalone release step does.
	if releaseAsset(plan) != "" && emulated(plan) {
		return imagePick{Name: emulatedImage}, true
	}
	if releaseAsset(plan) != "" || sourceBuilt(plan) {
		return imagePick{Name: sourceBuildImage}, true
	}
	eco := ""
	for _, in := range plan.Installs {
		if in.Ecosystem == "" {
			continue
		}
		if eco != "" && eco != in.Ecosystem {
			return imagePick{}, false
		}
		eco = in.Ecosystem
	}
	if tc, known := toolchains[eco]; known && tc.Image != "" {
		var published []publishedRelease
		if tc.Name == "python" {
			cmds := make([]string, 0, len(plan.Installs))
			for _, in := range plan.Installs {
				cmds = append(cmds, in.Cmd)
			}
			published = d.publishedReleases(ctx, cmds...)
		}
		return d.toolchainImage(ctx, tc, dir, published...), true
	}
	return imagePick{Name: d.Image}, true
}

// sessionBudget bounds the whole example session: each module build gets the
// install timeout, each runnable line gets a share, and setup gets a grace
// period, capped so one repo cannot stall the run.
func sessionBudget(plan *kplan.Plan, install time.Duration) time.Duration {
	lines := 0
	for _, s := range plan.Steps {
		for _, l := range s.Lines {
			if l.Skip == "" {
				lines++
			}
		}
	}
	budget := time.Duration(len(plan.Installs))*install +
		time.Duration(lines)*20*time.Second + 3*time.Minute
	if budget > 20*time.Minute {
		budget = 20 * time.Minute
	}
	return budget
}

// repoStreamCap bounds what kibble will send into the session. The old cap was
// 20 MB and the whole archive was built in memory first, so the ceiling was
// really the memory three concurrent workers could afford rather than anything
// about documentation. Measured against real projects it was far too low: mise
// carries a 45 MB working tree, hugo 33 MB and eslint 29 MB, all with .git and
// generated directories already excluded, and every one of them came back with
// no verdict at all. Streaming instead of buffering removes the memory reason
// for a small cap, and what is left is a runaway guard.
const repoStreamCap = 512 << 20

// treeSpec says which part of a checkout an archive carries.
type treeSpec struct {
	// sub is the directory under the checkout that is walked, empty for all of
	// it. Archive names stay relative to the checkout either way.
	sub string
	// skip holds the directory names left out.
	skip map[string]bool
	// maxFile is the size above which a file is left out, 0 for no limit.
	maxFile int64
	// whole reports whether a file git tracks is carried whatever its size.
	whole bool
	// dirs reports whether directories get entries of their own, so that an
	// empty one, such as a git ref directory, exists after extraction.
	dirs bool
	// only holds the names directly under the walked directory that are
	// carried, nil for all of them.
	only map[string]bool
}

// leftOut reports whether the entry at path, under the walked directory root,
// is outside what the spec carries. kept holds what git tracks, whose
// directories are carried whatever they are named. The root itself is always
// carried: a checkout cloned into a directory called build is still the
// checkout.
func (s treeSpec) leftOut(root, path string, d fs.DirEntry, kept trackedSet) bool {
	if path == root {
		return false
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return true
	}
	rel = filepath.ToSlash(rel)
	if d.IsDir() && s.skip[d.Name()] && !kept.dirs[rel] {
		return true
	}
	if s.only == nil {
		return false
	}
	top, _, _ := strings.Cut(rel, "/")
	return !s.only[top]
}

// kept returns what git tracks under dir, for a spec with a skip list. Such
// a spec carries a skip-named directory anyway when git tracks files in it.
// The skip list names what a build produces, and a name is only a guess:
// goreleaser keeps source in internal/pipe/dist and k6 in internal/build, and
// leaving those out made the tool unbuildable in the session. What git tracks
// is source by definition.
func (s treeSpec) kept(dir string) trackedSet {
	if len(s.skip) == 0 || s.sub != "" {
		return trackedSet{}
	}
	return tracked(dir)
}

// tooBig reports whether the spec leaves a file out for its size. rel is the
// file's slash-separated path under the checkout.
func (s treeSpec) tooBig(rel string, size int64, kept trackedSet) bool {
	if s.maxFile <= 0 || size <= s.maxFile {
		return false
	}
	return !s.whole || !kept.files[rel]
}

// sessionTree is what an example session receives: the working tree without
// generated directories and without files over 2 MB, so documented example
// files exist in the container.
var sessionTree = treeSpec{skip: tarSkipDirs, maxFile: 2 << 20}

// checkoutTree is what a session that builds the tool from the checkout
// receives: the session tree, with every file git tracks whatever its size.
// The size limit keeps stray output out of the budget, and a build needs the
// source whole: k6 vendors a 4.9 MB table of golang.org/x/text and does not
// compile without it.
var checkoutTree = treeSpec{skip: tarSkipDirs, maxFile: 2 << 20, whole: true}

// sessionSpec returns the tree an example session of plan receives from dir.
// A session whose install is a documented source build takes the git history,
// as the standalone source build does. A session that builds from the
// checkout takes the tracked files whole when that fits under
// [repoStreamCap], and the plain session tree otherwise, so a repository with
// heavy tracked assets still gets a session.
func sessionSpec(plan *kplan.Plan, dir string) treeSpec {
	if sourceBuilt(plan) {
		return gitTree
	}
	if fromCheckout(plan) && treeFits(dir, checkoutTree) {
		return checkoutTree
	}
	return sessionTree
}

// gitTree is what a source build receives: the objects and refs of the
// checkout's git directory, from which the container restores the committed
// tree. Nothing else in that directory is sent. Its config is where a CI
// checkout keeps the token it fetched with and where a remote URL can hold a
// password, and its hooks are programs from the host, so neither may reach a
// container that runs documented commands with the network open.
var gitTree = treeSpec{sub: ".git", dirs: true, only: map[string]bool{
	"HEAD": true, "objects": true, "refs": true, "packed-refs": true, "shallow": true,
}}

// repoFits reports whether the working tree is small enough to stream, and is
// a stat-only walk so the answer is known before a container starts. Deciding
// after the fact is not an option: a partially streamed repository makes a
// document look broken when the missing piece is kibble's.
func repoFits(dir string) bool {
	return treeFits(dir, sessionTree)
}

// treeFits reports whether the part of dir that spec selects fits under
// [repoStreamCap], walking stat-only.
func treeFits(dir string, spec treeSpec) bool {
	if dir == "" {
		return true
	}
	total := int64(0)
	fits := true
	root := filepath.Join(dir, spec.sub)
	kept := spec.kept(dir)
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if spec.leftOut(root, path, d, kept) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		rel, rerr := filepath.Rel(dir, path)
		if err != nil || rerr != nil || spec.tooBig(filepath.ToSlash(rel), info.Size(), kept) {
			return nil
		}
		if total += info.Size(); total > repoStreamCap {
			fits = false
			return filepath.SkipAll
		}
		return nil
	})
	return fits
}

// repoTar packs the repo working tree for the session. Call [repoFits] first:
// this writes whatever it walks and does not decide whether the result is
// complete.
func repoTar(dir string) ([]byte, bool) {
	var buf bytes.Buffer
	truncated, _ := repoTarTo(&buf, dir)
	return buf.Bytes(), truncated
}

// repoTarTo writes the session archive to w as it walks, so nothing larger
// than one file is held at once.
func repoTarTo(w io.Writer, dir string) (bool, error) {
	return treeTarTo(w, dir, sessionTree)
}

// treeTarTo writes the part of dir that spec selects to w as a tar stream,
// one file at a time, and reports whether [repoStreamCap] cut it short.
func treeTarTo(w io.Writer, dir string, spec treeSpec) (bool, error) {
	if dir == "" {
		return false, nil
	}
	truncated := false
	tw := tar.NewWriter(w)
	total := int64(0)
	root := filepath.Join(dir, spec.sub)
	kept := spec.kept(dir)
	_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, rerr := filepath.Rel(dir, path)
		if rerr != nil {
			return nil
		}
		if spec.leftOut(root, path, d, kept) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if spec.dirs && rel != "." {
				if err := tw.WriteHeader(&tar.Header{
					Typeflag: tar.TypeDir, Name: filepath.ToSlash(rel) + "/", Mode: 0o755,
				}); err != nil {
					return filepath.SkipAll
				}
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil || spec.tooBig(filepath.ToSlash(rel), info.Size(), kept) {
			return nil
		}
		if total += info.Size(); total > repoStreamCap {
			truncated = true
			return filepath.SkipAll
		}
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer func() { _ = f.Close() }()
		hdr := &tar.Header{
			Name: filepath.ToSlash(rel),
			Mode: int64(info.Mode().Perm()),
			Size: info.Size(),
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return filepath.SkipAll
		}
		if err := copyPadded(tw, f, info.Size()); err != nil {
			return filepath.SkipAll
		}
		return nil
	})
	err := tw.Close()
	return truncated, err
}

// copyPadded writes exactly size bytes to w, taken from r and then from zeros
// when r runs short. A file that shrank after its tar header was written still
// owes the archive its declared length, and stopping there would cut every
// later file out of the stream and leave a partial repository behind one file
// that changed mid-walk.
func copyPadded(w io.Writer, r io.Reader, size int64) error {
	n, err := io.CopyN(w, r, size)
	if err == nil {
		return nil
	}
	_, err = io.CopyN(w, zeroReader{}, size-n)
	return err
}

// zeroReader reads as an endless run of zero bytes.
type zeroReader struct{}

// Read fills p with zeros.
func (zeroReader) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

// tarSkipDirs are directories a build produces or a package manager fills.
// Streaming them wastes the budget on output nobody documents, and on a big
// repository it pushes the source a document needs past the cap. One that
// holds files git tracks is carried all the same, see kept.
var tarSkipDirs = map[string]bool{
	".git": true, "node_modules": true, "vendor": true, "dist": true,
	"build": true, "target": true, "out": true, ".gradle": true, ".idea": true,
	".next": true, ".venv": true, "__pycache__": true, "coverage": true,
	".terraform": true, ".tox": true, ".pytest_cache": true, ".mypy_cache": true,
}
