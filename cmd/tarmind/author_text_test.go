package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/testenv"
)

// authorMarker is part of every piece of author text these tests type where a
// key, id or variable name belongs. The output must never contain it.
const authorMarker = "Live9f3Q"

func requireNoAuthorText(t *testing.T, where, text string) {
	t.Helper()
	if strings.Contains(strings.ToLower(text), strings.ToLower(authorMarker)) {
		t.Fatalf("%s echoes author text: %s", where, text)
	}
}

func TestGraphValidateNeverEchoesInvalidAuthorText(t *testing.T) {
	text := "schema_version: 0\nid: \"G=sk-" + authorMarker + "\"\ninputs: {}\nnodes:\n" +
		"  \"N=sk-" + authorMarker + "\":\n    type: shell\n    config: {command: /usr/bin/true}\n" +
		"  a:\n    type: shell\n    config: {command: /usr/bin/true, env_allowlist: [\"TOKEN=sk-" + authorMarker + "\"]}\n" +
		"edges: []\noutputs: {}\n"
	path := writeGraph(t, text)
	for _, extra := range [][]string{nil, {"--json"}} {
		exit, out, errout := cli(t, append([]string{"graph", "validate", path}, extra...)...)
		if exit != 3 {
			t.Fatalf("exit=%d stdout=%s stderr=%s", exit, out, errout)
		}
		for _, code := range []string{"E_GRAPH_ID_INVALID", "E_IDENTIFIER_INVALID", "E_NODE_CONFIG_INVALID", "env_allowlist[0]"} {
			if !strings.Contains(out+errout, code) {
				t.Errorf("output lacks %q: %s%s", code, out, errout)
			}
		}
		requireNoAuthorText(t, "graph validate", out+errout)
	}
}

// Agent and Gate configuration errors follow the same rule: each row types
// author text in one field and names what the message says instead.
func TestGraphValidateNeverEchoesAgentOrGateConfigText(t *testing.T) {
	const pasted, assigned = "sk-" + authorMarker, "TOKEN=sk-" + authorMarker
	const agentNode = "type: agent\n    config: {adapter: codex, workspace: DIR, task: x, "
	const gateNode = "type: gate\n    inputs: {candidate: {type: json, required: true}}\n    config: {check_id: c, "
	const predicate = gateNode + "kind: json_predicate, field: [a], operator: eq, expected: true, "
	const reported = gateNode + "kind: reported_file_scope, input: candidate, "
	const changed = gateNode + "kind: changed_files_scope, mode: deny, workspace: DIR, "
	const command = gateNode + "kind: test_command, command: make, cwd: DIR, side_effects: none, "
	for name, tc := range map[string]struct{ node, inform string }{
		"agent unknown field":              {agentNode + "\"" + assigned + "\": 1}", "unknown agent config field <invalid identifier>"},
		"agent environment_refs empty":     {agentNode + "environment_refs: [\"" + assigned + "\", \"\"]}", "config.environment_refs[1] must be a nonempty string"},
		"agent environment_refs type":      {agentNode + "environment_refs: [\"" + assigned + "\", 5]}", "config.environment_refs[1] must be a nonempty string"},
		"agent allowed_paths empty":        {agentNode + "allowed_paths: [\"" + pasted + "\", \"\"]}", "config.allowed_paths[1] must be a nonempty string"},
		"agent output":                     {agentNode + "allowed_paths: []}\n    outputs: {\"" + pasted + "\": {type: string}}", "unsupported agent output <invalid identifier>"},
		"gate kind":                        {gateNode + "kind: \"" + pasted + "\"}", "unsupported gate kind <invalid identifier>"},
		"gate unknown field":               {predicate + "input: candidate, \"" + assigned + "\": 1}", "json: unknown field <invalid identifier>"},
		"gate left_input":                  {gateNode + "kind: command, command: /usr/bin/diff, cwd: DIR, left_input: \"" + pasted + "\", right_input: candidate}", "input named by config.left_input must be a required string port"},
		"json_predicate input":             {predicate + "input: \"" + assigned + "\"}", "input named by config.input must be a required json port"},
		"reported_file_scope input":        {gateNode + "kind: reported_file_scope, allowed_paths: [a], input: \"" + pasted + "\"}", "input named by config.input must be a required json port"},
		"reported_file_scope path":         {reported + "allowed_paths: [a, \"../" + pasted + "\"]}", "allowed_paths[1]: parent traversal is forbidden"},
		"changed_files_scope input":        {changed + "allowed_paths: [a], input: \"" + pasted + "\"}", "changed_files_scope input named by config.input must be a required string or JSON port"},
		"changed_files_scope pattern":      {changed + "input: candidate, allowed_paths: [a, \"" + pasted + "*\"]}", "changed_files_scope allowed_paths[1]: unsupported scope pattern"},
		"changed_files_scope path":         {changed + "input: candidate, allowed_paths: [a, \"/" + pasted + "\"]}", "changed_files_scope allowed_paths[1]: unit scope requires portable relative paths"},
		"test_command input":               {command + "input: \"" + assigned + "\"}", "test_command input named by config.input must be a required string or JSON port"},
		"test_command env_allowlist":       {command + "input: candidate, env_allowlist: [PATH, \"" + assigned + "\"]}", "env_allowlist[1] is not a valid environment name"},
		"test_command env name":            {command + "input: candidate, env: {\"" + assigned + "\": x}}", "env entry 0 is not a valid environment name"},
		"test_command env NUL":             {command + "input: candidate, env: {\"" + pasted + "\": \"a\\0\"}}", "env entry 0 contains a NUL byte"},
		"test_command env value of a type": {command + "input: candidate, env: {\"" + assigned + "\": 5}}", "cannot unmarshal number"},
	} {
		t.Run(name, func(t *testing.T) {
			path := writeGraph(t, "schema_version: 0\nid: g\ninputs: {}\nnodes:\n  a:\n    "+strings.ReplaceAll(tc.node, "DIR", strconv.Quote(t.TempDir()))+"\nedges: []\noutputs: {}\n")
			for _, extra := range [][]string{nil, {"--json"}} {
				exit, out, errout := cli(t, append([]string{"graph", "validate", path}, extra...)...)
				shown := strings.NewReplacer(`\u003c`, "<", `\u003e`, ">").Replace(out + errout)
				for _, want := range []string{"E_NODE_CONFIG_INVALID", "nodes.a.config", tc.inform} {
					if exit != 3 || !strings.Contains(shown, want) {
						t.Errorf("exit=%d, output lacks %q: %s", exit, want, shown)
					}
				}
				requireNoAuthorText(t, "graph validate", out+errout)
			}
		})
	}
}

// The YAML adapter checks timeout_seconds before the validator runs.
func TestTimeoutPrecheckNeverEchoesInvalidNodeID(t *testing.T) {
	text := "schema_version: 0\nid: g\ninputs: {}\nnodes:\n" +
		"  \"N=sk-" + authorMarker + "\":\n    type: shell\n    timeout_seconds: \"x\"\n    config: {command: /usr/bin/true}\n" +
		"edges: []\noutputs: {}\n"
	path := writeGraph(t, text)
	for _, extra := range [][]string{nil, {"--json"}} {
		exit, out, errout := cli(t, append([]string{"graph", "validate", path}, extra...)...)
		if exit == 0 || !strings.Contains(out+errout, "E_TIMEOUT_INVALID at nodes:") {
			t.Fatalf("exit=%d stdout=%s stderr=%s", exit, out, errout)
		}
		requireNoAuthorText(t, "graph validate", out+errout)
	}
}

// misplacedText are graphs with author text where the YAML decoder reads a field
// name, a key or an alias, and the line it stands on.
var misplacedText = map[string]struct {
	text string
	line int
}{
	"field name":        {"schema_version: 0\nid: g\nTOKEN=sk-" + authorMarker + ": 1\n", 3},
	"node field name":   {"schema_version: 0\nid: g\nnodes:\n  a:\n    TOKEN=sk-" + authorMarker + ": 1\n", 5},
	"repeated key":      {"schema_version: 0\nmetadata:\n  sk-" + authorMarker + ": 1\n  sk-" + authorMarker + ": 2\n", 4},
	"alias":             {"schema_version: 0\nid: *sk-" + authorMarker + "\n", 2},
	"second of several": {"schema_version: 0\nid: [a]\nsk-" + authorMarker + ": 1\n", 3},
}

func requireParseLine(t *testing.T, where, text string, line int) {
	t.Helper()
	if want := fmt.Sprintf("line %d: ", line); !strings.Contains(text, want) || !strings.Contains(text, "invalid identifier") {
		t.Fatalf("%s lacks %q or the placeholder: %s", where, want, text)
	}
	requireNoAuthorText(t, where, text)
}

func TestYAMLParseErrorsNeverEchoInvalidNames(t *testing.T) {
	for name, test := range misplacedText {
		t.Run(name, func(t *testing.T) {
			path := writeGraph(t, test.text)
			for _, args := range [][]string{{"graph", "validate", path}, {"graph", "validate", path, "--json"}, {"run", path}, {"run", path, "--json"}} {
				exit, out, errout := cli(t, args...)
				if exit == 0 {
					t.Fatalf("%v accepted the graph: %s", args, out)
				}
				requireParseLine(t, args[0], out+errout, test.line)
			}
		})
	}
}

func TestServeParseErrorsNeverEchoInvalidNames(t *testing.T) {
	s := startServe(t)
	for name, test := range misplacedText {
		t.Run(name, func(t *testing.T) {
			run, _ := json.Marshal(map[string]any{"graph_path": writeGraph(t, test.text)})
			code, response := s.call(t, "POST", "/runs", string(run))
			if code < 400 || code > 499 {
				t.Fatalf("POST /runs: %d %s", code, response)
			}
			requireParseLine(t, "POST /runs", response, test.line)
			typed, _ := json.Marshal(map[string]any{"text": test.text})
			code, response = s.call(t, "POST", "/graphs/validate", string(typed))
			if code != http.StatusOK {
				t.Fatalf("POST /graphs/validate: %d %s", code, response)
			}
			requireParseLine(t, "POST /graphs/validate", response, test.line)
		})
	}
}

func TestRunNeverEchoesUndeclaredInputKeyOrRedactEnvName(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	marker := filepath.Join(t.TempDir(), "ran")
	path := writeGraph(t, inputGraph(marker))
	key := "leaked" + strings.ToLower(authorMarker)
	for name, args := range map[string][]string{
		"undeclared input": {"--input", key + "=x"},
		"duplicate input":  {"--input", key + "=x", "--input", key + "=y"},
		"redact-env value": {"--redact-env", "sk-" + authorMarker},
		"approve value":    {"--approve", "sk-" + authorMarker},
		"reject value":     {"--reject", "sk-" + authorMarker},
	} {
		for _, extra := range [][]string{nil, {"--json"}} {
			t.Run(name, func(t *testing.T) {
				t.Setenv(deliveryEnvName, deliveryValue)
				exit, out, errout := cli(t, append(append([]string{"run", path}, args...), extra...)...)
				if exit == 0 {
					t.Fatalf("run accepted %v: %s", args, out)
				}
				requireNoAuthorText(t, "run", out+errout)
			})
		}
	}
}

func TestServeNeverEchoesUndeclaredInputKey(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	t.Setenv(deliveryEnvName, deliveryValue)
	marker := filepath.Join(t.TempDir(), "ran")
	s := startServe(t)
	body, _ := json.Marshal(map[string]any{"graph_path": writeGraph(t, inputGraph(marker)), "inputs": []string{"leaked" + strings.ToLower(authorMarker) + "=x"}})
	code, response := s.call(t, "POST", "/runs", string(body))
	if code != http.StatusUnprocessableEntity || !strings.Contains(response, "E_GRAPH_INPUT_VALUE_UNKNOWN") {
		t.Fatalf("%d %s", code, response)
	}
	requireNoAuthorText(t, "API response", response)
}
