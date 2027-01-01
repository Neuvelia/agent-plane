package main

import (
	"fmt"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"io"
	"strings"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

func renderDiagnostics(w io.Writer, diagnostics []graph.Diagnostic) error {
	for _, diagnostic := range diagnostics {
		location := diagnostic.Location.Path
		if location == "" {
			location = "graph"
		}
		if _, err := fmt.Fprintf(w, "%s %s at %s: %s\n", diagnostic.Severity, diagnostic.Code, location, diagnostic.Message); err != nil {
			return err
		}
		if diagnostic.Suggestion != "" {
			if _, err := fmt.Fprintf(w, "  hint: %s\n", diagnostic.Suggestion); err != nil {
				return err
			}
		}
	}
	return nil
}

func renderFailure(w io.Writer, failure *run.Failure) error {
	if failure == nil {
		return nil
	}
	if failure.Err != nil {
		if _, err := fmt.Fprintf(w, "Failure in %s: %v\n", failure.NodeID, failure.Err); err != nil {
			return err
		}
	}
	return renderDiagnostics(w, failure.Diagnostics)
}

type logKey struct {
	node   string
	stream events.Stream
}
type eventRenderer struct {
	stdout  io.Writer
	stderr  io.Writer
	live    bool
	pending map[logKey]string
	// forced holds, per node, how long its process tree took from the cancel
	// request to a forced kill (process_terminated), until the node's terminal
	// line is printed.
	forced map[string]time.Duration
	// brokenExit holds, per node, the exit code 126 or 127 of an attempt's
	// test_command check. An entry is never removed; the node's terminal line
	// names it only when the node failed as check_broken.
	brokenExit map[string]int
}

func newEventRenderer(stdout, stderr io.Writer, live bool) *eventRenderer {
	return &eventRenderer{stdout: stdout, stderr: stderr, live: live, pending: make(map[logKey]string), forced: make(map[string]time.Duration), brokenExit: make(map[string]int)}
}

// Live delivery is a prefix of the retained stream. Replay restores the
// missing tail after Run returns without rendering delivered events twice.
func renderWatchEvents(renderer *eventRenderer, live <-chan events.Event, replay <-chan []events.Event, cancelRun func()) error {
	var lastSequence uint64
	var renderErr error
	for event := range live {
		if renderErr == nil {
			renderErr = renderer.Event(event)
			if renderErr != nil && cancelRun != nil {
				cancelRun()
			}
		}
		lastSequence = event.Sequence
	}
	for _, event := range <-replay {
		if event.Sequence > lastSequence && renderErr == nil {
			renderErr = renderer.Event(event)
		}
	}
	return renderErr
}

// Event renders one event. Forced kills are tracked first so the node's
// terminal line can name them.
func (r *eventRenderer) Event(event events.Event) error {
	r.trackForced(event)
	switch event.Type {
	case events.RunStarted:
		_, err := fmt.Fprintf(r.stderr, "Run started: %s\n", event.RunID)
		return err
	case events.AttemptStarted:
		p := event.Payload.(events.AttemptStartedPayload)
		_, err := fmt.Fprintf(r.stderr, "%s attempt %d/%d started%s: %s\n", event.NodeID, p.Number, p.MaxAttempts, tierText(p), event.AttemptID)
		return err
	case events.AttemptFinished:
		if err := r.flushNode(event.NodeID); err != nil {
			return err
		}
		p := event.Payload.(events.AttemptFinishedPayload)
		text := p.Outcome
		if p.DurationMS != nil {
			text = fmt.Sprintf("%s %dms", text, *p.DurationMS)
		}
		_, err := fmt.Fprintf(r.stderr, "%s attempt %s: %s\n", event.NodeID, event.AttemptID, text)
		return err
	case events.RunInterrupted:
		_, err := fmt.Fprintln(r.stderr, interruptedText(event.Payload.(events.RunInterruptedPayload).Reason))
		return err
	case events.ApprovalRequested:
		_, err := fmt.Fprintf(r.stderr, "%s waiting for human approval\n", event.NodeID)
		return err
	case events.ApprovalDecided:
		p := event.Payload.(events.ApprovalDecidedPayload)
		_, err := fmt.Fprintf(r.stderr, "%s human decision: %s\n", event.NodeID, p.Decision)
		return err
	case events.NodeReady:
		_, err := fmt.Fprintf(r.stderr, "%s ready\n", event.NodeID)
		return err
	case events.NodeStarted:
		_, err := fmt.Fprintf(r.stderr, "%s running\n", event.NodeID)
		return err
	case events.LogChunk:
		payload := event.Payload.(events.LogChunkPayload)
		key := logKey{node: event.NodeID, stream: payload.Stream}
		r.pending[key] += string(payload.Data)
		for {
			line, rest, ok := strings.Cut(r.pending[key], "\n")
			if !ok {
				break
			}
			if err := r.logLine(key, line+"\n"); err != nil {
				return err
			}
			if rest == "" {
				delete(r.pending, key)
			} else {
				r.pending[key] = rest
			}
		}
		if r.live && r.pending[key] != "" {
			if err := r.logLine(key, r.pending[key]+"\n"); err != nil {
				return err
			}
			delete(r.pending, key)
		}
	case events.TextDelta:
		p := event.Payload.(events.TextDeltaPayload)
		_, err := fmt.Fprintf(r.stdout, "[%s text] %s\n", event.NodeID, p.Text)
		return err
	case events.ToolCallStarted, events.ToolCallFinished:
		p := event.Payload.(events.ToolCallPayload)
		_, err := fmt.Fprintf(r.stderr, "%s %s: %s %s\n", event.NodeID, event.Type, p.Name, p.Status)
		return err
	case events.CommandStarted, events.CommandFinished:
		p := event.Payload.(events.CommandPayload)
		_, err := fmt.Fprintf(r.stderr, "%s %s: %s %s\n", event.NodeID, event.Type, p.CommandID, p.Status)
		return err
	case events.FileChanged:
		p := event.Payload.(events.FileChangedPayload)
		_, err := fmt.Fprintf(r.stderr, "%s file_changed: %q %s (%s)\n", event.NodeID, p.Path, p.Action, p.Provenance)
		return err
	case events.Status:
		p := event.Payload.(events.StatusPayload)
		_, err := fmt.Fprintf(r.stderr, "%s status: %s\n", event.NodeID, p.Code)
		return err
	case events.ProgressOmitted:
		p := event.Payload.(events.ProgressOmittedPayload)
		_, err := fmt.Fprintf(r.stderr, "Progress omitted: retained %d events / %d bytes; live %d events / %d bytes (stopped=%t)\n", p.RetainedEvents, p.RetainedBytes, p.LiveEvents, p.LiveBytes, p.LiveStopped)
		return err
	case events.ReturnEnvelope:
		p := event.Payload.(events.ReturnEnvelopePayload)
		_, err := fmt.Fprintf(r.stderr, "unit %s return_envelope: %s attempt=%s check=%s\n", p.UnitID, p.Verdict, p.AttemptID, p.CheckID)
		return err
	case events.DeclaredScopeConflicts:
		p := event.Payload.(events.DeclaredScopeConflictsPayload)
		for _, d := range p.Details {
			if _, err := fmt.Fprintf(r.stderr, "Potential declared conflict %s / %s: %s (advisory; no filesystem isolation)\n", d.LeftNodeID, d.RightNodeID, d.Reason); err != nil {
				return err
			}
		}
		if p.Omitted > 0 {
			_, err := fmt.Fprintf(r.stderr, "Potential declared conflicts omitted: %d\n", p.Omitted)
			return err
		}
	case events.GateCheck:
		p := event.Payload.(events.GateCheckPayload)
		r.trackBrokenCheck(event, p)
		if _, err := fmt.Fprintf(r.stderr, "%s gate %s: %s (%s)\n", event.NodeID, p.CheckID, checkWords(p), p.Reason); err != nil {
			return err
		}
		return r.checkEvidence(p.Evidence)
	case events.BaselineCheck:
		return r.baselineCheck(event.NodeID, event.Payload.(events.BaselineCheckPayload))
	case events.NodeEvidence:
		p := event.Payload.(events.NodeEvidencePayload)
		label := event.NodeID
		if event.AttemptID != "" {
			label += " attempt " + string(event.AttemptID) + " producer"
		}
		if _, err := fmt.Fprintf(r.stderr, "%s evidence: %s %s (%d changed paths)\n", label, p.AdapterID, p.AdapterVersion, len(p.ChangedFiles)); err != nil {
			return err
		}
		for _, file := range p.ChangedFiles {
			if _, err := fmt.Fprintf(r.stderr, "  %q (%s)\n", file.Path, file.Provenance); err != nil {
				return err
			}
		}
	case events.NodeFinished:
		if err := r.flushNode(event.NodeID); err != nil {
			return err
		}
		return r.nodeFinished(event.NodeID, event.Payload.(events.NodeFinishedPayload))
	case events.NodeTerminated:
		if err := r.flushNode(event.NodeID); err != nil {
			return err
		}
		payload := event.Payload.(events.NodeTerminatedPayload)
		_, err := fmt.Fprintf(r.stderr, "%s %s\n", event.NodeID, r.terminalText(event.NodeID, payload.Status, payload.Reason))
		return err
	case events.RunFinished:
		if err := r.flushAll(); err != nil {
			return err
		}
		payload := event.Payload.(events.RunFinishedPayload)
		_, err := fmt.Fprintf(r.stderr, "Run %s\n", withReason(payload.Status, payload.Reason))
		return err
	}
	return nil
}

// checkWords is a check's verdict, or what a secret search that was not
// finished really says: its green verdict only means that nothing was found
// (ADR-0029, "secrets on Windows", S5).
func checkWords(p events.GateCheckPayload) string {
	switch {
	case p.Verdict != events.CheckGreen || !events.IsUnfinishedSecretSearch(p.Kind, p.Reason):
		return string(p.Verdict)
	case p.Reason == events.ReasonSecretScanIncomplete:
		return "searched in part"
	}
	return "not searched for secrets"
}

// codeExplanations explains the diagnostic codes of node_finished that a stored
// run shows nothing else about: those of a baseline that has no baseline_check,
// and an Agent output refused for its secret (ADR-0101).
var codeExplanations = map[string]string{
	"agent_output_holds_secret":   "the agent's output holds a secret the step was given, so it was not accepted and no later step received it; replace the key if the output was shown anywhere, tell the agent not to repeat its key, then run the graph again (a short or common value can also match ordinary text)",
	events.CodeBaselineTimeout:    "the check before attempt 1 exceeded its time limit",
	events.CodeBaselineSignal:     "the check before attempt 1 was ended by a signal",
	events.CodeBaselineError:      "the check before attempt 1 gave no usable result",
	runtime.CodeConfinementFailed: "the check could not be held to confinement: required, so it gave no result",
}

// goldenFailures explains the failure kinds of a golden proof.
var goldenFailures = map[run.FailureKind]string{
	run.FailureGoldenBroken:  "the golden patch could not be read or applied, so no attempt started",
	run.FailureCheckUnproven: "the golden patch does not turn the check green, so no attempt started",
}

func (r *eventRenderer) nodeFinished(node string, p events.NodeFinishedPayload) error {
	text := r.terminalText(node, p.Status, p.Reason)
	if p.DurationMS != nil {
		text = fmt.Sprintf("%s %dms", text, *p.DurationMS)
	}
	if _, err := fmt.Fprintf(r.stderr, "%s %s\n", node, text); err != nil {
		return err
	}
	if explanation, ok := goldenFailures[run.FailureKind(p.FailureKind)]; ok {
		if _, err := fmt.Fprintf(r.stderr, "  %s: %s\n", p.FailureKind, explanation); err != nil {
			return err
		}
	}
	if exit, ok := r.brokenExit[node]; ok && run.FailureKind(p.FailureKind) == run.FailureCheckBroken {
		if _, err := fmt.Fprintf(r.stderr, "  %s: the check exited %d, so it could not run and no further attempt started; a check that runs a file the change adds must test for it first\n", p.FailureKind, exit); err != nil {
			return err
		}
	}
	for _, code := range p.DiagnosticCodes {
		explanation, ok := codeExplanations[code]
		if !ok {
			continue
		}
		if _, err := fmt.Fprintf(r.stderr, "  %s: %s\n", code, explanation); err != nil {
			return err
		}
	}
	return nil
}

// trackBrokenCheck remembers an attempt's test_command check that exited 126
// or 127. A baseline's check_broken has its reason on its own line.
func (r *eventRenderer) trackBrokenCheck(event events.Event, p events.GateCheckPayload) {
	if event.AttemptID == "" || p.Kind != events.CheckTestCommand || len(p.Evidence) != 1 || p.Evidence[0].ExitCode == nil {
		return
	}
	if exit := *p.Evidence[0].ExitCode; events.ClassifyBaseline(exit) == events.BaselineCheckBroken {
		r.brokenExit[event.NodeID] = exit
	}
}

// checkEvidence prints one line per evidence item of a Check Result.
func (r *eventRenderer) checkEvidence(evidence []events.GateEvidence) error {
	for _, e := range evidence {
		exit := "absent"
		if e.ExitCode != nil {
			exit = fmt.Sprint(*e.ExitCode)
		}
		if _, err := fmt.Fprintf(r.stderr, "  source=%s path=%q exit=%s stdout=%q stderr=%q omitted=%d/%d/%d\n", e.Source, e.Path, exit, e.Stdout, e.Stderr, e.StdoutOmitted, e.StderrOmitted, e.Omitted); err != nil {
			return err
		}
		if e.SecretName == "" {
			continue
		}
		if _, err := fmt.Fprintf(r.stderr, "  secret=%s\n", e.SecretName); err != nil {
			return err
		}
	}
	return nil
}

// baselineCheck prints the classification of a loop's baseline (F1.4c), why it
// stopped the node, and the check's evidence.
func (r *eventRenderer) baselineCheck(node string, p events.BaselineCheckPayload) error {
	if _, err := fmt.Fprintf(r.stderr, "%s baseline %s\n", node, withReason(string(p.Classification), p.Reason)); err != nil {
		return err
	}
	if p.Check != nil {
		if err := r.checkEvidence(p.Check.Evidence); err != nil {
			return err
		}
	}
	return r.goldenResult(node, p.Golden)
}

// goldenResult prints what the golden proof of a red baseline showed; nothing
// without one.
func (r *eventRenderer) goldenResult(node string, p *events.GoldenResult) error {
	if p == nil {
		return nil
	}
	if _, err := fmt.Fprintf(r.stderr, "%s golden %s\n", node, withReason(string(p.Classification), p.Reason)); err != nil {
		return err
	}
	if p.Check == nil {
		return nil
	}
	return r.checkEvidence(p.Check.Evidence)
}

// withReason appends the typed cancel or timeout reason of a terminal fact
// (F3.4): "cancelled (run_timeout)". That reason comes from a closed
// vocabulary, never from process output. A baseline's reason (F1.4c) is bounded,
// redacted text without control characters.
func withReason(status, reason string) string {
	if reason == "" {
		return status
	}
	return status + " (" + reason + ")"
}

// interruptedText says that a runner left its run unfinished, and why
// (ADR-0091).
func interruptedText(reason string) string { return "Run " + withReason("interrupted", reason) }

// tierText names the tier of a tiered loop's attempt and why the loop escalated
// to it: " (tier 2, claude, identical_evidence)"; empty without tiers.
func tierText(p events.AttemptStartedPayload) string {
	if p.Tier == 0 {
		return ""
	}
	text := fmt.Sprintf(" (tier %d, %s", p.Tier, p.Adapter)
	if p.EscalationReason != "" {
		text += ", " + string(p.EscalationReason)
	}
	return text + ")"
}

// trackForced remembers a forced kill of a node's process tree until the node's
// terminal line. Graceful and already-exited terminations are not remembered, so
// they get no suffix, and a new attempt forgets the kill of the previous one.
func (r *eventRenderer) trackForced(event events.Event) {
	switch p := event.Payload.(type) {
	case events.AttemptStartedPayload:
		delete(r.forced, event.NodeID)
	case events.ProcessTerminatedPayload:
		if p.Method == events.ProcessForced {
			r.forced[event.NodeID] = time.Duration(p.ElapsedMS) * time.Millisecond
		}
	}
}

// terminalText is the status of a node's terminal line with its reason and, when
// its process tree was force-killed, "forced after Ns": the time from the cancel
// request to the kill as process_terminated recorded it (F3.4).
func (r *eventRenderer) terminalText(node, status, reason string) string {
	text := withReason(status, reason)
	elapsed, ok := r.forced[node]
	if !ok {
		return text
	}
	delete(r.forced, node)
	return fmt.Sprintf("%s, forced after %.1fs", text, elapsed.Seconds())
}

func (r *eventRenderer) logLine(key logKey, content string) error {
	w := r.stderr
	if key.stream == events.Stdout {
		w = r.stdout
	}
	_, err := fmt.Fprintf(w, "[%s %s] %s", key.node, key.stream, content)
	return err
}

func (r *eventRenderer) flushNode(node string) error {
	for _, stream := range []events.Stream{events.Stdout, events.Stderr} {
		key := logKey{node: node, stream: stream}
		if r.pending[key] != "" {
			if err := r.logLine(key, r.pending[key]+"\n"); err != nil {
				return err
			}
			delete(r.pending, key)
		}
	}
	return nil
}

// replay renders a whole log. A node that a hangup stopped has no end that would
// print its last, unterminated line.
func (r *eventRenderer) replay(log []events.Event) error {
	for _, event := range log {
		if err := r.Event(event); err != nil {
			return err
		}
	}
	return r.flushAll()
}

func (r *eventRenderer) flushAll() error {
	for key, content := range r.pending {
		if err := r.logLine(key, content+"\n"); err != nil {
			return err
		}
	}
	clear(r.pending)
	return nil
}

// renderIsolation prints the F3.1 summary after the run. A worktree is a
// separate directory, not a sandbox, and the integrated ref is never merged for
// the user, so both facts are stated where the result is shown.
func renderIsolation(w io.Writer, iso *run.IsolationResult) error {
	if iso == nil {
		return nil
	}
	lines := []string{"Workspace isolation: base commit " + iso.BaseSHA}
	if iso.BaseSHA == "" { // only the worktree of a golden proof is left (F1.4c)
		lines[0] = "Worktrees left on disk:"
	}
	if iso.IntegratedRef != "" {
		lines = append(lines, fmt.Sprintf("  integrated ref %s at %s", iso.IntegratedRef, iso.IntegratedCommit))
	}
	for _, u := range iso.Units {
		state := "integrated"
		if !u.Integrated {
			state = "not integrated"
		}
		lines = append(lines, fmt.Sprintf("  unit %s: %s at %s (%s)", u.NodeID, u.Ref, u.Commit, state))
	}
	for _, v := range iso.Views {
		lines = append(lines, fmt.Sprintf("  view of %s: %s at %s (units %s)", v.NodeID, v.Ref, v.Commit, strings.Join(v.Units, ", ")))
	}
	for _, r := range iso.Retained {
		lines = append(lines, fmt.Sprintf("  retained worktree for %s (%s): %s", r.NodeID, r.Reason, r.Path))
		switch {
		case r.CleanupAdvice != "":
			lines = append(lines, "    not removed: "+r.CleanupAdvice)
		case r.Reason == events.ReleaseCleanupError:
			lines = append(lines, fmt.Sprintf("    removal failed; delete it manually: git worktree remove --force %s", r.Path))
		}
	}
	if iso.IntegratedCommit != "" {
		lines = append(lines, fmt.Sprintf("  to apply the result yourself: git merge %s (Tarmind never changes your branch)", iso.IntegratedCommit))
	}
	lines = append(lines, "  note: a worktree is not a sandbox; an agent can still write outside it")
	_, err := fmt.Fprintln(w, strings.Join(lines, "\n"))
	return err
}
