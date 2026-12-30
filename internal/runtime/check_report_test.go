package runtime_test

import (
	"context"
	"errors"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/hostprobe"
	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// F3.9f requirement 12: what the permissions report says of a confined check,
// for a preview and for a run, over a stand-in runner and stand-in facts.

// preview is the report of a preview on the capable machine and the faults that
// would stop a run.
func preview(t *testing.T, d *graph.Definition, mode graph.PolicyMode, executor runtime.Executor) (permissions.NodeReport, []permissions.Fault) {
	t.Helper()
	report, err := permissions.BuildForRunner(d, mode, permissions.Machine{Facts: permissions.Facts(capableMachine), Mechanisms: builtHolding})
	if err != nil {
		t.Fatal(err)
	}
	faults, err := runtime.AdmitPreview(context.Background(), d, &report, runtime.PreviewHost{Paths: hostprobe.Roots{}, Executor: executor})
	if err != nil {
		t.Fatal(err)
	}
	return report.Nodes[0], faults
}

func requireCheck(t *testing.T, got *permissions.Check, want permissions.Check) {
	t.Helper()
	if got == nil || *got != want {
		t.Fatalf("check %+v, want %+v", got, want)
	}
}

// roadmap: F3.9f-AC12
func TestReportSaysWhatAPolicyHoldsTheCheckTo(t *testing.T) {
	d, _, _ := heldLoop(t, bothHeld)
	node, faults := preview(t, d, graph.PolicyModeEnforce, held{confining: &confining{}})
	if len(faults) != 0 {
		t.Fatalf("faults %+v", faults)
	}
	requireCheck(t, node.Check, permissions.Check{Held: true, Network: true, Writes: true, Localhost: permissions.LocalhostUnavailable})

	node, _ = preview(t, d, graph.PolicyModeAudit, held{confining: &confining{}})
	if node.Check != nil {
		t.Fatalf("audit holds nothing, check %+v", node.Check)
	}
}

// roadmap: F3.9f-AC12
func TestReportOfARequiredCheckNamesEveryLimit(t *testing.T) {
	d, _, _ := heldLoop(t, nil)
	confinedCheck(d, "work")
	node, faults := preview(t, d, graph.PolicyModeAudit, held{confining: &confining{localhost: true}})
	if len(faults) != 0 {
		t.Fatalf("faults %+v", faults)
	}
	requireCheck(t, node.Check, permissions.Check{Required: true, Held: true, Network: true, Writes: true, Credentials: true, Localhost: permissions.LocalhostPrivate})
}

// The preview's finding is the one the run is refused with.
//
// roadmap: F3.9f-AC12
func TestPreviewAndRunRefuseTheSameCheckWithTheSameWords(t *testing.T) {
	for name, required := range map[string]bool{"required": true, "policy": false} {
		t.Run(name, func(t *testing.T) {
			d, _, _ := heldLoop(t, bothHeld)
			if required {
				confinedCheck(d, "work")
			}
			missing := &confining{missing: errors.New("no Landlock")}
			node, faults := preview(t, d, graph.PolicyModeEnforce, held{confining: missing})
			if len(faults) != 1 || node.Check.Held || node.Check.Localhost != "" || node.Check.Code != faults[0].Code || node.Check.Message != faults[0].Message {
				t.Fatalf("faults %+v, check %+v", faults, node.Check)
			}
			_, _, err := runHeld(t, d, missing, graph.PolicyModeEnforce)
			var refused *run.PreflightError
			if !errors.As(err, &refused) || len(refused.Diagnostics.Diagnostics) != 1 {
				t.Fatalf("err %v", err)
			}
			said := refused.Diagnostics.Diagnostics[0]
			if said.Code != faults[0].Code || said.Message != faults[0].Message || said.Location.Path != faults[0].Path {
				t.Fatalf("run says %+v, preview %+v", said, faults[0])
			}
		})
	}
}

// A node that the policy refuses for another permission holds nothing, because
// its run does not start.
//
// roadmap: F3.9f-AC12
func TestCheckOfARefusedNodeIsNotSaidToBeHeld(t *testing.T) {
	d, _, _ := heldLoop(t, map[string]any{"paths": map[string]any{"write": []string{"one.txt"}}, "network": "off"})
	node, faults := preview(t, d, graph.PolicyModeEnforce, held{confining: &confining{localhost: true}})
	if len(faults) == 0 || node.Check == nil || node.Check.Held || node.Check.Localhost != "" || node.Check.Code != "" {
		t.Fatalf("faults %+v, check %+v", faults, node.Check)
	}
}

// roadmap: F3.9f-AC12
func TestPreviewThatWasCancelledIsNoAnswer(t *testing.T) {
	d, _, _ := heldLoop(t, bothHeld)
	report, err := permissions.BuildForRunner(d, graph.PolicyModeEnforce, permissions.Machine{Facts: permissions.Facts(capableMachine), Mechanisms: builtHolding})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	host := runtime.PreviewHost{Paths: hostprobe.Roots{}, Executor: held{confining: &confining{}}}
	if _, err := runtime.AdmitPreview(ctx, d, &report, host); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
}

// roadmap: F3.9f-AC12
func TestRunReportsWhatItsCheckIsHeldTo(t *testing.T) {
	d, _, _ := heldLoop(t, bothHeld)
	var shown permissions.Report
	var sink []events.Event
	options := holdingOptions(graph.PolicyModeEnforce, &sink)
	options.Policy.Report = func(report permissions.Report) error { shown = report; return nil }
	if _, err := runtime.Run(context.Background(), d, nil, held{confining: &confining{localhost: true}}, options); err != nil {
		t.Fatal(err)
	}
	requireCheck(t, shown.Nodes[0].Check, permissions.Check{Held: true, Network: true, Writes: true, Localhost: permissions.LocalhostPrivate})
}
