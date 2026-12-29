package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/capability"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// bodyRoutes maps every route that takes a request body to a body it decodes.
var bodyRoutes = map[string]string{
	"POST /capabilities/check":            `{}`,
	"POST /graphs/edit":                   `{"grant":"unknown"}`,
	"POST /graphs/grants":                 `{"path":"relative.yaml","mode":"open"}`,
	"POST /graphs/open":                   `{"grant":"unknown"}`,
	"POST /graphs/permissions":            `{"grant":"unknown"}`,
	"POST /graphs/stat":                   `{"grant":"unknown"}`,
	"POST /graphs/validate":               `{"path":"graph.yaml"}`,
	"POST /repositories/grants":           `{"path":"relative"}`,
	"POST /runs":                          `{"graph_path":"graph.yaml"}`,
	"POST /runs/{id}/decisions/{nodeRun}": `{"decision":"approved"}`,
	"POST /runs/{id}/resume":              `{"retry":[]}`,
	"PUT /graphs/save":                    `{"grant":"unknown","text":""}`,
}

// trailingData is what must not follow the value. A stray closing bracket is
// what json.Decoder.More overlooks.
var trailingData = []string{`{}`, ` {"decision":"rejected"}`, "\n1", ` "text"`, `null`, `}`, `]`, `,`, `garbage`, "\x00"}

// bodyServer refuses every start and resume, and counts them.
func bodyServer(t *testing.T) (*Server, *httptest.Server, *int) {
	t.Helper()
	started := new(int)
	s, ts := newServer(t, func(context.Context, StartRequest, func(events.Event) error, runtime.DecisionProvider) error {
		*started++
		return &StartError{Status: http.StatusUnprocessableEntity, Message: "stop here"}
	})
	s.Resume = func(context.Context, ResumeRequest, *ResumedRun, runtime.DecisionProvider) error {
		*started++
		return &StartError{Status: http.StatusUnprocessableEntity, Message: "stop here"}
	}
	s.Capabilities = &capability.Service{Detect: func(context.Context) capability.Report {
		*started++
		return fixedReport(1)
	}}
	return s, ts, started
}

func isInvalidBody(status int, body string) bool {
	return status == http.StatusBadRequest && strings.Contains(body, `"bad_request"`) && strings.Contains(body, "invalid JSON body")
}

func TestBodyRoutesCoverTheInventory(t *testing.T) {
	for _, pattern := range routeInventory {
		_, listed := bodyRoutes[pattern]
		takesBody := !strings.HasPrefix(pattern, "GET ") && !strings.HasPrefix(pattern, "DELETE ") && pattern != "POST /runs/{id}/cancel"
		if listed != takesBody {
			t.Errorf("%s: listed in bodyRoutes = %v, want %v", pattern, listed, takesBody)
		}
	}
}

func TestEveryBodyRouteRefusesDataAfterTheValue(t *testing.T) {
	_, ts, started := bodyServer(t)
	for pattern, valid := range bodyRoutes {
		method, path, _ := strings.Cut(pattern, " ")
		path = pathPlaceholder.ReplaceAllString(path, runID)
		for _, trailing := range trailingData {
			resp, body := do(t, ts, method, path, valid+trailing, true)
			if !isInvalidBody(resp.StatusCode, body) {
				t.Errorf("%s with %q after the value: %d %s", pattern, trailing, resp.StatusCode, body)
			}
		}
	}
	if *started != 0 {
		t.Errorf("%d runs, resumes or detections started by refused bodies", *started)
	}
}

func TestEveryBodyRouteAcceptsWhitespaceAfterTheValue(t *testing.T) {
	_, ts, _ := bodyServer(t)
	for pattern, valid := range bodyRoutes {
		method, path, _ := strings.Cut(pattern, " ")
		path = pathPlaceholder.ReplaceAllString(path, runID)
		want, wantBody := do(t, ts, method, path, valid, true)
		if isInvalidBody(want.StatusCode, wantBody) {
			t.Fatalf("%s does not decode %s", pattern, valid)
		}
		resp, body := do(t, ts, method, path, valid+" \r\n\t\n", true)
		if resp.StatusCode != want.StatusCode || isInvalidBody(resp.StatusCode, body) {
			t.Errorf("%s with trailing whitespace: %d %s, want %d", pattern, resp.StatusCode, body, want.StatusCode)
		}
	}
}

func TestDataAfterASaveWritesNothing(t *testing.T) {
	_, ts, dir := docServer(t)
	path := writeGraph(t, dir, "graph.yaml", pairGraph)
	hash := hashOf([]byte(pairGraph))
	request, err := json.Marshal(saveBody{Grant: grantFor(t, ts, path, "open"), BaseHash: &hash, Text: "changed: true\n"})
	if err != nil {
		t.Fatal(err)
	}
	if resp, body := do(t, ts, "PUT", "/graphs/save", string(request)+"{}", true); !isInvalidBody(resp.StatusCode, body) {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != pairGraph {
		t.Fatalf("the refused save changed the file: %q (%v)", data, err)
	}
	if resp, body := do(t, ts, "PUT", "/graphs/save", string(request)+"\n", true); resp.StatusCode != http.StatusOK {
		t.Fatalf("the same save without trailing data: %d %s", resp.StatusCode, body)
	}
}

func TestDataAfterADecisionDecidesNothing(t *testing.T) {
	s, ts := newServer(t, nil)
	decided := make(chan run.Decision, 1)
	go func() {
		d, _ := s.Hub.Decide(context.Background(), run.ApprovalRequest{RunID: runID, NodeID: "ask", NodeRunID: "nr-1", Prompt: "ship?"})
		decided <- d
	}()
	waitPending(t, s.Hub, 1)
	path := "/runs/" + runID + "/decisions/nr-1"
	if resp, body := do(t, ts, "POST", path, `{"decision":"approved"}{"decision":"rejected"}`, true); !isInvalidBody(resp.StatusCode, body) {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if len(s.Hub.Pending()) != 1 {
		t.Fatal("the refused request decided the approval")
	}
	if resp, body := do(t, ts, "POST", path, `{"decision":"rejected"}`, true); resp.StatusCode != http.StatusOK {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if d := <-decided; d.Approve {
		t.Fatal("the refused approval reached the run")
	}
}

// The first problem in reading order answers: a cap crossed by whitespace is a
// size problem, garbage seen before the cap is a malformed body.
func TestBodyCapCountsWhatFollowsTheValue(t *testing.T) {
	_, ts, started := bodyServer(t)
	padded := func(value, trailing string, size int) string {
		return value + strings.Repeat(" ", size-len(value)-len(trailing)) + trailing
	}
	const smallLimit = 64 << 10
	const validate, start = `{"path":"graph.yaml"}`, `{"graph_path":"graph.yaml"}`
	for _, c := range []struct {
		name, path, body string
		status           int
		code             string
	}{
		{"document body padded to the cap", "/graphs/validate", padded(validate, "", docBodyLimit), http.StatusOK, `"valid"`},
		{"document body padded over the cap", "/graphs/validate", padded(validate, "", docBodyLimit+1), http.StatusRequestEntityTooLarge, `"too_large"`},
		{"a second value over the cap", "/graphs/validate", padded(validate, "{}", docBodyLimit+2), http.StatusRequestEntityTooLarge, `"too_large"`},
		{"garbage before the cap", "/graphs/validate", validate + strings.Repeat("x", docBodyLimit), http.StatusBadRequest, "invalid JSON body"},
		{"small body padded over the cap", "/runs", padded(start, "", smallLimit+1), http.StatusBadRequest, "invalid JSON body"},
	} {
		if resp, body := do(t, ts, "POST", c.path, c.body, true); resp.StatusCode != c.status || !strings.Contains(body, c.code) {
			t.Errorf("%s: %d %s, want %d %s", c.name, resp.StatusCode, body, c.status, c.code)
		}
	}
	if *started != 0 {
		t.Error("an oversized body started a run")
	}
	if resp, body := do(t, ts, "POST", "/runs", padded(start, "", smallLimit), true); resp.StatusCode != http.StatusUnprocessableEntity || *started != 1 {
		t.Errorf("a small body padded to the cap must reach the start: %d %s, %d starts", resp.StatusCode, body, *started)
	}
}
