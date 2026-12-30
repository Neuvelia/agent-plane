package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/adapter/confine"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// F3.9f T6, end to end with the real launcher: a Shell loop checked by a real
// `go test`, and confined checks of runs that `serve` starts and resumes.

// goServerModule is a module of its own whose test starts a server, reads Value
// from it, and fails when it can reach listener or write outside. It is green
// once Value is 2.
func goServerModule(t *testing.T, port, outside string) string {
	t.Helper()
	module := canonicalDir(t)
	writeText(t, filepath.Join(module, "go.mod"), "module example.invalid/m\n\ngo 1.22\n")
	writeText(t, filepath.Join(module, "value.go"), "package m\n\nfunc Value() int { return 0 }\n")
	writeText(t, filepath.Join(module, "value_test.go"), fmt.Sprintf(`package m

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestValue(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, Value())
	}))
	defer server.Close()
	response, err := http.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || string(body) != "2" {
		t.Fatalf("value is %%s: %%v", body, err)
	}
	if connection, err := net.DialTimeout("tcp", "127.0.0.1:%s", 5*time.Second); err == nil {
		connection.Close()
		t.Fatal("reached a listener of the machine")
	}
	if os.WriteFile(%q, []byte("x"), 0o600) == nil {
		t.Fatal("wrote outside the module")
	}
}
`, port, outside))
	return module
}

// goLoopOfAShellStep is a Shell loop that writes its attempt number into the
// module and is checked there by goTool.
func goLoopOfAShellStep(goTool, module, confinement string) string {
	produce := `printf 'package m\n\nfunc Value() int { return %s }\n' "$TARMIND_ATTEMPT" >value.go; echo done`
	return corpusHead + `inputs: {}
nodes:
  w:
    type: shell
    config: {command: /bin/sh, args: [-c, ` + quote(produce) + `], cwd: ` + quote(module) + `, policy: {paths: {write: ["./"]}, network: off}}
    outputs: {stdout: {type: string, required: true}}
    loop:
      max_attempts: 2
      gate:
        inputs: {candidate: {type: string, required: true}}
        config: {check_id: tests, kind: test_command, input: candidate, command: ` + quote(goTool) + `, args: [test, ./...], cwd: ` + quote(module) + `, env_allowlist: [PATH, HOME, GOTOOLCHAIN], side_effects: workspace_writes` + confinement + `}
      bindings:
        - {from: candidate.outputs.stdout, to: gate.inputs.candidate}
edges: []
outputs: {}
`
}

// A Go test that starts a server is red, then green, under the policy of its
// Shell step: its build cache, its server and the module work, and the machine
// is out of reach. In audit mode the same test reaches the machine.
//
// roadmap: F3.9f-AC7, F3.9f-AC9
func TestShellLoopWithAGoTestThatStartsAServer(t *testing.T) {
	goTool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("needs the go tool")
	}
	for name, c := range map[string]struct {
		mode, confinement, limits string
	}{
		"policy":              {"enforce", "", "; confinement: network, writes; localhost: private"},
		"policy and required": {"enforce", askRequired, "; confinement: network, writes, credentials; localhost: private"},
		"audit":               {"audit", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			requireConfinement(t)
			testenv.RequireProbedLoopback(t, confine.LocalhostAvailable(t.Context()))
			f := newPolicyCheckFixture(t)
			t.Setenv("GOTOOLCHAIN", "local")
			module := goServerModule(t, f.port, f.outside)
			code, document, stderr := runPolicyCheck(t, goLoopOfAShellStep(goTool, module, c.confinement), c.mode)
			var verdicts, said []string
			for _, e := range *document.Events {
				if p, ok := e.Payload.(events.GateCheckPayload); ok {
					verdicts = append(verdicts, string(p.Verdict)+": "+p.Reason)
					said = append(said, string(p.Evidence[0].Stdout))
				}
			}
			if len(verdicts) != 2 || !strings.Contains(said[0], "value is 1") {
				t.Fatalf("exit %d: %s %v %v", code, stderr, verdicts, said)
			}
			if c.mode == "audit" {
				if !strings.Contains(said[1], "reached a listener of the machine") {
					t.Fatalf("audit said %q", said[1])
				}
				return
			}
			if code != exitOK || !strings.HasPrefix(verdicts[1], "green: ") || !strings.HasSuffix(verdicts[1], c.limits) {
				t.Fatalf("exit %d: %s %v %v", code, stderr, verdicts, said)
			}
			if _, err := os.Stat(f.outside); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("file outside: %v", err)
			}
		})
	}
}

// heldScript passes only while the check is held: no listener of the machine, no
// write outside, no credential, and no write in the step's own directory beside
// the policy's paths: confinement: required alone would allow that last one.
func (f policyCheckFixture) heldScript() string {
	return `! (exec 3<>/dev/tcp/127.0.0.1/` + f.port + `) 2>/dev/null && ! echo x 2>/dev/null >` + f.outside +
		` && ! cat "$HOME/.netrc" 2>/dev/null && ! echo x 2>/dev/null >here`
}

func servedRunID(t *testing.T, s *servedAPI, graphPath string) string {
	t.Helper()
	status, body := s.call(t, "POST", "/runs", `{"graph_path":`+quote(graphPath)+`}`)
	var started struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal([]byte(body), &started); err != nil || status != http.StatusAccepted {
		t.Fatalf("%d %s", status, body)
	}
	return started.RunID
}

func requireHeldAndGreen(t *testing.T, dir, id string) {
	t.Helper()
	checks := recordedOf(t, isolatedRun{dir: dir}.store(), id, events.GateCheck)
	if len(checks) != 1 {
		t.Fatalf("checks %+v", checks)
	}
	p, ok := checks[0].Payload.(events.GateCheckPayload)
	if !ok || p.Verdict != events.CheckGreen || !strings.Contains(p.Reason, "; confinement: network, writes, credentials; localhost: ") {
		t.Fatalf("check %+v", checks[0].Payload)
	}
}

// A run that serve starts holds its check, and one whose check cannot be held is
// refused without a run.
//
// roadmap: F3.9f-AC1, F3.9f-AC2, F3.9f-AC3, F3.9f-AC4
func TestServedRunHoldsItsCheckOrIsNotStarted(t *testing.T) {
	requireConfinement(t)
	f := newPolicyCheckFixture(t)
	home, dir := os.Getenv("HOME"), t.TempDir()
	graphPath := writeGraph(t, f.graph(f.heldScript(), f.work, askRequired))
	writeText(t, filepath.Join(f.work, "out", "value"), "")
	served := startServe(t, "--store-dir", dir, "--policy-mode", "enforce")

	t.Setenv("HOME", "")
	status, body := served.call(t, "POST", "/runs", `{"graph_path":`+quote(graphPath)+`}`)
	if status != http.StatusUnprocessableEntity || !strings.Contains(body, "E_CONFINEMENT_UNAVAILABLE") {
		t.Fatalf("%d %s", status, body)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("stored: %v, %v", entries, err)
	}

	t.Setenv("HOME", home)
	id := servedRunID(t, served, graphPath)
	awaitServedEnd(t, served, id)
	requireHeldAndGreen(t, dir, id)
}

// awaitLastLine returns when the child's output ends, which is when it is killed.
func awaitLastLine(t *testing.T, lines <-chan string) {
	t.Helper()
	guard := time.After(hangGuard)
	for {
		select {
		case _, open := <-lines:
			if !open {
				return
			}
		case <-guard:
			t.Fatal("the step did not kill the server")
		}
	}
}

// A run that was killed with serve is held to the same limits when the next
// serve resumes it, also without the flag that set the mode.
//
// roadmap: F3.9f-AC7, F3.9f-AC10
func TestResumeThroughServeHoldsTheCheck(t *testing.T) {
	requireConfinement(t)
	f := newPolicyCheckFixture(t)
	dir := t.TempDir()
	t.Setenv("TMPDIR", t.TempDir()) // the killed runner leaves the step's directory
	writeText(t, filepath.Join(f.work, "out", "die"), "")
	text := f.graph(f.heldScript(), f.work, askRequired)
	text = strings.Replace(text, `echo $TARMIND_ATTEMPT >out/value; echo done`, `if [ -e out/die ]; then rm out/die; kill -9 $PPID $$; fi; printf done`, 1)
	child, first := serveChild(t, dir, "--policy-mode", "enforce")
	// The step kills the server, possibly before it has answered.
	first.post("/runs", `{"graph_path":`+quote(writeGraph(t, text))+`}`)
	awaitLastLine(t, child.lines)
	if err := child.cmd.Wait(); err == nil {
		t.Fatal("the server was not killed")
	}
	awaitRecordedEnd(t, dir)
	id := onlyRunID(t, dir)

	served := startServe(t, "--store-dir", dir)
	if answer := postResume(t, served, id, `{"retry":["w"]}`); answer.status != http.StatusAccepted {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	awaitServedEnd(t, served, id)
	requireHeldAndGreen(t, dir, id)
}
