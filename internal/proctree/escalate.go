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
