package runtime

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// Results arrive in the given order; an upper-case name integrates, and isolated
// units are a to d.
func TestTurnsReleaseResultsInNodeOrder(t *testing.T) {
	for name, c := range map[string]struct {
		arrive []string
		want   []string
	}{
		"in order":                   {[]string{"A", "B", "C", "D"}, []string{"a", "b", "c", "d"}},
		"reversed":                   {[]string{"D", "C", "B", "A"}, []string{"a", "b", "c", "d"}},
		"a red unit gives up":        {[]string{"D", "C", "a", "B"}, []string{"a", "b", "c", "d"}},
		"behind a held unit":         {[]string{"C", "b", "A", "D"}, []string{"b", "a", "c", "d"}},
		"a shared node never waits":  {[]string{"B", "x", "A", "C", "D"}, []string{"x", "a", "b", "c", "d"}},
		"the last result frees them": {[]string{"B", "C", "D", "a"}, []string{"a", "b", "c", "d"}},
	} {
		t.Run(name, func(t *testing.T) {
			m := &runMachine{isolation: isolationPlan{nodes: map[string]bool{"a": true, "b": true, "c": true, "d": true}}}
			turns := m.integrationTurns([]string{"a", "b", "c", "d", "x"})
			var got []string
			for _, arrived := range c.arrive {
				integrates := arrived < "a"
				if integrates {
					arrived = string(arrived[0] + 'a' - 'A')
				}
				for _, work := range turns.release(completedNode{id: arrived}, integrates) {
					got = append(got, work.id)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Fatalf("recorded %v, want %v", got, c.want)
			}
		})
	}
}

func TestOnlyAUnitThatIntegratesWaitsForItsTurn(t *testing.T) {
	green := func() completedNode {
		return completedNode{id: "a", check: &events.GateCheckPayload{Verdict: events.CheckGreen}}
	}
	red := func() *workspaceScan {
		leak := scanObservation{report: secrets.ScanReport{Changed: []string{"leak.txt"}, Findings: []secrets.ScanFinding{{Path: "leak.txt", Secret: "token"}}}}
		check := secretScanCheck(leak, func(text string) string { return text })
		return &workspaceScan{secret: &check}
	}
	stopped, stop := context.WithCancel(context.Background())
	stop()
	for name, c := range map[string]struct {
		ctx    context.Context
		mode   string
		change func(*completedNode)
		want   bool
	}{
		"accepted":                  {change: func(*completedNode) {}, want: true},
		"not isolated":              {change: func(w *completedNode) { w.id = "x" }},
		"red":                       {change: func(w *completedNode) { w.check.Verdict = events.CheckRed }},
		"without a check":           {change: func(w *completedNode) { w.check = nil }},
		"invalid check":             {change: func(w *completedNode) { w.checkInvalid = true }},
		"failed":                    {change: func(w *completedNode) { w.err = errors.New("broken") }},
		"baseline":                  {change: func(w *completedNode) { w.loopBaseline = &baselineOutcome{} }},
		"blocked":                   {change: func(w *completedNode) { w.blocked = &policyBlock{} }},
		"run stopped":               {ctx: stopped, change: func(*completedNode) {}},
		"blocked by its scan":       {mode: events.PolicyModeEnforce, change: func(w *completedNode) { w.scan = red() }},
		"scan unobserved":           {mode: events.PolicyModeEnforce, change: func(w *completedNode) { w.scan = &workspaceScan{unobserved: []string{"secrets"}} }},
		"clean scan":                {mode: events.PolicyModeEnforce, change: func(w *completedNode) { w.scan = &workspaceScan{} }, want: true},
		"finding in audit mode":     {mode: events.PolicyModeAudit, change: func(w *completedNode) { w.scan = red() }, want: true},
		"finding without a policy":  {change: func(w *completedNode) { w.scan = red() }, want: true},
		"stray writes are recorded": {mode: events.PolicyModeAudit, change: func(w *completedNode) { w.scan = &workspaceScan{strayWrites: []string{"x"}} }, want: true},
	} {
		t.Run(name, func(t *testing.T) {
			m, _ := scanTestMachine()
			m.isolation.nodes = map[string]bool{"a": true}
			if c.mode != "" {
				m.policy = map[string]events.PolicyEvaluatedPayload{"a": {Mode: c.mode}}
			}
			ctx := c.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			work := green()
			c.change(&work)
			if got := m.wouldIntegrate(ctx, work); got != c.want {
				t.Fatalf("wouldIntegrate = %t, want %t", got, c.want)
			}
			if work.scan == nil || work.id != "a" {
				return
			}
			// The forecast agrees with what recording the scan then decides.
			m.recordWorkspaceScan(&work)
			if (work.blocked == nil) != c.want {
				t.Fatalf("blocked = %v although wouldIntegrate = %t", work.blocked, c.want)
			}
		})
	}
}
