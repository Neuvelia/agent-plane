package main

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The public feed (REL2, ADR-0031, ADR-0038) is the only interface to the
// landing site. It is public output: it is built from the dedicated structs
// below, so a registry field is published only when it is added here. It holds
// no date or timestamp and depends only on the registry.

const (
	feedPath          = "docs/roadmap.json"
	feedSchemaVersion = 1
)

type feed struct {
	SchemaVersion int         `json:"schema_version"`
	Phases        []feedPhase `json:"phases"`
	Items         []feedItem  `json:"items"`
}

type feedPhase struct {
	ID      int        `json:"id"`
	Name    string     `json:"name"`
	Goal    string     `json:"goal"`
	Release string     `json:"release"`
	State   phaseState `json:"state"`
}

type feedItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Phase    int    `json:"phase"`
	Priority string `json:"priority"`
	Status   string `json:"status"`
	SpecPath string `json:"spec_path,omitempty"`
}

type phaseState string

const (
	phaseDone  phaseState = "done"
	phaseNow   phaseState = "now"
	phaseNext  phaseState = "next"
	phaseLater phaseState = "later"
)

// publicStatus maps each registry status to its public word. The words are the
// registry's own, so the feed cannot claim more than the registry does; a new
// registry status is an error until it is listed here.
var publicStatus = map[string]string{
	"not_started": "not_started",
	"in_progress": "in_progress",
	"partial":     "partial",
	"done":        "done",
	"diverged":    "diverged",
	"deferred":    "deferred",
}

func checkPhaseMetadata(out *findings, location string, item phase) {
	if item.ID < 0 || item.ID > 6 {
		out.errorf(location, "id must be in 0-6")
	}
	for _, field := range []struct{ name, value string }{
		{"name", item.Name}, {"goal", item.Goal}, {"release", item.Release},
	} {
		if strings.TrimSpace(field.value) == "" {
			out.errorf(location, "%s must be a nonblank string", field.name)
		}
	}
}

// buildFeed publishes the roadmap entries only, in registry order. Derived
// entries are slices of a roadmap entry and are not published, so an entry can
// be done while one of its slices is open and the feed does not show it.
// Enablers and future entries are not part of the roadmap and have no phase.
func buildFeed(reg registry, phases phasesFile) (feed, error) {
	ordered := slices.Clone(phases.Phases)
	slices.SortFunc(ordered, func(a, b phase) int { return cmp.Compare(a.ID, b.ID) })
	items, err := feedItems(reg, ordered)
	if err != nil {
		return feed{}, err
	}
	return feed{SchemaVersion: feedSchemaVersion, Phases: feedPhases(ordered, items), Items: items}, nil
}

func feedItems(reg registry, phases []phase) ([]feedItem, error) {
	items := []feedItem{}
	for _, f := range reg.Features {
		if f.Kind != kindRoadmap {
			continue
		}
		status, known := publicStatus[f.Status]
		if !known {
			return nil, fmt.Errorf("%s: status %q has no public status", f.location(), f.Status)
		}
		if f.Phase == nil || !slices.ContainsFunc(phases, func(p phase) bool { return p.ID == *f.Phase }) {
			return nil, fmt.Errorf("%s: its phase has no entry in %s", f.location(), phasesPath)
		}
		items = append(items, feedItem{ID: f.ID, Title: f.Name, Phase: *f.Phase,
			Priority: f.Priority, Status: status, SpecPath: f.Spec})
	}
	return items, nil
}

// feedPhases derives the states of phases sorted by ID. "now" is the first
// phase that is not done and has work started, "next" the first phase after it
// that is not done. Without a "now" phase the first phase that is not done is
// "next".
func feedPhases(phases []phase, items []feedItem) []feedPhase {
	out := make([]feedPhase, len(phases))
	now := -1
	for i, p := range phases {
		out[i] = feedPhase{ID: p.ID, Name: p.Name, Goal: p.Goal, Release: p.Release, State: phaseLater}
		switch {
		case phaseComplete(p, items):
			out[i].State = phaseDone
		case now < 0 && phaseStarted(p.ID, items):
			out[i].State, now = phaseNow, i
		}
	}
	for i := now + 1; i < len(out); i++ {
		if out[i].State != phaseDone {
			out[i].State = phaseNext
			break
		}
	}
	return out
}

// phaseComplete requires a met exit criterion and at least one P0 item, all P0
// items complete. A diverged item meets every criterion (ADR-0038).
func phaseComplete(p phase, items []feedItem) bool {
	hasP0 := false
	for _, item := range items {
		if item.Phase != p.ID || item.Priority != "P0" {
			continue
		}
		if item.Status != statusDone && item.Status != statusDiverged {
			return false
		}
		hasP0 = true
	}
	return hasP0 && p.ExitStatus == criterionMet
}

func phaseStarted(id int, items []feedItem) bool {
	return slices.ContainsFunc(items, func(item feedItem) bool {
		return item.Phase == id && item.Status != statusNotStarted && item.Status != statusDeferred
	})
}

func renderFeed(reg registry, phases phasesFile) ([]byte, error) {
	built, err := buildFeed(reg, phases)
	if err != nil {
		return nil, err
	}
	data, err := json.MarshalIndent(built, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode %s: %w", feedPath, err)
	}
	return append(data, '\n'), nil
}

// syncFeed writes the feed or reports a stale one, like syncStatus. It must run
// only on a registry without errors, so that an invalid claim is never written.
func syncFeed(c *checker, root string, reg registry, phases phasesFile, mode statusMode) error {
	rendered, err := renderFeed(reg, phases)
	if err != nil {
		c.out.errorf(feedPath, "%v", err)
		return nil
	}
	path := filepath.Join(root, feedPath)
	if mode == writeStatus {
		return os.WriteFile(path, rendered, 0o644)
	}
	current, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read %s: %w", feedPath, err)
	}
	if string(current) != string(rendered) {
		c.out.errorf(feedPath, "out of date; run `make roadmap` and commit the result")
	}
	return nil
}
