package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

type inputFlags []string

func (f *inputFlags) String() string         { return strings.Join(*f, ",") }
func (f *inputFlags) Set(value string) error { *f = append(*f, value); return nil }

// Flag text never appears in these errors, which reach the terminal before the
// F3.8 input guard runs: a value typed where a key or a variable name belongs
// may be a secret. Entries are named by their position in the input list (the
// --input flags, or the inputs array of a serve request).
func validateInputSyntax(flags inputFlags) error {
	seen := make(map[string]bool, len(flags))
	for position, item := range flags {
		key, _, ok := strings.Cut(item, "=")
		if !ok || key == "" {
			return fmt.Errorf("--input must have the form key=value")
		}
		if seen[key] {
			return fmt.Errorf("input #%d repeats the key of an earlier input", position+1)
		}
		seen[key] = true
	}
	return nil
}

func redactionsFromEnv(names inputFlags) ([]string, error) {
	seen := make(map[string]bool, len(names))
	var values []string
	for position, name := range names {
		if name == "" || strings.ContainsAny(name, "=\x00") {
			return nil, fmt.Errorf("--redact-env #%d is not a valid variable name; use a non-empty name without '='", position+1)
		}
		if seen[name] {
			return nil, fmt.Errorf("--redact-env #%d repeats an earlier name", position+1)
		}
		seen[name] = true
		value, ok := os.LookupEnv(name)
		if !ok {
			return nil, fmt.Errorf("--redact-env #%d names a variable that is not set", position+1)
		}
		if value != "" {
			values = append(values, value)
		}
	}
	return values, nil
}

func parseInputs(def *graph.Definition, flags inputFlags) (map[string]graph.Value, graph.ValidationResult, error) {
	if err := validateInputSyntax(flags); err != nil {
		return nil, graph.ValidationResult{}, err
	}
	values := make(map[string]graph.Value, len(flags))
	seen := make(map[string]bool, len(flags))
	var diagnostics []graph.Diagnostic
	for _, item := range flags {
		key, raw, _ := strings.Cut(item, "=") // Syntax was checked above.
		seen[key] = true
		declared, exists := def.Inputs[key]
		if !exists {
			continue
		}
		var value graph.Value
		var err error
		switch declared.Type {
		case graph.ValueTypeString:
			value = graph.NewStringValue(raw)
		case graph.ValueTypeNumber:
			value, err = graph.NewNumberValue(json.Number(raw))
		case graph.ValueTypeBoolean:
			var parsed bool
			if raw != "true" && raw != "false" {
				err = fmt.Errorf("expected true or false")
			} else {
				parsed, _ = strconv.ParseBool(raw)
				value = graph.NewBooleanValue(parsed)
			}
		case graph.ValueTypeJSON:
			value, err = graph.NewJSONValue(json.RawMessage(raw))
		case graph.ValueTypeArtifactRef:
			value, err = graph.NewArtifactRefValue(raw)
		}
		if err != nil {
			diagnostics = append(diagnostics, graph.Diagnostic{Severity: graph.SeverityError, Code: "E_CLI_INPUT_VALUE_INVALID", Message: fmt.Sprintf("graph input %q requires a %s value: %v", graph.ShownName(key), declared.Type, err), GraphID: graph.ShownName(def.ID), Location: graph.DiagnosticLocation{Path: graph.MemberPath("inputs", key)}, Suggestion: "supply a value matching the declared graph input type"})
			continue
		}
		values[key] = value
	}
	for key := range seen {
		if _, exists := def.Inputs[key]; !exists {
			values[key] = graph.NewStringValue("")
		}
	}
	return values, graph.ValidationResult{Diagnostics: diagnostics}, nil
}
