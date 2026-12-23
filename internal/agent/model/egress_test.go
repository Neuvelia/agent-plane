package model

import (
	"context"
	"errors"
	"net/netip"
	"testing"
	"time"
)

func TestEndpointIsLocalOnlyWhenEveryAddressIsLoopback(t *testing.T) {
	cases := []struct {
		name, url string
		answers   []string
		local     bool
	}{
		{"localhost", "http://localhost", []string{"127.0.0.1", "::1"}, true},
		{"loopback block", "http://h.test", []string{"127.8.9.1"}, true},
		{"mapped loopback", "http://h.test", []string{"::ffff:127.0.0.1"}, true},
		{"literal v4", "http://127.0.0.1", nil, true},
		{"literal v6", "http://[::1]", nil, true},
		{"name says localhost, address does not", "http://localhost", []string{remoteAddr}, false},
		{"mixed", "http://h.test", []string{"127.0.0.1", remoteAddr}, false},
		{"mapped remote", "http://h.test", []string{"::ffff:203.0.113.7"}, false},
		{"unspecified v4", "http://0.0.0.0", nil, false},
		{"unspecified v6", "http://[::]", nil, false},
		{"zone", "http://[::1%25lo]", nil, false},
		{"link local zone", "http://[fe80::1%25eth0]", nil, false},
		{"private network", "http://h.test", []string{"10.0.0.1"}, false},
	}
	for _, c := range cases {
		e, err := NewEndpoint("e", c.url)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		resolver := &fakeResolver{}
		if c.answers != nil {
			resolver.answers = [][]string{c.answers}
		}
		got, err := classify(context.Background(), resolver, e)
		if err != nil || got.local != c.local {
			t.Errorf("%s: local=%t err=%v", c.name, got.local, err)
		}
	}
}

func TestUnresolvedHostSendsNothing(t *testing.T) {
	for name, resolver := range map[string]*fakeResolver{
		"empty answer":   {},
		"resolver error": {err: errors.New("lookup model.test on 10.0.0.53: no such host")},
	} {
		r := newRig(t, remoteAddr, answer(200, goodResponse))
		r.client.Resolver = resolver
		_, err := r.complete()
		var call *CallError
		if !errors.As(err, &call) || call.Class != ClassResolve || err.Error() != "model call: resolve" || len(r.dialer.addresses()) != 0 {
			t.Errorf("%s: err=%v dials=%v", name, err, r.dialer.addresses())
		}
	}
}

// Library part of F1.6b-AC4: a remote endpoint without consent gets nothing, not
// even a connection; a loopback one runs.
// roadmap: F1.6b-AC4
func TestRemoteEndpointNeedsConsentBeforeAnyConnection(t *testing.T) {
	r := newRig(t, remoteAddr, answer(200, goodResponse))
	r.call.Egress = EgressLocalOnly
	_, err := r.complete()
	var egress *EgressError
	if !errors.As(err, &egress) || egress.Code != CodeEgressNotAllowed {
		t.Fatalf("err=%v", err)
	}
	if n, dials := len(r.provider.seen()), r.dialer.addresses(); n != 0 || len(dials) != 0 {
		t.Fatalf("requests=%d dials=%v", n, dials)
	}
	local := newRig(t, "127.0.0.1", answer(200, goodResponse))
	if _, err := local.complete(); err != nil || len(local.provider.seen()) != 1 {
		t.Fatalf("local: err=%v", err)
	}
}

func TestConnectionGoesOnlyToTheClassifiedAddress(t *testing.T) {
	r := newRig(t, "127.0.0.1", answer(500, ""))
	r.resolver.answers = [][]string{{"127.0.0.1"}, {remoteAddr}}
	_, err := r.complete()
	dials := r.dialer.addresses()
	if err == nil || r.resolver.lookups != 1 || len(dials) != 2 || dials[0] != "127.0.0.1:80" || dials[1] != "127.0.0.1:80" {
		t.Fatalf("err=%v lookups=%d dials=%v", err, r.resolver.lookups, dials)
	}
}

func TestKeyIsNotSentInCleartextOffTheMachine(t *testing.T) {
	r := newRig(t, remoteAddr, answer(200, goodResponse))
	r.call.Key = secretValue("sk-0123456789")
	_, err := r.complete()
	var call *CallError
	if !errors.As(err, &call) || call.Class != ClassCleartextKey || len(r.dialer.addresses()) != 0 {
		t.Fatalf("err=%v", err)
	}
}

func TestInvalidModelOrKeySendsNothing(t *testing.T) {
	for name, change := range map[string]func(*Call){
		"empty model":         func(c *Call) { c.Model = "" },
		"control in model":    func(c *Call) { c.Model = "a\nb" },
		"newline in key":      func(c *Call) { c.Key = secretValue("abc\r\nX-Other: 1") },
		"no endpoint defined": func(c *Call) { c.Endpoint = Endpoint{} },
	} {
		r := newRig(t, "127.0.0.1", answer(200, goodResponse))
		change(&r.call)
		_, err := r.complete()
		var call *CallError
		if !errors.As(err, &call) || call.Class != ClassConfig || len(r.provider.seen()) != 0 {
			t.Errorf("%s: err=%v", name, err)
		}
	}
}

// blockedResolver answers only when its context ends.
type blockedResolver struct{}

func (blockedResolver) LookupNetIP(ctx context.Context, _, _ string) ([]netip.Addr, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

func TestSlowResolverIsBoundedAndNotReportedAsCancellation(t *testing.T) {
	r := newRig(t, remoteAddr, answer(200, goodResponse))
	r.client.Resolver, r.client.Timeout = blockedResolver{}, time.Millisecond
	_, err := r.complete()
	var call *CallError
	if !errors.As(err, &call) || call.Class != ClassResolve || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err=%v", err)
	}
}
