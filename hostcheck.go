package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dcadolph/kibble/internal/evidence"
)

// One lookup that failed in a container says as much about a busy resolver as
// about the name, and the two print the same words. So a name convicts only
// when kibble asks for it again, after the run, and it is still not there.

// hostState is what a second look says about a name.
type hostState int

const (
	// hostUnknown means that no lookup settled it.
	hostUnknown hostState = iota
	// hostFound means that the name has an address.
	hostFound
	// hostGone means that the name does not exist or has no address.
	hostGone
	// hostBroken means that the name's own servers fail for it, each time.
	hostBroken
)

// HostFinder looks a host name up. It exists so tests can stand in for the
// network.
type HostFinder interface {
	// LookupHost returns the addresses of a host.
	LookupHost(ctx context.Context, host string) ([]string, error)
}

// controlHost is a name that resolves wherever kibble can run its installs. A
// resolver that cannot find it has nothing to say about any other name.
const controlHost = "github.com"

// maxHosts is the most names one run looks up again.
const maxHosts = 10

// hostWaits are the pauses before each look at a name whose servers fail.
var hostWaits = []time.Duration{0, 5 * time.Second, 15 * time.Second}

// hostLimit is how long one look may take. A resolver spends up to ten seconds
// on a name whose servers fail before it says so.
const hostLimit = 15 * time.Second

// confirmHosts looks again at every host that convicted a document and blocks
// the lines whose host is there after all, or cannot be settled. The names are
// asked for together, so the wait is that of the slowest one.
func confirmHosts(ctx context.Context, results []Result, find HostFinder, waits []time.Duration) {
	var hosts []string
	for i := range results {
		r := &results[i]
		if r.Status == StatusFail && r.sig == evidence.DNSTypo {
			hosts = append(hosts, unresolvedHosts(r.Detail, stepText(r.Step))...)
		}
		for _, l := range deadLines(r.example) {
			hosts = append(hosts, unresolvedHosts(l.Detail, l.Cmd)...)
		}
	}
	states := lookAll(ctx, find, hosts, waits)
	for i := range results {
		r := &results[i]
		if r.Status == StatusFail && r.sig == evidence.DNSTypo {
			r.Status, r.Reason, r.Detail = hostVerdict(r.Detail, stepText(r.Step), states)
		}
		lines := deadLines(r.example)
		if len(lines) == 0 {
			continue
		}
		was, wasDetail := summarize(r.example)
		for _, l := range lines {
			l.Status, l.Reason, l.Detail = hostVerdict(l.Detail, l.Cmd, states)
		}
		// A session with a verdict of its own, such as one whose container
		// died, keeps it. The detail keeps the notes around the summary.
		if r.Status != was {
			continue
		}
		now, detail := summarize(r.example)
		r.Status, r.Detail = now, strings.Replace(r.Detail, wasDetail, detail, 1)
	}
}

// deadLines returns the lines of a run that failed on a host that did not
// resolve.
func deadLines(run *exampleRun) []*lineResult {
	if run == nil {
		return nil
	}
	var out []*lineResult
	for si := range run.Steps {
		for li := range run.Steps[si].Lines {
			if l := &run.Steps[si].Lines[li]; l.Status == StatusFail && l.sig == evidence.DNSTypo {
				out = append(out, l)
			}
		}
	}
	return out
}

// stepText is the whole text of an install step.
func stepText(s InstallStep) string {
	return strings.Join(append([]string{s.Raw}, s.Block...), "\n")
}

// lookAll asks for each distinct host at the same time, up to maxHosts of
// them. A host past the limit has no state, which settles nothing.
func lookAll(ctx context.Context, find HostFinder, hosts []string, waits []time.Duration) map[string]hostState {
	var names []string
	for _, h := range hosts {
		if len(names) < maxHosts && !slices.Contains(names, h) {
			names = append(names, h)
		}
	}
	found := make([]hostState, len(names))
	var wg sync.WaitGroup
	for i, h := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			found[i] = lookAgain(ctx, find, h, waits)
		}()
	}
	wg.Wait()
	states := map[string]hostState{}
	for i, h := range names {
		states[h] = found[i]
	}
	return states
}

// worstHost returns the host that settles a line: one that is not there, or
// else one that is, or else any.
func worstHost(hosts []string, states map[string]hostState) (string, hostState) {
	name, state := "", hostUnknown
	for _, h := range hosts {
		switch s := states[h]; {
		case s == hostGone || s == hostBroken:
			return h, s
		case name == "" || s == hostFound:
			name, state = h, s
		}
	}
	return name, state
}

// hostVerdict gives the verdict after the second look.
func hostVerdict(detail, cmd string, states map[string]hostState) (Status, Reason, string) {
	host, state := worstHost(unresolvedHosts(detail, cmd), states)
	switch state {
	case hostGone:
		return StatusFail, "", detail + "; looked up again after the run, and it does not exist"
	case hostBroken:
		return StatusFail, "", detail + "; looked up again after the run, and its name servers fail every time"
	case hostFound:
		return StatusBlocked, ReasonUnreachable, fmt.Sprintf(
			"the container could not resolve %s, and it resolves now, so the lookup failed and not the document", host)
	}
	return StatusBlocked, ReasonUnreachable,
		"a host did not resolve in the container, and a second lookup settled nothing: " + detail
}

// reNamedHost matches the host a resolver's message names.
var reNamedHost = regexp.MustCompile(`(?:resolve host: |lookup |ENOTFOUND )([\w-]+(?:\.[\w-]+)+)`)

// unresolvedHosts returns the host the message names, or every host the
// document wrote on the line when it names none.
func unresolvedHosts(detail, cmd string) []string {
	_, hosts := evidence.Literals(cmd)
	if m := reNamedHost.FindStringSubmatch(detail); m != nil && slices.Contains(hosts, m[1]) {
		return []string{m[1]}
	}
	return slices.DeleteFunc(hosts, func(h string) bool { return !strings.Contains(h, ".") })
}

// lookAgain asks for a name until an answer settles it. A name that does not
// exist is asked for once more, and one whose servers fail is asked for at
// every wait, since an overloaded resolver gives the same answer for a moment.
func lookAgain(ctx context.Context, find HostFinder, host string, waits []time.Duration) hostState {
	last := hostUnknown
	for i, w := range waits {
		select {
		case <-ctx.Done():
			return hostUnknown
		case <-time.After(w):
		}
		now := lookOnce(ctx, find, host)
		if now == hostFound || now == hostUnknown || i > 0 && now != last {
			if now == hostFound {
				return hostFound
			}
			return hostUnknown
		}
		if now == hostGone && i > 0 {
			break
		}
		last = now
	}
	if last == hostUnknown || lookOnce(ctx, find, controlHost) != hostFound {
		return hostUnknown
	}
	return last
}

// lookOnce asks for one name. The dot at its end keeps the resolver from trying
// the search domains of this machine.
func lookOnce(ctx context.Context, find HostFinder, host string) hostState {
	ctx, cancel := context.WithTimeout(ctx, hostLimit)
	defer cancel()
	addrs, err := find.LookupHost(ctx, host+".")
	var dns *net.DNSError
	switch {
	case err == nil && len(addrs) > 0:
		return hostFound
	case !errors.As(err, &dns) || dns.IsTimeout:
		return hostUnknown
	case dns.IsNotFound:
		return hostGone
	case dns.Err == "server misbehaving":
		return hostBroken
	}
	return hostUnknown
}

// systemHosts is the finder a run uses. Go's own resolver tells a name that
// does not exist from a server that fails, and the system's does not.
var systemHosts = &net.Resolver{PreferGo: true}
