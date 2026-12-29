package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/api"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// claudeWorkspace is the workspace of the Agent node of a claudeFixture graph.
func claudeWorkspace(t *testing.T, graphPath string) string {
	t.Helper()
	def, err := readDefinition(graphPath)
	if err != nil {
		t.Fatal(err)
	}
	workspace, _ := def.Nodes["agent"].Config["workspace"].(string)
	resolved, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		t.Fatal(err)
	}
	return resolved
}

// claudeGraphFor writes a one-node Claude graph in workspace with extra
// (already indented) config lines.
func claudeGraphFor(t *testing.T, workspace, extra string) string {
	t.Helper()
	text := "schema_version: 0\nid: serve-claude\ninputs: {}\nnodes:\n  work:\n    type: agent\n    config:\n      adapter: claude\n      workspace: " + quote(workspace) + "\n      task: edit\n" + extra + "    outputs:\n      summary: {type: string}\nedges: []\noutputs: {}\n"
	path := filepath.Join(t.TempDir(), "graph.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// streamEvents starts the graph and reads the finished run's event stream as
// generic objects.
func streamEvents(t *testing.T, s *servedAPI, graphPath string) []map[string]any {
	t.Helper()
	_, bodies := startSecretRun(t, s, graphPath)
	var out []map[string]any
	for _, line := range strings.Split(bodies[1], "\n") {
		if !strings.HasPrefix(line, `data: {"`) {
			continue
		}
		var event map[string]any
		if err := json.Unmarshal([]byte(line[6:]), &event); err != nil {
			t.Fatal(err)
		}
		out = append(out, event)
	}
	return out
}

func eventTypes(list []map[string]any) []string {
	types := make([]string, len(list))
	for i, event := range list {
		types[i], _ = event["type"].(string)
	}
	sort.Strings(types)
	return types
}

func evidenceOf(t *testing.T, list []map[string]any) map[string]any {
	t.Helper()
	for _, event := range list {
		if event["type"] == "node_evidence" {
			payload, _ := event["payload"].(map[string]any)
			return payload
		}
	}
	t.Fatal("no node_evidence event")
	return nil
}

// roadmap: F2.14-AC2
func TestServeRunsAnAgentGraphLikeRun(t *testing.T) {
	runGraph, binary := claudeFixture(t)
	var stdout, stderr strings.Builder
	var runDoc struct {
		Events []map[string]any `json:"events"`
	}
	code := runCommand(context.Background(), []string{"run", runGraph, "--adapter", "claude", "--claude-bin", binary, "--json"}, &stdout, &stderr)
	if err := json.Unmarshal([]byte(stdout.String()), &runDoc); code != 0 || err != nil {
		t.Fatalf("run: code=%d err=%v %s %s", code, err, &stdout, &stderr)
	}
	serveGraph, serveBinary := claudeFixture(t)
	s := startServe(t, "--claude-bin", serveBinary)
	s.register(t, claudeWorkspace(t, serveGraph))
	served := streamEvents(t, s, serveGraph)
	if got, want := strings.Join(eventTypes(served), ","), strings.Join(eventTypes(runDoc.Events), ","); got != want {
		t.Fatalf("serve events %s, run events %s", got, want)
	}
	got, want := evidenceOf(t, served), evidenceOf(t, runDoc.Events)
	for _, key := range []string{"adapter_id", "adapter_version", "changed_files"} {
		a, _ := json.Marshal(got[key])
		b, _ := json.Marshal(want[key])
		if string(a) != string(b) || string(a) == "null" {
			t.Errorf("node_evidence %s: serve %s, run %s", key, a, b)
		}
	}
}

func TestServeRejectsMalformedAdapterFlagsBeforeAnnouncing(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "opencode")
	for _, args := range [][]string{
		{"--claude-bin", "claude"},
		{"--opencode-bin", abs, "--opencode-model", "nomodel"},
		{"--opencode-bin", abs, "--opencode-model", ""},
		{"--opencode-model", "anthropic/model"},
	} {
		var out, errOut strings.Builder
		code := runCommand(context.Background(), append([]string{"serve", "--store-dir", t.TempDir()}, args...), &out, &errOut)
		if code != exitUsage || out.Len() != 0 || errOut.Len() == 0 {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, &out, &errOut)
		}
	}
}

func TestServeRegistersAnOpenCodeRowOnlyWithItsModel(t *testing.T) {
	abs := filepath.Join(t.TempDir(), "opencode")
	for _, tc := range []struct {
		args       []string
		registered bool
		remedy     string
	}{
		{[]string{"--opencode-bin", abs, "--opencode-model", "anthropic/model"}, true, "named by --opencode-bin is installed and runs"},
		{[]string{"--opencode-bin", abs}, false, "started without --opencode-model PROVIDER/MODEL; in the desktop, set the OpenCode model in Settings, Agents"},
		{nil, false, "started without --opencode-bin; in the desktop, choose the OpenCode CLI in Settings, Agents"},
	} {
		fs := flag.NewFlagSet("serve", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		agents := registerServeAdapterFlags(fs, installedAdapters())
		if err := fs.Parse(tc.args); err != nil {
			t.Fatal(err)
		}
		if err := agents.validate(); err != nil {
			t.Fatal(err)
		}
		agents.build()
		if _, ok := agents.built[opencodeAdapterID]; ok != tc.registered {
			t.Errorf("%v: registered = %v", tc.args, ok)
		}
		if got := agents.remedy(opencodeAdapterID); !strings.Contains(got, tc.remedy) || strings.Contains(got, abs) {
			t.Errorf("%v: remedy %q", tc.args, got)
		}
	}
}

// refusedStart posts the graph and returns the parsed refusal and raw body.
func refusedStart(t *testing.T, s *servedAPI, graphPath string, code int) (refusal, string) {
	t.Helper()
	status, r, body := s.start(t, graphPath)
	if status != code {
		t.Fatalf("status %d body %s, want %d", status, body, code)
	}
	return r, body
}

// roadmap: F2.14-AC3
func TestServeRefusesAnAdapterItWasStartedWithout(t *testing.T) {
	graphPath, _ := claudeFixture(t)
	s := startServe(t)
	s.register(t, claudeWorkspace(t, graphPath))
	r, body := refusedStart(t, s, graphPath, http.StatusUnprocessableEntity)
	want := "the engine was started without --claude-bin; in the desktop, choose the Claude Code CLI in Settings, Agents"
	if r.Error.Code != adapterNotRegisteredCode || !strings.Contains(r.Error.Message, want) || strings.Join(r.Nodes, ",") != "agent" {
		t.Fatalf("refusal %s", body)
	}
	requireNoRun(t, s)
}

// roadmap: F2.14-AC3
func TestServeRefusesAnAdapterWhoseDetectIsNotAvailable(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the Claude Code adapter")
	graphPath, _ := claudeFixture(t)
	failing := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(failing, []byte("#!/bin/sh\nexit 1\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, binary := range map[string]string{"failing": failing, "missing": filepath.Join(t.TempDir(), "claude-missing")} {
		s := startServe(t, "--claude-bin", binary)
		s.register(t, claudeWorkspace(t, graphPath))
		r, body := refusedStart(t, s, graphPath, http.StatusUnprocessableEntity)
		if r.Error.Code != adapterUnavailableCode || !strings.Contains(r.Error.Message, "Claude Code is not available (") || !strings.Contains(r.Error.Message, "--claude-bin is installed and runs") || strings.Join(r.Nodes, ",") != "agent" {
			t.Fatalf("%s: refusal %s", name, body)
		}
		if strings.Contains(body, binary) || strings.Contains(body, filepath.Dir(binary)) {
			t.Fatalf("%s: refusal names the binary path: %s", name, body)
		}
		requireNoRun(t, s)
	}
}

// roadmap: F2.14-AC4
func TestServeRefusesASetButUnredactedEnvironmentRef(t *testing.T) {
	const secret = "tok-1234-do-not-leak"
	t.Setenv("AP_TEST_ZED_KEY", secret)
	t.Setenv("AP_TEST_ALPHA_KEY", secret)
	t.Setenv("AP_TEST_UNSET_KEY", "")
	if err := os.Unsetenv("AP_TEST_UNSET_KEY"); err != nil {
		t.Fatal(err)
	}
	graphPath, binary := claudeFixture(t)
	workspace := claudeWorkspace(t, graphPath)
	refs := claudeGraphFor(t, workspace, "      environment_refs: [AP_TEST_ZED_KEY, AP_TEST_ALPHA_KEY, AP_TEST_UNSET_KEY]\n")
	s := startServe(t, "--claude-bin", binary, "--redact-env", "AP_TEST_ALPHA_KEY")
	s.register(t, workspace)
	r, body := refusedStart(t, s, refs, http.StatusUnprocessableEntity)
	if r.Error.Code != agentEnvironmentNotRedactedCode || !strings.Contains(r.Error.Message, "deliver AP_TEST_ZED_KEY without redaction") || strings.Contains(r.Error.Message, "AP_TEST_ALPHA_KEY") || strings.Contains(body, secret) || strings.Contains(body, "AP_TEST_UNSET_KEY") {
		t.Fatalf("refusal %s", body)
	}
	requireNoRun(t, s)
	// Redacting every set name, or naming only an unset one, passes.
	redacted := startServe(t, "--claude-bin", binary, "--redact-env", "AP_TEST_ALPHA_KEY", "--redact-env", "AP_TEST_ZED_KEY")
	redacted.register(t, workspace)
	if code, _, body := redacted.start(t, refs); code != http.StatusAccepted {
		t.Fatalf("redacted names: %d %s", code, body)
	}
	unsetOnly := startServe(t, "--claude-bin", binary)
	unsetOnly.register(t, workspace)
	if code, _, body := unsetOnly.start(t, claudeGraphFor(t, workspace, "      environment_refs: [AP_TEST_UNSET_KEY]\n")); code != http.StatusAccepted {
		t.Fatalf("unset name: %d %s", code, body)
	}
}

// roadmap: F2.14-AC4
func TestServeReportsTheEarliestFailingAgentCheck(t *testing.T) {
	t.Setenv("AP_TEST_ORDER_KEY", "v")
	graphPath, _ := claudeFixture(t)
	workspace := claudeWorkspace(t, graphPath)
	unredacted := claudeGraphFor(t, workspace, "      environment_refs: [AP_TEST_ORDER_KEY]\n")
	// 4.1 before 4.3: unredacted name and unregistered adapter.
	s := startServe(t)
	s.register(t, workspace)
	r, body := refusedStart(t, s, unredacted, http.StatusUnprocessableEntity)
	if r.Error.Code != agentEnvironmentNotRedactedCode {
		t.Fatalf("want 4.1 first: %s", body)
	}
	// 4.1 before 4.2: unredacted name and unregistered workspace.
	r, body = refusedStart(t, startServe(t), unredacted, http.StatusUnprocessableEntity)
	if r.Error.Code != agentEnvironmentNotRedactedCode {
		t.Fatalf("want 4.1 before 4.2: %s", body)
	}
	// 4.2 before 4.3: unregistered workspace and unregistered adapter.
	r, body = refusedStart(t, startServe(t), graphPath, http.StatusUnprocessableEntity)
	if r.Error.Code != workspaceNotRegisteredCode {
		t.Fatalf("want 4.2 first: %s", body)
	}
}

// probeAdapter is an Agent adapter whose Detect is scripted.
type probeAdapter struct {
	id     agent.AdapterID
	detect func(context.Context) (agent.CapabilityReport, error)
}

func (p probeAdapter) ID() agent.AdapterID { return p.id }
func (p probeAdapter) Detect(ctx context.Context) (agent.CapabilityReport, error) {
	return p.detect(ctx)
}
func (probeAdapter) Execute(context.Context, agent.AgentExecutionInput) (agent.AgentExecutionOutput, error) {
	return agent.AgentExecutionOutput{}, errors.New("not executed in this test")
}

func availableReport() agent.CapabilityReport {
	version := "1.0.0"
	return agent.CapabilityReport{Available: true, Version: &version}
}

func twoAdapterGraph() *graph.Definition {
	node := func(adapter string) graph.NodeDefinition {
		return graph.NodeDefinition{Type: "agent", Config: map[string]any{"adapter": adapter}}
	}
	return &graph.Definition{Nodes: map[string]graph.NodeDefinition{"a": node("probe-a"), "b": node("probe-b"), "c": node("probe-a")}}
}

// roadmap: F2.14-AC3
func TestDetectProbesRunConcurrentlyAndAreNotCached(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "adapter detection")
	var mu sync.Mutex
	calls := 0
	var arrived sync.WaitGroup
	barrier := func() chan struct{} {
		arrived.Add(2)
		release := make(chan struct{})
		go func() { arrived.Wait(); close(release) }()
		return release
	}
	release := barrier()
	probe := func(id agent.AdapterID) probeAdapter {
		return probeAdapter{id: id, detect: func(ctx context.Context) (agent.CapabilityReport, error) {
			mu.Lock()
			calls++
			current := release
			mu.Unlock()
			arrived.Done()
			select {
			case <-current: // both probes are in flight at once
				return availableReport(), nil
			case <-ctx.Done():
				return agent.CapabilityReport{}, ctx.Err()
			}
		}}
	}
	agents := serveAdapters{built: map[agent.AdapterID]agent.AgentAdapter{"probe-a": probe("probe-a"), "probe-b": probe("probe-b")}}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for request := 1; request <= 2; request++ {
		if err := refuseUnavailableAdapters(ctx, twoAdapterGraph(), agents); err != nil {
			t.Fatalf("request %d: %v", request, err)
		}
		mu.Lock()
		if calls != 2*request {
			t.Fatalf("after request %d Detect ran %d times, want one probe per distinct adapter and none cached", request, calls)
		}
		release = barrier()
		mu.Unlock()
	}
}

func TestDetectRefusalNamesEveryUnavailableAdapterAndItsNodes(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "adapter detection")
	agents := serveAdapters{built: map[agent.AdapterID]agent.AgentAdapter{
		"probe-a": probeAdapter{id: "probe-a", detect: func(context.Context) (agent.CapabilityReport, error) { return agent.CapabilityReport{}, nil }},
		"probe-b": probeAdapter{id: "probe-b", detect: func(context.Context) (agent.CapabilityReport, error) { return availableReport(), nil }},
	}}
	err := refuseUnavailableAdapters(context.Background(), twoAdapterGraph(), agents)
	var refusal *api.StartError
	if !errors.As(err, &refusal) || refusal.Status != http.StatusUnprocessableEntity || refusal.Code != adapterUnavailableCode || strings.Join(refusal.Nodes, ",") != "a,c" || !strings.Contains(refusal.Message, "probe-a is not available (missing)") {
		t.Fatalf("error %#v", err)
	}
}

// On a platform without adapters the probe is refused without running it.
func TestDetectRefusesOnWindowsWithoutProbing(t *testing.T) {
	if goruntime.GOOS != "windows" {
		t.Skip("Windows only")
	}
	probe := probeAdapter{id: "probe-a", detect: func(context.Context) (agent.CapabilityReport, error) {
		t.Error("Detect ran on Windows")
		return availableReport(), nil
	}}
	agents := serveAdapters{built: map[agent.AdapterID]agent.AgentAdapter{"probe-a": probe, "probe-b": probe}}
	err := refuseUnavailableAdapters(context.Background(), twoAdapterGraph(), agents)
	var refusal *api.StartError
	if !errors.As(err, &refusal) || !strings.Contains(refusal.Message, "unsupported_platform") {
		t.Fatalf("error %#v", err)
	}
}

// roadmap: F2.14-AC3
func TestStarterCreatesNoRunWhenTheRequestIsCancelledDuringDetect(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "adapter detection")
	repo := wsRepo(t, "repo")
	dir := t.TempDir()
	started := make(chan struct{})
	blocked := probeAdapter{id: claudeAdapterID, detect: func(ctx context.Context) (agent.CapabilityReport, error) {
		close(started)
		<-ctx.Done()
		return agent.CapabilityReport{}, ctx.Err()
	}}
	config := serveRunOptions{concurrency: 1, registered: func() map[string]struct{} { return map[string]struct{}{repo: {}} }, agents: serveAdapters{built: map[agent.AdapterID]agent.AgentAdapter{claudeAdapterID: blocked}}}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-started; cancel() }()
	err := starter(store.Store{Dir: dir}, config)(ctx, api.StartRequest{GraphPath: claudeGraphFor(t, repo, "")}, func(events.Event) error { return nil }, nil)
	var refusal *api.StartError
	if !errors.Is(err, context.Canceled) || errors.As(err, &refusal) {
		t.Fatalf("error %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("store holds %v", entries)
	}
}
