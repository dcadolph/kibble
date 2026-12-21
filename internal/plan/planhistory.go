package plan

import (
	"regexp"
	"slices"
	"strings"

	"github.com/dcadolph/kibble/internal/docblock"
)

// ExistingWorkCommit is the line kibble runs in a fresh project that assumes
// the reader's own repository, committing whatever the earlier blocks wrote
// so a command that reads history finds the one commit a reader would have.
const ExistingWorkCommit = `git add -A >/dev/null 2>&1; ` +
	`git commit -q --allow-empty -m "kibble: reader's existing work"`

// ExistingWorkNote is the setup note on that commit.
const ExistingWorkNote = "the document assumes an existing repository"

var (
	// reNeedsHistory matches a command that reads git history: goreleaser's
	// build and release, and git's tag, describe, and log.
	reNeedsHistory = regexp.MustCompile(`\bgoreleaser\s+(?:build|release)\b` +
		`|\bgit\s+(?:tag|describe|log)\b`)
	// reGitInit matches a line that makes a repository itself.
	reGitInit = regexp.MustCompile(`\bgit\s+init\b`)
)

// assumesRepo reports whether a fresh project's document expects the reader
// to already be in a repository of their own: it runs a command that reads
// git history and no block runs git init. goreleaser's quick start makes a
// new Go module and builds it with goreleaser, whose build reads history, and
// its reader is in their own repository with work committed.
func assumesRepo(markdown string) bool {
	needs := false
	for _, block := range docblock.CodeBlocks(markdown) {
		for _, ln := range docblock.LogicalLines(docblock.PrepareLines(block.Lines)) {
			flat := docblock.StripComment(docblock.Flatten(ln))
			if reGitInit.MatchString(flat) {
				return false
			}
			needs = needs || reNeedsHistory.MatchString(flat)
		}
	}
	return needs
}

// needsHistory reports whether a line reads git history.
func needsHistory(flat string) bool {
	return reNeedsHistory.MatchString(docblock.StripComment(flat))
}

// gitRemoteSubs are the git subcommands that talk to a remote.
var gitRemoteSubs = []string{"push", "pull", "fetch", "ls-remote"}

// gitNeedsRemote reports whether any git command in a line talks to a remote.
// kibble never invents one, so in a project standing in for the reader's own
// repository such a line is the reader's alone.
func gitNeedsRemote(flat string) bool {
	for _, c := range gitInvocations(flat) {
		sub, _ := gitSubcommand(c.Words[1:])
		if slices.Contains(gitRemoteSubs, strings.ToLower(sub)) {
			return true
		}
	}
	return false
}
