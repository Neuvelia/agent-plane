//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/capability"
)

// F3.9f requirement 12: the capability row, the permissions report and the run
// preflight ask the machine the same questions. The machine is a stand-in.

// credentialsRefusal is the launcher's refusal of the credential list.
type credentialsRefusal struct{}

func (credentialsRefusal) Error() string     { return "cannot prove the read rules" }
func (credentialsRefusal) Credentials() bool { return true }

// lacks takes one element of the profile from the stand-in machine.
func lacks(element string) {
	refused := errors.New("refused")
	if element == capability.ReasonNoCredentialLimit {
		refused = credentialsRefusal{}
	}
	checkHost.profile = func(context.Context, string, string) error { return refused }
	checkHost.writes = func() error { return nil }
	checkHost.network = func(context.Context) error { return nil }
	switch element {
	case capability.ReasonNoWriteLimit:
		checkHost.writes = func() error { return errors.New("no Landlock") }
	case capability.ReasonNoNetworkLimit:
		checkHost.network = func(context.Context) error { return errors.New("no namespaces") }
	}
}

var lackingWords = map[string]string{
	capability.ReasonNoWriteLimit:      "writes cannot be limited: no Landlock",
	capability.ReasonNoNetworkLimit:    "the network cannot be taken away: no namespaces",
	capability.ReasonNoCredentialLimit: "the credential list cannot be made unreadable",
	capability.ReasonProbeFailed:       "refused",
}

type checkDocument struct {
	Nodes []struct {
		ID    string             `json:"id"`
		Check *permissions.Check `json:"check"`
	} `json:"nodes"`
}

func checkOf(t *testing.T, report json.RawMessage) permissions.Check {
	t.Helper()
	var document checkDocument
	if err := json.Unmarshal(report, &document); err != nil || len(document.Nodes) != 1 || document.Nodes[0].Check == nil {
		t.Fatalf("report %s (%v)", report, err)
	}
	return *document.Nodes[0].Check
}

// roadmap: F3.9f-AC5, F3.9f-AC12
func TestCapabilityRowReportAndPreflightAgree(t *testing.T) {
	for element, words := range lackingWords {
		t.Run(element, func(t *testing.T) {
			useStandIn(t)
			lacks(element)
			found := confinedChecksProbe(context.Background())
			if found.Missing != element {
				t.Fatalf("probe %+v, want %s", found, element)
			}
			graph := confinedGraph(t, confinedNodeYAML("a", canonicalDir(t), "printf done"))
			check := checkOf(t, cliReport(t, graph))
			_, text, _ := cli(t, "graph", "permissions", graph)
			if said := "  check        " + check.Code + ": " + check.Message + "\n"; !strings.Contains(text, said) {
				t.Fatalf("the text does not say why:\n%s", text)
			}
			if check.Held || check.Code != "E_CONFINEMENT_UNAVAILABLE" || !strings.Contains(check.Message, words) {
				t.Fatalf("check %+v", check)
			}
			code, stdout, stderr := cli(t, "run", graph, "--store-dir", t.TempDir())
			if code == exitOK || !strings.Contains(stderr, check.Message) {
				t.Fatalf("exit %d: %s\n%s", code, stdout, stderr)
			}
		})
	}
}

// roadmap: F3.9f-AC5, F3.9f-AC12
func TestCapabilityRowReportAndPreflightAgreeOnAHeldCheck(t *testing.T) {
	useStandIn(t)
	if found := confinedChecksProbe(context.Background()); found != (capability.Confinement{Proven: true}) {
		t.Fatalf("probe %+v, want held without a localhost", found)
	}
	graph := confinedGraph(t, confinedNodeYAML("a", canonicalDir(t), "printf done"))
	want := permissions.Check{Required: true, Held: true, Network: true, Writes: true, Credentials: true, Localhost: permissions.LocalhostUnavailable}
	if check := checkOf(t, cliReport(t, graph)); check != want {
		t.Fatalf("check %+v, want %+v", check, want)
	}
	code, stdout, stderr := cli(t, "graph", "permissions", graph)
	line := "  check        confinement: required [network, writes, credentials]  held=true localhost=unavailable\n"
	if code != exitOK || !strings.Contains(stdout, line) {
		t.Fatalf("exit %d: %s %s", code, stdout, stderr)
	}
	if code, stdout, stderr = cli(t, "run", graph, "--store-dir", t.TempDir()); code != exitOK {
		t.Fatalf("exit %d: %s %s", code, stdout, stderr)
	}
}

// roadmap: F3.9f-AC12
func TestPermissionsRouteShowsTheCheckAsTheCLIDoes(t *testing.T) {
	useStandIn(t)
	s := startServe(t)
	graph := confinedGraph(t, confinedNodeYAML("a", canonicalDir(t), "printf done"))
	held, _ := askPermissions(t, s, graph, "")
	if want := cliReport(t, graph); !bytes.Equal(held.Report, want) || len(held.Blockers) != 0 {
		t.Fatalf("route %s\ncli %s\nblockers %v", held.Report, want, held.Blockers)
	}
	lacks(capability.ReasonNoWriteLimit)
	refused, _ := askPermissions(t, s, graph, "")
	want := []routeFinding{{Code: "E_CONFINEMENT_UNAVAILABLE", Node: "a"}}
	if cli := cliReport(t, graph); !bytes.Equal(refused.Report, cli) || len(refused.Blockers) != 1 || refused.Blockers[0] != want[0] {
		t.Fatalf("route %s\ncli %s\nblockers %v", refused.Report, cli, refused.Blockers)
	}
}

// roadmap: F3.9f-AC5
func TestCapabilitiesRouteAsksTheSameMachine(t *testing.T) {
	if runtime.GOOS != "linux" { // darwin is unix too
		t.Skip("the row is probed on Linux only")
	}
	useStandIn(t)
	lacks(capability.ReasonNoNetworkLimit)
	s := startServe(t)
	code, body := s.call(t, "GET", "/capabilities", "")
	row := `{"id":"check_confinement","kind":"tool","status":"error","version":"","reason":"no_network_limit"}`
	if code != 200 || !strings.Contains(body, row) {
		t.Fatalf("%d %s", code, body)
	}
}

// A refusal that the launcher joins with the helper's exit stays one line.
//
// roadmap: F3.9f-AC12
func TestRefusalOfACheckIsOneLine(t *testing.T) {
	useStandIn(t)
	checkHost.profile = func(context.Context, string, string) error {
		return errors.Join(errors.New("refused"), errors.New("exit status 1"))
	}
	err := probeProfile(context.Background(), "")
	if err == nil || strings.Contains(err.Error(), "\n") || !strings.HasSuffix(err.Error(), "refused; exit status 1") {
		t.Fatalf("refusal %q", err)
	}
}

// A localhost question that does not end within the row's time limit leaves a
// proven profile available, as preflight does.
//
// roadmap: F3.9f-AC5
func TestRowWithALocalhostQuestionThatRunsOutOfTime(t *testing.T) {
	useStandIn(t)
	checkHost.localhost = func(ctx context.Context) error {
		<-ctx.Done()
		return ctx.Err()
	}
	detector := capability.Detector{GOOS: "linux", Timeout: 50 * time.Millisecond, CheckConfinement: confinedChecksProbe}
	tools := detector.Detect(context.Background()).Tools
	row := tools[len(tools)-1]
	if row.Status != capability.StatusAvailable || row.Reason != capability.ReasonLocalhostUnavailable {
		t.Fatalf("row %+v", row)
	}
}

// One preview asks about a localhost once, under one time limit; a run asks at
// each check.
//
// roadmap: F3.9f-AC12
func TestPreviewAsksAboutALocalhostOnceAndWithinALimit(t *testing.T) {
	useStandIn(t)
	var mu sync.Mutex // a run asks for both nodes at once
	asked, limited := 0, []bool{}
	checkHost.localhost = func(ctx context.Context) error {
		_, has := ctx.Deadline()
		mu.Lock()
		defer mu.Unlock()
		asked, limited = asked+1, append(limited, has)
		return nil
	}
	graph := confinedGraph(t, confinedNodeYAML("a", canonicalDir(t), "printf done"), confinedNodeYAML("b", canonicalDir(t), "printf done"))
	if code, stdout, stderr := cli(t, "graph", "permissions", graph); code != exitOK || strings.Count(stdout, "localhost=private") != 2 {
		t.Fatalf("exit %d: %s %s", code, stdout, stderr)
	}
	if asked != 1 || !limited[0] {
		t.Fatalf("a preview asked %d times, with a limit %v", asked, limited)
	}
	asked = 0
	if code, stdout, stderr := cli(t, "run", graph, "--store-dir", t.TempDir()); code != exitOK || asked != 2 {
		t.Fatalf("a run asked %d times, exit %d: %s %s", asked, code, stdout, stderr)
	}
}

// The text report says that a check was not asked about, and never that it is held.
//
// roadmap: F3.9f-AC12
func TestTextSaysThatACheckWasNotAskedAbout(t *testing.T) {
	var out strings.Builder
	renderCheck(&out, permissions.Check{Required: true, Network: true, NotChecked: true, Message: "no answer in time"})
	want := "  check        confinement: required [network]  held=false\n  check        not checked: no answer in time\n"
	if out.String() != want {
		t.Fatalf("text %q", out.String())
	}
}
