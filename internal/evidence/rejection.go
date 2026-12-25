package evidence

import (
	"regexp"
	"slices"
	"strings"
)

// parserSignatures are the signatures an argument parser writes: the tool read
// the command and refused its words. No file, account, network, or terminal
// changes that answer.
var parserSignatures = []struct {
	Sig Signature
	RX  *regexp.Regexp
}{
	{UnknownFlag, reUnknownFlag},
	{UnknownCommand, reUnknownCommand},
	{InvalidValue, reInvalidValue},
	{UsageRejected, reUsageRejected},
	{ConflictingFlags, reConflictingFlags},
}

var (
	// reNamed captures the words a refusal can name: a quoted word, or a flag
	// written bare.
	reNamed = regexp.MustCompile("['\"`]([^'\"`]+)['\"`]|(?:^|[\\s(])(-{1,2}[\\w?][\\w.-]*)")
	// reShorthand captures the cluster of short flags in which pflag met one it
	// does not know. The cluster starts at the letter pflag stopped on.
	reShorthand = regexp.MustCompile(`unknown shorthand flag: '.' in -(\S+)`)
	// reRefusedList captures what argparse and yargs list bare after a colon.
	// Yargs leaves the dashes off.
	reRefusedList = regexp.MustCompile(`(?:unrecognized arguments|^Unknown arguments?): (.+)`)
	// reCluster matches a word of single-letter flags.
	reCluster = regexp.MustCompile(`^-[A-Za-z]+$`)
)

// Rejection is a parser refusing words of the command.
type Rejection struct {
	// Sig is the signature the line matched.
	Sig Signature
	// Line is the line of output that matched.
	Line string
	// Word is the word of the command the line names, empty when it names none
	// that the command wrote.
	Word string
}

// Rejected returns the first line of the output on which a parser refuses the
// command, preferring one that names a word the command wrote. words are the
// command's words as the shell passes them.
func Rejected(output string, words []string) (Rejection, bool) {
	var first Rejection
	for _, l := range strings.Split(output, "\n") {
		for _, p := range parserSignatures {
			if !p.RX.MatchString(l) {
				continue
			}
			r := Rejection{Sig: p.Sig, Line: strings.TrimSpace(l), Word: refusedWord(p.Sig, l, words)}
			if r.Word != "" {
				return r, true
			}
			if first.Sig == "" {
				first = r
			}
			break
		}
	}
	return first, first.Sig != ""
}

// refusedWord returns the word of the command that a refusal names, or empty
// when it names none the command wrote. A refused argument count names no
// word, whatever else the line quotes.
func refusedWord(sig Signature, line string, words []string) string {
	switch sig {
	case UsageRejected:
		return ""
	case UnknownCommand:
		// The line also quotes the tool's own name, which is always a word of
		// the command, so only the subcommand it refuses counts.
		if name := RejectedCommand(line); name != "" && slices.Contains(words, name) {
			return name
		}
		return ""
	case UnknownFlag:
		if m := reShorthand.FindStringSubmatch(line); m != nil {
			return find(words, func(w string) bool {
				return strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && strings.HasSuffix(w, m[1])
			})
		}
		if m := reRefusedList.FindStringSubmatch(line); m != nil {
			for _, n := range strings.Fields(strings.ReplaceAll(m[1], ",", " ")) {
				if w := find(words, func(w string) bool { return w == n || flagName(w) == flagName(n) }); w != "" {
					return w
				}
			}
			return ""
		}
	}
	for _, m := range reNamed.FindAllStringSubmatch(line, -1) {
		n := m[1] + m[2]
		w := find(words, func(w string) bool { return names(sig, n, w) })
		// Only the first name on an unknown flag's line is the refused one. A
		// later one is the parser's suggestion.
		if w != "" || sig == UnknownFlag {
			return w
		}
	}
	return ""
}

// names reports whether n, as a parser wrote it, is the command's word w. A
// flag is compared without its dashes, since Go's flag package reports --bogus
// as -bogus, and without a value joined by an equals sign. A single letter may
// sit in a cluster, and a refused value may be the one joined to its flag.
func names(sig Signature, n, w string) bool {
	if w == n {
		return true
	}
	if !strings.HasPrefix(w, "-") {
		return false
	}
	if !strings.HasPrefix(n, "-") {
		_, value, joined := strings.Cut(w, "=")
		return sig == InvalidValue && joined && value == n
	}
	if flagName(w) == flagName(n) {
		return true
	}
	return len(n) == 2 && reCluster.MatchString(w) && strings.Contains(w[1:], n[1:])
}

// flagName returns a flag without its dashes and without a value joined to it.
func flagName(w string) string {
	name, _, _ := strings.Cut(strings.TrimLeft(w, "-"), "=")
	return name
}

// find returns the first word ok accepts, or empty.
func find(words []string, ok func(string) bool) string {
	if i := slices.IndexFunc(words, ok); i >= 0 {
		return words[i]
	}
	return ""
}
