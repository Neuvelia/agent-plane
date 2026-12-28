package main

import (
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/testenv"
)

// stopServe closes the served API's stdin and waits for serve to exit, so
// every event of its runs is in the store before another serve reads it.
func stopServe(t *testing.T, s *servedAPI) {
	t.Helper()
	s.closeStdin()
	select {
	case code := <-s.exit:
		if code != 0 {
			t.Fatalf("serve exit %d", code)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("serve did not exit after its stdin closed")
	}
}

// roadmap: F2.14-AC6
// The durability half of AC6 (requirement 15): a served Agent run, read back
// from the store by a new serve (the desktop's sidecar after an app restart),
// answers the run list, the run and its event stream exactly as the live serve
// did, node_evidence included.
func TestServedAgentRunReadsTheSameFromTheStoreAfterARestart(t *testing.T) {
	graphPath, binary := claudeFixture(t)
	live := startServe(t, "--claude-bin", binary)
	live.register(t, claudeWorkspace(t, graphPath))
	runID, liveBodies := startSecretRun(t, live, graphPath)
	stream := liveBodies[1]
	if !strings.Contains(stream, `"type":"node_evidence"`) || !strings.Contains(stream, `"adapter_id":"claude"`) || !strings.Contains(stream, `"path":"actual.txt"`) || !strings.Contains(stream, `"type":"run_finished"`) {
		t.Fatalf("the live run has no Agent evidence or did not finish: %s", stream)
	}
	stopServe(t, live)

	// A new serve on the same store, without any adapter: reading needs none.
	restarted := startServe(t, "--store-dir", live.dir)
	routes := []string{"/runs/" + runID + "/events", "/runs/" + runID, "/runs"}
	for i, route := range routes {
		code, body := restarted.call(t, "GET", route, "")
		if code != 200 {
			t.Fatalf("GET %s after the restart: %d %s", route, code, body)
		}
		if want := liveBodies[i+1]; body != want {
			t.Errorf("GET %s after the restart differs from the live answer:\nlive:     %s\nrestarted: %s", route, want, body)
		}
	}
}

// roadmap: F2.14-AC4
// The part of AC4's marker scan the desktop e2e cannot reach: Electron main
// never forwards the sidecar's output, so serve's standard error (its log;
// standard output carries only the announce line) is scanned here, with the
// API answers and every stored file, for a key an Agent node names in
// environment_refs and serve redacts.
func TestServedAgentRunKeepsItsKeyOutOfServeOutputAnswersAndStore(t *testing.T) {
	const marker = "ap-serve-agent-marker-5150"
	t.Setenv("AP_SERVE_AGENT_KEY", marker)
	graphPath, binary := claudeFixture(t)
	workspace := claudeWorkspace(t, graphPath)
	refs := claudeGraphFor(t, workspace, "      environment_refs: [AP_SERVE_AGENT_KEY]\n")
	s := startServe(t, "--claude-bin", binary, "--redact-env", "AP_SERVE_AGENT_KEY")
	s.register(t, workspace)
	_, bodies := startSecretRun(t, s, refs)
	if !strings.Contains(bodies[1], `"type":"node_evidence"`) || !strings.Contains(bodies[1], `"status":"succeeded"`) {
		t.Fatalf("the Agent run did not succeed: %s", bodies[1])
	}
	for _, body := range bodies {
		testenv.AssertNoSecretText(t, "API response", body, marker)
	}
	stopServe(t, s)
	testenv.AssertNoSecretText(t, "serve standard error", s.stderr.String(), marker)
	testenv.AssertNoSecretBytes(t, s.dir, marker)
}
