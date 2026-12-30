package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// tierLadder is one node's position on its loop's tiers (F1.6b, ADR-0066
// decision 3). The coordinator owns it for the node's whole batch.
type tierLadder struct {
	index int // zero-based current tier
	used  int // attempts started on the current tier
	// lastRed fingerprints the previous attempt's red check on the current
	// tier; empty when that attempt had no red Check Result.
	lastRed string
	// reason explains the move to the current tier until its first attempt starts.
	reason events.EscalationReason
	// repeated is set when the last tier ended early on identical evidence.
	repeated bool
}

// startAttempt counts an attempt of node id and returns its opening fact.
func (s *batchState) startAttempt(id string, loop *graph.LoopDefinition) events.AttemptStartedPayload {
	s.numbers[id]++
	started := events.AttemptStartedPayload{Number: s.numbers[id], MaxAttempts: loop.Attempts()}
	if len(loop.Tiers) == 0 {
		return started
	}
	ladder := s.ladders[id]
	if ladder == nil {
		ladder = &tierLadder{}
		s.ladders[id] = ladder
	}
	ladder.used++
	started.Tier = ladder.index + 1
	started.Adapter = loop.Tiers[ladder.index].Adapter
	started.EscalationReason = ladder.reason
	ladder.reason = ""
	return started
}

// attemptNode is the node the current attempt of id runs: the current tier's
// view of a tiered loop, the node itself otherwise.
func (s *batchState) attemptNode(id string, node graph.NodeDefinition) graph.NodeDefinition {
	if ladder := s.ladders[id]; ladder != nil {
		return node.TierNodes()[ladder.index]
	}
	return node
}

// exhausted accounts for an attempt that ended red (its check) or without a
// verdict (nil) and reports whether the loop has no attempt left. On a tiered
// loop it also moves to the next tier, so it is called once per attempt.
func (s *batchState) exhausted(id string, loop *graph.LoopDefinition, check *events.GateCheckPayload) bool {
	return endsLoop(loop, s.numbers[id], s.ladders[id], check)
}

// forecast returns what exhausted will answer for the current attempt of id.
// It decides on copies taken now, so a worker may call it while the
// coordinator owns the state, and it never moves the ladder.
func (s *batchState) forecast(id string, loop *graph.LoopDefinition) func(*events.GateCheckPayload) bool {
	number, ladder := s.numbers[id], s.ladders[id]
	if ladder == nil {
		return func(check *events.GateCheckPayload) bool { return endsLoop(loop, number, nil, check) }
	}
	position := *ladder
	return func(check *events.GateCheckPayload) bool {
		next := position
		return endsLoop(loop, number, &next, check)
	}
}

// endsLoop is the one decision whether an attempt was the loop's last. A nil
// ladder means a loop without tiers; otherwise the ladder moves.
func endsLoop(loop *graph.LoopDefinition, number int, ladder *tierLadder, check *events.GateCheckPayload) bool {
	if ladder == nil {
		return number >= loop.Attempts()
	}
	return ladder.close(loop.Tiers, redFingerprint(check))
}

// close ends the current attempt: it stays on the tier while attempts remain
// and the evidence is not a repetition, else it escalates. It returns true when
// the ended tier was the last.
func (l *tierLadder) close(tiers []graph.LoopTier, red string) bool {
	repeated := red != "" && red == l.lastRed
	spent := l.used >= tiers[l.index].Attempts
	if !spent && !repeated {
		l.lastRed = red
		return false
	}
	if l.index == len(tiers)-1 {
		l.repeated = !spent
		return true
	}
	reason := events.EscalationIdenticalEvidence
	if spent {
		reason = events.EscalationTierExhausted // nothing was skipped
	}
	*l = tierLadder{index: l.index + 1, reason: reason}
	return false
}

// intervention is the terminal error of an exhausted loop.
func (s *batchState) intervention(id string) error {
	if ladder := s.ladders[id]; ladder != nil && ladder.repeated {
		return interventionError{repeated: true}
	}
	return interventionError{}
}

// redFingerprint hashes the reason and the bounded, redacted evidence of a red
// check; empty without one (ADR-0066 decision 3, amended). Duration, check
// identity and a failed removal of a private directory (F3.9f) do not tell two
// failures apart.
func redFingerprint(check *events.GateCheckPayload) string {
	if check == nil {
		return ""
	}
	encoded, err := json.Marshal(struct {
		Reason   string
		Evidence []events.GateEvidence
	}{strings.TrimSuffix(check.Reason, CheckCleanupNote), check.Evidence})
	if err != nil {
		return "" // unreadable evidence never equals another attempt's
	}
	return fmt.Sprintf("%x", sha256.Sum256(encoded))
}

// tierError names the tier a preflight finding belongs to; a node without
// tiers keeps its message.
func tierError(node graph.NodeDefinition, index int, err error) error {
	if err == nil || node.Loop == nil || len(node.Loop.Tiers) == 0 {
		return err
	}
	return fmt.Errorf("loop.tiers[%d] adapter %q: %w", index, node.Loop.Tiers[index].Adapter, err)
}

// validateLoopNode checks the configuration of every tier's node and of the
// embedded Gate, without side effects.
func validateLoopNode(p LoopPreflight, id string, node graph.NodeDefinition) error {
	for i, view := range node.TierNodes() {
		if err := p.ValidateNodeConfig(id, view); err != nil {
			return tierError(node, i, err)
		}
	}
	return p.ValidateNodeConfig(id, node.Loop.GateNode())
}

// detectLoopNode asks for the capabilities of every adapter the node's tiers
// name, each once, so a later tier's missing adapter fails before the run.
func detectLoopNode(ctx context.Context, p LoopPreflight, id string, node graph.NodeDefinition) error {
	detected := map[any]bool{}
	for i, view := range node.TierNodes() {
		adapter := view.Config["adapter"]
		if detected[adapter] {
			continue
		}
		detected[adapter] = true
		if err := p.PreflightNode(ctx, id, view); err != nil {
			return tierError(node, i, err)
		}
	}
	return nil
}
