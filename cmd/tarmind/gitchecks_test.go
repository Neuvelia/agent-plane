package main

import (
	"context"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/api"
)

// The limit is one for counts and work tree questions: with every slot held, a
// further check of either kind does not run and reads as out of time, and it
// runs once a slot is free.
func TestGitChecksShareOneLimit(t *testing.T) {
	checks := newGitChecks()
	entered, release := make(chan struct{}, 16), make(chan struct{})
	count := checks.limitCount(func(context.Context, string) (api.WorkspaceCount, string) {
		entered <- struct{}{}
		<-release
		return api.WorkspaceCount{}, ""
	})
	trees := limitedWorkTrees{checks: checks, prober: proberFunc(func() bool { entered <- struct{}{}; return true })}
	finished := make(chan string, gitCheckLimit+1)
	for range gitCheckLimit {
		go func() { _, reason := count(context.Background(), "w"); finished <- reason }()
	}
	for range gitCheckLimit {
		receive(t, entered)
	}

	ended, cancel := context.WithCancel(context.Background())
	cancel()
	go func() { _, reason := count(ended, "w"); finished <- reason }()
	if reason := receive(t, finished); reason != api.WorkspaceTimeout {
		t.Errorf("count without a slot: reason %q, want %q", reason, api.WorkspaceTimeout)
	}
	if trees.WorkTreeRoot(ended, "d") {
		t.Error("a question without a slot was answered")
	}
	budget, stop := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer stop()
	if trees.WorkTreeRoot(budget, "d") {
		t.Error("a question was answered while every slot was held")
	}
	if len(entered) != 0 {
		t.Fatalf("%d checks ran beyond the limit", len(entered))
	}

	go func() { _, reason := count(context.Background(), "w"); finished <- reason }()
	release <- struct{}{}
	receive(t, entered) // the waiting count takes the freed slot
	close(release)
	for range gitCheckLimit + 1 {
		if reason := receive(t, finished); reason != "" {
			t.Errorf("reason %q", reason)
		}
	}
}

// proberFunc is a fake permissions.WorkTreeProber.
type proberFunc func() bool

func (f proberFunc) WorkTreeRoot(context.Context, string) bool { return f() }

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatal("nothing arrived")
		var zero T
		return zero
	}
}
