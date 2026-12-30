package store

import (
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// The accepted tier of a node (F1.6b, ADR-0066) is derived from the log: the
// tier of the accepted attempt of a node run that succeeded. A node without
// that whole chain of facts has no entry, so no tier is ever guessed.

// tierAttempt is the latest tier attempt of a node run that has not ended.
type tierAttempt struct {
	id       events.AttemptID
	tier     int
	accepted bool
}

// observeTier folds one accepted event into AcceptedTiers.
func (s *Summary) observeTier(e events.Event) {
	switch p := e.Payload.(type) {
	case events.AttemptStartedPayload:
		s.openTierAttempt(e, p.Tier)
	case events.AttemptFinishedPayload:
		if a, ok := s.tierAttempts[e.NodeRunID]; ok && a.id == e.AttemptID {
			a.accepted = p.Outcome == "accepted"
			s.tierAttempts[e.NodeRunID] = a
		}
	case events.NodeFinishedPayload:
		s.closeTierNode(e, p)
	case events.RunFinishedPayload:
		// Dropped so that a finished summary equals the one its snapshot holds.
		s.tierAttempts = nil
	}
}

func (s *Summary) openTierAttempt(e events.Event, tier int) {
	if tier == 0 {
		return
	}
	if s.tierAttempts == nil {
		s.tierAttempts = map[events.NodeRunID]tierAttempt{}
	}
	s.tierAttempts[e.NodeRunID] = tierAttempt{id: e.AttemptID, tier: tier}
}

// closeTierNode records the tier only when the node itself succeeded: a green
// attempt whose node then fails was not accepted.
func (s *Summary) closeTierNode(e events.Event, p events.NodeFinishedPayload) {
	a, ok := s.tierAttempts[e.NodeRunID]
	delete(s.tierAttempts, e.NodeRunID)
	if !ok || !a.accepted || p.Status != string(run.NodeSucceeded) {
		return
	}
	if s.AcceptedTiers == nil {
		s.AcceptedTiers = map[string]int{}
	}
	s.AcceptedTiers[e.NodeID] = a.tier
}
