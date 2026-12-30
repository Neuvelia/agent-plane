package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// F3.9f T4 from the command line with the real launcher: a Shell loop's
// paths.write and network: off hold its test_command Gate in enforce mode.

// policyCheckFixture is a directory a Shell loop works in, a fake HOME with a
// credential, a place outside and a listener of the test.
type policyCheckFixture struct {
	work, outside, port string
}

func newPolicyCheckFixture(t *testing.T) policyCheckFixture {
	t.Helper()
	requireLandlock(t)
	home := canonicalDir(t)
	writeText(t, filepath.Join(home, ".netrc"), "a secret")
	t.Setenv("HOME", home)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	work := canonicalDir(t)
	if err := errors.Join(os.Mkdir(filepath.Join(work, "sub"), 0o700), os.Mkdir(filepath.Join(work, "out"), 0o700)); err != nil {
		t.Fatal(err)
	}
	return policyCheckFixture{work: work, outside: filepath.Join(canonicalDir(t), "written"), port: strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)}
}

// lookScript says what the check could do and passes on the second attempt.
func (f policyCheckFixture) lookScript() string {
	return `t(){ n=$1; shift; if ( eval "$@" ) >/dev/null 2>&1; then echo $n=yes; else echo $n=no; fi; }
t network 'exec 3<>/dev/tcp/127.0.0.1/` + f.port + `'
t outside 'echo x >` + f.outside + `'
t here 'echo x >here'
t allowed 'echo x >` + f.work + `/out/from-check'
t tmpdir 'echo x >"$TMPDIR/scratch"'
t credential 'cat "$HOME/.netrc"'
grep -qx 2 ` + f.work + `/out/value`
}

// graph is a Shell loop that writes its attempt number below out/ and is checked
// by check in checkDir.
func (f policyCheckFixture) graph(check, checkDir, confinement string) string {
	return corpusHead + `inputs: {}
nodes:
  w:
    type: shell
    config: {command: /bin/bash, args: [-c, 'echo $TARMIND_ATTEMPT >out/value; echo done'], cwd: ` + quote(f.work) + `, policy: {paths: {write: ["out/**"]}, network: off}}
    outputs: {stdout: {type: string, required: true}}
    loop:
      max_attempts: 2
      gate:
        inputs: {candidate: {type: string, required: true}}
        config: {check_id: tests, kind: test_command, input: candidate, command: /bin/bash, args: [-c, ` + quote(check) + `], cwd: ` + quote(checkDir) + `, env_allowlist: [HOME], side_effects: workspace_writes` + confinement + `}
      bindings:
        - {from: candidate.outputs.stdout, to: gate.inputs.candidate}
edges: []
outputs: {}
`
}

const askRequired = ", confinement: required"

// checksOf is what each run of the check said and its reason.
func checksOf(t *testing.T, document cliDocument) (said []map[string]string, reasons []string) {
	t.Helper()
	for _, e := range *document.Events {
		p, ok := e.Payload.(events.GateCheckPayload)
		if !ok || p.CheckID != "tests" {
			continue
		}
		answers := map[string]string{}
		for _, line := range strings.Split(string(p.Evidence[0].Stdout), "\n") {
			if name, value, found := strings.Cut(line, "="); found {
				answers[name] = value
			}
		}
		said, reasons = append(said, answers), append(reasons, string(p.Verdict)+": "+p.Reason)
	}
	return said, reasons
}

func runPolicyCheck(t *testing.T, text, mode string) (int, cliDocument, string) {
	t.Helper()
	code, stdout, stderr := invoke(t, context.Background(), "run", writeGraph(t, text), "--policy-mode", mode, "--json")
	return code, runDocument(t, stdout), stderr
}

// A Shell loop is red, then corrected, and every run of its check is held to the
// node's paths.write and network. Audit mode holds nothing.
//
// roadmap: F3.9f-AC7
func TestShellLoopCheckIsHeldToItsPolicy(t *testing.T) {
	for name, c := range map[string]struct {
		mode, confinement, sub, suffix string
		writesAlone                    bool // needs no network namespace
		want                           map[string]string
	}{
		"writes alone": {"enforce", "", ".", "; confinement: writes", true,
			map[string]string{"network": "yes", "outside": "no", "here": "no", "allowed": "yes", "tmpdir": "yes", "credential": "yes"}},
		"policy": {"enforce", "", ".", "; confinement: network, writes; localhost: ", false,
			map[string]string{"network": "no", "outside": "no", "here": "no", "allowed": "yes", "tmpdir": "yes", "credential": "yes"}},
		"policy and required": {"enforce", askRequired, ".", "; confinement: network, writes, credentials; localhost: ", false,
			map[string]string{"network": "no", "outside": "no", "here": "no", "allowed": "yes", "tmpdir": "yes", "credential": "no"}},
		"policy and required, a cwd the patterns do not name": {"enforce", askRequired, "sub", "; confinement: network, writes, credentials; localhost: ", false,
			map[string]string{"network": "no", "outside": "no", "here": "no", "allowed": "no", "tmpdir": "yes", "credential": "no"}},
		"audit": {"audit", "", ".", "", false,
			map[string]string{"network": "yes", "outside": "yes", "here": "yes", "allowed": "yes", "credential": "yes"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPolicyCheckFixture(t)
			text := f.graph(f.lookScript(), filepath.Join(f.work, c.sub), c.confinement)
			if c.writesAlone {
				text = strings.Replace(text, ", network: off", "", 1)
			} else {
				requireConfinement(t)
			}
			code, document, stderr := runPolicyCheck(t, text, c.mode)
			if code != exitOK {
				t.Fatalf("exit %d: %s", code, stderr)
			}
			said, reasons := checksOf(t, document)
			if len(reasons) != 2 || !strings.HasPrefix(reasons[0], "red: ") || !strings.HasPrefix(reasons[1], "green: ") {
				t.Fatalf("checks %v", reasons)
			}
			for i := range said {
				requireAnswers(t, said[i], c.want)
				held := strings.Contains(reasons[i], "confinement: ")
				if held != (c.suffix != "") || !strings.Contains(reasons[i], c.suffix) {
					t.Errorf("reason %q, want %q", reasons[i], c.suffix)
				}
			}
			if _, err := os.Stat(f.outside); (c.want["outside"] == "yes") == errors.Is(err, os.ErrNotExist) {
				t.Errorf("file outside: %v", err)
			}
		})
	}
}

// A check whose directory the step replaced by a link cannot be confined: its
// command does not run and the node is blocked, also when the check asks for
// confinement itself.
//
// roadmap: F3.9f-AC8
func TestCheckThatCannotBeHeldBlocksTheShellLoop(t *testing.T) {
	for name, confinement := range map[string]string{"policy": "", "policy and required": askRequired} {
		t.Run(name, func(t *testing.T) {
			requireConfinement(t)
			f := newPolicyCheckFixture(t)
			elsewhere := canonicalDir(t)
			text := f.graph("touch ran", filepath.Join(f.work, "sub"), confinement)
			text = strings.Replace(text, `echo $TARMIND_ATTEMPT >out/value; echo done`, `mv sub gone; ln -s `+elsewhere+` sub; echo done`, 1)
			text = strings.Replace(text, `["out/**"]`, `["./"]`, 1)
			code, document, stderr := runPolicyCheck(t, text, "enforce")
			if code != exitRun || document.Failure == nil || document.Failure.Kind != run.FailurePolicyBlocked {
				t.Fatalf("exit %d: %s %+v", code, stderr, document.Failure)
			}
			got := violations(document)
			if len(got) != 1 || got[0].Permission != events.PolicyPermissionPathsWrite || got[0].Reason != events.PolicyReasonEnforcementUnavailable {
				t.Fatalf("violations %+v", got)
			}
			if _, err := os.Stat(filepath.Join(elsewhere, "ran")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the check ran: %v", err)
			}
		})
	}
}

// The golden proof writes below the node's patterns in its own worktree, not in
// the source the run started from.
//
// roadmap: F3.9f-AC10
func TestGoldenProofOfAShellLoopWritesInItsOwnWorktree(t *testing.T) {
	requireLandlock(t)
	t.Setenv("HOME", canonicalDir(t))
	source := canonicalDir(t)
	work := filepath.Join(source, "svc")
	writeText(t, filepath.Join(work, "out", "keep"), "kept\n")
	isolationGit(t, source, "init", "-q")
	isolationGit(t, source, "add", ".")
	isolationGit(t, source, "commit", "-qm", "base")
	writeText(t, filepath.Join(work, "out", "done"), "x\n")
	isolationGit(t, source, "add", ".")
	patch := filepath.Join(t.TempDir(), "golden.diff")
	writeText(t, patch, isolationGit(t, source, "diff", "--cached")+"\n")
	isolationGit(t, source, "rm", "-qf", "svc/out/done")
	leak := filepath.Join(work, "out", "from-the-proof")
	// Green needs the file of the patch and a write below out/ where the check
	// runs; in the proof's worktree the source's own out/ is out of reach.
	check := fmt.Sprintf(`test -f svc/out/done && echo x >svc/out/probe && ! echo x >svc/probe && if [ "$PWD" != %q ]; then ! echo x >%q; fi`, source, leak)
	text := corpusHead + `inputs:
  task: {type: string, required: true}
nodes:
  w:
    type: shell
    config: {command: /bin/bash, args: [-c, 'echo x >out/done; echo done'], cwd: ` + quote(work) + `, policy: {paths: {write: ["out/**"]}}}
    inputs: {task: {type: string, required: true}}
    outputs: {stdout: {type: string, required: true}}
    loop:
      max_attempts: 1
      baseline: {require: red, golden_patch: ` + quote(patch) + `}
      gate:
        inputs: {task: {type: string, required: true}, candidate: {type: string}}
        config: {check_id: tests, kind: test_command, input: task, command: /bin/bash, args: [-c, ` + quote(check) + `], cwd: ` + quote(source) + `, side_effects: workspace_writes}
      bindings:
        - {from: node.inputs.task, to: gate.inputs.task}
        - {from: candidate.outputs.stdout, to: gate.inputs.candidate}
graph_input_bindings:
  - {from: inputs.task, to: w.inputs.task}
edges: []
outputs: {}
`
	code, stdout, stderr := invoke(t, context.Background(), "run", writeGraph(t, text), "--input", "task=x", "--policy-mode", "enforce", "--worktree-root", filepath.Join(canonicalDir(t), "worktrees"), "--json")
	if code != exitOK {
		t.Fatalf("exit %d: %s %s", code, stderr, stdout)
	}
	_, reasons := checksOf(t, runDocument(t, stdout))
	if !slices.Equal(reasons, []string{"green: command exited 0; declared side_effects: workspace_writes; confinement: writes"}) {
		t.Errorf("checks %v", reasons)
	}
	if _, err := os.Stat(leak); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the proof wrote into the source: %v", err)
	}
}

// A loop step in its own worktree has its check without a network too.
//
// roadmap: F3.9f-AC7
func TestCheckOfAStepInAWorktreeRunsWithoutNetwork(t *testing.T) {
	requireConfinement(t)
	for name, confinement := range map[string]string{"policy": "", "policy and required": askRequired} {
		t.Run(name, func(t *testing.T) {
			f := newShellIsolationFixture(t)
			t.Setenv("HOME", canonicalDir(t))
			check := "! " + loopbackListener(t) + " 2>/dev/null"
			text := "schema_version: 0\nid: offline-check\nunits: [a]\npolicy: {mode: enforce}\ninputs: {}\nnodes:\n  a:\n    type: shell\n" +
				"    config: {command: /bin/sh, args: [-c, 'echo x >made'], cwd: " + quote(f.source) + ", isolation: worktree, policy: {network: off}}\n" +
				"    outputs: {stdout: {type: string, required: true}}\n    loop:\n      max_attempts: 1\n      gate:\n" +
				"        inputs: {candidate: {type: string, required: true}}\n" +
				"        config: {check_id: tests, kind: test_command, input: candidate, command: /bin/bash, args: [-c, " + quote(check) + "], cwd: " + quote(f.source) + ", side_effects: none" + confinement + "}\n" +
				"      bindings: [{from: candidate.outputs.stdout, to: gate.inputs.candidate}]\nedges: []\noutputs: {}\n"
			code, stdout, stderr := invoke(t, context.Background(), "run", writeGraph(t, text), "--worktree-root", f.root, "--json")
			if code != exitOK {
				t.Fatalf("exit %d: %s %s", code, stderr, stdout)
			}
			_, reasons := checksOf(t, runDocument(t, stdout))
			if len(reasons) != 1 || !strings.Contains(reasons[0], "; confinement: network") {
				t.Errorf("checks %v", reasons)
			}
		})
	}
}

// A resumed run holds its check to the node's policy.
//
// roadmap: F3.9f-AC10
func TestResumedRunHoldsItsCheckToThePolicy(t *testing.T) {
	requireConfinement(t)
	f := newPolicyCheckFixture(t)
	marks, dir := t.TempDir(), t.TempDir()
	die := filepath.Join(marks, "die")
	writeText(t, die, "")
	text := f.graph(`! echo x >`+f.outside+` 2>/dev/null`, f.work, "")
	// The first try of the step ends the runner; the policy lets it remove its
	// own mark below out/.
	writeText(t, filepath.Join(f.work, "out", "die"), "")
	text = strings.Replace(text, `echo $TARMIND_ATTEMPT >out/value; echo done`, `if [ -e out/die ]; then rm out/die; kill -9 $PPID $$; fi; printf done`, 1)
	graphPath := filepath.Join(t.TempDir(), "graph.yaml")
	writeText(t, graphPath, text)
	crash(t, nil, "run", graphPath, "--resumable", "--store-dir", dir, "--policy-mode", "enforce")
	resumed := isolatedRun{dir: dir}
	id := onlyRunID(t, dir)
	code, document, errout := resumeJSON(t, resumed.store(), id, "--retry", "w")
	if code != exitOK {
		t.Fatalf("exit %d: %s %+v", code, errout, document)
	}
	if log := logBytes(t, resumed.store(), id); !strings.Contains(log, "confinement: network, writes") {
		t.Fatalf("the resumed check does not name its limits: %s", log)
	}
	if _, err := os.Stat(f.outside); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the check wrote outside: %v", err)
	}
}
