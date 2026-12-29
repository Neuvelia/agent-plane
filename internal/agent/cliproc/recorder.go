package cliproc

import (
	"context"

	"github.com/Neuvelia/tarmind/internal/proctree"
)

type recorderKey struct{}

// WithRecorder makes Run report every process it starts under ctx to recorder
// (ADR-0083). An adapter is shared between runs, so the recorder travels with
// one execution and is never stored on the adapter. Nil records nothing.
func WithRecorder(ctx context.Context, recorder proctree.Recorder) context.Context {
	return context.WithValue(ctx, recorderKey{}, recorder)
}

// recorderFrom is read by Run only.
func recorderFrom(ctx context.Context) proctree.Recorder {
	recorder, _ := ctx.Value(recorderKey{}).(proctree.Recorder)
	return recorder
}
