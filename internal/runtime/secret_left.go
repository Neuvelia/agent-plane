package runtime

import (
	"context"
	"errors"
	"fmt"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// What an interrupted node run left in a shared workspace (ADR-0029, amendment
// 2026-12-31, #722). The window of a retry opens over those files and sees no
// change in them, so a resume searches the work tree of each retried node for
// the node's own secrets before any node starts. A file with a value blocks the
// node in enforce mode; audit mode adds it to the node run's one
// secret_in_workspace check. The search says that the workspace holds a value,
// never who wrote it.

// newRunAdvice closes the message of every block before a retry: the run ends
// with it.
const newRunAdvice = "This run is now finished and the work it accepted is not reused; start a new run"

// errLeftSecretBlocked is why a retried node did not start. The text is fixed:
// it holds no path, command or value.
var errLeftSecretBlocked = fmt.Errorf("%w: before the retry, a file that is changed, untracked or ignored in its workspace "+
	"holds the value of a secret of this node (secret_in_workspace); this does not say who wrote the file. "+
	"Remove the value from the files the check names. "+newRunAdvice, errPolicyBlocked)

// errLeftUnread makes a search that left a listed file unread one without
// evidence, as an unreadable file makes a scan window.
var errLeftUnread = errors.New("a file of the work tree could not be read")

// searchLeft searches for the retried nodes that hold a secret and share their
// workspace. Nothing is done for any other node, nor when the log is lost.
func (m *runMachine) searchLeft(ctx context.Context, retried []string, start secrets.RunStart) {
	if m.logLost() {
		return
	}
	for _, id := range retried {
		targets := m.secretEnvFor(id, m.definition.Nodes[id]).Targets()
		if len(targets) == 0 || m.isolation.nodes[id] {
			continue
		}
		if m.scans.left == nil {
			m.scans.left = map[string]scanObservation{}
		}
		root := scanRoot(nodeWork{id: id, node: m.definition.Nodes[id]})
		m.scans.left[id] = m.searchWorkTree(ctx, root, start, targets)
	}
}

func (m *runMachine) searchWorkTree(ctx context.Context, root string, start secrets.RunStart, targets []secrets.ScanTarget) scanObservation {
	if m.scanner == nil {
		return scanObservation{err: errScannerNotConfigured}
	}
	ctx, cancel := context.WithTimeout(ctx, scanTimeout)
	defer cancel()
	started := m.clock.Now()
	report, err := m.scanner.SearchWorkTree(ctx, root, start, targets)
	if err == nil && len(report.Findings) == 0 && leftUnread(report.Gaps) {
		err = errLeftUnread
	}
	return scanObservation{report: report, err: err, duration: m.clock.Now().Sub(started)}
}

// leftUnread reports a file that could not be read or a folder that could not
// be opened. Every other gap makes the search incomplete instead.
func leftUnread(gaps []secrets.ScanGap) bool {
	for _, gap := range gaps {
		if gap.Reason == secrets.GapUnreadable || gap.Reason == secrets.GapNotRegularFile {
			return true
		}
	}
	return false
}

// with adds what the search before the retry found to what the window saw.
// Findings of either stay findings, also when the other gave no evidence;
// missing reports that one of the two gave none. Without findings that makes
// the whole unobserved.
func (o scanObservation) with(left *scanObservation) (seen scanObservation, missing bool) {
	if left == nil {
		return o, o.err != nil
	}
	seen = scanObservation{report: secrets.Merge(o.report, left.report), duration: o.duration + left.duration}
	if len(seen.report.Findings) == 0 {
		seen.err = errors.Join(o.err, left.err)
	}
	return seen, o.err != nil || left.err != nil
}

func (b *scanBook) leftFor(id string) *scanObservation {
	left, ok := b.left[id]
	if !ok {
		return nil
	}
	return &left
}

// closeSecretCheck is the secret check of a window closed unread. What the
// search before the retry found is still recorded.
func (m *runMachine) closeSecretCheck(id string, left *scanObservation) {
	check := unobservedCheck(scanObservation{}, "scan_not_completed")
	if left != nil && len(left.report.Findings) > 0 {
		check = secretScanCheck(*left, pathRedactor(m.redaction))
	}
	m.emitSecretScan(id, check)
	m.recordSecretViolation(&completedNode{id: id}, check)
}

// startReady moves a ready node to running. stop ends the batch, and proceed is
// false for a node that the enforced policy does not allow to start.
func (m *runMachine) startReady(id string) (proceed, stop bool) {
	if m.logLost() || !m.unlessSuspended(func() { m.transitionNode(id, run.NodeRunning) }) {
		return false, true // the node stays unstarted
	}
	m.emitPolicyEvaluated(id)
	return !m.blockedByLeft(id), false
}

// blockedByLeft ends a node that is about to start when the enforced policy
// does not allow it to run over what was found: it records the same facts as a
// block found by the window and fails the node without starting its command. It
// reports whether it did. With a lost log it does nothing.
func (m *runMachine) blockedByLeft(id string) bool {
	left := m.scans.leftFor(id)
	if left == nil || m.logLost() || m.policy[id].Mode != events.PolicyModeEnforce ||
		left.err == nil && len(left.report.Findings) == 0 {
		return false
	}
	check := secretScanCheck(*left, pathRedactor(m.redaction))
	m.emitSecretScan(id, check)
	work := completedNode{id: id}
	if left.err != nil {
		m.recordUnobservedScan(&work, []string{events.PolicyPermissionSecrets})
	} else {
		m.recordSecretViolation(&work, check)
	}
	m.nodes[id].Failure = &run.Failure{NodeID: id, Kind: run.FailurePolicyBlocked, Err: leftBlockCause(*left, pathRedactor(m.redaction))}
	m.transitionNode(id, run.NodeFailed)
	return true
}

// leftBlockCause says why the retry did not start. A file name is redacted and
// quoted, because it is untrusted text.
func leftBlockCause(left scanObservation, redact func(string) string) error {
	switch {
	case left.err == nil:
		return errLeftSecretBlocked
	case !errors.Is(left.err, errLeftUnread):
		return fmt.Errorf("%w: before the retry, its workspace could not be searched (scan_unobserved): Git or the scanner "+
			"gave no evidence, for example because the folder is not the root of a Git work tree with a commit, it has a file name "+
			"that Git cannot give as UTF-8, or it has too many files. "+newRunAdvice, errPolicyBlocked)
	}
	what := "a folder of its workspace could not be opened"
	if unread := left.report.Unread; len(unread) > 0 {
		what = fmt.Sprintf("%q in its workspace could not be read or is not a regular file", redact(unread[0]))
	}
	return fmt.Errorf("%w: before the retry, %s (scan_unobserved); make it readable or remove it. "+newRunAdvice, errPolicyBlocked, what)
}
