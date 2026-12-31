package gate

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
	scoperules "github.com/Neuvelia/tarmind/internal/domain/scope"
	"github.com/Neuvelia/tarmind/internal/fields"
)

type config struct {
	CheckID      string          `json:"check_id"`
	Kind         string          `json:"kind"`
	Cwd          string          `json:"cwd"`
	Command      string          `json:"command"`
	Left         string          `json:"left_input"`
	Right        string          `json:"right_input"`
	Input        string          `json:"input"`
	Field        []string        `json:"field"`
	Operator     string          `json:"operator"`
	ExpectedJSON *string         `json:"expected_json"`
	Expected     json.RawMessage `json:"expected"`
	Allowed      []string        `json:"allowed_paths"`
	Mode         string          `json:"mode"`
	Workspace    string          `json:"workspace"`
	// Keys of kind test_command (ADR-0042).
	Args         []string          `json:"args"`
	EnvAllowlist []string          `json:"env_allowlist"`
	Env          map[string]string `json:"env"`
	SideEffects  string            `json:"side_effects"`
	Confinement  string            `json:"confinement"`
	// View is F3.1b's key; the runtime acts on it, the Gate only checks it.
	View string `json:"workspace_view"`
}

func parse(n graph.NodeDefinition) (config, error) {
	var c config
	if n.Type != "gate" {
		return c, fmt.Errorf("expected gate node")
	}
	b, err := json.Marshal(n.Config)
	if err != nil {
		return c, err
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err = d.Decode(&c); err != nil {
		return c, shownDecodeError(err)
	}
	if strings.TrimSpace(c.CheckID) == "" || len(c.CheckID) > 256 {
		return c, fmt.Errorf("check_id must be nonempty and at most 256 bytes")
	}
	port := func(field, name string, t graph.ValueType) error {
		p, ok := n.Inputs[name]
		if name == "" || !ok || p.Type != t || !p.Required {
			return fmt.Errorf("%s must be a required %s port", inputText(field, name), t)
		}
		return nil
	}
	switch c.Kind {
	case "command":
		if c.Command != diffCommand || !filepath.IsAbs(c.Cwd) || filepath.Clean(c.Cwd) != c.Cwd {
			return c, fmt.Errorf("command requires /usr/bin/diff and canonical absolute cwd")
		}
		if err = graph.ValidateWorkspaceView(n.Config); err != nil {
			return c, err
		}
		if err = port("left_input", c.Left, graph.ValueTypeString); err == nil {
			err = port("right_input", c.Right, graph.ValueTypeString)
		}
	case "json_predicate":
		_, hasExpected := n.Config["expected"]
		_, hasLiteral := n.Config["expected_json"]
		if hasExpected == hasLiteral {
			return c, fmt.Errorf("predicate requires exactly one of expected or expected_json")
		}
		if hasLiteral {
			if c.ExpectedJSON == nil {
				return c, fmt.Errorf("expected_json must be a JSON scalar/null literal string")
			}
			c.Expected = json.RawMessage(*c.ExpectedJSON)
		} else {
			switch n.Config["expected"].(type) {
			case float32, float64:
				return c, fmt.Errorf("floating-point expected may lose precision; use expected_json with an exact JSON literal")
			}
		}
		if len(c.Field) == 0 || (c.Operator != "eq" && c.Operator != "ne") || len(c.Expected) == 0 {
			return c, fmt.Errorf("predicate requires field, eq/ne operator and expected scalar/null")
		}
		for _, f := range c.Field {
			if f == "" {
				return c, fmt.Errorf("field keys must be nonempty")
			}
		}
		if !json.Valid(c.Expected) {
			return c, fmt.Errorf("expected_json must contain exactly one valid JSON scalar/null")
		}
		var v any
		d := json.NewDecoder(bytes.NewReader(c.Expected))
		d.UseNumber()
		if e := d.Decode(&v); e != nil {
			return c, e
		}
		switch v.(type) {
		case nil, string, bool, json.Number:
		default:
			return c, fmt.Errorf("expected must be scalar/null")
		}
		err = port("input", c.Input, graph.ValueTypeJSON)
	case "reported_file_scope":
		if _, ok := n.Config["allowed_paths"]; !ok || c.Allowed == nil {
			return c, fmt.Errorf("allowed_paths must be a list")
		}
		for i, p := range c.Allowed {
			q, e := normalize(p)
			if e != nil {
				return c, fmt.Errorf("allowed_paths[%d]: %w", i, e)
			}
			if strings.HasSuffix(p, "/") {
				q += "/"
			}
			c.Allowed[i] = q
		}
		err = port("input", c.Input, graph.ValueTypeJSON)
	case "changed_files_scope":
		if c.Mode != "warn" && c.Mode != "deny" {
			return c, fmt.Errorf("changed_files_scope mode must be warn or deny")
		}
		if !filepath.IsAbs(c.Workspace) || filepath.Clean(c.Workspace) != c.Workspace {
			return c, fmt.Errorf("changed_files_scope workspace must be an absolute clean path")
		}
		if _, ok := n.Config["allowed_paths"]; !ok || c.Allowed == nil {
			return c, fmt.Errorf("changed_files_scope allowed_paths must be a list")
		}
		c.Allowed, err = normalizeScope(c.Allowed)
		if err != nil {
			return c, err
		}
		candidate, ok := n.Inputs[c.Input]
		if c.Input == "" || !ok || !candidate.Required || (candidate.Type != graph.ValueTypeString && candidate.Type != graph.ValueTypeJSON) {
			return c, fmt.Errorf("changed_files_scope %s must be a required string or JSON port", inputText("input", c.Input))
		}
	case KindTestCommand:
		err = validateTestCommand(c, n)
	default:
		return c, fmt.Errorf("unsupported gate kind %s", graph.QuotedIdentifier(c.Kind))
	}
	keys := make([]string, 0, len(n.Config))
	for k := range n.Config {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	allowed := fields.AllowedKeys(ConfigFields(), n.Config)
	for _, k := range keys {
		if !allowed[k] {
			return c, fmt.Errorf("config field %q is unsupported for %s", k, c.Kind)
		}
	}
	if err != nil {
		return c, err
	}
	keys = keys[:0]
	for k := range n.Outputs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if k != "verdict" || n.Outputs[k].Type != graph.ValueTypeString {
			return c, fmt.Errorf("only verdict:string output is supported")
		}
	}
	return c, nil
}

// shownDecodeError keeps author text out of the errors of decoding a node's
// configuration: an unknown field is shown only when it matches the identifier
// grammar, and a type error names the config key but not a key inside its value,
// which the decoder of Go 1.27 adds.
func shownDecodeError(err error) error {
	const unknownField = "json: unknown field "
	var mistyped *json.UnmarshalTypeError
	if errors.As(err, &mistyped) {
		shown := *mistyped
		shown.Field, _, _ = strings.Cut(mistyped.Field, ".")
		shown.Value, _, _ = strings.Cut(mistyped.Value, " ") // "number 5" is a kind and a literal
		return &shown
	}
	quoted, found := strings.CutPrefix(err.Error(), unknownField)
	name, unquoteErr := strconv.Unquote(quoted)
	if !found || unquoteErr != nil {
		return err
	}
	return fmt.Errorf("%s%s", unknownField, graph.QuotedIdentifier(name))
}

// normalizeScope is scoperules.Normalize with the position of a refused entry.
func normalizeScope(allowed []string) (scoperules.Rules, error) {
	for i, rule := range allowed {
		if _, err := scoperules.Normalize([]string{rule}); err != nil {
			return nil, fmt.Errorf("changed_files_scope allowed_paths[%d]: %w", i, err)
		}
	}
	return scoperules.Normalize(allowed)
}

func normalize(p string) (string, error) {
	if p == "" || strings.HasPrefix(p, "/") || strings.ContainsAny(p, "\x00\\") || filepath.VolumeName(p) != "" {
		return "", fmt.Errorf("invalid portable relative path")
	}
	// Drive prefixes are forbidden even on Unix.
	if len(p) >= 2 && p[1] == ':' {
		return "", fmt.Errorf("invalid portable relative path")
	}
	for _, s := range strings.Split(p, "/") {
		if s == ".." {
			return "", fmt.Errorf("parent traversal is forbidden")
		}
	}
	q := path.Clean(p)
	if q == "." {
		return "", fmt.Errorf("path must identify a file/directory")
	}
	return q, nil
}

// ValidateNodeConfig checks Gate configuration without evaluating inputs.
func (Executor) ValidateNodeConfig(_ string, n graph.NodeDefinition) error {
	_, err := parse(n)
	return err
}
