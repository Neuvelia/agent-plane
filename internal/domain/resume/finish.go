package resume

import (
	"slices"

	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// Finish says how a resume that starts no node ends the run. The zero value
// means the resume does not finish the run that way: it executes the plan. A
// failed finish has no cancel reason and a cancelled one always has one; only a
// failed finish can name unrecorded graph outputs. No other combination can be
// built.
type Finish struct {
	state  run.State
	reason run.CancelReason
	// outputs is a pointer so that Finish stays comparable.
	outputs *[]AffectedValue
}

func finishCancelled(reason run.CancelReason) Finish {
	return Finish{state: run.RunCancelled, reason: reason}
}

func finishFailed() Finish { return Finish{state: run.RunFailed} }

// finishUnrecorded takes the graph-output sources without a recorded value,
// at least one.
func finishUnrecorded(outputs []AffectedValue) Finish {
	return Finish{state: run.RunFailed, outputs: &outputs}
}

// UnrecordedOutputs lists, sorted by node and port, the sources that graph
// outputs read and that have no recorded value. It is set only when that is why
// the run finishes; the failure kind is then run.FailureGraphOutput. The log
// does not say why a value was not recorded.
func (f Finish) UnrecordedOutputs() []AffectedValue {
	if f.outputs == nil {
		return nil
	}
	return slices.Clone(*f.outputs)
}

// Ends reports that the resume only finishes the run.
func (f Finish) Ends() bool { return f.state != "" }

// State is the terminal state of the run: run.RunFailed or run.RunCancelled,
// and empty when Ends is false.
func (f Finish) State() run.State { return f.state }

// CancelReason is why the run is cancelled; empty unless State is
// run.RunCancelled.
func (f Finish) CancelReason() run.CancelReason { return f.reason }

// finishOf is what the log alone says about ending the run. A failed node wins
// over a recorded run cancel, as in the live scheduler (F3.3 FR3); the run limit
// is applied later.
func (h *history) finishOf() Finish {
	for _, node := range h.nodes {
		if node.terminal == run.NodeFailed {
			return finishFailed()
		}
	}
	if h.cancel != "" {
		return finishCancelled(h.cancel)
	}
	return Finish{}
}

// UntouchedIntegration is the integration ref that a resume which only finishes
// the run leaves as it is although it was not seen at the kept tip. An unread ref
// counts only when the log shows isolation. Such a
// resume never moves or deletes the ref (F3.3 FR6).
type UntouchedIntegration struct {
	// Observed reports that the ref was read. Tip means nothing otherwise.
	Observed bool
	// Tip is the commit the ref points to; empty when the ref does not exist.
	Tip string
	// KeptTip is the commit of the last kept integration; empty when the ref
	// should not exist.
	KeptTip string
}

// untouchedIntegration returns what a finishing resume has to report about the
// ref, or nil when the ref was read and is at the kept tip, and when it was not
// read for a run whose log shows no isolated unit.
func untouchedIntegration(h *history, classes map[string]class, ref IntegrationRef) *UntouchedIntegration {
	kept := h.keptTip(classes)
	if !ref.Observed {
		if !h.isolated {
			return nil
		}
		return &UntouchedIntegration{KeptTip: kept}
	}
	if ref.Tip == kept {
		return nil
	}
	return &UntouchedIntegration{Observed: true, Tip: ref.Tip, KeptTip: kept}
}
