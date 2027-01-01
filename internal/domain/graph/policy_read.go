package graph

import (
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Neuvelia/tarmind/internal/domain/blastradius"
	"github.com/Neuvelia/tarmind/internal/domain/scope"
)

// policyProblem is one thing wrong with an authored policy. Key is the dotted
// key inside the policy block ("defaults.network", "paths.write"); text never
// contains a pattern, command or value the author typed, only key names that
// match the identifier grammar (F3.8 criterion 18, F3.9 A6).
type policyProblem struct {
	code       string
	key        string
	text       string
	suggestion string
}

// policyReader reads the generic values YAML decoding produced into typed
// permissions, collecting every problem instead of stopping at the first.
type policyReader struct {
	problems []policyProblem
}

func (r *policyReader) report(code, key, text, suggestion string) {
	r.problems = append(r.problems, policyProblem{code: code, key: key, text: text, suggestion: suggestion})
}

// err returns the first problem as an ErrPolicyInvalid error, or nil.
func (r *policyReader) err() error {
	if len(r.problems) == 0 {
		return nil
	}
	p := r.problems[0]
	return fmt.Errorf("%w: %s", ErrPolicyInvalid, joinKey(p.key, p.text))
}

func joinKey(key, text string) string {
	if key == "" {
		return text
	}
	return "key " + key + ": " + text
}

const (
	policyKeyMode     = "mode"
	policyKeyDefaults = "defaults"
	policyKeyPaths    = "paths"
	policyKeyWrite    = "write"
	policyKeyNetwork  = "network"
	policyKeyShell    = "shell"
	policyKeyCommands = "commands"
	// policyKeyHumanGateAt is the F3.9d threshold (FR5, ADR-0078 decision 4).
	policyKeyHumanGateAt = "human_gate_at"
)

var (
	graphPolicyKeys = []string{policyKeyMode, policyKeyDefaults, policyKeyHumanGateAt}
	permissionKeys  = []string{policyKeyPaths, policyKeyNetwork, policyKeyShell, policyKeyCommands}
	pathsKeys       = []string{policyKeyWrite}
)

func (r *policyReader) graphPolicy(config PolicyConfig) Policy {
	policy := Policy{Mode: PolicyModeAudit}
	if config == nil {
		return policy
	}
	r.unknownKeys(config, "", graphPolicyKeys)
	if raw, present := config[policyKeyMode]; present {
		policy.Mode = r.mode(raw)
	}
	if raw, present := config[policyKeyDefaults]; present {
		policy.Defaults = r.permissions(raw, policyKeyDefaults)
	}
	if raw, present := config[policyKeyHumanGateAt]; present {
		policy.HumanGateAt = r.humanGateAt(raw)
	}
	return policy
}

// humanGateLevels are the values human_gate_at accepts, in level order.
func humanGateLevels() []string {
	return []string{blastradius.L2.String(), blastradius.L3.String()}
}

// humanGateAt reads the threshold. Only L2 and L3 are thresholds: at L1 every
// Human node would itself need a Human node downstream.
func (r *policyReader) humanGateAt(raw any) blastradius.Level {
	text, _ := raw.(string)
	if level, ok := blastradius.ParseLevel(text); ok && level >= blastradius.L2 {
		return level
	}
	r.report("E_POLICY_VALUE_INVALID", policyKeyHumanGateAt, "must be L2 or L3",
		"write human_gate_at: L2 (every agent, shell and test_command gate node) or L3 (nodes with secret_env, environment_refs or network: on)")
	return 0
}

func (r *policyReader) mode(raw any) PolicyMode {
	text, _ := raw.(string)
	switch PolicyMode(text) {
	case PolicyModeAudit, PolicyModeEnforce:
		return PolicyMode(text)
	}
	r.report("E_POLICY_VALUE_INVALID", policyKeyMode, "must be audit or enforce", "write mode: audit (records only) or mode: enforce")
	return PolicyModeAudit
}

func (r *policyReader) nodePermissions(raw any) Permissions {
	return r.permissions(raw, "")
}

// permissions reads one permissions mapping found at prefix.
func (r *policyReader) permissions(raw any, prefix string) Permissions {
	mapping, ok := policyMapping(raw)
	if !ok {
		r.report("E_POLICY_INVALID", prefix, "must be a mapping of paths, network, shell and commands", "write for example {network: off, commands: [go]}")
		return Permissions{}
	}
	r.unknownKeys(mapping, prefix, permissionKeys)
	var out Permissions
	if value, present := mapping[policyKeyPaths]; present {
		out.WritePaths = r.paths(value, subKey(prefix, policyKeyPaths))
	}
	if value, present := mapping[policyKeyNetwork]; present {
		out.Network = r.toggle(value, subKey(prefix, policyKeyNetwork))
	}
	if value, present := mapping[policyKeyShell]; present {
		out.Shell = r.toggle(value, subKey(prefix, policyKeyShell))
	}
	if value, present := mapping[policyKeyCommands]; present {
		out.Commands = r.commands(value, subKey(prefix, policyKeyCommands))
	}
	return out
}

func (r *policyReader) paths(raw any, key string) PathSet {
	mapping, ok := policyMapping(raw)
	if !ok {
		r.report("E_POLICY_INVALID", key, "must be a mapping with the key write", "write paths: {write: [\"out/**\"]}")
		return PathSet{}
	}
	r.unknownKeys(mapping, key, pathsKeys)
	value, present := mapping[policyKeyWrite]
	if !present {
		return PathSet{}
	}
	key = subKey(key, policyKeyWrite)
	patterns, ok := stringItems(value)
	if !ok {
		r.report("E_POLICY_VALUE_INVALID", key, "must be a list of workspace-relative patterns", "write a list such as [\"out/**\"]; an empty list allows no writes")
		return PathSet{}
	}
	for i, pattern := range patterns {
		if _, err := scope.NormalizePolicy([]string{pattern}); err != nil {
			r.report("E_POLICY_PATTERN_INVALID", key, fmt.Sprintf("pattern %d is not a workspace-relative F1.8 pattern (not shown)", i), "use a relative path or a directory followed by /**; absolute, .., drive, UNC, stream and NUL forms are refused")
			return PathSet{}
		}
	}
	rules, _ := scope.NormalizePolicy(patterns)
	if rules == nil {
		rules = scope.Rules{}
	}
	return PathSet{Declared: true, Rules: rules}
}

func (r *policyReader) toggle(raw any, key string) Toggle {
	text, _ := raw.(string)
	switch Toggle(text) {
	case ToggleOn, ToggleOff:
		return Toggle(text)
	}
	r.report("E_POLICY_VALUE_INVALID", key, "must be on or off", "write on or off (not true or false)")
	return ""
}

func (r *policyReader) commands(raw any, key string) CommandSet {
	names, ok := stringItems(raw)
	if !ok {
		r.report("E_POLICY_VALUE_INVALID", key, "must be a list of command names or absolute paths", "write a list such as [go, /usr/bin/make]; an empty list allows no command")
		return CommandSet{}
	}
	for i, name := range names {
		if !validPolicyCommand(name) {
			r.report("E_POLICY_COMMAND_INVALID", key, fmt.Sprintf("entry %d is not a command name or an absolute path (not shown)", i), "use a bare name such as go or a clean absolute path; relative paths, .., UNC and drive-relative forms are refused")
			return CommandSet{}
		}
	}
	unique := slices.Compact(slices.Sorted(slices.Values(names)))
	if unique == nil {
		unique = []string{}
	}
	return CommandSet{Declared: true, Names: unique}
}

// unknownKeys reports the keys of mapping not in allowed, naming only those
// that match the identifier grammar.
func (r *policyReader) unknownKeys(mapping map[string]any, prefix string, allowed []string) {
	var unknown []string
	for _, key := range sortedKeys(mapping) {
		if !slices.Contains(allowed, key) {
			unknown = append(unknown, key)
		}
	}
	if len(unknown) == 0 {
		return
	}
	suggestion := "use only " + strings.Join(allowed, ", ")
	if slices.Contains(unknown, "secrets") {
		suggestion += "; a policy cannot grant secrets: assign them per node with secret_env"
	}
	r.report("E_POLICY_KEY_UNKNOWN", prefix, "has unsupported "+describeFields(unknown), suggestion)
}

// validPolicyCommand accepts a bare command name or a clean absolute path
// (POSIX or drive-letter). It refuses relative paths with a separator, parent
// segments, UNC and verbatim forms, alternate data streams, NUL and control
// characters. Resolution and comparison with the launched path are in
// internal/shell (launch.go, F3.9a T5).
func validPolicyCommand(name string) bool {
	if name == "" || strings.TrimSpace(name) != name || !utf8.ValidString(name) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return false
	}
	if !strings.ContainsAny(name, `/\`) {
		return !strings.Contains(name, ":") && name != "." && name != ".."
	}
	return validAbsoluteCommandPath(name)
}

// validAbsoluteCommandPath accepts "/x/y" or "X:\x\y" (either separator)
// without empty segments, UNC, stream, "." or ".." forms.
func validAbsoluteCommandPath(name string) bool {
	rest, ok := strings.CutPrefix(name, "/")
	if !ok {
		rest, ok = cutDrivePrefix(name)
	}
	if !ok || strings.Contains(rest, ":") {
		return false
	}
	// A repeated or trailing separator is an empty component, not a clean path.
	for segment := range strings.SplitSeq(strings.ReplaceAll(rest, `\`, "/"), "/") {
		if segment == "" || segment == ".." || segment == "." {
			return false
		}
	}
	return true
}

// cutDrivePrefix removes "X:\" or "X:/" from an absolute Windows path.
func cutDrivePrefix(name string) (string, bool) {
	if len(name) < 3 || name[1] != ':' || (name[2] != '\\' && name[2] != '/') {
		return "", false
	}
	letter := name[0] | 0x20
	if letter < 'a' || letter > 'z' {
		return "", false
	}
	return name[3:], true
}

func policyMapping(raw any) (map[string]any, bool) {
	switch m := raw.(type) {
	case map[string]any:
		return m, true
	case NodeConfig:
		return m, true
	case PolicyConfig:
		return m, true
	}
	return nil, false
}

func subKey(prefix, key string) string {
	if prefix == "" {
		return key
	}
	return prefix + "." + key
}
