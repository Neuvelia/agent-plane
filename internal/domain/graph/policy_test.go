package graph

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/scope"
)

func policyBaseDefinition(policy PolicyConfig, nodePolicy any) *Definition {
	config := NodeConfig{"command": "go"}
	if nodePolicy != nil {
		config[policyKey] = nodePolicy
	}
	return &Definition{
		SchemaVersion: SchemaVersionV0,
		ID:            "g",
		Policy:        policy,
		Inputs:        map[string]InputDefinition{},
		Nodes:         map[string]NodeDefinition{"build": {Type: "shell", Config: config}},
		Edges:         []EdgeDefinition{},
		Outputs:       map[string]OutputDefinition{},
	}
}

func policyCodes(result ValidationResult) []string {
	var codes []string
	for _, d := range result.Diagnostics {
		if strings.HasPrefix(d.Code, "E_POLICY_") {
			codes = append(codes, d.Code)
		}
	}
	return codes
}

func strictDefaults() PolicyConfig {
	return PolicyConfig{"mode": "enforce", "defaults": map[string]any{
		"paths": map[string]any{"write": []any{"bin/**"}}, "network": "off", "shell": "off", "commands": []any{"go", "make"},
	}}
}

// F3.9 spec: criterion 2 (task T1).
func TestPolicyNodeWideningDefaultIsRejected(t *testing.T) {
	for _, tc := range []struct {
		name, key string
		node      map[string]any
	}{
		{"paths outside the default", "paths.write", map[string]any{"paths": map[string]any{"write": []any{"src/**"}}}},
		{"whole workspace under a narrower default", "paths.write", map[string]any{"paths": map[string]any{"write": []any{"."}}}},
		{"network on under off", "network", map[string]any{"network": "on"}},
		{"shell on under off", "shell", map[string]any{"shell": "on"}},
		{"command outside the default", "commands", map[string]any{"commands": []any{"go", "curl"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := Validate(policyBaseDefinition(strictDefaults(), tc.node))
			if got := policyCodes(result); !reflect.DeepEqual(got, []string{"E_POLICY_WIDENS_DEFAULT"}) {
				t.Fatalf("codes = %v, diagnostics %#v", got, result.Diagnostics)
			}
			d := result.Diagnostics[0]
			if d.Location.NodeID != "build" || d.Location.Path != "nodes.build.config.policy."+tc.key ||
				!strings.Contains(d.Message, `"build"`) || !strings.Contains(d.Message, tc.key) {
				t.Fatalf("diagnostic does not name node and key: %#v", d)
			}
		})
	}
}

func TestPolicyNodeNarrowingDefaultIsAccepted(t *testing.T) {
	for name, node := range map[string]map[string]any{
		"sub-directory":        {"paths": map[string]any{"write": []any{"bin/linux/**", "bin/a"}}},
		"no writes":            {"paths": map[string]any{"write": []any{}}},
		"off under off":        {"network": "off", "shell": "off"},
		"subset of commands":   {"commands": []any{"go"}},
		"empty command set":    {"commands": []any{}},
		"undeclared keys only": {},
	} {
		if result := Validate(policyBaseDefinition(strictDefaults(), node)); len(policyCodes(result)) > 0 {
			t.Errorf("%s: %#v", name, result.Diagnostics)
		}
	}
	// Without a default any declared value is narrower than unrestricted.
	open := map[string]any{"network": "on", "shell": "on", "commands": []any{"curl"}, "paths": map[string]any{"write": []any{"."}}}
	if result := Validate(policyBaseDefinition(nil, open)); len(policyCodes(result)) > 0 {
		t.Errorf("no defaults: %#v", result.Diagnostics)
	}
}

// F3.9 spec: criterion 3 (task T1).
func TestEffectiveModeIsStrongerOfRunnerAndGraph(t *testing.T) {
	for _, tc := range []struct{ runner, declared, want PolicyMode }{
		{"", "", PolicyModeAudit},
		{PolicyModeAudit, PolicyModeAudit, PolicyModeAudit},
		{PolicyModeAudit, PolicyModeEnforce, PolicyModeEnforce},
		{PolicyModeEnforce, PolicyModeAudit, PolicyModeEnforce},
		{PolicyModeEnforce, "", PolicyModeEnforce},
		{PolicyModeEnforce, PolicyModeEnforce, PolicyModeEnforce},
	} {
		if got := EffectiveMode(tc.runner, tc.declared); got != tc.want {
			t.Errorf("EffectiveMode(%q, %q) = %q, want %q", tc.runner, tc.declared, got, tc.want)
		}
	}
	policy, err := ReadGraphPolicy(nil)
	if err != nil || policy.Mode != PolicyModeAudit {
		t.Fatalf("absent policy: %+v %v", policy, err)
	}
}

// F3.9 spec: A3 (task T1).
func TestPolicyOnGateOrHumanIsRejected(t *testing.T) {
	policy := map[string]any{"network": "off"}
	for _, tc := range []struct {
		name, path string
		mutate     func(*Definition)
	}{
		{"gate", "nodes.check.config.policy", func(d *Definition) {
			d.Nodes["check"] = NodeDefinition{Type: "gate", Config: NodeConfig{"kind": "command", policyKey: policy}}
		}},
		{"human", "nodes.approve.config.policy", func(d *Definition) {
			d.Nodes["approve"] = NodeDefinition{Type: "human", Config: NodeConfig{policyKey: policy},
				Outputs: map[string]PortDefinition{"decision": {Type: ValueTypeString, Required: true}}}
		}},
		{"loop gate", "nodes.build.loop.gate.config.policy", func(d *Definition) {
			node := d.Nodes["build"]
			node.Loop = &LoopDefinition{MaxAttempts: 2, Gate: LoopGateDefinition{Config: NodeConfig{"kind": "command", policyKey: policy}}}
			d.Nodes["build"] = node
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			definition := policyBaseDefinition(nil, nil)
			tc.mutate(definition)
			result := Validate(definition)
			var found bool
			for _, d := range result.Diagnostics {
				if d.Code == "E_POLICY_NODE_TYPE" && d.Location.Path == tc.path {
					found = true
				}
				if d.Code == "E_HUMAN_INVALID" && strings.Contains(d.Message, "policy") {
					t.Errorf("policy reported twice: %#v", d)
				}
			}
			if !found {
				t.Fatalf("no E_POLICY_NODE_TYPE at %s: %#v", tc.path, result.Diagnostics)
			}
		})
	}
	for _, nodeType := range []string{"shell", "agent"} {
		definition := policyBaseDefinition(nil, nil)
		definition.Nodes["n"] = NodeDefinition{Type: nodeType, Config: NodeConfig{policyKey: policy}}
		if codes := policyCodes(Validate(definition)); len(codes) > 0 {
			t.Errorf("%s: %v", nodeType, codes)
		}
	}
}

// F3.9 spec: A7 (task T1).
func TestPolicyUnknownKeyAndWrongTypeAreRejected(t *testing.T) {
	for _, tc := range []struct {
		name, code, path string
		graph            PolicyConfig
		node             any
	}{
		{"graph unknown key", "E_POLICY_KEY_UNKNOWN", "policy", PolicyConfig{"approvals": "x"}, nil},
		{"graph mode", "E_POLICY_VALUE_INVALID", "policy.mode", PolicyConfig{"mode": "strict"}, nil},
		{"graph mode wrong type", "E_POLICY_VALUE_INVALID", "policy.mode", PolicyConfig{"mode": true}, nil},
		{"defaults not a mapping", "E_POLICY_INVALID", "policy.defaults", PolicyConfig{"defaults": []any{"x"}}, nil},
		{"defaults cannot grant secrets", "E_POLICY_KEY_UNKNOWN", "policy.defaults", PolicyConfig{"defaults": map[string]any{"secrets": []any{"gh"}}}, nil},
		{"defaults network bool", "E_POLICY_VALUE_INVALID", "policy.defaults.network", PolicyConfig{"defaults": map[string]any{"network": false}}, nil},
		{"node not a mapping", "E_POLICY_INVALID", "nodes.build.config.policy", nil, "off"},
		{"node unknown key", "E_POLICY_KEY_UNKNOWN", "nodes.build.config.policy", nil, map[string]any{"read": "off"}},
		{"node paths not a mapping", "E_POLICY_INVALID", "nodes.build.config.policy.paths", nil, map[string]any{"paths": []any{"x"}}},
		{"node paths unknown key", "E_POLICY_KEY_UNKNOWN", "nodes.build.config.policy.paths", nil, map[string]any{"paths": map[string]any{"read": []any{"x"}}}},
		{"node write not a list", "E_POLICY_VALUE_INVALID", "nodes.build.config.policy.paths.write", nil, map[string]any{"paths": map[string]any{"write": "out/**"}}},
		{"node escaping pattern", "E_POLICY_PATTERN_INVALID", "nodes.build.config.policy.paths.write", nil, map[string]any{"paths": map[string]any{"write": []any{"../x"}}}},
		{"node shell value", "E_POLICY_VALUE_INVALID", "nodes.build.config.policy.shell", nil, map[string]any{"shell": "maybe"}},
		{"node commands not a list", "E_POLICY_VALUE_INVALID", "nodes.build.config.policy.commands", nil, map[string]any{"commands": "go"}},
		{"node command item type", "E_POLICY_VALUE_INVALID", "nodes.build.config.policy.commands", nil, map[string]any{"commands": []any{1}}},
		{"node relative command path", "E_POLICY_COMMAND_INVALID", "nodes.build.config.policy.commands", nil, map[string]any{"commands": []any{"./bin/go"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := Validate(policyBaseDefinition(tc.graph, tc.node))
			if got := policyCodes(result); !reflect.DeepEqual(got, []string{tc.code}) {
				t.Fatalf("codes = %v: %#v", got, result.Diagnostics)
			}
			d := result.Diagnostics[0]
			if d.Location.Path != tc.path || d.Severity != SeverityError {
				t.Fatalf("diagnostic = %#v, want an error at %s", d, tc.path)
			}
			if tc.node != nil && (d.Location.NodeID != "build" || !strings.Contains(d.Message, `"build"`)) {
				t.Fatalf("diagnostic does not name the node: %#v", d)
			}
		})
	}
}

func TestPolicyCommandForms(t *testing.T) {
	for _, ok := range []string{"go", "make", "go.exe", "/usr/bin/go", "C:\\Go\\bin\\go.exe", "c:/go/bin/go.exe", "/opt/x y/z"} {
		if !validPolicyCommand(ok) {
			t.Errorf("refused %q", ok)
		}
	}
	for _, bad := range []string{"", " go", "go\n", "a\x00b", ".", "..", "bin/go", "./go", "../go", "/usr/../bin/go", "/usr/./go",
		"//server/share/go", "\\\\server\\share\\go", "\\\\?\\C:\\go", "C:go", "C:", "C:\\", "go:stream", "/usr/bin/go:stream", "/"} {
		if validPolicyCommand(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
}

func TestReadNodePolicyNormalizesAndMergesOverDefaults(t *testing.T) {
	node, err := ReadNodePolicy(map[string]any{"paths": map[string]any{"write": []any{"./out/**", "out/**", "a.txt"}}, "commands": []any{"go", "go", "make"}, "network": "off"})
	if err != nil {
		t.Fatal(err)
	}
	want := Permissions{WritePaths: PathSet{Declared: true, Rules: scope.Rules{"a.txt", "out/"}}, Network: ToggleOff,
		Commands: CommandSet{Declared: true, Names: []string{"go", "make"}}}
	if !reflect.DeepEqual(node, want) {
		t.Fatalf("node = %+v, want %+v", node, want)
	}
	defaults := Permissions{Network: ToggleOn, Shell: ToggleOff, Commands: CommandSet{Declared: true, Names: []string{"go"}}}
	merged := EffectivePermissions(defaults, Permissions{Network: ToggleOff, WritePaths: PathSet{Declared: true, Rules: scope.Rules{}}})
	if merged.Network != ToggleOff || merged.Shell != ToggleOff || !reflect.DeepEqual(merged.Commands, defaults.Commands) || !merged.WritePaths.Declared || len(merged.WritePaths.Rules) != 0 {
		t.Fatalf("merged = %+v", merged)
	}
	if _, err := ReadNodePolicy("off"); !errors.Is(err, ErrPolicyInvalid) {
		t.Fatalf("err = %v, want ErrPolicyInvalid", err)
	}
}

func TestNodePolicyIsDefaultsMergedWithNodeValues(t *testing.T) {
	definition := policyBaseDefinition(strictDefaults(), map[string]any{"commands": []any{"go"}})
	got, err := NodePolicy(definition, "build")
	if err != nil {
		t.Fatal(err)
	}
	want := Permissions{WritePaths: PathSet{Declared: true, Rules: scope.Rules{"bin/"}}, Network: ToggleOff, Shell: ToggleOff,
		Commands: CommandSet{Declared: true, Names: []string{"go"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("NodePolicy = %+v, want %+v", got, want)
	}
	if empty, err := NodePolicy(policyBaseDefinition(nil, nil), "build"); err != nil || !reflect.DeepEqual(empty, Permissions{}) {
		t.Fatalf("no policy: %+v %v", empty, err)
	}
}

// F3.9a T4 evaluates a declared policy, so the interim W_POLICY_NOT_EVALUATED
// warning of T1 (owner decision D1 of #330) is gone: a declared policy draws no
// diagnostic, and DeclaresExecutionPolicy says whether the run evaluates one.
func TestDeclaredPolicyIsEvaluatedWithoutInterimWarning(t *testing.T) {
	for _, tc := range []struct {
		name       string
		policy     PolicyConfig
		nodePolicy any
		declared   bool
	}{
		{"top-level and node policy", strictDefaults(), map[string]any{"network": "off"}, true},
		{"top-level mode only", PolicyConfig{"mode": "enforce"}, nil, true},
		{"node policy only", nil, map[string]any{"commands": []any{"go"}}, true},
		{"no policy", nil, nil, false},
		{"empty top-level policy", PolicyConfig{}, nil, false},
		{"empty node policy", nil, map[string]any{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			definition := policyBaseDefinition(tc.policy, tc.nodePolicy)
			if result := Validate(definition); len(result.Diagnostics) != 0 {
				t.Fatalf("unexpected diagnostics: %#v", result.Diagnostics)
			}
			if got := DeclaresExecutionPolicy(definition); got != tc.declared {
				t.Fatalf("DeclaresExecutionPolicy = %t, want %t", got, tc.declared)
			}
		})
	}
}

// roadmap: F3.9-AC11
func TestPolicyRejectsEmptyCommandPathComponentsWithoutQuotingValues(t *testing.T) {
	for _, path := range []string{"/private-marker//go", "/private-marker/go/", `C:\private-marker\\go.exe`, `D:/private-marker/go.exe\`, `C:\private-marker/\go.exe`} {
		permissions := map[string]any{"commands": []any{path}}
		for location, definition := range map[string]*Definition{
			"policy.defaults.commands":           policyBaseDefinition(PolicyConfig{"defaults": permissions}, nil),
			"nodes.build.config.policy.commands": policyBaseDefinition(nil, permissions),
		} {
			result := Validate(definition)
			if got := policyCodes(result); !reflect.DeepEqual(got, []string{"E_POLICY_COMMAND_INVALID"}) {
				t.Fatalf("command %q at %s: got %v", path, location, got)
			}
			finding := result.Diagnostics[0]
			if finding.Location.Path != location || strings.Contains(finding.Message+finding.Suggestion, "private-marker") {
				t.Errorf("expected a value-free error at %s, got %+v", location, finding)
			}
		}
	}
}
