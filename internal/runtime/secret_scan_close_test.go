package runtime

import (
	"context"
	"slices"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/app/trace"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

type noopWindow struct{}

func (noopWindow) Scan(context.Context, []secrets.ScanTarget) (secrets.ScanReport, error) {
	return secrets.ScanReport{}, nil
}

// scanTestMachine returns a machine whose emitted events land in the slice.
func scanTestMachine() (*runMachine, *[]events.Event) {
	var emitted []events.Event
	collector := trace.NewCollector(system.Clock{}, "run", "g", "v")
	collector.SetPersist(func(e events.Event) error { emitted = append(emitted, e); return nil })
	machine := &runMachine{
		nodes:   map[string]*run.NodeResult{"a": {NodeRunID: "nr-a"}},
		emitter: collector,
		clock:   system.Clock{},
	}
	return machine, &emitted
}

func secretScanReasons(emitted *[]events.Event) []string {
	var reasons []string
	for _, e := range *emitted {
		if check, ok := e.Payload.(events.GateCheckPayload); ok && check.Kind == events.CheckSecretInWorkspace {
			reasons = append(reasons, check.Reason)
		}
	}
	return reasons
}

// The worker skipped the scan because it expected a retry that the coordinator
// then did not schedule: the open window must become an unobserved result.
func TestOpenScanWindowOfFinishedNodeIsRecordedUnobserved(t *testing.T) {
	m, emitted := scanTestMachine()
	m.scans.store("a", scanSession{window: noopWindow{}, permissions: []string{events.PolicyPermissionSecrets}})
	m.closeUnscannedWindows(context.Background(), []completedNode{{id: "a"}}, nil)
	if got := secretScanReasons(emitted); len(got) != 1 || got[0] != "secret_scan_unobserved" {
		t.Fatalf("reasons = %v, want one secret_scan_unobserved", got)
	}
	if _, open := m.scans.lookup("a"); open {
		t.Error("the window must be closed")
	}
}

func TestOpenScanWindowOfRetriedNodeStaysOpen(t *testing.T) {
	m, emitted := scanTestMachine()
	m.scans.store("a", scanSession{window: noopWindow{}})
	m.closeUnscannedWindows(context.Background(), []completedNode{{id: "a"}}, []string{"a"})
	if got := secretScanReasons(emitted); len(got) != 0 {
		t.Fatalf("reasons = %v, want none while a retry follows", got)
	}
	if _, open := m.scans.lookup("a"); !open {
		t.Error("the window must stay open for the retry")
	}
}

// A window opened only to detect writes (F3.9a T6b) belongs to a node without
// a grant, which never gets a secret_in_workspace result.
func TestOpenWriteOnlyWindowIsClosedWithoutASecretResult(t *testing.T) {
	m, emitted := scanTestMachine()
	m.scans.store("a", scanSession{window: noopWindow{}})
	m.closeUnscannedWindows(context.Background(), []completedNode{{id: "a"}}, nil)
	if got := secretScanReasons(emitted); len(got) != 0 {
		t.Fatalf("reasons = %v, want none for a node without a grant", got)
	}
	if _, open := m.scans.lookup("a"); open {
		t.Error("the window must be closed")
	}
}

func TestOpenScanWindowIsDroppedSilentlyOnCancellation(t *testing.T) {
	m, emitted := scanTestMachine()
	m.scans.store("a", scanSession{window: noopWindow{}, permissions: []string{events.PolicyPermissionSecrets}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m.closeUnscannedWindows(ctx, []completedNode{{id: "a"}}, nil)
	if got := secretScanReasons(emitted); len(got) != 0 {
		t.Fatalf("reasons = %v, want none after cancellation", got)
	}
}

// A window closed after its node ended leaves a policy violation too (#455
// decision 2 = A): recorded in audit mode, blocked in enforce mode, one per
// permission the window was opened for, and the settled failure stays.
//
// roadmap: F3.9-AC12
func TestOpenScanWindowOfFinishedNodeIsAPolicyViolation(t *testing.T) {
	both := []string{events.PolicyPermissionSecrets, events.PolicyPermissionPathsWrite}
	cases := []struct {
		name, mode        string
		failure           run.FailureKind
		permissions, want []string
	}{
		{"audit", events.PolicyModeAudit, run.FailureTimeout, both, []string{"secrets recorded", "paths_write recorded"}},
		{"enforce", events.PolicyModeEnforce, run.FailureTimeout, both[:1], []string{"secrets blocked"}},
		{"already blocked", events.PolicyModeEnforce, run.FailurePolicyBlocked, both[:1], nil},
		{"no policy record", "", run.FailureTimeout, both, nil},
		{"no open window", events.PolicyModeEnforce, run.FailureTimeout, nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, emitted := scanTestMachine()
			m.nodes["a"].Failure = &run.Failure{NodeID: "a", Kind: tc.failure}
			if tc.mode != "" {
				m.policy = map[string]events.PolicyEvaluatedPayload{"a": {Mode: tc.mode}}
			}
			if tc.permissions != nil {
				m.scans.store("a", scanSession{window: noopWindow{}, permissions: tc.permissions})
			}
			m.closeUnscannedWindows(context.Background(), []completedNode{{id: "a"}}, nil)
			if got := unobservedViolations(t, emitted); !slices.Equal(got, tc.want) {
				t.Errorf("violations = %q, want %q", got, tc.want)
			}
			if kind := m.nodes["a"].Failure.Kind; kind != tc.failure {
				t.Errorf("failure kind = %s, want the settled %s", kind, tc.failure)
			}
		})
	}
}

func unobservedViolations(t *testing.T, emitted *[]events.Event) []string {
	t.Helper()
	var found []string
	for _, e := range *emitted {
		violation, ok := e.Payload.(events.PolicyViolationPayload)
		if !ok {
			continue
		}
		if e.NodeRunID != "nr-a" || violation.Reason != events.PolicyReasonScanUnobserved {
			t.Errorf("violation = %+v of node run %s, want scan_unobserved of nr-a", violation, e.NodeRunID)
		}
		found = append(found, violation.Permission+" "+violation.Outcome)
	}
	return found
}

func TestFinishScanWithoutWindowIsUnobservedNotAPanic(t *testing.T) {
	m, _ := scanTestMachine()
	redactor, err := newLogRedactor(nil)
	if err != nil {
		t.Fatal(err)
	}
	target, err := secrets.NewScanTarget("tok", secrets.NewValue("value"))
	if err != nil {
		t.Fatal(err)
	}
	scan := m.finishScan(context.Background(), m.scans.take("missing"), scanPlan{targets: []secrets.ScanTarget{target}, writes: true}, redactor)
	if scan.secret == nil || len(scan.strayWrites) != 0 {
		t.Fatalf("scan = %+v, want a secret result and no stray writes without a window", scan)
	}
	check := *scan.secret
	if check.Reason != "secret_scan_unobserved" || check.Verdict != events.CheckGreen {
		t.Fatalf("check = %s/%s, want green secret_scan_unobserved", check.Verdict, check.Reason)
	}
}
