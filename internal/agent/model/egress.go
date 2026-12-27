package model

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"slices"
	"time"
)

// Egress is the caller's consent for one call (F1.6b FR 15). The zero value
// allows loopback endpoints only.
type Egress int

const (
	// EgressLocalOnly refuses every remote endpoint.
	EgressLocalOnly Egress = iota
	// EgressRemoteAllowed records data_egress: remote.
	EgressRemoteAllowed
)

// Resolver looks a host name up; *net.Resolver satisfies it.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

// Dialer opens a connection; *net.Dialer satisfies it.
type Dialer interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}

// target is a classified endpoint: the only addresses a call may connect to.
type target struct {
	addrs []netip.Addr
	port  string
	local bool
}

var errUnresolved = errors.New("the endpoint host has no usable address")

// classify resolves the endpoint's host once. The result is local only if every
// address is loopback without a zone. 0.0.0.0 and :: are not loopback.
func classify(ctx context.Context, resolver Resolver, e Endpoint) (target, error) {
	host := e.url().Hostname()
	addrs := []netip.Addr{}
	if literal, err := netip.ParseAddr(host); err == nil {
		addrs = append(addrs, literal)
	} else {
		if addrs, err = resolver.LookupNetIP(ctx, "ip", host); err != nil {
			return target{}, errUnresolved
		}
	}
	if len(addrs) == 0 || slices.ContainsFunc(addrs, func(a netip.Addr) bool { return !a.IsValid() }) {
		return target{}, errUnresolved
	}
	remote := func(a netip.Addr) bool { return a.Zone() != "" || !a.Unmap().IsLoopback() }
	return target{addrs: slices.Clone(addrs), port: e.port(), local: !slices.ContainsFunc(addrs, remote)}, nil
}

// dial ignores the address the HTTP client asks for and connects only to a
// classified one, so that a name that changes after the check cannot redirect
// the request. TLS still verifies the certificate against the URL's host.
func (t target) dial(ctx context.Context, dialer Dialer) (net.Conn, error) {
	var failure error
	for i, addr := range t.addrs {
		share, cancel := shareOf(ctx, len(t.addrs)-i)
		conn, err := dialer.DialContext(share, "tcp", net.JoinHostPort(addr.Unmap().String(), t.port))
		cancel()
		if err == nil {
			return conn, nil
		}
		failure = err
	}
	return nil, failure
}

// shareOf gives one of the remaining addresses an equal part of the remaining
// time, so that an address that never answers leaves time for the others.
func shareOf(ctx context.Context, remaining int) (context.Context, context.CancelFunc) {
	deadline, ok := ctx.Deadline()
	if !ok {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, time.Until(deadline)/time.Duration(remaining))
}

// Code is a stable code of a refused egress.
type Code string

const (
	// CodeEgressNotAllowed refuses a remote endpoint without consent.
	CodeEgressNotAllowed Code = "E_MODEL_EGRESS_NOT_ALLOWED"
	// CodeEgressSecret refuses content holding a resolved secret.
	CodeEgressSecret Code = "E_MODEL_EGRESS_SECRET"
)

// EgressError says why nothing was sent. It never holds a secret value, a URL
// or content.
type EgressError struct {
	Code Code
	// Secret is the declared name of the secret found.
	Secret string
	// Part names what held it, for example "file", "task" or "feedback".
	Part string
	// Path is the workspace file, when Part is one of its files.
	Path string
	// Line is the 1-based line within the part, or 0.
	Line int
}

// Error renders the fields.
func (e *EgressError) Error() string {
	if e.Code != CodeEgressSecret {
		return string(e.Code) + ": the endpoint is remote and data_egress: remote is not set"
	}
	text := fmt.Sprintf("%s: secret %q found in %s", e.Code, e.Secret, e.Part)
	if e.Path != "" {
		text += fmt.Sprintf(" %q", e.Path)
	}
	if e.Line > 0 {
		text += fmt.Sprintf(" line %d", e.Line)
	}
	return text
}
