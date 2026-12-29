package graph

import "github.com/Neuvelia/tarmind/internal/fields"

// HumanConfigFields describes the human node configuration validateHumanNodes
// accepts (F2.2, ADR-0017). validateHumanNodes derives its allowed keys from it.
func HumanConfigFields() []fields.Field {
	return []fields.Field{
		{ID: "human.config.prompt", Key: "prompt", Kind: fields.Text, MaxBytes: HumanPromptLimit},
		{ID: "human.config.context_inputs", Key: "context_inputs", Kind: fields.List, MaxItems: humanContextLimit,
			Item: &fields.Field{ID: "human.config.context_inputs.item", Kind: fields.InputName, InputTypes: []string{string(ValueTypeString)}}},
		{ID: "human.config.on_reject", Key: "on_reject", Kind: fields.Enum, Enum: []string{HumanRejectFail, HumanRejectContinue}, Default: HumanRejectFail},
	}
}

// HumanOutputPorts is the one output a human node declares; it cannot be edited.
func HumanOutputPorts() []fields.Port {
	return []fields.Port{{Name: "decision", Type: string(ValueTypeString), Required: true}}
}

// Loop budget bounds (ADR-0014, ADR-0018).
const (
	loopMinAttempts     = 1
	loopMaxAttempts     = 10
	loopDefaultAttempts = 3
)

// LoopFields describes the loop block's own settings; its embedded Gate is
// described by the Gate executor and its bindings by LoopGateKinds' rules.
func LoopFields() []fields.Field {
	return []fields.Field{
		{ID: "loop.max_attempts", Key: "max_attempts", Kind: fields.Int, Default: loopDefaultAttempts,
			Min: fields.IntPtr(loopMinAttempts), Max: fields.IntPtr(loopMaxAttempts)},
		{ID: "loop.baseline", Key: "baseline", Kind: fields.Group, Fields: []fields.Field{
			{ID: "loop.baseline.require", Key: "require", Kind: fields.Enum, Required: true, Enum: []string{BaselineRequireRed}},
			{ID: "loop.baseline.golden_patch", Key: "golden_patch", Kind: fields.String, Format: fields.FormatCleanAbsolutePath},
		}},
	}
}

// LoopProducer reports whether a node type may declare a loop.
func LoopProducer(nodeType string) bool { return nodeType == "agent" || nodeType == "shell" }

// LoopGateKinds lists the embedded Gate kinds a loop of nodeType may select,
// or nil when the type cannot loop. Only an Agent loop may check changed files.
func LoopGateKinds(nodeType string) []string {
	switch nodeType {
	case "shell":
		return []string{"command", "json_predicate", "reported_file_scope", gateKindTestCommand}
	case "agent":
		return []string{"command", "json_predicate", "reported_file_scope", "changed_files_scope", gateKindTestCommand}
	}
	return nil
}

// Timeout bounds in seconds (F3.4, ADR-0028).
const (
	timeoutMinSeconds = 1
	timeoutMaxSeconds = 86400
)

// NodeTimeoutFields describes the node-level timeout_seconds key. A human node
// cannot carry it; it has no default because absent means no limit.
func NodeTimeoutFields() []fields.Field {
	return []fields.Field{
		{ID: "node.timeout_seconds", Key: "timeout_seconds", Kind: fields.Int,
			Min: fields.IntPtr(timeoutMinSeconds), Max: fields.IntPtr(timeoutMaxSeconds)},
	}
}

// RunLimitFields describes the graph-level limits block.
func RunLimitFields() []fields.Field {
	return []fields.Field{
		{ID: "limits.run_timeout_seconds", Key: "run_timeout_seconds", Kind: fields.Int,
			Min: fields.IntPtr(timeoutMinSeconds), Max: fields.IntPtr(timeoutMaxSeconds)},
	}
}

// permissionFields describes one permissions mapping (F3.9 requirement 1);
// prefix makes the ids of a node's policy and of the graph defaults distinct.
func permissionFields(prefix string) []fields.Field {
	toggle := []string{string(ToggleOn), string(ToggleOff)}
	return []fields.Field{
		{ID: prefix + ".paths", Key: policyKeyPaths, Kind: fields.Group, Fields: []fields.Field{
			{ID: prefix + ".paths.write", Key: policyKeyWrite, Kind: fields.PathList,
				Item: &fields.Field{ID: prefix + ".paths.write.item", Kind: fields.String, Format: fields.FormatScopePattern}},
		}},
		{ID: prefix + ".network", Key: policyKeyNetwork, Kind: fields.Enum, Enum: toggle},
		{ID: prefix + ".shell", Key: policyKeyShell, Kind: fields.Enum, Enum: toggle},
		{ID: prefix + ".commands", Key: policyKeyCommands, Kind: fields.List,
			Item: &fields.Field{ID: prefix + ".commands.item", Kind: fields.String, Format: fields.FormatCommand}},
	}
}

// NodePolicyField describes config.policy of Shell and Agent nodes (F3.9a).
// Both executors list it in their ConfigFields and check its value with
// ReadNodePolicy, so the graph package owns its grammar. An absent key
// restricts nothing; what a declared key enforces is F3.9a's decision table
// (internal/app/permissions).
func NodePolicyField() fields.Field {
	return fields.Field{ID: "node.config.policy", Key: policyKey, Kind: fields.Group, Fields: permissionFields("node.config.policy")}
}

// PolicyFields describes the top-level policy block: its mode (default
// audit, Open question 6), the defaults every node inherits and the optional
// F3.9d human_gate_at threshold.
func PolicyFields() []fields.Field {
	return []fields.Field{
		{ID: "policy.mode", Key: policyKeyMode, Kind: fields.Enum, Enum: []string{string(PolicyModeAudit), string(PolicyModeEnforce)}, Default: string(PolicyModeAudit)},
		{ID: "policy.defaults", Key: policyKeyDefaults, Kind: fields.Group, Fields: permissionFields("policy.defaults")},
		{ID: "policy.human_gate_at", Key: policyKeyHumanGateAt, Kind: fields.Enum, Enum: humanGateLevels()},
	}
}
