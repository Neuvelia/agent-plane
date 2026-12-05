package edit

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"
)

// OpsVersion is the version of the operation vocabulary (ADR-0020).
const OpsVersion = 1

// MaxOps bounds one batch (ADR-0021).
const MaxOps = 500

// Position is a canvas position in pixels.
type Position struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// Operation names of ops_version 1 defined by F2.1.
const (
	OpAddNode    = "add_node"
	OpRemoveNode = "remove_node"
	OpRenameNode = "rename_node"
	OpSetName    = "set_name"
	OpSetLayout  = "set_layout"
	OpAddEdge    = "add_edge"
	OpRemoveEdge = "remove_edge"
	OpCanConnect = "can_connect"
)

// Operation names of ops_version 1 added by F2.2 (Node Inspector).
const (
	OpSetConfig   = "set_config"
	OpUnsetConfig = "unset_config"
	OpAddPort     = "add_port"
	OpUpdatePort  = "update_port"
	OpRemovePort  = "remove_port"
	OpSetLoop     = "set_loop"
	OpClearLoop   = "clear_loop"
	OpSetUnits    = "set_units"

	// Targeted loop edits: each changes one part of an existing loop in place.
	OpSetLoopAttempts     = "set_loop_attempts"
	OpSetLoopConfig       = "set_loop_config"
	OpUnsetLoopConfig     = "unset_loop_config"
	OpSetLoopGateInput    = "set_loop_gate_input"
	OpRemoveLoopGateInput = "remove_loop_gate_input"
	OpSetLoopBindings     = "set_loop_bindings"
)

// Operation names of ops_version 1 added by F2.3 (Edge / Data Mapping Editor).
const (
	OpAddGraphInput           = "add_graph_input"
	OpUpdateGraphInput        = "update_graph_input"
	OpRemoveGraphInput        = "remove_graph_input"
	OpAddGraphInputBinding    = "add_graph_input_binding"
	OpRemoveGraphInputBinding = "remove_graph_input_binding"
	OpSetGraphOutput          = "set_graph_output"
	OpRemoveGraphOutput       = "remove_graph_output"
	OpListConnections         = "list_connections"
)

// OpSetEdgeSelect is added by F2.3b (ADR-0040): it sets or clears the JSON
// Pointer select of an existing edge or graph input binding, named by from and
// to as can_connect names them. An empty select clears it.
const OpSetEdgeSelect = "set_edge_select"

// Port directions of the port operations.
const (
	DirectionInput  = "input"
	DirectionOutput = "output"
)

// Op is one editor operation. Which fields apply depends on Op.
type Op struct {
	Op     string              `json:"op"`
	ID     string              `json:"id,omitempty"`
	Type   string              `json:"type,omitempty"`
	NewID  string              `json:"new_id,omitempty"`
	Name   *string             `json:"name,omitempty"`
	From   string              `json:"from,omitempty"`
	To     string              `json:"to,omitempty"`
	Layout *Position           `json:"layout,omitempty"`
	Nodes  map[string]Position `json:"nodes,omitempty"`
	Clear  bool                `json:"clear,omitempty"`

	// F2.2 fields. A port operation names its port in Port because Name is
	// set_name's.
	Node        string          `json:"node,omitempty"`         // the node a config, port or loop operation edits
	Path        []string        `json:"path,omitempty"`         // config keys from the node's config mapping down
	Value       json.RawMessage `json:"value,omitempty"`        // set_config: a JSON scalar, list or object
	Direction   string          `json:"direction,omitempty"`    // input or output
	Port        string          `json:"port,omitempty"`         // the port a port operation edits
	NewPort     string          `json:"new_port,omitempty"`     // update_port: rename the port
	Required    *bool           `json:"required,omitempty"`     // add_port, update_port
	MaxAttempts *int            `json:"max_attempts,omitempty"` // set_loop, set_loop_attempts; absent or null means the default
	Gate        *LoopGate       `json:"gate,omitempty"`         // set_loop
	Bindings    []LoopBinding   `json:"bindings,omitempty"`     // set_loop, set_loop_bindings
	Units       []string        `json:"units,omitempty"`        // set_units; an empty list clears them

	// Select is the F2.3b JSON Pointer of a binding: on add_edge,
	// add_graph_input_binding, can_connect and list_connections it is the
	// select of the connection asked about; on set_edge_select it is the new
	// value, and empty clears it.
	Select *string `json:"select,omitempty"`
}

// selectText is the operation's select, empty when absent.
func (o Op) selectText() string {
	if o.Select == nil {
		return ""
	}
	return *o.Select
}

// takesSelect lists the operations that accept a select.
func (o Op) takesSelect() bool {
	switch o.Op {
	case OpAddEdge, OpAddGraphInputBinding, OpCanConnect, OpListConnections, OpSetEdgeSelect:
		return true
	}
	return false
}

// LoopGate is the embedded Gate of set_loop.
type LoopGate struct {
	Inputs map[string]PortSpec `json:"inputs,omitempty"`
	Config json.RawMessage     `json:"config"`
}

// PortSpec declares a port of a loop's embedded Gate.
type PortSpec struct {
	Type     string `json:"type"`
	Required bool   `json:"required,omitempty"`
}

// LoopBinding feeds a loop's Gate input from the candidate's output or the
// node's input.
type LoopBinding struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// presentation operations never change the semantic version.
func (o Op) presentation() bool { return o.Op == OpSetName || o.Op == OpSetLayout }

func (o Op) query() bool { return o.Op == OpCanConnect || o.Op == OpListConnections }

// Decode parses a JSON array of operations strictly: unknown fields and unknown
// operations are errors, and each operation's required fields are checked.
func Decode(data []byte) ([]Op, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var ops []Op
	if err := dec.Decode(&ops); err != nil {
		return nil, fail(CodeInvalidOp, "operations are not a valid JSON array of operation objects: "+err.Error(), "send [{\"op\": ...}, ...]")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fail(CodeInvalidOp, "operations must be exactly one JSON array", "")
	}
	if len(ops) > MaxOps {
		return nil, fail(CodeTooManyOps, fmt.Sprintf("a batch may hold at most %d operations, got %d", MaxOps, len(ops)), "split the batch")
	}
	for i, op := range ops {
		if err := op.check(); err != nil {
			err.OpIndex = i
			return nil, err
		}
	}
	return ops, nil
}

func (o Op) check() *Error {
	need := func(cond bool, what string) *Error {
		if cond {
			return nil
		}
		return &Error{Code: CodeInvalidOp, Message: fmt.Sprintf("%s requires %s", o.Op, what), OpIndex: -1}
	}
	if o.Select != nil && !o.takesSelect() {
		return &Error{Code: CodeInvalidOp, Message: fmt.Sprintf("%s does not take select", o.Op), OpIndex: -1, Suggestion: "select applies to add_edge, add_graph_input_binding, can_connect, list_connections and set_edge_select"}
	}
	switch o.Op {
	case OpAddNode:
		return firstErr(need(o.ID != "", "id"), need(o.Type != "", "type"))
	case OpRemoveNode:
		return need(o.ID != "", "id")
	case OpRenameNode:
		return firstErr(need(o.ID != "", "id"), need(o.NewID != "", "new_id"))
	case OpSetName:
		return need(o.Name != nil, "name (use an empty string to clear it)")
	case OpSetLayout:
		return need(o.Clear != (len(o.Nodes) > 0), "exactly one of nodes or clear")
	case OpAddEdge, OpRemoveEdge, OpCanConnect:
		return firstErr(need(o.From != "", "from"), need(o.To != "", "to"))
	case OpSetConfig:
		return firstErr(need(o.Node != "", "node"), need(validPath(o.Path), "a path of non-empty keys"), need(len(o.Value) > 0, "value"))
	case OpUnsetConfig:
		return firstErr(need(o.Node != "", "node"), need(validPath(o.Path), "a path of non-empty keys"))
	case OpAddPort:
		return firstErr(o.portCheck(need), need(o.Type != "", "type"))
	case OpUpdatePort:
		return firstErr(o.portCheck(need), need(o.NewPort != "" || o.Type != "" || o.Required != nil, "at least one of new_port, type or required"))
	case OpRemovePort:
		return o.portCheck(need)
	case OpSetLoop:
		return firstErr(need(o.Node != "", "node"), need(o.Gate != nil && len(o.Gate.Config) > 0, "gate with config"))
	case OpClearLoop:
		return need(o.Node != "", "node")
	case OpSetUnits:
		return need(o.Units != nil, "units (use an empty list to clear them)")
	case OpSetLoopAttempts:
		return need(o.Node != "", "node")
	case OpSetLoopConfig:
		return firstErr(need(o.Node != "", "node"), need(validPath(o.Path), "a path of non-empty keys"), need(len(o.Value) > 0, "value"))
	case OpUnsetLoopConfig:
		return firstErr(need(o.Node != "", "node"), need(validPath(o.Path), "a path of non-empty keys"))
	case OpSetLoopGateInput:
		return firstErr(need(o.Node != "", "node"), need(o.Port != "", "port"), need(o.Type != "", "type"))
	case OpRemoveLoopGateInput:
		return firstErr(need(o.Node != "", "node"), need(o.Port != "", "port"))
	case OpSetLoopBindings:
		return firstErr(need(o.Node != "", "node"), need(o.Bindings != nil, "bindings"))
	case OpAddGraphInput:
		return firstErr(need(o.ID != "", "id"), need(o.Type != "", "type"))
	case OpUpdateGraphInput:
		return firstErr(need(o.ID != "", "id"), need(o.NewID != "" || o.Type != "" || o.Required != nil, "at least one of new_id, type or required"))
	case OpRemoveGraphInput, OpRemoveGraphOutput:
		return need(o.ID != "", "id")
	case OpAddGraphInputBinding, OpRemoveGraphInputBinding:
		return firstErr(need(o.From != "", "from"), need(o.To != "", "to"))
	case OpSetGraphOutput:
		return firstErr(need(o.ID != "", "id"), need(o.From != "", "from"))
	case OpListConnections:
		return need((o.From != "") != (o.To != ""), "exactly one of from or to")
	case OpSetEdgeSelect:
		return firstErr(need(o.From != "", "from"), need(o.To != "", "to"), need(o.Select != nil, "select (use an empty string to clear it)"))
	default:
		return &Error{Code: CodeUnknownOp, Message: fmt.Sprintf("unknown operation %q", o.Op), OpIndex: -1, Suggestion: "operations of ops_version 1: " + strings.Join(opNames, ", ")}
	}
}

// opNames lists the operations of ops_version 1, for the unknown-operation hint.
var opNames = []string{OpAddNode, OpRemoveNode, OpRenameNode, OpSetName, OpSetLayout, OpAddEdge, OpRemoveEdge, OpCanConnect,
	OpSetConfig, OpUnsetConfig, OpAddPort, OpUpdatePort, OpRemovePort, OpSetLoop, OpClearLoop, OpSetUnits,
	OpSetLoopAttempts, OpSetLoopConfig, OpUnsetLoopConfig, OpSetLoopGateInput, OpRemoveLoopGateInput, OpSetLoopBindings,
	OpAddGraphInput, OpUpdateGraphInput, OpRemoveGraphInput, OpAddGraphInputBinding, OpRemoveGraphInputBinding,
	OpSetGraphOutput, OpRemoveGraphOutput, OpListConnections, OpSetEdgeSelect}

func (o Op) portCheck(need func(bool, string) *Error) *Error {
	return firstErr(need(o.Node != "", "node"), need(o.Direction == DirectionInput || o.Direction == DirectionOutput, "direction input or output"), need(o.Port != "", "port"))
}

// maxPathDepth bounds a config path; deeper config is edited as text.
const maxPathDepth = 16

func validPath(path []string) bool {
	if len(path) == 0 || len(path) > maxPathDepth {
		return false
	}
	for _, k := range path {
		if k == "" {
			return false
		}
	}
	return true
}

func firstErr(errs ...*Error) *Error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

// round turns a canvas coordinate into the integer that is stored.
func (p Position) round() (int, int, bool) {
	const limit = 100000
	if math.IsNaN(p.X) || math.IsNaN(p.Y) || math.IsInf(p.X, 0) || math.IsInf(p.Y, 0) {
		return 0, 0, false
	}
	x, y := int(math.Round(p.X)), int(math.Round(p.Y))
	if x < -limit || x > limit || y < -limit || y > limit {
		return 0, 0, false
	}
	return x, y, true
}
