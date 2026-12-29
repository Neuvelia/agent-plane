package proctree

import "context"

type escalationKey struct{}

// WithEscalation returns a context whose owner can end the grace of a process
// tree started under it: once kill is closed, a runner that reads
// EscalationFrom kills the tree without waiting further. It cancels nothing.
func WithEscalation(ctx context.Context, kill <-chan struct{}) context.Context {
	return context.WithValue(ctx, escalationKey{}, kill)
}

// EscalationFrom returns the channel of WithEscalation, for Policy.Escalate,
// or nil.
func EscalationFrom(ctx context.Context) <-chan struct{} {
	kill, _ := ctx.Value(escalationKey{}).(<-chan struct{})
	return kill
}

// Under returns p with the escalation of ctx, when ctx has one, in place of its
// own: an owner that sets one closes it on every occasion that skips a grace.
func (p Policy) Under(ctx context.Context) Policy {
	if kill := EscalationFrom(ctx); kill != nil {
		p.Escalate = kill
	}
	return p
}
