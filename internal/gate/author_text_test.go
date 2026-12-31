package gate

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// pastedValue is outside the graph and the environment identifier grammars.
const pastedValue = "sk-Live9f3Q"

func configuredTestCommand(t *testing.T, config graph.NodeConfig) graph.NodeDefinition {
	t.Helper()
	merged := graph.NodeConfig{"kind": "test_command", "check_id": "c", "command": "true", "cwd": t.TempDir(), "side_effects": "none", "input": "candidate"}
	for key, value := range config {
		merged[key] = value
	}
	return graph.NodeDefinition{Type: "gate", Config: merged,
		Inputs: map[string]graph.PortDefinition{"candidate": {Type: graph.ValueTypeString, Required: true}}}
}

// A name that matches the grammar of its field stays readable in the message.
func TestConfigErrorsStillQuoteNamesThatMatchTheGrammar(t *testing.T) {
	for name, tc := range map[string]struct {
		config graph.NodeConfig
		want   string
	}{
		"input":         {graph.NodeConfig{"input": "other"}, `test_command input "other" must be a required string or JSON port`},
		"kind":          {graph.NodeConfig{"kind": "lint"}, `unsupported gate kind "lint"`},
		"unknown field": {graph.NodeConfig{"extra": 1}, `json: unknown field "extra"`},
		"env NUL":       {graph.NodeConfig{"env": map[string]any{"GH_TOKEN": "a\x00"}}, `env "GH_TOKEN" contains a NUL byte`},
	} {
		if err := (Executor{}).ValidateNodeConfig("check", configuredTestCommand(t, tc.config)); err == nil || err.Error() != tc.want {
			t.Errorf("%s: %v, want %s", name, err, tc.want)
		}
	}
}

// An environment name that is too long for the grammar is named by position.
func TestConfigErrorsNameEnvironmentEntriesByPosition(t *testing.T) {
	long := strings.Repeat("n", 5*graph.MaxNodeIDLength)
	for name, tc := range map[string]struct {
		config graph.NodeConfig
		want   string
	}{
		"long env NUL": {graph.NodeConfig{"env": map[string]any{"A": "x", long: "\x00"}}, "env entry 1 contains a NUL byte"},
		"allowlist":    {graph.NodeConfig{"env_allowlist": []any{"PATH", long + "="}}, "env_allowlist[1] is not a valid environment name"},
		"empty name":   {graph.NodeConfig{"env": map[string]any{"": "x"}}, "env entry 0 is not a valid environment name"},
	} {
		if err := (Executor{}).ValidateNodeConfig("check", configuredTestCommand(t, tc.config)); err == nil || err.Error() != tc.want {
			t.Errorf("%s: %.300v, want %s", name, err, tc.want)
		}
	}
}

func TestInputResolutionErrorsNeverQuoteAuthorText(t *testing.T) {
	_, err := decodeInput(config{Input: pastedValue}, map[string]graph.Value{})
	if err == nil || err.Error() != "input named by config.input must resolve to JSON" {
		t.Errorf("error = %v", err)
	}
}

// The decoder of Go 1.27 adds the key of a map entry to the field path.
func TestDecodeErrorNamesTheConfigKeyOnly(t *testing.T) {
	for _, field := range []string{"env", "env.TOKEN=" + pastedValue, "env.a." + pastedValue} {
		err := shownDecodeError(&json.UnmarshalTypeError{Value: "number 5", Type: reflect.TypeFor[string](), Struct: "config", Field: field})
		if want := "json: cannot unmarshal number into Go struct field config.env of type string"; err.Error() != want {
			t.Errorf("%s: %v, want %s", field, err, want)
		}
	}
}
