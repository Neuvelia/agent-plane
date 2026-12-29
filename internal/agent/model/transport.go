package model

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// Bounds on one exchange.
const (
	// maxResponseBytes leaves room for a reply of MaxReplyBytes with JSON
	// escapes.
	maxResponseBytes  = 8 << 20
	maxResponseHeader = 64 << 10
	dialTimeout       = 30 * time.Second
	defaultRetryPause = time.Second
	maxRetryPause     = 5 * time.Second
)

// CallClass is the fixed vocabulary of failures of a call.
type CallClass string

// Call failure classes.
const (
	ClassConfig       CallClass = "invalid_config"
	ClassCleartextKey CallClass = "cleartext_key_refused"
	ClassResolve      CallClass = "resolve"
	ClassTransport    CallClass = "transport"
	ClassTimeout      CallClass = "timeout"
	ClassStatus       CallClass = "http_status"
	ClassTooLarge     CallClass = "response_too_large"
	ClassCanceled     CallClass = "canceled"
)

// CallError is a failed call: a class and, for ClassStatus, the status code. It
// never holds provider text, the URL or the key; only a cancellation cause is
// wrapped.
type CallError struct {
	Class  CallClass
	Status int
	causes []error
}

// Error renders the class and status.
func (e *CallError) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("model call: %s %d", e.Class, e.Status)
	}
	return "model call: " + string(e.Class)
}

// Unwrap returns the cancellation errors of the caller's context.
func (e *CallError) Unwrap() []error { return e.causes }

// callError reports class, unless the caller's context ended.
func callError(ctx context.Context, class CallClass) *CallError {
	if ctx.Err() != nil {
		return &CallError{Class: ClassCanceled, causes: []error{ctx.Err(), context.Cause(ctx)}}
	}
	return &CallError{Class: class}
}

func (e *CallError) retryable() bool {
	switch e.Class {
	case ClassTransport, ClassTimeout:
		return true
	case ClassStatus:
		return e.Status == http.StatusTooManyRequests || e.Status >= 500 && e.Status <= 599
	}
	return false
}

// request is the one POST of a call.
type request struct {
	url  string
	key  secrets.Value
	body []byte
}

// attempt is the outcome of one POST: a body, or a failure with the pause the
// server asked for.
type attempt struct {
	body    []byte
	failure *CallError
	pause   time.Duration
}

// send posts r at most twice (ADR-0066 decision 6).
func (c Client) send(ctx context.Context, to target, r request) ([]byte, error) {
	transport := c.transport(to)
	defer transport.CloseIdleConnections()
	result := c.post(ctx, transport, r)
	if result.failure != nil && result.failure.retryable() {
		err := c.Pause(ctx, result.pause)
		switch {
		case ctx.Err() != nil:
			return nil, callError(ctx, ClassCanceled)
		case err != nil:
			return nil, result.failure
		}
		result = c.post(ctx, transport, r)
	}
	if result.failure != nil {
		return nil, result.failure
	}
	return result.body, nil
}

// transport uses no proxy and no compression and connects only to the
// classified addresses. TLS verification stays on.
func (c Client) transport(to target) *http.Transport {
	return &http.Transport{
		Proxy: nil,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			bounded, cancel := context.WithTimeout(ctx, min(c.Timeout, dialTimeout))
			defer cancel()
			return to.dial(bounded, c.Dialer)
		},
		DisableKeepAlives:      true,
		DisableCompression:     true,
		MaxResponseHeaderBytes: maxResponseHeader,
		TLSHandshakeTimeout:    dialTimeout,
	}
}

// post makes one exchange, bounded by the client's timeout. It calls the
// transport itself: no redirect is followed or even parsed, and no cookie
// exists.
func (c Client) post(ctx context.Context, transport http.RoundTripper, r request) attempt {
	if ctx.Err() != nil {
		return attempt{failure: callError(ctx, ClassCanceled)}
	}
	bounded, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(bounded, http.MethodPost, r.url, bytes.NewReader(r.body))
	if err != nil {
		return attempt{failure: &CallError{Class: ClassConfig}}
	}
	req.Header.Set("Content-Type", "application/json")
	if key := r.key.Reveal(); key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	response, err := transport.RoundTrip(req)
	if err != nil {
		return attempt{failure: transportError(ctx, err), pause: defaultRetryPause}
	}
	defer func() { _ = response.Body.Close() }() // the body was read or is not wanted
	if response.StatusCode != http.StatusOK {
		failure := callError(ctx, ClassStatus)
		if failure.Class == ClassStatus {
			failure.Status = response.StatusCode
		}
		return attempt{failure: failure, pause: retryPause(response.Header.Get("Retry-After"))}
	}
	return readBody(ctx, response.Body)
}

func readBody(ctx context.Context, body io.Reader) attempt {
	data, err := io.ReadAll(io.LimitReader(body, maxResponseBytes+1))
	switch {
	case err != nil:
		return attempt{failure: transportError(ctx, err), pause: defaultRetryPause}
	case len(data) > maxResponseBytes:
		return attempt{failure: callError(ctx, ClassTooLarge)}
	}
	return attempt{body: data}
}

// transportError drops err, whose text holds the URL.
func transportError(ctx context.Context, err error) *CallError {
	var timeout net.Error
	if errors.As(err, &timeout) && timeout.Timeout() {
		return callError(ctx, ClassTimeout)
	}
	return callError(ctx, ClassTransport)
}

// retryPause obeys a Retry-After in seconds up to maxRetryPause; a date or
// anything else gets the default.
func retryPause(header string) time.Duration {
	seconds, err := strconv.ParseUint(header, 10, 32)
	if err != nil {
		return defaultRetryPause
	}
	return time.Duration(min(seconds, uint64(maxRetryPause/time.Second))) * time.Second
}

func pause(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
