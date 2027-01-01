package runtime

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/Neuvelia/tarmind/internal/app/trace"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// What an interrupted node run left in a shared workspace (ADR-0029, amendment
// 2026-12-31, #722). The window of a retry opens over those files and sees no
// change in them, so a resume searches the work tree of each retried node for
// the node's own secrets before it writes anything. In enforce mode a file with
// a value, or a workspace that cannot be searched, refuses the resume: the run
// stays interrupted. Audit mode adds a finding to the node run's one
// secret_in_workspace check. The search says that the workspace holds a value,
// never who wrote it.
//
// The work tree is searched once. In enforce mode the window of the node opens
// before that search, and lookAgain reads only what changed since, before the
// first node starts: a file with the value that appeared meanwhile blocks the
// node (blockedByLeft). What appears later is in the same window, which is read
// when the node ends.

// leftSearch is what the search of a resume needs.
type leftSearch struct {
	scanner WorkspaceScanner
	clock   trace.Clock
	start   secrets.RunStart
}

// leftBehind is what one retried node would start over.
type leftBehind struct {
	search scanObservation
	// window is open since before the search; nil when enforced policy does not
	// govern the node.
	window *scanSession
}

// searchLeft searches for the retried nodes that hold a secret and share their
// workspace, and does nothing for any other node. It refuses the resume when the
// enforced policy lets one of them not start. It writes nothing. Each search has
// the bound of a scan; the run limit does not count it, because the run has not
// gone on yet.
func (r resumedRun) searchLeft(ctx context.Context, prepared runPreparation) (map[string]leftBehind, error) {
	owned, done, err := ownedChecks(ctx, r.options)
	if err != nil {
		return nil, err
	}
	defer done()
	search := leftSearch{scanner: r.options.WorkspaceScanner, clock: r.options.Clock, start: recordedStart(r.Log)}
	left := map[string]leftBehind{}
	var unsafe []resume.UnsafeRetry
	for _, id := range slices.Sorted(slices.Values(r.Plan.Retried)) {
		targets := prepared.grants[id].Targets()
		if len(targets) == 0 || prepared.isolation.nodes[id] {
			continue
		}
		enforced := prepared.policy.evaluated[id].Mode == events.PolicyModeEnforce
		found := search.node(owned, scanRoot(nodeWork{id: id, node: r.definition.Nodes[id]}), targets, enforced)
		if err := ctx.Err(); err != nil { // a search that was cut short is no fact
			return nil, err
		}
		if enforced && found.search.blocks() {
			unsafe = append(unsafe, unsafeRetry(id, found.search, pathRedactor(prepared.redactionTemplate)))
		}
		left[id] = found
	}
	if len(unsafe) > 0 {
		return nil, resume.RefuseRetries(unsafe)
	}
	return left, nil
}

// node searches the work tree at root. With window it first opens the window of
// the node, and a window that does not open leaves the node without evidence.
func (s leftSearch) node(ctx context.Context, root string, targets []secrets.ScanTarget, window bool) leftBehind {
	var found leftBehind
	if window {
		session := openWindow(ctx, s.scanner, root)
		found.window = &session
	}
	found.search = s.workTree(ctx, root, targets)
	if found.window != nil && len(found.search.report.Findings) == 0 {
		found.search.err = errors.Join(found.search.err, found.window.err)
	}
	return found
}

func (s leftSearch) workTree(ctx context.Context, root string, targets []secrets.ScanTarget) scanObservation {
	if s.scanner == nil {
		return scanObservation{err: errScannerNotConfigured}
	}
	ctx, cancel := context.WithTimeout(ctx, scanTimeout)
	defer cancel()
	started := s.clock.Now()
	report, err := s.scanner.SearchWorkTree(ctx, root, s.start, targets)
	return scanObservation{report: report, err: err, duration: s.clock.Now().Sub(started)}.judged()
}

// errLeftUnread makes a search that left a listed file unread one without
// evidence, as an unreadable file makes a scan window.
var errLeftUnread = errors.New("a file of the work tree could not be read")

// judged is o without evidence when it found nothing and a file could not be
// read or a folder not be opened. Every other gap makes it incomplete instead.
func (o scanObservation) judged() scanObservation {
	unread := slices.ContainsFunc(o.report.Gaps, func(gap secrets.ScanGap) bool {
		return gap.Reason == secrets.GapUnreadable || gap.Reason == secrets.GapNotRegularFile
	})
	if o.err == nil && len(o.report.Findings) == 0 && unread {
		o.err = errLeftUnread
	}
	return o
}

// blocks reports whether enforce mode does not let a node start over o.
func (o scanObservation) blocks() bool { return o.err != nil || len(o.report.Findings) > 0 }

// unsafeRetry is what the refusal says about one node. The files are redacted
// and bounded like those of a recorded violation.
func unsafeRetry(id string, left scanObservation, redact func(string) string) resume.UnsafeRetry {
	unsafe := resume.UnsafeRetry{NodeID: id, Reason: events.PolicyReasonScanUnobserved}
	switch {
	case left.err == nil:
		violation := secretViolation(secretScanCheck(left, redact), events.PolicyOutcomeBlocked)
		unsafe.Reason, unsafe.Files, unsafe.Omitted = events.PolicyReasonSecretInWorkspace, violation.Evidence, violation.Omitted
	case errors.Is(left.err, errLeftUnread) && len(left.report.Unread) > 0:
		violation := boundedViolation(events.PolicyViolationPayload{Evidence: left.report.Unread}, events.PolicyOutcomeBlocked, redact)
		unsafe.Files, unsafe.Omitted = violation.Evidence, violation.Omitted
	default:
		unsafe.Cause = unsearchedCause(left, redact)
	}
	return unsafe
}

// takeLeft gives the machine what the search found, and the windows that are
// open since before it.
func (m *runMachine) takeLeft(left map[string]leftBehind) {
	m.scans.left = map[string]scanObservation{}
	for id, found := range left {
		m.scans.left[id] = found.search
		if found.window == nil {
			continue
		}
		session := *found.window
		session.permissions = m.scanPlanFor(nodeWork{id: id, node: m.definition.Nodes[id]}).observedPermissions()
		session.left = m.scans.leftFor(id)
		m.scans.store(id, session)
	}
}

// lookAgain reads, for the nodes whose window is open since before the search of
// the resume, what changed meanwhile. What blocks a node replaces what the
// search found. A run that is not resumed has no such window, and nothing is
// done when the log is lost.
func (m *runMachine) lookAgain(ctx context.Context) {
	for _, id := range slices.Sorted(maps.Keys(m.scans.left)) {
		session, open := m.scans.lookup(id)
		if !open || m.logLost() {
			continue
		}
		targets := m.secretEnvFor(id, m.definition.Nodes[id]).Targets()
		if again := m.observe(ctx, session, targets).judged(); again.blocks() {
			m.scans.left[id] = again
		}
	}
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
// reports whether it did. With a lost log it does nothing. The search of the
// resume refuses such a start before anything is written, so this is the second
// line, for what lookAgain saw.
func (m *runMachine) blockedByLeft(id string) bool {
	left := m.scans.leftFor(id)
	if left == nil || m.logLost() || m.policy[id].Mode != events.PolicyModeEnforce || !left.blocks() {
		return false
	}
	m.scans.take(id)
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

// leftBlockCause says why the retry did not start although the search of the
// resume let it: the run ends with this block, and its accepted work with it.
func leftBlockCause(left scanObservation, redact func(string) string) error {
	const advice = ". The check before the run was resumed had passed. This run is now finished and the work it accepted is not reused; start a new run"
	if left.err != nil {
		return fmt.Errorf("%w: before the retry, %s (scan_unobserved)"+advice, errPolicyBlocked, unsearchedCause(left, redact))
	}
	return fmt.Errorf("%w: before the retry, a file that is new or changed in its workspace "+
		"holds the value of a secret of this node (secret_in_workspace); this does not say who wrote the file. "+
		"Remove the value from the files the check names"+advice, errPolicyBlocked)
}

// unsearchedCause says why a search gave no evidence. A file name is redacted
// and quoted, because it is untrusted text.
func unsearchedCause(left scanObservation, redact func(string) string) string {
	switch {
	case !errors.Is(left.err, errLeftUnread):
		return "its workspace could not be searched: Git or the scanner gave no evidence, for example because the folder " +
			"is not the root of a Git work tree with a commit, it has a file name that Git cannot give as UTF-8, it has too " +
			"many files or the search took too long"
	case len(left.report.Unread) > 0:
		return fmt.Sprintf("%q in its workspace could not be read or is not a regular file; make it readable or remove it", redact(left.report.Unread[0]))
	}
	return "a folder of its workspace could not be opened; make it readable or remove it"
}
