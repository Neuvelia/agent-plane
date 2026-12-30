package graph

import (
	"errors"
	"fmt"
)

// selectedBinding is one edge or graph input binding that carries a select,
// with the declared types of its two ends (F2.3b, ADR-0040).
type selectedBinding struct {
	pointer  string
	path     string
	location DiagnosticLocation
	fromType ValueType
	toType   ValueType
}

// selectableTarget lists the input types a selected value may be bound to:
// every type a JSON member can have. artifact_ref is never selectable.
var selectableTarget = map[ValueType]bool{
	ValueTypeString:  true,
	ValueTypeNumber:  true,
	ValueTypeBoolean: true,
	ValueTypeJSON:    true,
}

// validateSelect reports every static problem of a select and returns whether
// its types pair, so the target still counts as provided when only the
// pointer text or the schema version is wrong.
func (v *definitionValidator) validateSelect(binding selectedBinding) bool {
	if v.definition.SchemaVersion < SchemaVersionV1 {
		v.error("E_BINDING_SELECT_SCHEMA_VERSION", fmt.Sprintf("%s requires schema_version %d", binding.path, SchemaVersionV1), binding.location, fmt.Sprintf("set schema_version: %d or remove the select", SchemaVersionV1))
	}
	if _, err := ParsePointer(binding.pointer); err != nil {
		v.error("E_BINDING_SELECT_INVALID", fmt.Sprintf("%s is not a JSON Pointer (RFC 6901, at most %d bytes and %d tokens)", binding.path, MaxPointerBytes, MaxPointerTokens), binding.location, `start with "/", separate keys with "/", and write "~0" for "~" and "~1" for "/"`)
	}
	typesPair := true
	if binding.fromType != ValueTypeJSON {
		v.error("E_BINDING_SELECT_SOURCE_TYPE", fmt.Sprintf("%s selects from a source of type %s; only json values can be selected from", binding.path, binding.fromType), binding.location, "bind a json source or remove the select")
		typesPair = false
	}
	if !selectableTarget[binding.toType] {
		v.error("E_BINDING_SELECT_TARGET_TYPE", fmt.Sprintf("%s binds a selected value to an input of type %s", binding.path, binding.toType), binding.location, "bind the selected value to a string, number, boolean or json input")
		typesPair = false
	}
	return typesPair
}

// SelectedInput names one node input whose value is selected from a json
// source by a pointer (F2.3b).
type SelectedInput struct {
	InputID string
	Select  string
}

// SelectedInputs returns the node's inputs bound through a select, sorted by
// input ID. Callers use it to record the value each such input received.
func (p *BindingPlan) SelectedInputs(nodeID string) []SelectedInput {
	if p == nil {
		return nil
	}
	node := p.nodes[nodeID]
	var selected []SelectedInput
	for _, inputID := range sortedKeys(node.bindings) {
		if text := node.bindings[inputID].selectText; text != "" {
			selected = append(selected, SelectedInput{InputID: inputID, Select: text})
		}
	}
	return selected
}

// selectValue applies a binding's pointer to the accepted source value. A
// missing path or a selected type other than the target's is a binding error
// naming the pointer and the observed type; nothing is converted or defaulted.
func (p *BindingPlan) selectValue(binding resolvedBinding, source Value, target ValueType, location DiagnosticLocation) (Value, *Diagnostic) {
	document, ok := source.AsJSON()
	if !ok {
		diagnostic := p.diagnostic("E_BOUND_VALUE_TYPE_MISMATCH", fmt.Sprintf("select %q expects a json source value but received %s", binding.selectText, source.Type()), location, "provide a json source value")
		return Value{}, &diagnostic
	}
	selected, err := binding.selector.Resolve(document)
	if err != nil {
		diagnostic := p.diagnostic("E_BINDING_SELECT_NOT_FOUND", fmt.Sprintf("select %q found no value in the source %s: %s", binding.selectText, binding.sourceDescription(), missDetail(err)), location, "check the pointer against the source value, or make the producer emit the field")
		return Value{}, &diagnostic
	}
	if selected.Type != target {
		diagnostic := p.diagnostic("E_BINDING_SELECT_TYPE_MISMATCH", fmt.Sprintf("select %q on %s found %s but the input expects %s", binding.selectText, binding.sourceDescription(), selected.Type, target), location, "point at a member of the declared input type; values are never converted")
		return Value{}, &diagnostic
	}
	value, err := selected.Value()
	if err != nil {
		diagnostic := p.diagnostic("E_BINDING_SELECT_TYPE_MISMATCH", fmt.Sprintf("select %q on %s found a value that is not a valid %s", binding.selectText, binding.sourceDescription(), target), location, "point at a member of the declared input type")
		return Value{}, &diagnostic
	}
	return value, nil
}

func (b resolvedBinding) sourceDescription() string {
	if b.graphInputID != "" {
		return fmt.Sprintf("graph input %q", ShownName(b.graphInputID))
	}
	return fmt.Sprintf("node output %q", ShownName(b.sourceNodeID+".outputs."+b.sourcePortID))
}

// missDetail names where the pointer stopped and the JSON kind observed there.
// The value itself is never quoted: it is run data and may hold a secret.
func missDetail(err error) string {
	var miss *PointerMissError
	if errors.As(err, &miss) {
		if miss.Reached == "" {
			return "the source value is " + miss.Kind
		}
		return fmt.Sprintf("%q holds %s", miss.Reached, miss.Kind)
	}
	return "the value could not be read"
}
