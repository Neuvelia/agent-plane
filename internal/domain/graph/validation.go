package graph

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Severity classifies whether a diagnostic blocks graph execution.
type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

// DiagnosticLocation identifies the definition element associated with a
// diagnostic. F0.1 parsing does not retain YAML source positions, so Path is
// the stable location available to callers in schema v0.
type DiagnosticLocation struct {
	NodeID                 string `json:"node_id,omitempty"`
	EdgeIndex              *int   `json:"edge_index,omitempty"`
	GraphInputBindingIndex *int   `json:"graph_input_binding_index,omitempty"`
	Path                   string `json:"path,omitempty"`
}

// Diagnostic is one machine-readable validation finding.
type Diagnostic struct {
	Severity   Severity           `json:"severity"`
	Code       string             `json:"code"`
	Message    string             `json:"message"`
	GraphID    string             `json:"graph_id,omitempty"`
	Location   DiagnosticLocation `json:"location,omitempty"`
	Suggestion string             `json:"suggestion,omitempty"`
}

// ValidationResult holds machine-readable definition or value diagnostics.
// Warnings are retained even when there are blocking errors.
type ValidationResult struct {
	Diagnostics []Diagnostic `json:"diagnostics"`
}

// Valid reports whether the result contains no blocking diagnostics.
func (r ValidationResult) Valid() bool {
	return !r.HasErrors()
}

// HasErrors reports whether the result contains a blocking diagnostic.
func (r ValidationResult) HasErrors() bool {
	for _, diagnostic := range r.Diagnostics {
		if diagnostic.Severity == SeverityError {
			return true
		}
	}
	return false
}

// Validate performs deterministic, side-effect-free semantic validation of a
// parsed graph definition. Structural YAML decoding remains the responsibility
// of Parse.
func Validate(definition *Definition) ValidationResult {
	validator := definitionValidator{definition: definition, usedOutputs: make(map[portKey]bool)}
	if definition == nil {
		validator.error("E_DEFINITION_NIL", "graph definition is nil", DiagnosticLocation{}, "provide a parsed graph definition")
		return validator.result()
	}

	validator.validateDefinition()
	validator.validateLoops()
	validator.validateHumanNodes()
	validator.validateLoopOnlyGateKinds()
	validator.validateTimeouts()
	validator.validateUnits()
	validator.validateSecrets()
	validator.validatePolicy()
	validator.validateEdges()
	validator.validateSecretFlowToAgent()
	validator.validateGraphInputBindings()
	validator.validateGraphOutputs()
	validator.validateRequiredInputs()
	validator.validateCycles()
	validator.validateHumanGateThreshold()
	validator.validateUnusedOutputs()
	return validator.result()
}

type definitionValidator struct {
	definition   *Definition
	diagnostics  []Diagnostic
	providers    map[portKey]int
	dependencies []dependency
	usedOutputs  map[portKey]bool
	nodeIDs      []string
}

type dependency struct {
	from      string
	to        string
	edgeIndex int
}

type nodeOutputReference struct {
	nodeID string
	portID string
}

type nodeInputReference struct {
	nodeID string
	portID string
}

func (v *definitionValidator) validateDefinition() {
	if v.definition.ID == "" {
		v.error("E_GRAPH_ID_REQUIRED", "graph id is required", DiagnosticLocation{Path: "id"}, "set a stable graph id")
	} else if !validIdentifier(v.definition.ID) {
		v.error("E_GRAPH_ID_INVALID", "graph id is invalid", DiagnosticLocation{Path: "id"}, "use lowercase letters, digits, hyphens, and underscores")
	}

	v.requireCollection(v.definition.Inputs != nil, "inputs")
	v.requireCollection(v.definition.Nodes != nil, "nodes")
	v.requireCollection(v.definition.Edges != nil, "edges")
	v.requireCollection(v.definition.Outputs != nil, "outputs")

	for _, inputID := range sortedInputIDs(v.definition.Inputs) {
		input := v.definition.Inputs[inputID]
		v.validateIdentifier(inputID, mapPath("inputs", inputID), "graph input", "")
		v.validateValueType(input.Type, fieldPath("inputs", inputID, "type"), "")
	}

	for _, nodeID := range v.sortedNodes() {
		node := v.definition.Nodes[nodeID]
		nodePath := mapPath("nodes", nodeID)
		v.validateIdentifier(nodeID, nodePath, "node id", nodeID)
		v.validateNodeIDLength(nodeID)
		if node.Type == "" {
			v.error("E_NODE_TYPE_REQUIRED", fmt.Sprintf("node %s is missing required type", quotedKey(nodeID)), DiagnosticLocation{NodeID: nodeID, Path: nodePath + ".type"}, "set the node type")
		}
		for _, inputID := range sortedPortIDs(node.Inputs) {
			port := node.Inputs[inputID]
			v.validateIdentifier(inputID, mapPath(nodePath+".inputs", inputID), "node input", nodeID)
			v.validateValueType(port.Type, fieldPath(nodePath+".inputs", inputID, "type"), nodeID)
		}
		for _, outputID := range sortedPortIDs(node.Outputs) {
			port := node.Outputs[outputID]
			v.validateIdentifier(outputID, mapPath(nodePath+".outputs", outputID), "node output", nodeID)
			v.validateValueType(port.Type, fieldPath(nodePath+".outputs", outputID, "type"), nodeID)
		}
	}

	for _, outputID := range sortedOutputIDs(v.definition.Outputs) {
		v.validateIdentifier(outputID, mapPath("outputs", outputID), "graph output", "")
	}
}

func (v *definitionValidator) requireCollection(present bool, name string) {
	if !present {
		v.error("E_GRAPH_FIELD_REQUIRED", fmt.Sprintf("graph is missing required %q collection", name), DiagnosticLocation{Path: name}, "declare the collection, using an empty mapping or list when appropriate")
	}
}

func (v *definitionValidator) validateIdentifier(identifier, path, kind, nodeID string) {
	if validIdentifier(identifier) {
		return
	}
	v.error("E_IDENTIFIER_INVALID", fmt.Sprintf("%s %s does not match the identifier grammar", kind, InvalidIdentifierText), DiagnosticLocation{NodeID: nodeID, Path: path}, "use lowercase letters, digits, hyphens, and underscores")
}

func (v *definitionValidator) validateValueType(valueType ValueType, path, nodeID string) {
	if supportedValueType(valueType) {
		return
	}
	v.error("E_VALUE_TYPE_INVALID", fmt.Sprintf("value type %s is not supported", quotedKey(string(valueType))), DiagnosticLocation{NodeID: nodeID, Path: path}, "use string, number, boolean, json, or artifact_ref")
}

func (v *definitionValidator) validateEdges() {
	for edgeIndex, edge := range v.definition.Edges {
		if v.validateSoundEdge(edgeIndex, edge) {
			continue
		}
		fromPath := fmt.Sprintf("edges[%d].from", edgeIndex)
		toPath := fmt.Sprintf("edges[%d].to", edgeIndex)
		from, fromValid := v.parseNodeOutputReference(string(edge.From), fromPath, edgeIndex, "E_EDGE_SOURCE_REFERENCE_INVALID")
		to, toValid := v.parseNodeInputReference(string(edge.To), toPath, edgeIndex, "E_EDGE_TARGET_REFERENCE_INVALID")

		fromPort, sourceValid := v.resolveNodeOutput(from, fromValid, edgeIndex, fromPath, "E_EDGE_SOURCE")
		toPort, targetValid := v.resolveNodeInput(to, toValid, edgeIndex, toPath, "E_EDGE_TARGET")
		if sourceValid && targetValid {
			v.acceptEdge(edgeIndex, edge, resolvedEdge{from: from, to: to, fromPort: fromPort, toPort: toPort})
		}
	}
}

func (v *definitionValidator) validateGraphInputBindings() {
	for bindingIndex, binding := range v.definition.GraphInputBindings {
		fromPath := fmt.Sprintf("graph_input_bindings[%d].from", bindingIndex)
		toPath := fmt.Sprintf("graph_input_bindings[%d].to", bindingIndex)
		inputID, inputValid := v.parseGraphInputReference(string(binding.From), fromPath, bindingIndex)
		to, toValid := v.parseNodeInputReferenceForBinding(string(binding.To), toPath, bindingIndex)

		input, sourceValid := v.definition.Inputs[inputID]
		if inputValid {
			if _, ok := v.definition.Inputs[inputID]; !ok {
				v.error("E_GRAPH_INPUT_NOT_FOUND", fmt.Sprintf("graph input %q does not exist", ShownName(inputID)), bindingLocation(bindingIndex, fromPath), "declare the graph input or update the binding")
				sourceValid = false
			}
		}

		toPort, targetValid := v.resolveNodeInputForBinding(to, toValid, bindingIndex, toPath)
		if sourceValid && targetValid && supportedValueType(input.Type) && supportedValueType(toPort.Type) {
			selectPath := fmt.Sprintf("graph_input_bindings[%d].select", bindingIndex)
			switch {
			case binding.Select != "":
				if v.validateSelect(selectedBinding{pointer: binding.Select, path: selectPath, location: bindingLocation(bindingIndex, selectPath), fromType: input.Type, toType: toPort.Type}) {
					v.addProvider(to.nodeID, to.portID, bindingLocation(bindingIndex, toPath))
				}
			case input.Type != toPort.Type:
				v.error("E_BINDING_TYPE_MISMATCH", fmt.Sprintf("graph input binding binds %q (%s) to %q (%s)", ShownName(string(binding.From)), input.Type, ShownName(string(binding.To)), toPort.Type), bindingLocation(bindingIndex, fmt.Sprintf("graph_input_bindings[%d]", bindingIndex)), "bind ports with the same declared type")
			default:
				v.addProvider(to.nodeID, to.portID, bindingLocation(bindingIndex, toPath))
			}
		}
	}
}

func (v *definitionValidator) validateGraphOutputs() {
	for _, outputID := range sortedOutputIDs(v.definition.Outputs) {
		output := v.definition.Outputs[outputID]
		path := fieldPath("outputs", outputID, "from")
		from, valid := v.parseNodeOutputReference(string(output.From), path, -1, "E_GRAPH_OUTPUT_REFERENCE_INVALID")
		if !valid {
			continue
		}
		node, ok := v.definition.Nodes[from.nodeID]
		if !ok {
			v.error("E_GRAPH_OUTPUT_SOURCE_NODE_NOT_FOUND", fmt.Sprintf("graph output %s references missing node %q", quotedKey(outputID), ShownName(from.nodeID)), DiagnosticLocation{Path: path}, "declare the node or update the graph output")
			continue
		}
		if _, ok := node.Outputs[from.portID]; !ok {
			v.error("E_GRAPH_OUTPUT_SOURCE_OUTPUT_NOT_FOUND", fmt.Sprintf("graph output %s references missing output %q on node %q", quotedKey(outputID), ShownName(from.portID), ShownName(from.nodeID)), DiagnosticLocation{NodeID: from.nodeID, Path: path}, "declare the node output or update the graph output")
		} else {
			v.usedOutputs[outputKey(from.nodeID, from.portID)] = true
		}
	}
}

func (v *definitionValidator) validateRequiredInputs() {
	for _, nodeID := range v.sortedNodes() {
		node := v.definition.Nodes[nodeID]
		for _, inputID := range sortedPortIDs(node.Inputs) {
			if !node.Inputs[inputID].Required || v.providers[inputKey(nodeID, inputID)] > 0 {
				continue
			}
			path := mapPath(mapPath("nodes", nodeID)+".inputs", inputID)
			v.error("E_REQUIRED_INPUT_UNBOUND", fmt.Sprintf("required input %s on node %s has no valid binding", quotedKey(inputID), quotedKey(nodeID)), DiagnosticLocation{NodeID: nodeID, Path: path}, "add one compatible edge or graph input binding")
		}
	}
}

func (v *definitionValidator) validateCycles() {
	adjacency := make(map[string][]dependency, len(v.definition.Nodes))
	for _, nodeID := range v.sortedNodes() {
		adjacency[nodeID] = nil
	}
	for _, dependency := range v.dependencies {
		adjacency[dependency.from] = append(adjacency[dependency.from], dependency)
	}
	for nodeID := range adjacency {
		slices.SortFunc(adjacency[nodeID], func(a, b dependency) int { return a.edgeIndex - b.edgeIndex })
	}

	state := make(map[string]uint8, len(adjacency))
	stack := make([]string, 0, len(adjacency))
	positions := make(map[string]int, len(adjacency))
	var visit func(string)
	visit = func(nodeID string) {
		state[nodeID] = 1
		positions[nodeID] = len(stack)
		stack = append(stack, nodeID)
		for _, dependency := range adjacency[nodeID] {
			switch state[dependency.to] {
			case 0:
				visit(dependency.to)
			case 1:
				cycle := append([]string(nil), stack[positions[dependency.to]:]...)
				cycle = append(cycle, dependency.to)
				path := fmt.Sprintf("edges[%d]", dependency.edgeIndex)
				v.error("E_GRAPH_CYCLE", fmt.Sprintf("graph contains cycle: %s", shownChain(cycle)), edgeLocation(dependency.edgeIndex, path), "remove a dependency from the cycle")
			}
		}
		stack = stack[:len(stack)-1]
		delete(positions, nodeID)
		state[nodeID] = 2
	}

	for _, nodeID := range v.sortedNodes() {
		if state[nodeID] == 0 {
			visit(nodeID)
		}
	}
}

func (v *definitionValidator) validateUnusedOutputs() {
	for _, nodeID := range v.sortedNodes() {
		for _, outputID := range sortedPortIDs(v.definition.Nodes[nodeID].Outputs) {
			if v.usedOutputs[outputKey(nodeID, outputID)] {
				continue
			}
			path := mapPath(mapPath("nodes", nodeID)+".outputs", outputID)
			v.warning("W_DECLARED_OUTPUT_UNUSED", fmt.Sprintf("output %s on node %s is not consumed", quotedKey(outputID), quotedKey(nodeID)), DiagnosticLocation{NodeID: nodeID, Path: path}, "remove the output or bind it to an edge or graph output")
		}
	}
}

func (v *definitionValidator) parseNodeOutputReference(reference, path string, edgeIndex int, code string) (nodeOutputReference, bool) {
	parsed, ok := parseNodeOutputReference(reference)
	if !ok {
		v.error(code, "the reference is not a valid node output reference", edgeLocation(edgeIndex, path), "use NODE.outputs.PORT")
	}
	return parsed, ok
}

func (v *definitionValidator) parseNodeInputReference(reference, path string, edgeIndex int, code string) (nodeInputReference, bool) {
	parsed, ok := parseNodeInputReference(reference)
	if !ok {
		v.error(code, "the reference is not a valid node input reference", edgeLocation(edgeIndex, path), "use NODE.inputs.PORT")
	}
	return parsed, ok
}

func (v *definitionValidator) parseNodeInputReferenceForBinding(reference, path string, bindingIndex int) (nodeInputReference, bool) {
	parsed, ok := parseNodeInputReference(reference)
	if !ok {
		v.error("E_GRAPH_INPUT_TARGET_REFERENCE_INVALID", "the reference is not a valid node input reference", bindingLocation(bindingIndex, path), "use NODE.inputs.PORT")
	}
	return parsed, ok
}

func (v *definitionValidator) parseGraphInputReference(reference, path string, bindingIndex int) (string, bool) {
	inputID, ok := parseGraphInputReference(reference)
	if ok {
		return inputID, true
	}
	v.error("E_GRAPH_INPUT_REFERENCE_INVALID", "the reference is not a valid graph input reference", bindingLocation(bindingIndex, path), "use inputs.INPUT")
	return "", false
}

func (v *definitionValidator) resolveNodeOutput(reference nodeOutputReference, referenceValid bool, edgeIndex int, path, codePrefix string) (PortDefinition, bool) {
	if !referenceValid {
		return PortDefinition{}, false
	}
	node, ok := v.definition.Nodes[reference.nodeID]
	if !ok {
		v.error(codePrefix+"_NODE_NOT_FOUND", fmt.Sprintf("reference %q uses missing node %q", ShownName(reference.nodeID+".outputs."+reference.portID), ShownName(reference.nodeID)), edgeLocation(edgeIndex, path), "declare the node or update the reference")
		return PortDefinition{}, false
	}
	port, ok := node.Outputs[reference.portID]
	if !ok {
		v.error(codePrefix+"_OUTPUT_NOT_FOUND", fmt.Sprintf("output %q does not exist on node %q", ShownName(reference.portID), ShownName(reference.nodeID)), DiagnosticLocation{NodeID: reference.nodeID, EdgeIndex: intPointer(edgeIndex), Path: path}, "declare the output or update the reference")
		return PortDefinition{}, false
	}
	return port, true
}

func (v *definitionValidator) resolveNodeInput(reference nodeInputReference, referenceValid bool, edgeIndex int, path, codePrefix string) (PortDefinition, bool) {
	if !referenceValid {
		return PortDefinition{}, false
	}
	node, ok := v.definition.Nodes[reference.nodeID]
	if !ok {
		v.error(codePrefix+"_NODE_NOT_FOUND", fmt.Sprintf("reference %q uses missing node %q", ShownName(reference.nodeID+".inputs."+reference.portID), ShownName(reference.nodeID)), edgeLocation(edgeIndex, path), "declare the node or update the reference")
		return PortDefinition{}, false
	}
	port, ok := node.Inputs[reference.portID]
	if !ok {
		v.error(codePrefix+"_INPUT_NOT_FOUND", fmt.Sprintf("input %q does not exist on node %q", ShownName(reference.portID), ShownName(reference.nodeID)), DiagnosticLocation{NodeID: reference.nodeID, EdgeIndex: intPointer(edgeIndex), Path: path}, "declare the input or update the reference")
		return PortDefinition{}, false
	}
	return port, true
}

func (v *definitionValidator) resolveNodeInputForBinding(reference nodeInputReference, referenceValid bool, bindingIndex int, path string) (PortDefinition, bool) {
	if !referenceValid {
		return PortDefinition{}, false
	}
	node, ok := v.definition.Nodes[reference.nodeID]
	if !ok {
		v.error("E_GRAPH_INPUT_TARGET_NODE_NOT_FOUND", fmt.Sprintf("node %q does not exist", ShownName(reference.nodeID)), bindingLocation(bindingIndex, path), "declare the node or update the binding")
		return PortDefinition{}, false
	}
	port, ok := node.Inputs[reference.portID]
	if !ok {
		v.error("E_GRAPH_INPUT_TARGET_INPUT_NOT_FOUND", fmt.Sprintf("input %q does not exist on node %q", ShownName(reference.portID), ShownName(reference.nodeID)), DiagnosticLocation{NodeID: reference.nodeID, GraphInputBindingIndex: intPointer(bindingIndex), Path: path}, "declare the input or update the binding")
		return PortDefinition{}, false
	}
	return port, true
}

func (v *definitionValidator) addProvider(nodeID, inputID string, location DiagnosticLocation) {
	if v.countProvider(nodeID, inputID) {
		v.reportMultipleProviders(nodeID, inputID, location)
	}
}

// countProvider records one more provider of the input and reports whether it
// now has more than one.
func (v *definitionValidator) countProvider(nodeID, inputID string) bool {
	if v.providers == nil {
		v.providers = make(map[portKey]int)
	}
	key := inputKey(nodeID, inputID)
	v.providers[key]++
	return v.providers[key] > 1
}

// reportMultipleProviders keeps only the index fields of location: the path is
// always the input's own.
func (v *definitionValidator) reportMultipleProviders(nodeID, inputID string, location DiagnosticLocation) {
	location.NodeID = nodeID
	location.Path = mapPath(mapPath("nodes", nodeID)+".inputs", inputID)
	v.error("E_INPUT_MULTIPLE_PROVIDERS", fmt.Sprintf("input %s on node %s has multiple providers", quotedKey(inputID), quotedKey(nodeID)), location, "bind exactly one source to this input")
}

func (v *definitionValidator) error(code, message string, location DiagnosticLocation, suggestion string) {
	v.diagnostics = append(v.diagnostics, Diagnostic{Severity: SeverityError, Code: code, Message: message, GraphID: v.graphID(), Location: safeLocation(location), Suggestion: suggestion})
}

func (v *definitionValidator) warning(code, message string, location DiagnosticLocation, suggestion string) {
	v.diagnostics = append(v.diagnostics, Diagnostic{Severity: SeverityWarning, Code: code, Message: message, GraphID: v.graphID(), Location: safeLocation(location), Suggestion: suggestion})
}

func (v *definitionValidator) graphID() string {
	if v.definition == nil || !validIdentifier(v.definition.ID) {
		return ""
	}
	return ShownName(v.definition.ID)
}

func (v *definitionValidator) result() ValidationResult {
	return sortedValidationResult(v.diagnostics)
}

func sortedValidationResult(diagnostics []Diagnostic) ValidationResult {
	sort.SliceStable(diagnostics, func(i, j int) bool {
		left, right := diagnostics[i], diagnostics[j]
		if left.Severity != right.Severity {
			return left.Severity < right.Severity
		}
		if left.Location.Path != right.Location.Path {
			return left.Location.Path < right.Location.Path
		}
		return left.Code < right.Code
	})
	return ValidationResult{Diagnostics: diagnostics}
}

func parseNodeOutputReference(reference string) (nodeOutputReference, bool) {
	node, kind, port, ok := splitReference(reference)
	if !ok || kind != "outputs" || !validIdentifier(node) || !validIdentifier(port) {
		return nodeOutputReference{}, false
	}
	return nodeOutputReference{nodeID: node, portID: port}, true
}

func parseNodeInputReference(reference string) (nodeInputReference, bool) {
	node, kind, port, ok := splitReference(reference)
	if !ok || kind != "inputs" || !validIdentifier(node) || !validIdentifier(port) {
		return nodeInputReference{}, false
	}
	return nodeInputReference{nodeID: node, portID: port}, true
}

func parseGraphInputReference(reference string) (string, bool) {
	parts := strings.Split(reference, ".")
	if len(parts) == 2 && parts[0] == "inputs" && validIdentifier(parts[1]) {
		return parts[1], true
	}
	return "", false
}

// ValidIdentifier reports whether identifier follows the graph identifier
// grammar (docs/graph-spec.md): a lowercase letter, then lowercase letters,
// digits, hyphens or underscores. Editors use it to refuse ids the validator would.
func ValidIdentifier(identifier string) bool { return validIdentifier(identifier) }

func validIdentifier(identifier string) bool {
	if identifier == "" || identifier[0] < 'a' || identifier[0] > 'z' {
		return false
	}
	for _, character := range identifier[1:] {
		if (character < 'a' || character > 'z') && (character < '0' || character > '9') && character != '-' && character != '_' {
			return false
		}
	}
	return true
}

func supportedValueType(valueType ValueType) bool {
	switch valueType {
	case ValueTypeString, ValueTypeNumber, ValueTypeBoolean, ValueTypeJSON, ValueTypeArtifactRef:
		return true
	default:
		return false
	}
}

func sortedInputIDs(inputs map[string]InputDefinition) []string {
	return sortedKeys(inputs)
}

func sortedNodeIDs(nodes map[string]NodeDefinition) []string {
	return sortedKeys(nodes)
}

func sortedPortIDs(ports map[string]PortDefinition) []string {
	return sortedKeys(ports)
}

func sortedOutputIDs(outputs map[string]OutputDefinition) []string {
	return sortedKeys(outputs)
}

func sortedKeys[T any](values map[string]T) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func inputKey(nodeID, inputID string) portKey {
	return portKey{nodeID: nodeID, portID: inputID}
}

func outputKey(nodeID, outputID string) portKey {
	return portKey{nodeID: nodeID, portID: outputID}
}

func edgeLocation(edgeIndex int, path string) DiagnosticLocation {
	if edgeIndex < 0 {
		return DiagnosticLocation{Path: path}
	}
	return DiagnosticLocation{EdgeIndex: intPointer(edgeIndex), Path: path}
}

func bindingLocation(bindingIndex int, path string) DiagnosticLocation {
	return DiagnosticLocation{GraphInputBindingIndex: intPointer(bindingIndex), Path: path}
}

func intPointer(value int) *int {
	return &value
}

func (v *definitionValidator) validateUnits() {
	if v.definition.Units == nil {
		return
	}
	seen := map[string]bool{}
	if len(v.definition.Units) == 0 {
		v.error("E_UNIT_INVALID", "units must be a nonempty set of loop Agent or loop Shell node IDs", DiagnosticLocation{Path: "units"}, "omit units or enroll loop Agent or loop Shell nodes")
	}
	for i, id := range v.definition.Units {
		n, ok := v.definition.Nodes[id]
		if len(id) > 256 {
			v.error("E_UNIT_INVALID", "enrolled unit/node ID exceeds 256 UTF-8 bytes", DiagnosticLocation{NodeID: id, Path: fmt.Sprintf("units[%d]", i)}, "use an enrolled node ID of at most 256 UTF-8 bytes")
			continue
		}
		if id == "" || !ok || seen[id] || !LoopProducer(n.Type) || n.Loop == nil {
			v.error("E_UNIT_INVALID", fmt.Sprintf("unit %s must uniquely reference an existing loop Agent or loop Shell node", quotedKey(id)), DiagnosticLocation{NodeID: id, Path: fmt.Sprintf("units[%d]", i)}, "use each loop Agent or loop Shell node ID at most once")
		}
		seen[id] = true
	}
}
