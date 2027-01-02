package runtime

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/scope"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// WorkspaceScanner opens an observation window over a node's workspace root
// before the node runs (F3.8 requirement 13, ADR-0029). The runtime owns when
// to scan and what the result means; an adapter owns Git and file access. A
// scanner reports "no evidence" by returning an error that wraps
// secrets.ErrUnobservable; any other error is recorded as a failed observation.
// Neither ever changes the outcome of the node. The execution policy reads the
// same window: a red result blocks the node in enforce mode, and the changed
// paths are checked against a detected paths.write (policy_workspace.go).
type WorkspaceScanner interface {
	// Begin captures the state of root. An empty root means the runner's own
	// working directory; the adapter resolves it. The returned window must not
	// depend on ctx outliving the call.
	Begin(ctx context.Context, root string) (ScanWindow, error)
	// SearchWorkTree looks for the targets in every file of the work tree at
	// root that differs from the commit of start or is untracked, ignored files
	// included; its report has a gap for content it does not read. A
	// resume asks it for what an interrupted node run left (secret_left.go).
	// It reports "no evidence" as Begin does.
	SearchWorkTree(ctx context.Context, root string, start secrets.RunStart, targets []secrets.ScanTarget) (secrets.ScanReport, error)
}

// ScanWindow reports which of the granted values the files changed since Begin
// contain, and which paths changed (ScanReport.Changed). With no target it
// reads no file content. The report holds paths and secret names, never a
// value.
type ScanWindow interface {
	Scan(ctx context.Context, targets []secrets.ScanTarget) (secrets.ScanReport, error)
}

// scanTimeout bounds each of Begin and Scan so a huge workspace degrades to
// "unobserved" instead of stalling the node run.
const scanTimeout = 30 * time.Second

// scanSession is the open window of one node run, or why there is none.
// permissions is what the window was opened for (observedPermissions), so that
// only a node that holds a grant ever gets a secret_in_workspace result.
type scanSession struct {
	window      ScanWindow
	err         error
	permissions []string
	// left is what a resume found before any node started; nil otherwise.
	left *scanObservation
}

// scanBook holds the open scan sessions by node ID. A node is driven by one
// worker at a time, so the mutex only protects the map itself.
type scanBook struct {
	// left holds, per retried node, what a resume found in its workspace before
	// any node started. It is written before the first worker and only read
	// afterwards. In enforce mode the node's window is open since then, too.
	left     map[string]scanObservation
	mu       sync.Mutex
	sessions map[string]scanSession
}

func (b *scanBook) lookup(id string) (scanSession, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	session, ok := b.sessions[id]
	return session, ok
}

func (b *scanBook) store(id string, session scanSession) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sessions == nil {
		b.sessions = map[string]scanSession{}
	}
	b.sessions[id] = session
}

func (b *scanBook) take(id string) scanSession {
	b.mu.Lock()
	defer b.mu.Unlock()
	session := b.sessions[id]
	delete(b.sessions, id)
	return session
}

// nodeWork is the node run a worker drives.
type nodeWork struct {
	id       string
	node     graph.NodeDefinition
	redactor *logRedactor
	// endsLoop forecasts whether a red check ends the loop (batchState.forecast);
	// nil for a node without a loop.
	endsLoop func(*events.GateCheckPayload) bool
	// isolated holds the isolated node's worktree. Its non-ignored files are
	// integrated wherever they are, so all of it is scanned even when
	// the Shell cwd is a subdirectory. The scan also covers ignored files, which
	// are not integrated and go with the worktree under the default retention.
	isolated isolatedDirectories
}

// scanned wraps one worker cycle. A node without a grant and without
// detected paths.write runs untouched: no port call and no event. Any other
// node gets its window before the first attempt and one scan after the last
// one, in the worker goroutine so a slow scan never blocks the coordinator or
// sibling nodes. A cancelled run is not scanned: nothing is known about the
// workspace and an event would blur the trace. In a run that a hangup suspends,
// a scan that the stop itself cut short is dropped as well: its gap says nothing
// about the workspace. The result is carried on the worker result; the
// coordinator records it.
func (m *runMachine) scanned(ctx context.Context, request nodeWork, produce func() completedNode) completedNode {
	plan := m.scanPlanFor(request)
	if !plan.needed() {
		return produce()
	}
	if _, open := m.scans.lookup(request.id); !open && ctx.Err() == nil {
		session := m.beginScan(ctx, request)
		session.permissions = plan.observedPermissions()
		session.left = m.scans.leftFor(request.id)
		m.scans.store(request.id, session)
	}
	work := produce()
	if ctx.Err() != nil {
		m.scans.take(request.id)
		work.unscanned = true
		return work
	}
	if attemptWillRetry(ctx, request, work) {
		return work
	}
	session := m.scans.take(request.id)
	if session.err == nil {
		session.err = request.isolated.checkRoot()
	}
	scan := m.finishScan(ctx, session, plan, request.redactor)
	if len(scan.unobserved) > 0 && ctx.Err() != nil && m.suspending() {
		work.unscanned = true
		return work
	}
	work.scan = &scan
	return work
}

// scanPlan is what one node run's window is read for: the granted values to
// look for and, for a node whose writes the run detects, its paths.write rules.
type scanPlan struct {
	targets []secrets.ScanTarget
	rules   scope.Rules
	writes  bool
}

func (p scanPlan) needed() bool { return len(p.targets) > 0 || p.writes }

func (m *runMachine) scanPlanFor(request nodeWork) scanPlan {
	rules, writes := m.writeRulesFor(request.id, request.node)
	return scanPlan{targets: m.secretEnvFor(request.id, request.node).Targets(), rules: rules, writes: writes}
}

// scanRoot is the directory a node works in: its isolated worktree, the Agent
// workspace or the Shell cwd. Empty means the runner's own.
func scanRoot(request nodeWork) string {
	if root := request.isolated.root(); root != "" {
		return root
	}
	for _, key := range []string{"workspace", "cwd"} {
		if root, ok := request.node.Config[key].(string); ok {
			return root
		}
	}
	return ""
}

func (m *runMachine) beginScan(ctx context.Context, request nodeWork) scanSession {
	if err := request.isolated.checkRoot(); err != nil && m.scanner != nil {
		return scanSession{err: err}
	}
	return openWindow(ctx, m.scanner, scanRoot(request))
}

// openWindow opens the window over root, or says why there is none.
func openWindow(ctx context.Context, scanner WorkspaceScanner, root string) scanSession {
	if scanner == nil {
		return scanSession{err: errScannerNotConfigured}
	}
	ctx, cancel := context.WithTimeout(ctx, scanTimeout)
	defer cancel()
	window, err := scanner.Begin(ctx, root)
	if err == nil && window == nil {
		err = errors.New("workspace scanner returned no window")
	}
	return scanSession{window: window, err: err}
}

// finishScan reads the window once and derives both results from that one
// observation, adding to the secrets what a resume had found before the node
// started: the secret check of a granted node and the stray writes of a
// node whose writes the run detects. A window that could not be read gives a
// green secret_scan_unobserved check, no stray writes, and the permissions it
// leaves unobserved.
func (m *runMachine) finishScan(ctx context.Context, session scanSession, plan scanPlan, redactor *logRedactor) workspaceScan {
	observation := m.observe(ctx, session, plan.targets)
	searched, missing := observation.with(session.left)
	var scan workspaceScan
	if len(plan.targets) > 0 {
		check := secretScanCheck(searched, pathRedactor(redactor))
		scan.secret = &check
	}
	if plan.writes && observation.err == nil {
		scan.strayWrites = strayWrites(observation.report.Changed, plan.rules, pathRedactor(redactor))
	}
	switch {
	case observation.err != nil:
		scan.unobserved = plan.observedPermissions()
	case missing: // only the search of what was left: the writes were seen
		scan.unobserved = []string{events.PolicyPermissionSecrets}
	}
	return scan
}

func (m *runMachine) observe(ctx context.Context, session scanSession, targets []secrets.ScanTarget) scanObservation {
	observation := scanObservation{err: session.err}
	if session.err == nil && session.window == nil {
		observation.err = errors.New("no open scan window for this node run")
	}
	if observation.err == nil {
		ctx, cancel := context.WithTimeout(ctx, scanTimeout)
		defer cancel()
		started := m.clock.Now()
		observation.report, observation.err = session.window.Scan(ctx, targets)
		observation.duration = m.clock.Now().Sub(started)
	}
	return observation
}

// attemptWillRetry mirrors the rule judgeAttempt applies to a red, valid
// check; whether the loop has an attempt left is the same decision (endsLoop).
func attemptWillRetry(ctx context.Context, request nodeWork, work completedNode) bool {
	if work.loopBaseline != nil {
		return work.err == nil && ctx.Err() == nil // attempt 1 follows a red baseline
	}
	return request.endsLoop != nil && work.check != nil && !work.checkInvalid &&
		work.check.Verdict == events.CheckRed && brokenCheckReason(work.check) == "" &&
		!request.endsLoop(work.check) && ctx.Err() == nil
}

func (m *runMachine) emitSecretScan(id string, check events.GateCheckPayload) {
	m.appendEvent(events.Event{Type: events.GateCheck, NodeID: id, NodeRunID: m.nodes[id].NodeRunID, Payload: events.CloneGate(check)})
}

// closeUnscannedWindows is the safety net for the one rule the worker and the
// coordinator both apply to decide "another attempt follows" (attemptWillRetry
// mirrors accept_attempt.go). If they ever disagree, the worker leaves the window open
// for a retry that never comes. Rather than trust that the two copies stay in
// step, the coordinator, which makes the final decision, closes every window of
// a node it is not retrying and records an unobserved scan (reason
// scan_not_completed) and its policy violations. A cancelled run records nothing, like the worker.
func (m *runMachine) closeUnscannedWindows(ctx context.Context, results []completedNode, retry []string) {
	for _, work := range results {
		if !slices.Contains(retry, work.id) {
			m.closeUnscannedWindow(ctx, work.id)
		}
	}
}

// closeUnscannedWindow does that for one node the coordinator has ended; it does
// nothing without an open window.
func (m *runMachine) closeUnscannedWindow(ctx context.Context, id string) {
	session := m.scans.take(id)
	if ctx.Err() != nil {
		return
	}
	if slices.Contains(session.permissions, events.PolicyPermissionSecrets) {
		m.closeSecretCheck(id, session.left)
	}
	m.recordUnscannedWindow(id, session.permissions)
}
