package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/api"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/resume"
	"github.com/Neuvelia/tarmind/internal/store"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// F3.3 T9: the limits of `serve` are ceilings the launch manifest cannot widen.

// settled are the launch settings of a run as `serve` executes them.
func TestServedResumeSettlesOnTheLimitsOfServe(t *testing.T) {
	served := termination{grace: time.Second, escalate: make(chan struct{})}
	host := &serveHost{config: serveRunOptions{term: served, policyMode: graph.PolicyModeAudit, redactions: []string{"served"}, redactEnv: inputFlags{"SERVED"}}}
	launch := restoredLaunch{
		manifest:   store.Manifest{GraphPath: "graph.yaml", WorkspacePath: t.TempDir(), RunTimeout: time.Hour},
		term:       termination{grace: time.Minute, runTimeout: time.Hour},
		policyMode: graph.PolicyModeEnforce, redactions: []string{"recorded"}, redactNames: inputFlags{"RECORDED"},
	}
	host.settle(&launch, nil)
	if launch.term.grace != time.Second || launch.term.escalate != served.escalate || launch.term.runTimeout != time.Hour {
		t.Fatalf("termination %+v", launch.term)
	}
	if launch.policyMode != graph.PolicyModeEnforce || !slices.Equal(launch.redactions, []string{"recorded", "served"}) ||
		!slices.Equal(launch.redactNames, inputFlags{"RECORDED", "SERVED"}) {
		t.Fatalf("%q %v %v", launch.policyMode, launch.redactions, launch.redactNames)
	}
	if launch.manifest.GraphPath != filepath.Join(launch.manifest.WorkspacePath, "graph.yaml") {
		t.Fatalf("graph path %q", launch.manifest.GraphPath)
	}
	enforced := []events.Event{{Payload: events.PolicyEvaluatedPayload{Mode: events.PolicyModeEnforce}}}
	for _, c := range []struct {
		log           []events.Event
		recorded, own graph.PolicyMode
		want          graph.PolicyMode
	}{
		{nil, graph.PolicyModeAudit, graph.PolicyModeAudit, graph.PolicyModeAudit},
		{nil, graph.PolicyModeAudit, graph.PolicyModeEnforce, graph.PolicyModeEnforce},
		{enforced, graph.PolicyModeAudit, graph.PolicyModeAudit, graph.PolicyModeEnforce},
	} {
		if got := strictestMode(c.log, c.recorded, c.own); got != c.want {
			t.Errorf("strictestMode(%q, %q) = %q, want %q", c.recorded, c.own, got, c.want)
		}
	}
}

const printingDoc = `schema_version: 0
id: resumed-printing
inputs: {}
nodes:
  w:
    type: shell
    config: {command: /bin/sh, args: [-c, "printf w"]}
    outputs: {stdout: {type: string}}
  v:
    type: shell
    inputs: {in: {type: string, required: true}}
    config: {command: /bin/sh, args: [-c, "echo $AP_RECORDED $AP_SERVED"], input_env: {in: IN}, env_allowlist: [AP_RECORDED, AP_SERVED]}
edges: [{from: w.outputs.stdout, to: v.inputs.in}]
outputs: {}
`

// The values redacted by the run and those redacted by `serve` are both kept
// out of what the resumed nodes log, and out of every answer.
func TestResumeAPIRedactsForTheRunAndForServe(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	const recorded, served = "recorded-value-71ad", "served-value-09ce"
	t.Setenv("AP_RECORDED", recorded)
	t.Setenv("AP_SERVED", served)
	dir := t.TempDir()
	if code, _, errout := cli(t, "run", graphFile(t, printingDoc), "--store-dir", dir, "--resumable", "--redact-env", "AP_RECORDED"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	s := store.Store{Dir: dir}
	id, _ := onlyRun(t, dir)
	cutLog(t, s, id, events.NodeStarted, "v")
	cut := len(logBytes(t, s, id))
	server := serveStore(t, s, "--redact-env", "AP_SERVED")
	answer := postResume(t, server, id, `{"retry":["v"]}`)
	if answer.status != http.StatusAccepted || !hasWarning(answer.Warnings, resume.WarnSecretsNotCompared) {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	requireStream(t, server, s, id)
	var printed strings.Builder
	for _, e := range recordedOf(t, s, id, events.LogChunk) {
		if e.NodeID == "v" {
			printed.Write(e.Payload.(events.LogChunkPayload).Data)
		}
	}
	if printed.String() != "*** ***\n" {
		t.Fatalf("output %q", printed.String())
	}
	appended := logBytes(t, s, id)[cut:]
	for _, value := range []string{recorded, served} {
		if strings.Contains(appended+answer.body, value) {
			t.Fatalf("%q shows a redacted value", appended+answer.body)
		}
	}
}

const enforcedDoc = `schema_version: 0
id: enforced
inputs: {}
nodes:
  w:
    type: shell
    config: {command: /bin/sh, args: [-c, "printf w"], policy: {network: on}}
    outputs: {stdout: {type: string}}
  v:
    type: shell
    inputs: {in: {type: string, required: true}}
    config: {command: /bin/sh, args: [-c, "true"], input_env: {in: IN}}
edges: [{from: w.outputs.stdout, to: v.inputs.in}]
outputs: {}
`

// The one refusal of the command that the route does not have: a manifest
// weakened after an enforced run is resumed under the mode the log records.
func TestResumeAPIKeepsTheEnforceModeOfTheLog(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	dir := t.TempDir()
	if code, _, errout := cli(t, "run", graphFile(t, enforcedDoc), "--store-dir", dir, "--resumable", "--policy-mode", "enforce"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	s := store.Store{Dir: dir}
	id, _ := onlyRun(t, dir)
	cutLog(t, s, id, events.NodeStarted, "v")
	editManifest(t, s, id, func(m map[string]any) { m["policy_mode"] = "audit" })
	before := len(recordedOf(t, s, id, events.PolicyEvaluated))
	server := serveStore(t, s)
	answer := postResume(t, server, id, `{"retry":["v"]}`)
	if answer.status != http.StatusAccepted || !hasWarning(answer.Warnings, policyModeWeakerWarning) ||
		!strings.Contains(answer.body, "records enforce mode, its launch manifest a weaker one") {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	awaitServedEnd(t, server, id)
	evaluated := recordedOf(t, s, id, events.PolicyEvaluated)[before:]
	for _, e := range evaluated {
		if mode := e.Payload.(events.PolicyEvaluatedPayload).Mode; mode != events.PolicyModeEnforce {
			t.Fatalf("evaluated in %q mode", mode)
		}
	}
	if len(evaluated) == 0 {
		t.Fatal("no policy was evaluated")
	}
}

// servedAgentRun is a resumable run of one Codex node cut while it ran.
func servedAgentRun(t *testing.T) (s store.Store, id, workspace, binary string) {
	t.Helper()
	testenv.RequireDarwinOrLinux(t, "the Codex adapter")
	workspace, dir := t.TempDir(), t.TempDir()
	isolationGit(t, workspace, "init", "-q")
	isolationGit(t, workspace, "commit", "--allow-empty", "-qm", "base")
	binary = filepath.Join(t.TempDir(), "codex")
	writeExecutable(t, binary, fakeCodex)
	path := graphFile(t, "schema_version: 0\nid: resumed-agent\ninputs: {}\nnodes:\n  agent:\n    type: agent\n    config: {adapter: codex, workspace: "+quote(workspace)+", task: edit}\n    outputs: {summary: {type: string, required: true}}\nedges: []\noutputs: {}\n")
	if code, _, errout := cli(t, "run", path, "--store-dir", dir, "--resumable", "--adapter", "codex", "--codex-bin", binary); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	s = store.Store{Dir: dir}
	id, _ = onlyRun(t, dir)
	cutLog(t, s, id, events.NodeStarted, "agent")
	return s, id, workspace, binary
}

func writeExecutable(t *testing.T, path, script string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
}

// A resumed Agent node runs the adapter `serve` was started with, under the
// start checks of POST /runs. The binary the manifest names is never executed.
func TestResumeAPIHoldsAgentNodesToTheLimitsOfServe(t *testing.T) {
	s, id, workspace, binary := servedAgentRun(t)
	marker := filepath.Join(t.TempDir(), "executed")
	other := filepath.Join(t.TempDir(), "codex")
	writeExecutable(t, other, fakeCodex)
	refuse := func(server *servedAPI, code string) {
		t.Helper()
		before := logBytes(t, s, id)
		answer := postResume(t, server, id, `{"retry":["agent"]}`)
		if answer.status != http.StatusUnprocessableEntity || answer.Error.Code != code || !slices.Equal(answer.Nodes, []string{"agent"}) {
			t.Fatalf("%d %s, want %s", answer.status, answer.body, code)
		}
		if strings.Contains(answer.body, binary) || strings.Contains(answer.body, workspace) || logBytes(t, s, id) != before {
			t.Fatalf("the refusal shows a path or changed the log: %s", answer.body)
		}
	}
	t.Run("not registered", func(t *testing.T) { refuse(serveStore(t, s), workspaceNotRegisteredCode) })
	t.Run("no adapter", func(t *testing.T) {
		server := serveStore(t, s)
		server.register(t, workspace)
		refuse(server, adapterNotRegisteredCode)
	})
	t.Run("another binary", func(t *testing.T) {
		writeExecutable(t, binary, "#!/bin/sh\n: >"+marker+"\n")
		server := serveStore(t, s, "--codex-bin", other)
		server.register(t, workspace)
		refuse(server, adapterMismatchCode)
		if _, err := os.Stat(marker); !os.IsNotExist(err) {
			t.Fatalf("the binary of the manifest was executed: %v", err)
		}
	})
	t.Run("unavailable", func(t *testing.T) {
		server := serveStore(t, s, "--codex-bin", binary) // the script above reports no version
		server.register(t, workspace)
		refuse(server, adapterUnavailableCode)
	})
	t.Run("accepted", func(t *testing.T) {
		writeExecutable(t, binary, fakeCodex)
		server := serveStore(t, s, "--codex-bin", binary)
		server.register(t, workspace)
		if answer := postResume(t, server, id, `{"retry":["agent"]}`); answer.status != http.StatusAccepted {
			t.Fatalf("%d %s", answer.status, answer.body)
		}
		awaitServedEnd(t, server, id)
		if record, err := s.Read(id); err != nil || record.Summary.Status != "succeeded" {
			t.Fatalf("%+v %v", record.Summary, err)
		}
	})
}

// A request that is gone before the resume began appends nothing and releases
// the run.
func TestServedResumeOfAnAbandonedRequestAppendsNothing(t *testing.T) {
	s, _, id := cutRun(t)
	before := logBytes(t, s, id)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := resumer(s, serveRunOptions{concurrency: 2})(ctx, api.ResumeRequest{RunID: id, Retry: []string{"b"}}, &api.ResumedRun{}, nil)
	var refusal *api.StartError
	if !errors.As(err, &refusal) || refusal.Status != http.StatusServiceUnavailable || logBytes(t, s, id) != before {
		t.Fatalf("%v", err)
	}
	held, err := s.Reopen(id)
	if err != nil {
		t.Fatalf("the run stayed locked: %v", err)
	}
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
}

// The route is not offered where the command is not.
func TestServedResumeIsNotOfferedOnWindows(t *testing.T) {
	err := serveResumer{store: store.Store{Dir: filepath.Join(t.TempDir(), "absent")}, goos: windowsGOOS}.
		resume(context.Background(), api.ResumeRequest{RunID: "id"}, &api.ResumedRun{}, nil)
	var refusal *api.StartError
	if !errors.As(err, &refusal) || refusal.Status != http.StatusConflict || refusal.Code != resumeRefusedCode || !strings.Contains(refusal.Message, "Windows") {
		t.Fatalf("%v", err)
	}
}

// An unedited manifest of an enforcing graph says audit, and nothing is wrong.
func TestResumeAPIDoesNotWarnForAnEnforcingGraph(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the graph uses /bin/sh")
	dir := t.TempDir()
	doc := strings.Replace(enforcedDoc, "inputs: {}\n", "inputs: {}\npolicy: {mode: enforce}\n", 1)
	if code, _, errout := cli(t, "run", graphFile(t, doc), "--store-dir", dir, "--resumable"); code != exitOK {
		t.Fatalf("code=%d %s", code, errout)
	}
	s := store.Store{Dir: dir}
	id, _ := onlyRun(t, dir)
	cutLog(t, s, id, events.NodeStarted, "v")
	server := serveStore(t, s)
	answer := postResume(t, server, id, `{"retry":["v"]}`)
	if answer.status != http.StatusAccepted || hasWarning(answer.Warnings, policyModeWeakerWarning) {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	awaitServedEnd(t, server, id)
}
