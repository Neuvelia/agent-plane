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

// errLeftSecretBlocked is why a retried node did not start. The text is fixed:
// it holds no path, command or value.
var errLeftSecretBlocked = fmt.Errorf("%w: before the retry, a file that is changed, untracked or ignored in its workspace "+
	"holds the value of a secret of this node (secret_in_workspace); this does not say who wrote the file. "+
	"Remove the value from the files the check names, then start a new run", errPolicyBlocked)

// errLeftUnread makes a search that left a listed file unread one without
// evidence, as an unreadable file makes a scan window.
var errLeftUnread = errors.New("a file of the work tree could not be read")

// searchLeft searches for the retried nodes that hold a secret and share their
// workspace. Nothing is done for any other node.
func (m *runMachine) searchLeft(ctx context.Context, retried []string) {
	for _, id := range retried {
		targets := m.secretEnvFor(id, m.definition.Nodes[id]).Targets()
		if len(targets) == 0 || m.isolation.nodes[id] {
			continue
		}
		if m.scans.left == nil {
			m.scans.left = map[string]scanObservation{}
		}
		m.scans.left[id] = m.searchWorkTree(ctx, scanRoot(nodeWork{id: id, node: m.definition.Nodes[id]}), targets)
	}
}

func (m *runMachine) searchWorkTree(ctx context.Context, root string, targets []secrets.ScanTarget) scanObservation {
	if m.scanner == nil {
		return scanObservation{err: errScannerNotConfigured}
	}
	ctx, cancel := context.WithTimeout(ctx, scanTimeout)
	defer cancel()
	started := m.clock.Now()
	report, err := m.scanner.SearchWorkTree(ctx, root, targets)
	if err == nil && len(report.Findings) == 0 && leftUnread(report.Gaps) {
		err = errLeftUnread
	}
	return scanObservation{report: report, err: err, duration: m.clock.Now().Sub(started)}
}

// leftUnread reports a file that could not be read at all. A file or byte over
// a bound is an incomplete search instead, as for any node run.
func leftUnread(gaps []secrets.ScanGap) bool {
	for _, gap := range gaps {
		if gap.Reason == secrets.GapUnreadable || gap.Reason == secrets.GapNotRegularFile {
			return true
		}
	}
	return false
}

// with adds what the search before the retry found to what the window saw.
// Findings of either stay findings; without any, a missing observation of
// either leaves the whole unobserved.
func (o scanObservation) with(left *scanObservation) scanObservation {
	if left == nil || o.err != nil {
		return o
	}
	merged := scanObservation{report: secrets.Merge(o.report, left.report), duration: o.duration + left.duration}
	if len(merged.report.Findings) == 0 {
		merged.err = left.err
	}
	return merged
}

func (b *scanBook) leftFor(id string) *scanObservation {
	left, ok := b.left[id]
	if !ok {
		return nil
	}
	return &left
}

// blockedByLeft ends a node that is about to start when the enforced policy
// does not allow it to run over what was found: it records the same facts as a
// block found by the window and fails the node without starting its command. It
// reports whether it did.
func (m *runMachine) blockedByLeft(id string) bool {
	left := m.scans.leftFor(id)
	if left == nil || m.policy[id].Mode != events.PolicyModeEnforce || left.err == nil && len(left.report.Findings) == 0 {
		return false
	}
	check := secretScanCheck(*left, pathRedactor(m.redaction))
	m.emitSecretScan(id, check)
	work, cause := completedNode{id: id}, errLeftSecretBlocked
	if left.err != nil {
		cause = errScanUnobservedBlocked
		m.recordUnobservedScan(&work, []string{events.PolicyPermissionSecrets})
	} else {
		m.recordSecretViolation(&work, check)
	}
	m.nodes[id].Failure = &run.Failure{NodeID: id, Kind: run.FailurePolicyBlocked, Err: cause}
	m.transitionNode(id, run.NodeFailed)
	return true
}
