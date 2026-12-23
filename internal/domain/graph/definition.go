package graph

// SchemaVersion identifies the graph definition contract used by a document.
type SchemaVersion int

// SchemaVersionV0 is the graph definition schema introduced by F0.1.
const SchemaVersionV0 SchemaVersion = 0

// SchemaVersionV1 adds the optional JSON Pointer select on edges and graph
// input bindings (F2.3b, ADR-0040). A graph that uses no select stays valid as
// v0 with an unchanged semantic version.
const SchemaVersionV1 SchemaVersion = 1

// ValueType names a value that may cross a graph or node port.
type ValueType string

const (
	ValueTypeString      ValueType = "string"
	ValueTypeNumber      ValueType = "number"
	ValueTypeBoolean     ValueType = "boolean"
	ValueTypeJSON        ValueType = "json"
	ValueTypeArtifactRef ValueType = "artifact_ref"
)

// Metadata holds non-semantic graph information. Future semantic hashing must
// exclude this field.
type Metadata map[string]any

// NodeConfig holds configuration interpreted by a node-type implementation.
// The graph package preserves this data but does not interpret it.
type NodeConfig map[string]any

type NodeOutputReference string
type NodeInputReference string
type GraphInputReference string

// Definition is the typed representation of a graph definition document.
type Definition struct {
	Units   []string
	Secrets map[string]SecretDefinition

	SchemaVersion      SchemaVersion
	ID                 string
	Name               string
	Metadata           Metadata
	Inputs             map[string]InputDefinition
	Nodes              map[string]NodeDefinition
	Edges              []EdgeDefinition
	GraphInputBindings []GraphInputBindingDefinition
	Outputs            map[string]OutputDefinition
	// Limits is nil when the graph authors none (F3.4); a nil block and an
	// empty one are the same graph.
	Limits *LimitsDefinition
	// Policy is the authored top-level execution policy (F3.9a); nil when the
	// graph declares none, and then it hashes exactly as before F3.9.
	Policy PolicyConfig
}

// LimitsDefinition holds opt-in, semantic run limits (F3.4, ADR-0028).
type LimitsDefinition struct {
	RunTimeoutSeconds *int
}

// InputDefinition declares one input accepted by the graph.
type InputDefinition struct {
	Type     ValueType
	Required bool
}

// NodeDefinition declares one bounded unit of work. Its stable ID is the key
// under Definition.Nodes.
type NodeDefinition struct {
	Type    string
	Loop    *LoopDefinition
	Inputs  map[string]PortDefinition
	Config  NodeConfig
	Outputs map[string]PortDefinition
	// TimeoutSeconds bounds one attempt of the node; nil means no limit.
	TimeoutSeconds *int
}

// PortDefinition declares a typed node input or output.
type PortDefinition struct {
	Type     ValueType
	Required bool
}

// EdgeDefinition maps a node output to a node input. Reference validation is
// deliberately deferred to F0.2.
type EdgeDefinition struct {
	From NodeOutputReference
	To   NodeInputReference
	// Select is an optional RFC 6901 JSON Pointer into a json source value
	// (schema v1, ADR-0040); empty means the whole value crosses the edge.
	Select string
}

// GraphInputBindingDefinition maps a graph input to a node input. Reference
// validation is deliberately deferred to F0.2.
type GraphInputBindingDefinition struct {
	From GraphInputReference
	To   NodeInputReference
	// Select is an optional RFC 6901 JSON Pointer, as on EdgeDefinition.
	Select string
}

// OutputDefinition exposes a node output as a graph output.
type OutputDefinition struct {
	From NodeOutputReference
}

// LoopDefinition checks each candidate before publishing any producer outputs.
type LoopDefinition struct {
	MaxAttempts int
	// Tiers is the optional adapter ladder of an Agent loop (F1.6b); nil means
	// the node's config.adapter runs every attempt.
	Tiers []LoopTier
	// Baseline is the optional run of the Gate before attempt 1 (F1.4c); nil
	// means the producer always starts.
	Baseline *LoopBaseline
	Gate     LoopGateDefinition
	Bindings []LoopBinding
}
type LoopGateDefinition struct {
	Inputs map[string]PortDefinition
	Config NodeConfig
}
type LoopBinding struct {
	From string
	To   string
}

func (l *LoopDefinition) Attempts() int {
	if l.MaxAttempts == 0 {
		return loopDefaultAttempts
	}
	return l.MaxAttempts
}
func (l *LoopDefinition) GateNode() NodeDefinition {
	return NodeDefinition{Type: "gate", Inputs: l.Gate.Inputs, Config: l.Gate.Config}
}
