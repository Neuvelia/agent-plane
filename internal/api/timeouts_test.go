package api

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/store"
)

// shortTimeout is the configured bound of the tests; clientPatience only stops
// a broken build from hanging.
const (
	shortTimeout   = 200 * time.Millisecond
	clientPatience = 20 * time.Second
)

func serveWithTimeouts(t *testing.T, read, idle time.Duration, start StartFunc) (string, *Server) {
	t.Helper()
	s := &Server{Token: token, Store: store.Store{Dir: t.TempDir()}, Hub: NewHub(), Start: start, readTimeout: read, idleTimeout: idle}
	l, err := Listen()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Serve(ctx, l) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return l.Addr().String(), s
}

func dialRaw(t *testing.T, addr, request string) net.Conn {
	t.Helper()
	conn, err := net.Dial("tcp4", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(clientPatience)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, request); err != nil {
		t.Fatal(err)
	}
	return conn
}

// awaitClose returns what the server sent before it closed the connection.
func awaitClose(t *testing.T, conn net.Conn) string {
	t.Helper()
	data, err := io.ReadAll(conn)
	var nerr net.Error
	if errors.As(err, &nerr) && nerr.Timeout() {
		t.Fatalf("the server kept the connection open: %q", data)
	}
	return string(data)
}

func unfinished(addr, auth string) string {
	return "POST /runs HTTP/1.1\r\nHost: " + addr + "\r\n" + auth + "Content-Length: 1000\r\n\r\n{"
}

func authorization() string { return "Authorization: Bearer " + token + "\r\n" }

// stallPast returns once the server has ended a request that never finished, so
// at least shortTimeout has passed for every request sent before it.
func stallPast(t *testing.T, addr string) {
	t.Helper()
	awaitClose(t, dialRaw(t, addr, unfinished(addr, authorization())))
}

func TestAnUnfinishedRequestEnds(t *testing.T) {
	addr, _ := serveWithTimeouts(t, shortTimeout, time.Hour, nil)
	for name, auth := range map[string]string{"authenticated": authorization(), "unauthenticated": ""} {
		t.Run(name, func(t *testing.T) { awaitClose(t, dialRaw(t, addr, unfinished(addr, auth))) })
	}
}

func TestAnIdleConnectionEnds(t *testing.T) {
	addr, _ := serveWithTimeouts(t, time.Hour, shortTimeout, nil)
	got := awaitClose(t, dialRaw(t, addr, "GET /runs HTTP/1.1\r\nHost: "+addr+"\r\n"+authorization()+"\r\n"))
	if !strings.HasPrefix(got, "HTTP/1.1 200") {
		t.Fatalf("%q", got)
	}
}

func TestAStreamAndAWaitingStartOutliveTheReadTimeout(t *testing.T) {
	proceed, finish := make(chan struct{}), make(chan struct{})
	ended := make(chan error, 1)
	addr, _ := serveWithTimeouts(t, shortTimeout, shortTimeout, func(ctx context.Context, _ StartRequest, persist func(events.Event) error, _ runtime.DecisionProvider) error {
		<-proceed
		ended <- ctx.Err()
		persist(fakeEvent(1, events.RunStarted, events.RunStartedPayload{NodeCount: 1}))
		<-finish
		return persist(fakeEvent(2, events.RunFinished, events.RunFinishedPayload{Status: "succeeded"}))
	})
	body := `{"graph_path":"/x"}`
	start := dialRaw(t, addr, "POST /runs HTTP/1.1\r\nHost: "+addr+"\r\n"+authorization()+"Content-Length: 19\r\n\r\n"+body)
	stallPast(t, addr)
	close(proceed)
	if err := <-ended; err != nil {
		t.Fatalf("the waiting start was cancelled: %v", err)
	}
	accepted, err := http.ReadResponse(bufio.NewReader(start), nil)
	if err != nil || accepted.StatusCode != http.StatusAccepted {
		t.Fatalf("waiting start: %v %v", accepted, err)
	}
	accepted.Body.Close()
	stream := dialRaw(t, addr, "GET /runs/"+runID+"/events HTTP/1.1\r\nHost: "+addr+"\r\n"+authorization()+"Connection: close\r\n\r\n")
	stallPast(t, addr)
	close(finish)
	if got := awaitClose(t, stream); !strings.Contains(got, "event: end") || !strings.Contains(got, "run_finished") {
		t.Fatalf("stream: %q", got)
	}
}

func TestARequestSentInPiecesWithinTheTimeoutIsServed(t *testing.T) {
	addr, _ := serveWithTimeouts(t, 0, 0, nil)
	conn := dialRaw(t, addr, "POST /graphs/validate HTTP/1.1\r\nHost: "+addr+"\r\n"+authorization()+"Connection: close\r\nContent-Length: 11\r\n\r\n")
	for _, piece := range []string{`{"text`, `":""}`} {
		if _, err := io.WriteString(conn, piece); err != nil {
			t.Fatal(err)
		}
	}
	if got := awaitClose(t, conn); !strings.HasPrefix(got, "HTTP/1.1 200") {
		t.Fatalf("%q", got)
	}
}
