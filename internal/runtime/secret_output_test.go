package runtime_test

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
	"github.com/Neuvelia/tarmind/internal/gate"
	"github.com/Neuvelia/tarmind/internal/runtime"
)

// echoCanary is a fake login key with characters that the encoded forms spell
// differently from the raw value.
const echoCanary = `sk-fake-"Out"/Canary+9 Value`

const otherCanary = "sk-fake-Second0Canary7Value"

type agentOutputs = map[string]graph.Value

// echoAgent is a hand-written Agent executor: each call of a node returns the
// next of its scripted outputs, and the last one again after that. A loop Gate
// is delegated to the real Gate.
type echoAgent struct {
	mu      sync.Mutex
	scripts map[string][]agentOutputs
	calls   map[string]int // by node ID, Gate calls under "<id>/gate"
}

func newEchoAgent(scripts map[string][]agentOutputs) *echoAgent {
	return &echoAgent{scripts: scripts, calls: map[string]int{}}
}

func (*echoAgent) ReceivesSecret(node graph.NodeDefinition, variable string) bool {
	adapter, _ := node.Config["adapter"].(string)
	return variable == strings.ToUpper(adapter)+"_KEY"
}

func (*echoAgent) ValidateNodeConfig(string, graph.NodeDefinition) error { return nil }

func (*echoAgent) PreflightNode(context.Context, string, graph.NodeDefinition) error { return nil }

func (e *echoAgent) ExecuteNode(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value) (map[string]graph.Value, error) {
	out, _, err := e.ExecuteNodeObserved(ctx, id, n, in, runtime.ExecutionObservation{})
	return out, err
}

func (e *echoAgent) ExecuteNodeObserved(ctx context.Context, id string, n graph.NodeDefinition, in map[string]graph.Value, o runtime.ExecutionObservation) (map[string]graph.Value, *events.NodeEvidencePayload, error) {
	key := id
	if n.Type == "gate" {
		key += "/gate"
	}
	e.mu.Lock()
	call := e.calls[key]
	e.calls[key]++
	e.mu.Unlock()
	if n.Type == "gate" {
		return (gate.Executor{}).ExecuteNodeObserved(ctx, id, n, in, o)
	}
	script := e.scripts[id]
	if len(script) == 0 {
		return agentOutputs{}, nil, nil
	}
	return script[min(call, len(script)-1)], nil, nil
}

func (e *echoAgent) count(key string) int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.calls[key]
}

type mapResolver map[string]string

func (r mapResolver) Resolve(_ context.Context, ref secrets.Ref) (secrets.Value, error) {
	return secrets.NewValue(r[ref.String()]), nil
}

// outputKeeper records every value the run keeps for a resume.
type outputKeeper struct{ kept []graph.Value }

func (k *outputKeeper) KeepValue(v graph.Value) (string, error) {
	k.kept = append(k.kept, v)
	return fmt.Sprintf("%064x", len(k.kept)), nil
}

func text(s string) graph.Value { return graph.NewStringValue(s) }

func document(t *testing.T, s string) graph.Value {
	t.Helper()
	value, err := graph.NewJSONValue(json.RawMessage(s))
	if err != nil {
		t.Fatal(err)
	}
	return value
}

func quotedJSON(s string) string {
	data, err := json.Marshal(s)
	if err != nil {
		panic(err)
	}
	return string(data)
}

// escapedJSON spells every character of s as a \u escape, so no byte form of
// the value is in the document.
func escapedJSON(s string) string {
	var out strings.Builder
	out.WriteByte('"')
	for _, r := range s {
		fmt.Fprintf(&out, `\u%04x`, r)
	}
	out.WriteByte('"')
	return out.String()
}

func agentStep(workspace string, secretEnv map[string]any, port string, kind graph.ValueType) graph.NodeDefinition {
	node := graph.NodeDefinition{Type: "agent", Config: graph.NodeConfig{"adapter": "login", "workspace": workspace, "task": "t"}}
	if secretEnv != nil {
		node.Config["secret_env"] = secretEnv
	}
	node.Outputs = map[string]graph.PortDefinition{port: {Type: kind, Required: true}}
	return node
}

// echoChain is a holder of the secret "login" whose port feeds a second Agent.
func echoChain(t *testing.T, holder graph.NodeDefinition, port string, selected string) *graph.Definition {
	t.Helper()
	kind := holder.Outputs[port].Type
	if selected != "" {
		kind = graph.ValueTypeString
	}
	next := graph.NodeDefinition{Type: "agent", Config: graph.NodeConfig{"adapter": "login", "workspace": t.TempDir(), "task": "t"},
		Inputs: map[string]graph.PortDefinition{"i": {Type: kind, Required: true}}}
	edge := graph.EdgeDefinition{From: graph.NodeOutputReference("work.outputs." + port), To: "next.inputs.i"}
	if selected != "" {
		edge.Select = selected
	}
	return &graph.Definition{
		SchemaVersion: graph.SchemaVersionV1, ID: "echo", Nodes: map[string]graph.NodeDefinition{"work": holder, "next": next},
		Edges: []graph.EdgeDefinition{edge}, Inputs: map[string]graph.InputDefinition{}, Outputs: map[string]graph.OutputDefinition{},
		Secrets: map[string]graph.SecretDefinition{"login": {SecretRef: "env/WORK_LOGIN"}, "second": {SecretRef: "env/SECOND_LOGIN"}},
	}
}

func holder(t *testing.T, port string, kind graph.ValueType) graph.NodeDefinition {
	return agentStep(t.TempDir(), map[string]any{"LOGIN_KEY": "login"}, port, kind)
}

// loopHolder is a holder in a loop whose Gate asks raw_metadata for ok: true.
func loopHolder(t *testing.T, budget int) graph.NodeDefinition {
	node := holder(t, "raw_metadata", graph.ValueTypeJSON)
	node.Config["allowed_paths"] = []any{"src"}
	node.Loop = &graph.LoopDefinition{
		MaxAttempts: budget,
		Gate: graph.LoopGateDefinition{
			Inputs: map[string]graph.PortDefinition{"candidate": {Type: graph.ValueTypeJSON, Required: true}},
			Config: graph.NodeConfig{"check_id": "quality", "kind": "json_predicate", "input": "candidate", "field": []any{"ok"}, "operator": "eq", "expected": true},
		},
		Bindings: []graph.LoopBinding{{From: "candidate.outputs.raw_metadata", To: "gate.inputs.candidate"}},
	}
	return node
}

type echoRun struct {
	result run.Result
	events []events.Event
	kept   *outputKeeper
}

func runEcho(t *testing.T, def *graph.Definition, exec *echoAgent) echoRun {
	t.Helper()
	var sink []events.Event
	options := deliveryOptions(mapResolver{"env/WORK_LOGIN": echoCanary, "env/SECOND_LOGIN": otherCanary}, &sink)
	options.RecordValues = true
	kept := &outputKeeper{}
	options.AcceptedValues = kept
	result, err := runtime.Run(context.Background(), def, nil, exec, options)
	if err != nil {
		t.Fatal(err)
	}
	return echoRun{result: result, events: sink, kept: kept}
}

func payloadsOf[P events.Payload](r echoRun, node string) []P {
	var found []P
	for _, e := range r.events {
		if p, ok := e.Payload.(P); ok && e.NodeID == node {
			found = append(found, p)
		}
	}
	return found
}

// requireRefusedOutput asserts that node work failed for its output, that
// nothing of it was accepted or passed on, and that no form of either value is
// in what the run records and returns.
func requireRefusedOutput(t *testing.T, r echoRun, exec *echoAgent, port, secret, variable string) {
	t.Helper()
	finished := payloadsOf[events.NodeFinishedPayload](r, "work")
	if len(finished) != 1 || finished[0].Status != "failed" || !slices.Contains(finished[0].DiagnosticCodes, "agent_output_holds_secret") {
		t.Fatalf("node_finished = %+v", finished)
	}
	if r.result.State != run.RunFailed || exec.count("next") != 0 {
		t.Fatalf("state = %s, next ran %d times", r.result.State, exec.count("next"))
	}
	message := r.result.Failure.Err.Error()
	for _, want := range []string{port, fmt.Sprintf("%q", secret), "variable " + variable, "then run the graph again"} {
		if !strings.Contains(message, want) {
			t.Errorf("failure %q does not name %s", message, want)
		}
	}
	accepted := len(payloadsOf[events.ValueRecordedPayload](r, "work")) + len(r.kept.kept)
	for _, node := range r.result.Nodes {
		accepted += len(node.Outputs)
	}
	if accepted != 0 || len(r.result.Outputs) != 0 {
		t.Errorf("%d values of the refused output were accepted, recorded or kept", accepted)
	}
	recorded, err := json.Marshal(r.events)
	if err != nil {
		t.Fatal(err)
	}
	shown := string(recorded) + message + fmt.Sprintf("%+v", r.result.Nodes)
	for _, value := range []string{echoCanary, otherCanary} {
		for _, form := range secrets.Forms(value) {
			if strings.Contains(shown, string(form)) {
				t.Errorf("the run shows a form of a secret (%d bytes)", len(form))
			}
		}
	}
}

// roadmap: F3.8-AC9
func TestAgentOutputHoldingItsSecretIsNotAccepted(t *testing.T) {
	quoted := quotedJSON(echoCanary)
	for name, c := range map[string]struct {
		port  string
		value graph.Value
	}{
		"raw":                 {"summary", text("the key is " + echoCanary + ".")},
		"base64":              {"summary", text(base64.StdEncoding.EncodeToString([]byte("key=" + echoCanary)))},
		"hex":                 {"summary", text(hex.EncodeToString([]byte(echoCanary)))},
		"percent encoded":     {"summary", text("https://example.invalid/?k=" + url.QueryEscape(echoCanary))},
		"JSON escaped":        {"summary", text(quoted)},
		"artifact reference":  {"artifacts", document(t, `[{"ref":`+quoted+`}]`)},
		"changed file name":   {"changed_files", document(t, `[{"path":`+quoted+`,"provenance":"reported"}]`)},
		"JSON escapes only":   {"raw_metadata", document(t, `{"note":`+escapedJSON(echoCanary)+`}`)},
		"JSON object key":     {"raw_metadata", document(t, `{`+escapedJSON(echoCanary)+`:1}`)},
		"base64 behind \\u0s": {"raw_metadata", document(t, `{"note":`+escapedJSON(base64.StdEncoding.EncodeToString([]byte(echoCanary)))+`}`)},
	} {
		t.Run(name, func(t *testing.T) {
			kind := graph.ValueTypeJSON
			if c.port == "summary" {
				kind = graph.ValueTypeString
			}
			exec := newEchoAgent(map[string][]agentOutputs{"work": {{c.port: c.value}}})
			r := runEcho(t, echoChain(t, holder(t, c.port, kind), c.port, ""), exec)
			requireRefusedOutput(t, r, exec, fmt.Sprintf("output %q", c.port), "login", "LOGIN_KEY")
		})
	}
}

// An output name is text of the executor: it is not repeated when it spells the
// value, and the node fails for it before the output contract is judged.
//
// roadmap: F3.8-AC9
func TestAgentOutputNameHoldingItsSecretIsNotRepeated(t *testing.T) {
	exec := newEchoAgent(map[string][]agentOutputs{"work": {{"summary": text("done"), echoCanary: text("x")}}})
	r := runEcho(t, echoChain(t, holder(t, "summary", graph.ValueTypeString), "summary", ""), exec)
	requireRefusedOutput(t, r, exec, "the name of an output", "login", "LOGIN_KEY")
}

// The whole value is searched, not only what a consumer selects.
//
// roadmap: F3.8-AC9
func TestAgentOutputIsSearchedOutsideTheSelectedMember(t *testing.T) {
	value := document(t, `{"plan":"do it","debug":`+quotedJSON(echoCanary)+`}`)
	exec := newEchoAgent(map[string][]agentOutputs{"work": {{"raw_metadata": value}}})
	r := runEcho(t, echoChain(t, holder(t, "raw_metadata", graph.ValueTypeJSON), "raw_metadata", "/plan"), exec)
	requireRefusedOutput(t, r, exec, `output "raw_metadata"`, "login", "LOGIN_KEY")
}

// roadmap: F3.8-AC9
func TestCleanAgentOutputReachesTheNextAgent(t *testing.T) {
	for name, node := range map[string]graph.NodeDefinition{"once": holder(t, "raw_metadata", graph.ValueTypeJSON), "loop": loopHolder(t, 2)} {
		t.Run(name, func(t *testing.T) {
			// Another node's value is not this node's: only its own are searched.
			value := document(t, `{"ok":true,"plan":`+quotedJSON("LOGIN_KEY login "+otherCanary[:12])+`}`)
			exec := newEchoAgent(map[string][]agentOutputs{"work": {{"raw_metadata": value}}})
			r := runEcho(t, echoChain(t, node, "raw_metadata", ""), exec)
			if r.result.State != run.RunSucceeded || exec.count("next") != 1 {
				t.Fatalf("state = %s, next ran %d times, failure = %+v", r.result.State, exec.count("next"), r.result.Failure)
			}
		})
	}
}

// A hit ends the loop at once: the Gate reads nothing and the clean output a
// second attempt would return is never asked for.
//
// roadmap: F3.8-AC9
func TestAgentOutputHitInTheFirstAttemptIsNotRetried(t *testing.T) {
	hit := document(t, `{"ok":false,"note":`+quotedJSON(echoCanary)+`}`)
	exec := newEchoAgent(map[string][]agentOutputs{"work": {{"raw_metadata": hit}, {"raw_metadata": document(t, `{"ok":true}`)}}})
	def := echoChain(t, loopHolder(t, 3), "raw_metadata", "")
	def.Units = []string{"work"}
	r := runEcho(t, def, exec)
	requireRefusedOutput(t, r, exec, `output "raw_metadata"`, "login", "LOGIN_KEY")
	if exec.count("work") != 1 || exec.count("work/gate") != 0 {
		t.Errorf("producer ran %d times and the Gate %d times, want 1 and 0", exec.count("work"), exec.count("work/gate"))
	}
	requireNoVerdict(t, r, 0)
}

// roadmap: F3.8-AC9
func TestAgentOutputHitInTheLastAttemptFailsForTheSecret(t *testing.T) {
	red := document(t, `{"ok":false}`)
	hit := document(t, `{"ok":true,"note":`+quotedJSON(echoCanary)+`}`)
	exec := newEchoAgent(map[string][]agentOutputs{"work": {{"raw_metadata": red}, {"raw_metadata": hit}}})
	r := runEcho(t, echoChain(t, loopHolder(t, 2), "raw_metadata", ""), exec)
	requireRefusedOutput(t, r, exec, `output "raw_metadata"`, "login", "LOGIN_KEY")
	if exec.count("work") != 2 || exec.count("work/gate") != 1 {
		t.Errorf("producer ran %d times and the Gate %d times, want 2 and 1", exec.count("work"), exec.count("work/gate"))
	}
	requireNoVerdict(t, r, 1)
}

// requireNoVerdict asserts that the refused attempt, the last one, ended as an
// execution error without a Gate check or envelope beyond the earlier ones.
func requireNoVerdict(t *testing.T, r echoRun, earlier int) {
	t.Helper()
	finished := payloadsOf[events.AttemptFinishedPayload](r, "work")
	if len(finished) != earlier+1 || finished[earlier].Outcome != "execution_error" || finished[earlier].CheckID != "" {
		t.Errorf("attempt_finished = %+v", finished)
	}
	checks := payloadsOf[events.GateCheckPayload](r, "work")
	judged := slices.DeleteFunc(checks, func(c events.GateCheckPayload) bool { return c.CheckID != "quality" })
	if len(judged) != earlier {
		t.Errorf("%d Gate checks, want %d", len(judged), earlier)
	}
	for _, envelope := range payloadsOf[events.ReturnEnvelopePayload](r, "work") {
		if envelope.Verdict == events.CheckGreen {
			t.Errorf("a green envelope for a refused output: %+v", envelope)
		}
	}
}

// The adapter of the first tier receives only its own variable; the value of
// the other grant is searched for as well.
//
// roadmap: F3.8-AC9
func TestAgentOutputIsSearchedForEveryGrantOfATieredLoop(t *testing.T) {
	node := loopHolder(t, 2)
	delete(node.Config, "adapter")
	node.Config["secret_env"] = map[string]any{"CHEAP_KEY": "login", "STRONG_KEY": "second"}
	node.Loop.Tiers = []graph.LoopTier{{Adapter: "cheap", Attempts: 1}, {Adapter: "strong", Attempts: 1}}
	def := echoChain(t, node, "raw_metadata", "")
	consumer := def.Nodes["next"]
	consumer.Config["adapter"] = "cheap"
	def.Nodes["next"] = consumer
	hit := document(t, `{"ok":true,"note":`+quotedJSON(otherCanary)+`}`)
	exec := newEchoAgent(map[string][]agentOutputs{"work": {{"raw_metadata": hit}}})
	r := runEcho(t, def, exec)
	requireRefusedOutput(t, r, exec, `output "raw_metadata"`, "second", "STRONG_KEY")
	if exec.count("work") != 1 {
		t.Errorf("producer ran %d times, want 1", exec.count("work"))
	}
}
