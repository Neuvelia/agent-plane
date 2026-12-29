package model

import (
	"context"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/agent"
)

// fakeResolver answers each lookup with the next answer, then repeats the last.
type fakeResolver struct {
	mu      sync.Mutex
	answers [][]string
	err     error
	lookups int
}

func (r *fakeResolver) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lookups++
	if r.err != nil || len(r.answers) == 0 {
		return nil, r.err
	}
	var addrs []netip.Addr
	for _, a := range r.answers[min(r.lookups, len(r.answers))-1] {
		addrs = append(addrs, netip.MustParseAddr(a))
	}
	return addrs, nil
}

// fakeDialer records the address it was asked for and connects to the loopback
// test server instead, so no test leaves the machine.
type fakeDialer struct {
	mu     sync.Mutex
	server string
	asked  []string
}

func (d *fakeDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	d.mu.Lock()
	d.asked = append(d.asked, address)
	d.mu.Unlock()
	return (&net.Dialer{}).DialContext(ctx, network, d.server)
}

func (d *fakeDialer) addresses() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.asked...)
}

// received is one request the fake provider saw.
type received struct {
	method, uri, body string
	header            http.Header
}

// provider is a fake chat completion server on loopback.
type provider struct {
	server   *httptest.Server
	mu       sync.Mutex
	requests []received
}

// newProvider serves handle; n is the 1-based request number.
func newProvider(t *testing.T, handle func(w http.ResponseWriter, r *http.Request, n int)) *provider {
	t.Helper()
	p := &provider{}
	p.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		p.mu.Lock()
		p.requests = append(p.requests, received{r.Method, r.RequestURI, string(body), r.Header.Clone()})
		n := len(p.requests)
		p.mu.Unlock()
		handle(w, r, n)
	}))
	t.Cleanup(p.server.Close)
	return p
}

func (p *provider) seen() []received {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]received(nil), p.requests...)
}

const goodResponse = `{"model":"m1","choices":[{"finish_reason":"stop","message":{"content":"=== FILE b.txt ===\n=== END ===\n"}}],"usage":{"prompt_tokens":7,"completion_tokens":3}}`

func answer(status int, body string) func(http.ResponseWriter, *http.Request, int) {
	return func(w http.ResponseWriter, _ *http.Request, _ int) {
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}
}

// remoteRig is a client and a call whose endpoint resolves to a documentation
// address that the dialer maps to the fake provider.
type rig struct {
	client   Client
	call     Call
	resolver *fakeResolver
	dialer   *fakeDialer
	provider *provider
	pauses   []time.Duration
}

const remoteAddr = "203.0.113.7"

func newRig(t *testing.T, addr string, handle func(http.ResponseWriter, *http.Request, int)) *rig {
	t.Helper()
	r := &rig{provider: newProvider(t, handle), resolver: &fakeResolver{answers: [][]string{{addr}}}}
	r.dialer = &fakeDialer{server: r.provider.server.Listener.Addr().String()}
	r.client = Client{Resolver: r.resolver, Dialer: r.dialer, Pause: func(_ context.Context, d time.Duration) error {
		r.pauses = append(r.pauses, d)
		return nil
	}}
	endpoint, err := NewEndpoint("e", "http://model.test/v1")
	if err != nil {
		t.Fatal(err)
	}
	r.call = Call{Endpoint: endpoint, Model: "m1", Input: agent.AgentExecutionInput{
		Task: "do it", Workspace: tree(t, map[string]string{"a.txt": "one\ntwo\n"}), AllowedPaths: []string{"a.txt", "b.txt"},
	}}
	if addr == remoteAddr {
		r.call.Egress = EgressRemoteAllowed
	}
	return r
}

func (r *rig) complete() (Completion, error) {
	return r.client.Complete(context.Background(), r.call)
}

// quietLog drops the server's handshake complaints.
func quietLog() *log.Logger { return log.New(io.Discard, "", 0) }
