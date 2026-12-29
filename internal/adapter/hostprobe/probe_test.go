package hostprobe

import (
	"context"
	"errors"
	"testing"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
)

func TestProbeWithCancelledContextReportsNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	facts, err := Host{}.Probe(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if facts != (permissions.Facts{}) {
		t.Fatalf("a cancelled probe reported facts: %+v", facts)
	}
	if got := permissions.ProbeFacts(ctx, Host{}); got != (permissions.Facts{}) {
		t.Fatalf("ProbeFacts after a failed probe = %+v, want nothing available", got)
	}
}

func TestProbeIsRepeatable(t *testing.T) {
	first, err := Host{}.Probe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	second, err := Host{}.Probe(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Fatalf("probe changed between calls: %+v then %+v", first, second)
	}
}

func TestHostWithoutNetworkDoesNotTryIt(t *testing.T) {
	tried := false
	host := Host{NetworkIsolation: func(context.Context) error { tried = true; return nil }}
	facts, err := host.WithoutNetwork().Probe(context.Background())
	if err != nil || tried || facts.UserNamespaces {
		t.Fatalf("tried %v, facts %+v, %v", tried, facts, err)
	}
}
