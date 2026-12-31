package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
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
