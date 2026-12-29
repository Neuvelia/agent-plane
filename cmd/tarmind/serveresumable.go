package main

import (
	"errors"
	goruntime "runtime"

	"github.com/Neuvelia/tarmind/internal/api"
	"github.com/Neuvelia/tarmind/internal/store"
)

// The `resume` member of GET /runs/{id} (F3.3a): whether POST /runs/{id}/resume
// can be attempted at all. It reads the launch manifest only; every precondition
// stays with the resume itself.

func resumability(runStore store.Store) func(string) api.ResumeAvailability {
	return func(runID string) api.ResumeAvailability {
		return resumeAvailability(runStore, goruntime.GOOS, runID)
	}
}

func resumeAvailability(runStore store.Store, goos, runID string) api.ResumeAvailability {
	if goos == windowsGOOS {
		return api.ResumeAvailability{Reason: api.ResumeUnsupportedPlatform}
	}
	switch _, err := runStore.ReadManifest(runID); {
	case errors.Is(err, store.ErrNoManifest):
		return api.ResumeAvailability{Reason: api.ResumeNotStored}
	case err != nil:
		return api.ResumeAvailability{Reason: api.ResumeUnreadable}
	}
	return api.ResumeAvailability{Available: true}
}
