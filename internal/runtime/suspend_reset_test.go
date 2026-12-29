package runtime_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// A resume that ends between run_resumed and its first node, because the reset of
// the integration ref failed.

// failingReset is a resumingWorkspaces whose reset calls stop and then fails.
type failingReset struct {
	*resumingWorkspaces
	stop func()
}

func (f failingReset) ResetIntegration(ctx context.Context, source runtime.WorkspaceSource, ref string, reset resume.IntegrationReset) error {
	f.stop()
	return errors.Join(errors.New("git update-ref failed"), f.resumingWorkspaces.ResetIntegration(ctx, source, ref, reset))
}

// stoppedReset resumes a cut unit whose reset fails after stop.
func stoppedReset(t *testing.T, ctx context.Context, stop func(), live chan<- events.Event) *failingLog {
	t.Helper()
	c, facts, _ := cutIsolatedUnit(t)
	retry, log := c.resumption(t, facts, resume.Selection{Retry: []string{"a"}}), &failingLog{}
	options := baseOptions(log, c.values)
	options.LiveEvents = live
	options.Workspaces = failingReset{&resumingWorkspaces{fakeWorkspaces: &fakeWorkspaces{root: t.TempDir()}}, stop}
	_, err := runtime.Resume(ctx, c.definition, retry, shellRunner{agents: compose(newLoopAdapter())}, options)
	var stopped *runtime.ResumeStoppedError
	if !errors.As(err, &stopped) {
		t.Fatalf("resume: %v", err)
	}
	return log
}

// roadmap: F3.4-AC2, F3.3-AC2
func TestHangupWhileTheResetFailsIsRecorded(t *testing.T) {
	ctx, hangUp := hangupContext(t)
	log := stoppedReset(t, ctx, hangUp, nil)
	if got := kinds(log.accepted); !slices.Equal(got, []string{"run_resumed", "run_interrupted"}) {
		t.Fatalf("recorded %v", got)
	}
}

// The caller closes its live channel once the resume has returned. Nobody reads
// here, so a delivery that is still running waits to send and would panic.
//
// roadmap: F3.4-AC2
func TestFailedResetEndsLiveDelivery(t *testing.T) {
	live := make(chan events.Event)
	stoppedReset(t, context.Background(), func() {}, live)
	select {
	case e := <-live:
		t.Fatalf("%s is still being sent", e.Type)
	case <-time.After(20 * time.Millisecond): // a wrong sender is already waiting; a slow machine can only miss it
	}
	close(live)
}
