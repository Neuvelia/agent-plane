package model

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
)

func (r *rig) adapter() adapter {
	return adapter{client: r.client, endpoint: r.call.Endpoint, model: r.call.Model, key: r.call.Key, egress: r.call.Egress, secrets: r.call.Secrets}
}

func TestAdapterDetectsConfigurationWithoutContactingProvider(t *testing.T) {
	fixture := newRig(t, "127.0.0.1", answer(200, goodResponse))
	var configured agent.AgentAdapter = fixture.adapter()
	report, err := configured.Detect(context.Background())
	if err != nil || configured.ID() != "model" || !report.Available || report.DisplayName != "model (e)" ||
		report.CorrectionFeedback == nil || !*report.CorrectionFeedback || fixture.resolver.lookups != 0 || len(fixture.provider.seen()) != 0 {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	missing, err := (adapter{}).Detect(context.Background())
	if err != nil || missing.Available {
		t.Fatalf("missing=%+v err=%v", missing, err)
	}
}

func TestAdapterReportsOnlyAppliedChanges(t *testing.T) {
	fixture := newRig(t, "127.0.0.1", answer(200, goodResponse))
	output, err := fixture.adapter().Execute(context.Background(), fixture.call.Input)
	want := []agent.ChangedFile{{Path: "b.txt", Provenance: agent.ProvenanceReported}}
	if err != nil || len(fixture.provider.seen()) != 1 || !reflect.DeepEqual(output.ChangedFiles, want) || read(t, fixture.call.Input.Workspace, "b.txt") != "" {
		t.Fatalf("output=%+v err=%v", output, err)
	}
}

// roadmap: F1.6b-AC4
func TestAdapterRefusesRemoteWithoutConsent(t *testing.T) {
	fixture := newRig(t, remoteAddr, answer(200, goodResponse))
	configured := fixture.adapter()
	configured.egress = EgressLocalOnly
	output, err := configured.Execute(context.Background(), fixture.call.Input)
	var refusal *EgressError
	if !errors.As(err, &refusal) || refusal.Code != CodeEgressNotAllowed || output.ChangedFiles != nil || len(fixture.dialer.addresses()) != 0 {
		t.Fatalf("output=%+v err=%v", output, err)
	}
}

func TestAdapterHonorsCancellationBeforeDispatch(t *testing.T) {
	fixture := newRig(t, "127.0.0.1", answer(200, goodResponse))
	ctx, cancel := context.WithCancelCause(context.Background())
	cause := errors.New("stop attempt")
	cancel(cause)
	configured := fixture.adapter()
	_, detectErr := configured.Detect(ctx)
	_, executeErr := configured.Execute(ctx, fixture.call.Input)
	if !errors.Is(detectErr, cause) || !errors.Is(executeErr, cause) || strings.Contains(executeErr.Error(), cause.Error()) || len(fixture.provider.seen()) != 0 {
		t.Fatalf("detect=%v execute=%v", detectErr, executeErr)
	}
}
