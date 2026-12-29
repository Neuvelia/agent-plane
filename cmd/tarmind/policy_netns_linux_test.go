package main

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/adapter/confine"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/shell"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

func requireNetworkNamespaces(t *testing.T) {
	t.Helper()
	testenv.RequireProbedNetworkNamespaces(t, confine.NetworkAvailable(context.Background()))
}

// loopbackListener is a listener of the test and the shell script that connects
// to it.
func loopbackListener(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return "exec 3<>/dev/tcp/127.0.0.1/" + strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)
}

func networkGraphText(script, policy string) string {
	return corpusHead + "inputs: {}\nnodes:\n  w:\n    type: shell\n    config: {command: /bin/bash, args: [-c, " + quote(script) + "], policy: " + policy + "}\nedges: []\noutputs: {}\n"
}

func networkState(t *testing.T, document cliDocument) events.PolicyPermission {
	t.Helper()
	for _, e := range *document.Events {
		if e.Type != events.PolicyEvaluated {
			continue
		}
		for _, permission := range e.Payload.(events.PolicyEvaluatedPayload).Permissions {
			if permission.Name == events.PolicyPermissionNetwork {
				return permission
			}
		}
	}
	t.Fatal("no policy_evaluated with network")
	return events.PolicyPermission{}
}

// Row 7 of the acceptance map, on the built CLI: with network: off the step
// cannot connect to a loopback listener of the test; with network: on, and in
// audit mode, it can.
//
// roadmap: F3.9-AC15
func TestNetworkNamespaceBlocksLoopbackConnect(t *testing.T) {
	requireNetworkNamespaces(t)
	binary := buildGoldenBinary(t)
	connect := loopbackListener(t)
	for name, tc := range map[string]struct {
		mode, policy string
		exit         int
		applied      bool
		state        string
	}{
		"off":   {"enforce", "{network: off}", exitRun, true, events.PolicyStatePrevented},
		"on":    {"enforce", "{network: on}", exitOK, false, events.PolicyStateUnenforceable},
		"audit": {"audit", "{network: off}", exitOK, false, events.PolicyStateUnobserved},
	} {
		t.Run(name, func(t *testing.T) {
			path := writeGraph(t, networkGraphText(connect, tc.policy))
			stdout, stderr, exit := runGolden(t, binary, "run", path, "--policy-mode", tc.mode, "--json")
			if exit != tc.exit {
				t.Fatalf("exit = %d, want %d: %s\n%s", exit, tc.exit, stderr, stdout)
			}
			document := runDocument(t, string(stdout))
			if state := networkState(t, document); state.State != tc.state || state.Applied != tc.applied {
				t.Errorf("network = %+v, want %s applied %v", state, tc.state, tc.applied)
			}
			if tc.exit == exitRun && (document.Failure == nil || document.Failure.Kind != run.FailureExecutor) {
				t.Errorf("failure = %+v, want the command's own", document.Failure)
			}
		})
	}
}

// A check that runs a command of the graph would keep the network, so such a
// step is refused before anything runs.
//
// roadmap: F3.9-AC15
func TestEnforceRefusesNetworkOffBesideATestCommandCheck(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "checked")
	text := strings.Replace(launchGateGraphText(t.TempDir(), marker, false), "{commands: [/bin/echo]}", "{network: off}", 1)
	code, _, stderr := invoke(t, context.Background(), "run", writeGraph(t, text), "--policy-mode", "enforce", "--input", "task=x")
	if code != exitGraph || !strings.Contains(stderr, "policy_unenforceable") {
		t.Fatalf("exit = %d: %s", code, stderr)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the check ran")
	}
}

// A loop producer in its own worktree runs without network like any other
// Shell step, in each attempt.
func TestLoopStepInAWorktreeRunsWithoutNetwork(t *testing.T) {
	requireNetworkNamespaces(t)
	f := newShellIsolationFixture(t)
	script := loopbackListener(t) + " 2>/dev/null || touch offline.txt; echo \"{\\\"ready\\\": $([ $TARMIND_ATTEMPT = 2 ] && echo true || echo false)}\""
	text := "schema_version: 0\nid: offline-loop\nunits: [a]\npolicy: {mode: enforce}\ninputs: {}\nnodes:\n  a:\n    type: shell\n" +
		"    config: {command: /bin/bash, args: [-c, " + quote(script) + "], isolation: worktree, stdout_json: true, policy: {network: off}}\n" +
		"    outputs: {json: {type: json, required: true}}\n    loop:\n      max_attempts: 2\n      gate:\n" +
		"        inputs: {candidate: {type: json, required: true}}\n" +
		"        config: {check_id: ready, kind: json_predicate, input: candidate, field: [ready], operator: eq, expected: true}\n" +
		"      bindings: [{from: candidate.outputs.json, to: gate.inputs.candidate}]\nedges: []\noutputs: {}\n"
	command := exec.Command(f.binary, "run", writeGraph(t, text), "--worktree-root", f.root, "--json")
	command.Dir = f.source
	output, err := command.Output()
	if err != nil {
		t.Fatalf("%v: %s", err, output)
	}
	document := runDocument(t, string(output))
	if state := networkState(t, document); !state.Applied || state.State != events.PolicyStatePrevented {
		t.Errorf("network = %+v", state)
	}
	if document.Isolation == nil {
		t.Fatalf("no isolation: %s", output)
	}
	isolationGit(t, f.source, "show", document.Isolation.IntegratedRef+":offline.txt")
}

// Acceptance map A16: stopping a run ends a command without network and what it
// started.
func TestCommandWithoutNetworkIsCancelled(t *testing.T) {
	requireNetworkNamespaces(t)
	dir := t.TempDir()
	ready := filepath.Join(dir, "ready")
	path := writeGraph(t, networkGraphText("sleep 600 & echo $! > "+ready+".tmp; mv "+ready+".tmp "+ready+"; wait", "{network: off}"))
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(ready); err == nil {
				cancel()
				return
			}
			time.Sleep(5 * time.Millisecond) // the command has no other way to tell us
		}
	}()
	code, _, stderr := invoke(t, ctx, "run", path, "--policy-mode", "enforce", "--json")
	if code == exitOK {
		t.Fatalf("exit = %d: %s", code, stderr)
	}
	requireGone(t, ready)
}

// startedProcess keeps the identity recorded for the orphan report.
type startedProcess struct{ id proctree.Identity }

func (p *startedProcess) Starting() proctree.RecordEntry { return p }
func (p *startedProcess) Started(id proctree.Identity)   { p.id = id }
func (*startedProcess) Ended()                           {}

// The command keeps its working directory, environment, standard streams (the
// input is empty) and exit code.
func TestCommandWithoutNetworkKeepsItsProcessContract(t *testing.T) {
	requireNetworkNamespaces(t)
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	recorded := &startedProcess{}
	executor := shell.Executor{Confiner: kernelConfiner{}, Recorder: func(string) proctree.Recorder { return recorded }}
	node := graph.NodeDefinition{Type: "shell", Config: graph.NodeConfig{"command": "/bin/sh", "cwd": dir, "env": map[string]any{"WORD": "kept"},
		"args": []any{"-c", `read line; echo "$$ $PWD $WORD ${line:-empty}"; echo err >&2; exit 7`}}}
	result, err := runOffline(context.Background(), executor, node)
	var failure *shell.ExecutionError
	if !errors.As(err, &failure) || failure.Kind != shell.FailureExit || result.ExitCode != 7 {
		t.Fatalf("exit = %d, %v", result.ExitCode, err)
	}
	fields := strings.Fields(result.Stdout)
	if len(fields) != 4 || fields[1] != dir || fields[2] != "kept" || fields[3] != "empty" || result.Stderr != "err\n" {
		t.Fatalf("stdout %q, stderr %q", result.Stdout, result.Stderr)
	}
	if fields[0] != strconv.Itoa(recorded.id.PID) {
		t.Errorf("the command is process %s, the record names %d", fields[0], recorded.id.PID)
	}
}

func runOffline(ctx context.Context, executor shell.Executor, node graph.NodeDefinition) (shell.Result, error) {
	var stdout, stderr strings.Builder
	_, err := executor.Run(ctx, shell.Request{NodeID: "w", Node: node, Launch: shell.LaunchPolicy{Network: graph.ToggleOff},
		Observe: func(stream string, data []byte) {
			if stream == "stdout" {
				stdout.Write(data)
			} else {
				stderr.Write(data)
			}
		}})
	result := shell.Result{Stdout: stdout.String(), Stderr: stderr.String()}
	var failure *shell.ExecutionError
	if errors.As(err, &failure) {
		result.ExitCode = failure.Result.ExitCode
	}
	return result, err
}

func TestCommandWithoutNetworkThatIgnoresTheStopIsKilled(t *testing.T) {
	requireNetworkNamespaces(t)
	executor := shell.Executor{Confiner: kernelConfiner{}, Policy: proctree.Policy{Grace: 100 * time.Millisecond}}
	node := graph.NodeDefinition{Type: "shell", Config: graph.NodeConfig{"command": "/bin/sh", "args": []any{"-c", `trap "" TERM INT; echo ready; while :; do sleep 1; done`}}}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_, err := executor.Run(ctx, shell.Request{NodeID: "w", Node: node, Launch: shell.LaunchPolicy{Network: graph.ToggleOff},
		Observe: func(string, []byte) { cancel() }})
	var failure *shell.ExecutionError
	if !errors.As(err, &failure) || failure.Kind != shell.FailureCanceled || failure.Termination == nil || failure.Termination.Method != proctree.MethodForced {
		t.Fatalf("err = %v, %+v", err, failure)
	}
}

// On a machine that lets the runner make no namespace, the probe says so and an
// enforce run is refused before anything starts. The limit is set inside a user
// namespace of the test's own, so the machine is not changed.
//
// roadmap: F3.9-AC15
func TestEnforceWithoutNamespacesFailsPreflight(t *testing.T) {
	requireNetworkNamespaces(t)
	testenv.RequireNamespacePowers(t)
	binary := buildGoldenBinary(t)
	marker := filepath.Join(t.TempDir(), "started")
	path := writeGraph(t, networkGraphText("touch "+marker, "{network: off}"))
	command := exec.Command("/bin/sh", "-c", `echo 0 > /proc/sys/user/max_user_namespaces && exec "$0" run "$1" --policy-mode enforce`, binary, path)
	command.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Geteuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getegid(), Size: 1}},
	}
	output, err := command.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != exitGraph || !strings.Contains(string(output), "policy_unenforceable") {
		t.Fatalf("%v: %s", err, output)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the step ran")
	}
}

// Node and run timeouts end a command without network as any other, with what
// it started.
func TestCommandWithoutNetworkTimesOut(t *testing.T) {
	requireNetworkNamespaces(t)
	binary := buildGoldenBinary(t)
	for name, tc := range map[string]struct {
		from, to, reason string
		exit             int
	}{
		"node": {"    type: shell\n", "    type: shell\n    timeout_seconds: 2\n", "node_timeout", exitRun},
		"run":  {"inputs: {}\n", "inputs: {}\nlimits: {run_timeout_seconds: 2}\n", "run_timeout", exitRunTimeout},
	} {
		t.Run(name, func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "pid")
			text := strings.Replace(networkGraphText("sleep 600 & echo $! > "+pidFile+"; wait", "{network: off}"), tc.from, tc.to, 1)
			stdout, stderr, exit := runGolden(t, binary, "run", writeGraph(t, text), "--policy-mode", "enforce", "--json")
			if exit != tc.exit || !strings.Contains(string(stdout), `"reason":"`+tc.reason+`"`) {
				t.Fatalf("exit = %d: %s\n%s", exit, stderr, stdout)
			}
			if state := networkState(t, runDocument(t, string(stdout))); !state.Applied {
				t.Errorf("network = %+v", state)
			}
			requireGone(t, pidFile)
		})
	}
}

// requireGone fails when the process named in pidFile still runs.
func requireGone(t *testing.T, pidFile string) {
	t.Helper()
	pid, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatalf("the command never started: %v", err)
	}
	stat, err := os.ReadFile(filepath.Join("/proc", strings.TrimSpace(string(pid)), "stat"))
	if err == nil && !strings.Contains(string(stat), ") Z ") {
		t.Fatalf("the grandchild still runs: %s", stat)
	}
}

// A working directory the user cannot enter fails the start in enforce mode as
// in audit mode, though the step's namespace would let the helper in.
func TestCommandWithoutNetworkInADirectoryThatCannotBeEntered(t *testing.T) {
	requireNetworkNamespaces(t)
	if os.Geteuid() == 0 {
		t.Skip("root can enter every directory")
	}
	closed := t.TempDir()
	if err := os.Chmod(closed, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(closed, 0o700) })
	binary := buildGoldenBinary(t)
	text := strings.Replace(networkGraphText("exit 0", "{network: off}"), "command: /bin/bash", "cwd: "+quote(closed)+", command: /bin/bash", 1)
	for _, mode := range []string{"audit", "enforce"} {
		stdout, stderr, exit := runGolden(t, binary, "run", writeGraph(t, text), "--policy-mode", mode, "--json")
		document := runDocument(t, string(stdout))
		if exit != exitRun || document.Failure == nil || document.Failure.Kind != run.FailureExecutor || strings.Contains(string(stdout), "enforcement_unavailable") {
			t.Errorf("%s: exit = %d: %s\n%s", mode, exit, stderr, stdout)
		}
	}
}
