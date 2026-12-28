//go:build darwin || linux || windows

package cliproc

import (
	"context"
	"errors"
	"testing"

	"github.com/Neuvelia/tarmind/internal/proctree"
)

// The exit status alone never decides: a child that traps the request may exit 0.
func TestClassifyTellsACancelFromACompletedLeader(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tt := range []struct {
		name     string
		waitErr  error
		outcome  proctree.Outcome
		canceled bool
	}{
		{name: "leader ended before the request", outcome: proctree.Outcome{Method: proctree.MethodGraceful, LeaderEnded: true}},
		{name: "tree ended before the request", outcome: proctree.Outcome{Method: proctree.MethodAlreadyExited}},
		{name: "exit 0 after the request", outcome: proctree.Outcome{Method: proctree.MethodGraceful}, canceled: true},
		{name: "leader failed", waitErr: errors.New("exit status 1"),
			outcome: proctree.Outcome{Method: proctree.MethodGraceful, LeaderEnded: true}, canceled: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := classify(ctx, tt.waitErr, cancellation{requested: true, outcome: tt.outcome})
			typed, ok := AsError(got)
			if canceled := ok && typed.Stage == StageCancelled; canceled != tt.canceled || (got != nil) != tt.canceled {
				t.Fatalf("classify = %v; want cancelled %v", got, tt.canceled)
			}
		})
	}
}
