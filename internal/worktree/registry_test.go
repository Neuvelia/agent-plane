package worktree

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// gatedLocker is the registry lock of a test: it runs hooks when it is taken
// and released.
type gatedLocker struct {
	mu               sync.Mutex
	locked, unlocked func()
}

func (l *gatedLocker) Lock() {
	l.mu.Lock()
	if l.locked != nil {
		l.locked()
	}
}

func (l *gatedLocker) Unlock() {
	if l.unlocked != nil {
		l.unlocked()
	}
	l.mu.Unlock()
}

// Git adds and removes a worktree only while the registry is held: either
// command reads the metadata of all worktrees.
func TestGitAddsAndRemovesAWorktreeUnderTheRegistryLock(t *testing.T) {
	f := newFixture(t)
	var seen []int
	count := func() {
		seen = append(seen, len(strings.Split(strings.TrimSpace(gitIn(t, f.src, "worktree", "list")), "\n")))
	}
	f.mgr.registry = &gatedLocker{locked: count, unlocked: count}
	h, err := f.mgr.Create(context.Background(), f.pre, "run", "node")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.mgr.Remove(context.Background(), h); err != nil {
		t.Fatal(err)
	}
	// Worktrees registered at lock and unlock: of the addition, then of the removal.
	if want := []int{1, 2, 2, 1}; !slices.Equal(seen, want) {
		t.Fatalf("worktrees at lock and unlock: %v, want %v", seen, want)
	}
}

// expiringContext has a time limit that the test lets run out.
type expiringContext struct {
	context.Context
	deadline time.Time
	done     chan struct{}
}

func (c expiringContext) Deadline() (time.Time, bool) { return c.deadline, true }
func (c expiringContext) Done() <-chan struct{}       { return c.done }
func (c expiringContext) Err() error {
	select {
	case <-c.done:
		return context.DeadlineExceeded
	default:
		return nil
	}
}

// The time limit of a removal does not run while it waits for the lock.
func TestRemovalWhoseLimitRanOutWhileItWaitedStillRemoves(t *testing.T) {
	f := newFixture(t)
	h := f.create(t, nodeA)
	ctx := expiringContext{Context: context.Background(), deadline: time.Now().Add(time.Minute), done: make(chan struct{})}
	f.mgr.registry = &gatedLocker{locked: func() { close(ctx.done) }}
	if err := f.mgr.Remove(ctx, h); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(h.Path()); !os.IsNotExist(err) {
		t.Fatalf("still there: %v", err)
	}
}

func TestRestartedLimitKeepsCancellationAndTheAbsenceOfALimit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	restarted, stop := limitRestarter(ctx)()
	defer stop()
	cancel()
	<-restarted.Done()
	if !errors.Is(restarted.Err(), context.Canceled) {
		t.Fatalf("error %v", restarted.Err())
	}
	unlimited, stopUnlimited := limitRestarter(context.Background())()
	defer stopUnlimited()
	if _, limited := unlimited.Deadline(); limited {
		t.Fatal("a limit appeared")
	}
}
