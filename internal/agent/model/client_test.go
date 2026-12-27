package model

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestOneRetryOnlyForTransientFailures(t *testing.T) {
	for status, requests := range map[int]int{
		429: 2, 500: 2, 502: 2, 503: 2, 599: 2,
		201: 1, 204: 1, 400: 1, 401: 1, 403: 1, 404: 1, 408: 1, 422: 1,
	} {
		r := newRig(t, "127.0.0.1", answer(status, "provider-text "+goodResponse))
		_, err := r.complete()
		var call *CallError
		if !errors.As(err, &call) || call.Class != ClassStatus || call.Status != status || len(r.provider.seen()) != requests {
			t.Errorf("status %d: err=%v requests=%d", status, err, len(r.provider.seen()))
		}
		if err != nil && (strings.Contains(err.Error(), "provider-text") || strings.Contains(err.Error(), "model.test")) {
			t.Errorf("status %d: error text %q", status, err)
		}
	}
}

func TestSecondAttemptCanSucceedAndCarriesNoCookie(t *testing.T) {
	r := newRig(t, "127.0.0.1", func(w http.ResponseWriter, _ *http.Request, n int) {
		if n == 1 {
			http.SetCookie(w, &http.Cookie{Name: "session", Value: "1"})
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = io.WriteString(w, goodResponse)
	})
	got, err := r.complete()
	seen := r.provider.seen()
	if err != nil || got.Reply == "" || len(seen) != 2 || seen[1].header.Get("Cookie") != "" || seen[0].body != seen[1].body {
		t.Fatalf("err=%v requests=%d", err, len(seen))
	}
}

func TestRetryAfterIsBounded(t *testing.T) {
	for header, want := range map[string]time.Duration{
		"": time.Second, "0": 0, "2": 2 * time.Second, "3600": 5 * time.Second,
		"-1": time.Second, "1.5": time.Second, "Wed, 21 Oct 2026 07:28:00 GMT": time.Second,
	} {
		r := newRig(t, "127.0.0.1", func(w http.ResponseWriter, _ *http.Request, _ int) {
			w.Header().Set("Retry-After", header)
			w.WriteHeader(http.StatusTooManyRequests)
		})
		if _, err := r.complete(); err == nil || len(r.pauses) != 1 || r.pauses[0] != want {
			t.Errorf("%q: pauses=%v err=%v", header, r.pauses, err)
		}
	}
}

// Only the first request is redirected, so that a client that follows gets its
// reply at once; the pinned dialer brings it back to this server.
func TestRedirectIsNotFollowed(t *testing.T) {
	for _, location := range []string{"http://elsewhere.test/v1", "/other", "http://%zz"} {
		for _, status := range []int{301, 302, 303, 307, 308} {
			r := newRig(t, "127.0.0.1", func(w http.ResponseWriter, _ *http.Request, n int) {
				if n == 1 {
					w.Header().Set("Location", location)
					w.WriteHeader(status)
					return
				}
				_, _ = io.WriteString(w, goodResponse)
			})
			_, err := r.complete()
			var call *CallError
			if !errors.As(err, &call) || call.Class != ClassStatus || call.Status != status || len(r.provider.seen()) != 1 {
				t.Errorf("%d %s: err=%v requests=%d", status, location, err, len(r.provider.seen()))
			}
		}
	}
}

func TestTransportFailureIsRetriedOnce(t *testing.T) {
	for name, handle := range map[string]func(http.ResponseWriter, *http.Request, int){
		"connection dropped": func(http.ResponseWriter, *http.Request, int) { panic(http.ErrAbortHandler) },
		"body cut off": func(w http.ResponseWriter, _ *http.Request, _ int) {
			w.Header().Set("Content-Length", "1000")
			_, _ = io.WriteString(w, `{"choices":`)
		},
		"headers over the bound": func(w http.ResponseWriter, _ *http.Request, _ int) {
			w.Header().Set("X-Big", strings.Repeat("a", 2*maxResponseHeader))
		},
	} {
		r := newRig(t, "127.0.0.1", handle)
		_, err := r.complete()
		var call *CallError
		if !errors.As(err, &call) || call.Class != ClassTransport || err.Error() != "model call: transport" || len(r.provider.seen()) != 2 {
			t.Errorf("%s: err=%v requests=%d", name, err, len(r.provider.seen()))
		}
	}
}

func TestSlowServerTimesOutAndIsRetriedOnce(t *testing.T) {
	release := make(chan struct{})
	r := newRig(t, "127.0.0.1", func(http.ResponseWriter, *http.Request, int) { <-release })
	t.Cleanup(func() { close(release) }) // runs before the server closes
	r.client.Timeout = 200 * time.Millisecond
	_, err := r.complete()
	var call *CallError
	if !errors.As(err, &call) || call.Class != ClassTimeout || len(r.dialer.addresses()) != 2 {
		t.Fatalf("err=%v dials=%v", err, r.dialer.addresses())
	}
}

func TestCancellationIsNeverRetried(t *testing.T) {
	cause := errors.New("stopped by the runtime")
	ctx, cancel := context.WithCancelCause(context.Background())
	release := make(chan struct{})
	r := newRig(t, "127.0.0.1", func(http.ResponseWriter, *http.Request, int) {
		cancel(cause)
		<-release
	})
	t.Cleanup(func() { close(release) })
	_, err := r.client.Complete(ctx, r.call)
	if !errors.Is(err, context.Canceled) || !errors.Is(err, cause) || err.Error() != "model call: canceled" || len(r.provider.seen()) != 1 || len(r.pauses) != 0 {
		t.Fatalf("err=%v requests=%d pauses=%v", err, len(r.provider.seen()), r.pauses)
	}
}

func TestCancellationDuringThePauseStopsTheRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	r := newRig(t, "127.0.0.1", answer(500, ""))
	r.client.Pause = func(ctx context.Context, d time.Duration) error {
		cancel()
		return pause(ctx, d)
	}
	_, err := r.client.Complete(ctx, r.call)
	if !errors.Is(err, context.Canceled) || len(r.provider.seen()) != 1 {
		t.Fatalf("err=%v requests=%d", err, len(r.provider.seen()))
	}
}

func TestOversizedResponseIsRefusedWithoutRetry(t *testing.T) {
	r := newRig(t, "127.0.0.1", answer(200, strings.Repeat(" ", maxResponseBytes+1)))
	_, err := r.complete()
	var call *CallError
	if !errors.As(err, &call) || call.Class != ClassTooLarge || len(r.provider.seen()) != 1 {
		t.Fatalf("err=%v", err)
	}
}

func TestCertificateIsVerified(t *testing.T) {
	var handled atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { handled.Add(1) }))
	server.Config.ErrorLog = quietLog()
	server.StartTLS()
	t.Cleanup(server.Close)
	r := newRig(t, "127.0.0.1", answer(200, goodResponse))
	endpoint, err := NewEndpoint("e", server.URL)
	if err != nil {
		t.Fatal(err)
	}
	r.call.Endpoint, r.client.Dialer = endpoint, nil
	_, err = r.complete()
	var call *CallError
	if !errors.As(err, &call) || call.Class != ClassTransport || handled.Load() != 0 {
		t.Fatalf("err=%v handled=%d", err, handled.Load())
	}
}

// The environment's proxy settings are read once per process, so the test runs
// itself in a child that has them from the start.
func TestProxyFromTheEnvironmentIsIgnored(t *testing.T) {
	const child = "AGENTPLANE_MODEL_PROXY_CHILD"
	if os.Getenv(child) == "" {
		command := exec.Command(os.Args[0], "-test.run=^TestProxyFromTheEnvironmentIsIgnored$", "-test.timeout=60s")
		command.Env = append(os.Environ(), child+"=1", "HTTP_PROXY=http://user:pw@127.0.0.1:1", "NO_PROXY=")
		if out, err := command.CombinedOutput(); err != nil {
			t.Fatalf("child: %v\n%s", err, out)
		}
		return
	}
	r := newRig(t, remoteAddr, answer(200, goodResponse))
	_, err := r.complete()
	seen := r.provider.seen()
	if err != nil || len(seen) != 1 || seen[0].uri != "/v1/chat/completions" || seen[0].header.Get("Proxy-Authorization") != "" {
		t.Fatalf("err=%v requests=%+v", err, seen)
	}
}

func TestNoCompressionIsOffered(t *testing.T) {
	r := newRig(t, "127.0.0.1", answer(200, goodResponse))
	if _, err := r.complete(); err != nil {
		t.Fatal(err)
	}
	if got := r.provider.seen()[0].header.Get("Accept-Encoding"); got != "" {
		t.Fatalf("Accept-Encoding = %q", got)
	}
}
