package model

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/netip"
	"strings"
	"time"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// DefaultTimeout bounds one HTTP request, from connect to the last body byte.
const DefaultTimeout = 5 * time.Minute

// Client makes chat completion calls. The zero value uses the system resolver,
// a plain dialer, a real timer and DefaultTimeout.
type Client struct {
	Resolver Resolver
	Dialer   Dialer
	// Pause waits before the one retry; it returns early with ctx's error.
	Pause   func(ctx context.Context, d time.Duration) error
	Timeout time.Duration
}

// Call is one chat completion. It formats as its endpoint name alone, because
// its input holds the task and the workspace path. fmt calls no method for a
// value in an unexported field, so a struct that holds a Call that way must not
// be formatted.
type Call struct {
	Endpoint Endpoint
	Model    string
	// Key is sent as a bearer token when set.
	Key    secrets.Value
	Egress Egress
	// Secrets are the resolved values that must not reach a remote endpoint.
	// The scan knows no other; the key is always among them.
	Secrets []secrets.ScanTarget
	Input   agent.AgentExecutionInput
}

// Format implements fmt.Formatter so that no verb prints the input.
func (c Call) Format(f fmt.State, _ rune) { _, _ = f.Write([]byte("Call(" + c.Endpoint.name + ")")) }

// Complete sends one prompt and returns the reply for Apply. Errors are a
// *CallError, *EgressError, *ReplyError (with the Completion's usage),
// *PromptError, the *Rejection of a file no reply could edit, or a workspace
// error that holds paths. Only *CallError and *ReplyError follow a request.
func (c Client) Complete(ctx context.Context, call Call) (Completion, error) {
	c = c.withDefaults()
	to, err := c.checkEndpoint(ctx, call)
	if err != nil {
		return Completion{}, err
	}
	body, err := prepare(call, to)
	if err != nil {
		return Completion{}, err
	}
	response, err := c.send(ctx, to, request{url: call.Endpoint.completionsURL(), key: call.Key, body: body})
	if err != nil {
		return Completion{}, err
	}
	return parseResponse(response)
}

// Preflight validates this call's endpoint and egress consent without reading
// the workspace or dialing the provider. Supply the same key and secrets as for
// Complete so the host is scanned before DNS. Complete repeats the check because
// a later lookup may return different addresses (F1.6b FR 15).
func (c Client) Preflight(ctx context.Context, call Call) error {
	_, err := c.withDefaults().checkEndpoint(ctx, call)
	return err
}

func (c Client) checkEndpoint(ctx context.Context, call Call) (target, error) {
	if !validModelName(call.Model) || !validKey(call.Key.Reveal()) {
		return target{}, &CallError{Class: ClassConfig}
	}
	if err := checkHost(call); err != nil {
		return target{}, err
	}
	return c.permit(ctx, call)
}

func (c Client) withDefaults() Client {
	if c.Resolver == nil {
		c.Resolver = net.DefaultResolver
	}
	if c.Dialer == nil {
		c.Dialer = &net.Dialer{}
	}
	if c.Pause == nil {
		c.Pause = pause
	}
	if c.Timeout <= 0 {
		c.Timeout = DefaultTimeout
	}
	return c
}

// permit classifies the endpoint and refuses it before anything is read or
// connected. A key is never sent in cleartext off the machine.
func (c Client) permit(ctx context.Context, call Call) (target, error) {
	if call.Endpoint.isZero() {
		return target{}, &CallError{Class: ClassConfig}
	}
	bounded, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	to, err := classify(bounded, c.Resolver, call.Endpoint)
	switch {
	case err != nil:
		// The caller's ctx, not the bounded one: a slow resolver is no cancel.
		return target{}, callError(ctx, ClassResolve)
	case !to.local && call.Egress != EgressRemoteAllowed:
		return target{}, &EgressError{Code: CodeEgressNotAllowed}
	case !to.local && call.Endpoint.url().Scheme != "https" && call.Key.Reveal() != "":
		return target{}, &CallError{Class: ClassCleartextKey}
	}
	return to, nil
}

// checkHost scans a host name before it is looked up, because the lookup itself
// sends it. An address literal or localhost asks no one.
func checkHost(call Call) error {
	if call.Endpoint.isZero() {
		return nil // permit reports it
	}
	host := call.Endpoint.url().Hostname()
	if _, err := netip.ParseAddr(host); err == nil || strings.EqualFold(host, "localhost") {
		return nil
	}
	s, err := newScanner(call.Secrets, call.Key)
	if err != nil {
		return err
	}
	return s.scan([]part{{name: "the endpoint host", lineless: true, texts: []string{host}}})
}

type wireMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type wireRequest struct {
	Model    string        `json:"model"`
	Messages []wireMessage `json:"messages"`
	Stream   bool          `json:"stream"`
}

// prepare builds the body and, for a remote target, scans what it would send.
func prepare(call Call, to target) ([]byte, error) {
	p, err := buildPrompt(call.Input)
	if err != nil {
		return nil, err
	}
	body, err := json.Marshal(wireRequest{Model: call.Model, Messages: []wireMessage{
		{Role: "system", Content: p.system}, {Role: "user", Content: p.user},
	}})
	if err != nil {
		return nil, &CallError{Class: ClassConfig}
	}
	if to.local {
		return body, nil
	}
	s, err := newScanner(call.Secrets, call.Key)
	if err != nil {
		return nil, err
	}
	return body, s.check(scanned{host: call.Endpoint.url().Host, urlPath: call.Endpoint.url().Path, model: call.Model, prompt: p, body: body})
}

// validKey accepts no key or visible ASCII, which a header can carry.
func validKey(key string) bool {
	return strings.IndexFunc(key, func(r rune) bool { return r <= ' ' || r > '~' }) < 0
}
