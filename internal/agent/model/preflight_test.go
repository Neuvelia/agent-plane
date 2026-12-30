package model

import (
	"context"
	"errors"
	"testing"
)

// roadmap: F1.6b-AC4
func TestPreflightChecksConsentWithoutDialing(t *testing.T) {
	r := newRig(t, remoteAddr, answer(200, goodResponse))
	r.call.Input.Workspace = ""
	r.call.Egress = EgressLocalOnly
	err := r.client.Preflight(context.Background(), r.call)
	var refusal *EgressError
	if !errors.As(err, &refusal) || refusal.Code != CodeEgressNotAllowed {
		t.Fatalf("missing consent: %v", err)
	}
	r.call.Egress = EgressRemoteAllowed
	if err := r.client.Preflight(context.Background(), r.call); err != nil {
		t.Fatalf("with consent: %v", err)
	}
	if len(r.dialer.addresses()) != 0 || len(r.provider.seen()) != 0 {
		t.Fatal("preflight contacted provider")
	}
}

func TestPreflightDoesNotAuthorizeChangedAddresses(t *testing.T) {
	r := newRig(t, "127.0.0.1", answer(200, goodResponse))
	r.resolver.answers = [][]string{{"127.0.0.1"}, {"127.0.0.1", remoteAddr}}
	if err := r.client.Preflight(context.Background(), r.call); err != nil {
		t.Fatal(err)
	}
	_, err := r.complete()
	var refusal *EgressError
	if !errors.As(err, &refusal) || refusal.Code != CodeEgressNotAllowed || len(r.dialer.addresses()) != 0 {
		t.Fatalf("changed DNS: %v, dials %v", err, r.dialer.addresses())
	}
}

func TestPreflightScansHostBeforeResolution(t *testing.T) {
	r := newRig(t, remoteAddr, answer(200, goodResponse))
	r.call.Key = secretValue("model.test")
	err := r.client.Preflight(context.Background(), r.call)
	var refusal *EgressError
	if !errors.As(err, &refusal) || refusal.Code != CodeEgressSecret || r.resolver.lookups != 0 {
		t.Fatalf("host scan: %v, lookups %d", err, r.resolver.lookups)
	}
}
