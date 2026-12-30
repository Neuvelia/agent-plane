package model

import "errors"

// editFeedback identifies refused edits for a future correction loop. A
// pre-request workspace failure and an incomplete provider response remain
// separate errors until F1.6b-Q3 and Q8 are decided.
type editFeedback struct {
	kind   Kind
	reason string
	block  int
	line   int
}

// Error reports only fixed reasons and numeric locations. Even an allowed
// path can contain a sensitive name.
func (feedback *editFeedback) Error() string {
	rejection := Rejection{Kind: feedback.kind, Reason: feedback.reason, Block: feedback.block, Line: feedback.line}
	return rejection.Error()
}

func editFailure(err error) error {
	var refusal *Rejection
	if !errors.As(err, &refusal) || refusal.FromWorkspace() {
		return err
	}
	return &editFeedback{kind: refusal.Kind, reason: refusal.Reason, block: refusal.Block, line: refusal.Line}
}
