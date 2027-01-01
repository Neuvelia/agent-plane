package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/capability"
)

type claimingAdapter struct {
	agent.AgentAdapter
	report agent.CapabilityReport
}

func (a claimingAdapter) Detect(context.Context) (agent.CapabilityReport, error) {
	return a.report, nil
}

// goldenAgents has one adapter per shape of an agent row: all three
// capabilities known, some unknown, not installed, and not configured.
func goldenAgents() []capability.Agent {
	yes, no, version := true, false, "1.2.3"
	installed := agent.CapabilityReport{Available: true, Version: &version}
	known, partly := installed, installed
	known.Streaming, known.StructuredOutput, known.UsageReporting = &yes, &yes, &no
	partly.UsageReporting = &no
	// A claim of an adapter whose CLI is not installed is not reported.
	absent := agent.CapabilityReport{Streaming: &yes, UsageReporting: &yes}
	return []capability.Agent{
		{ID: "a-known", Adapter: claimingAdapter{report: known}},
		{ID: "b-partly-unknown", Adapter: claimingAdapter{report: partly}},
		{ID: "c-missing", Adapter: claimingAdapter{report: absent}},
		{ID: "d-not-configured"},
	}
}

// The response of GET /capabilities, with the capabilities of ADR-0109.
// roadmap: F1.1-AC3
func TestGetCapabilitiesMatchesTheGolden(t *testing.T) {
	s, ts := newServer(t, nil)
	detector := capability.Detector{
		Agents: goldenAgents(), GOOS: "linux", GOARCH: "amd64",
		Now:      func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) },
		LookPath: func(string) (string, error) { return "", os.ErrNotExist },
	}
	s.Capabilities = &capability.Service{Detect: func(ctx context.Context) capability.Report {
		report := detector.Detect(ctx)
		// Only the agent adapter rows depend on this test's input.
		rows := report.Tools[:0]
		for _, tool := range report.Tools {
			if tool.Kind == "agent_adapter" {
				rows = append(rows, tool)
			}
		}
		report.Tools, report.Engine.Version = rows, "test"
		return report
	}}
	response, body := do(t, ts, http.MethodGet, "/capabilities", "", true)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status %d: %s", response.StatusCode, body)
	}
	var got bytes.Buffer
	if err := json.Indent(&got, []byte(body), "", "  "); err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("testdata/capabilities.golden.json")
	if err != nil {
		t.Fatal(err)
	}
	if got.String() != string(want) {
		t.Fatalf("GET /capabilities:\n%s\nwant:\n%s", got.String(), want)
	}
}
