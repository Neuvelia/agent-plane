package orphans_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/app/orphans"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
)

// decide is what resume.Build says about a run whose record was read as
// segments: a refusal code, or the codes of its warnings.
func decide(t *testing.T, segments []orphans.SegmentReport, protected []int) (resume.Code, []resume.WarningCode) {
	t.Helper()
	definition := &graph.Definition{
		ID: "g", Name: "g", Inputs: map[string]graph.InputDefinition{}, Edges: []graph.EdgeDefinition{}, Outputs: map[string]graph.OutputDefinition{},
		Nodes: map[string]graph.NodeDefinition{"a": {Type: "shell", Config: graph.NodeConfig{"command": "true"}}},
	}
	if result := graph.Validate(definition); !result.Valid() {
		t.Fatalf("%+v", result.Diagnostics)
	}
	log := []events.Event{{
		SchemaVersion: events.SchemaVersion, Type: events.RunStarted, Timestamp: time.Unix(1, 0).UTC(),
		Sequence: 1, RunID: "run", GraphID: "g", GraphVersion: "v", Payload: events.RunStartedPayload{NodeCount: 1},
	}}
	facts := resume.Facts{
		LockAcquired: true, Manifest: true, Definition: definition, GraphVersion: "v", Workspace: true,
		Integration: resume.IntegrationRef{Observed: true}, Processes: orphans.ResumeFacts(segments, protected),
	}
	plan, err := resume.Build(log, facts, resume.Selection{})
	var refusal *resume.Refusal
	if errors.As(err, &refusal) {
		return refusal.Code, nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var warnings []resume.WarningCode
	for _, w := range plan.Warnings {
		warnings = append(warnings, w.Code)
	}
	return "", warnings
}

// The table of ADR-0083 decision 7, one row per finding.
func TestResumeFollowsTheDecisionTable(t *testing.T) {
	segment := func(runner orphans.RunnerState, states ...orphans.EntryState) []orphans.SegmentReport {
		report := orphans.SegmentReport{Runner: runner, RunnerPID: 10, Complete: true, ThisBoot: true}
		for i, state := range states {
			report.Entries = append(report.Entries, orphans.EntryReport{Number: uint64(i + 1), State: state, PID: 100 + i})
		}
		return []orphans.SegmentReport{report}
	}
	incomplete := func(thisBoot bool) []orphans.SegmentReport {
		return []orphans.SegmentReport{{Runner: orphans.RunnerOver, ThisBoot: thisBoot}}
	}
	over := orphans.RunnerOver
	for name, c := range map[string]struct {
		segments []orphans.SegmentReport
		refused  resume.Code
		warnings []resume.WarningCode
	}{
		"runner alive":                      {segments: segment(orphans.RunnerAlive), refused: resume.CodeRunnerAlive},
		"runner alive and orphan":           {segments: segment(orphans.RunnerAlive, orphans.Confirmed), refused: resume.CodeRunnerAlive},
		"alive in a later segment":          {segments: append(segment(over), segment(orphans.RunnerAlive)...), refused: resume.CodeRunnerAlive},
		"confirmed, runner over":            {segments: segment(over, orphans.Confirmed), refused: resume.CodeOrphanAlive},
		"confirmed, runner unverifiable":    {segments: segment(orphans.RunnerUnverifiable, orphans.Confirmed), refused: resume.CodeOrphanAlive},
		"confirmed in an earlier segment":   {segments: append(segment(over, orphans.Confirmed), segment(over)...), refused: resume.CodeOrphanAlive},
		"leader gone":                       {segments: segment(over, orphans.LeaderGone), warnings: []resume.WarningCode{resume.WarnLeaderGone}},
		"unidentified":                      {segments: segment(over, orphans.Unidentified), warnings: []resume.WarningCode{resume.WarnUnidentified}},
		"unverifiable entry":                {segments: segment(over, orphans.Unverifiable), warnings: []resume.WarningCode{resume.WarnUnverifiableProcess}},
		"unverifiable runner":               {segments: segment(orphans.RunnerUnverifiable), warnings: []resume.WarningCode{resume.WarnUnverifiableRunner}},
		"incomplete record of this boot":    {segments: incomplete(true), warnings: []resume.WarningCode{resume.WarnRecordIncomplete}},
		"incomplete record of another boot": {segments: incomplete(false)},
		"other boot":                        {segments: segment(over, orphans.OtherBoot)},
		"gone":                              {segments: segment(over, orphans.Gone)},
		"nothing left":                      {segments: segment(over)},
	} {
		t.Run(name, func(t *testing.T) {
			refused, warnings := decide(t, c.segments, nil)
			if refused != c.refused || !slices.Equal(warnings, c.warnings) {
				t.Fatalf("refused %q warnings %v", refused, warnings)
			}
		})
	}
}

// The command is advised for exactly what Select would let it signal.
func TestResumeFactsCallAnOrphanStoppableOnlyWhenSelectWouldPickIt(t *testing.T) {
	confirmed := orphans.EntryReport{Number: 1, State: orphans.Confirmed, PID: 100}
	for name, c := range map[string]struct {
		runner    orphans.RunnerState
		protected []int
		want      resume.ProcessFindingKind
	}{
		"stoppable":           {orphans.RunnerOver, []int{7}, resume.FindingStoppableOrphan},
		"protected group":     {orphans.RunnerOver, []int{100}, resume.FindingOrphan},
		"unverifiable runner": {orphans.RunnerUnverifiable, nil, resume.FindingOrphan},
	} {
		segments := []orphans.SegmentReport{{Runner: c.runner, Complete: true, Entries: []orphans.EntryReport{confirmed}}}
		findings := orphans.ResumeFacts(segments, c.protected).Findings
		picked := len(orphans.Select(segments, c.protected).Targets) == 1
		if !slices.Contains(findings, resume.ProcessFinding{Kind: c.want, PID: 100}) || picked != (c.want == resume.FindingStoppableOrphan) {
			t.Fatalf("%s: findings %+v, picked %v", name, findings, picked)
		}
	}
}
