package edit

import (
	"fmt"
	"strconv"

	"github.com/Neuvelia/tarmind/internal/domain/graph"

	"go.yaml.in/yaml/v3"
)

// bindingNode is the YAML item of a new edge or graph input binding; select is
// written only when the operation carries one, so a v0 graph keeps its shape.
func bindingNode(flow bool, op Op) *yaml.Node {
	pairs := []*yaml.Node{str("from"), str(op.From), str("to"), str(op.To)}
	if pointer := op.selectText(); pointer != "" {
		pairs = append(pairs, str("select"), str(pointer))
	}
	return mapNode(flow, pairs...)
}

// usesSelect reports whether any edge or graph input binding carries a select.
func usesSelect(definition *graph.Definition) bool {
	for _, edge := range definition.Edges {
		if edge.Select != "" {
			return true
		}
	}
	for _, binding := range definition.GraphInputBindings {
		if binding.Select != "" {
			return true
		}
	}
	return false
}

// syncSchemaVersion keeps schema_version at the lowest version the graph needs
// (ADR-0040): an edit that adds the first select raises a v0 graph to v1, and
// one that removes the last select returns it to v0, so its semantic version
// is the one it had before. A hand-written v1 graph without select is left as
// it is: only an edit that removed a select lowers the version.
func (s *session) syncSchemaVersion(selectedBefore bool) *Error {
	selectedNow := usesSelect(s.want)
	switch {
	case selectedNow && s.want.SchemaVersion == graph.SchemaVersionV0:
		return s.setSchemaVersion(graph.SchemaVersionV1)
	case selectedBefore && !selectedNow && s.want.SchemaVersion == graph.SchemaVersionV1:
		return s.setSchemaVersion(graph.SchemaVersionV0)
	}
	return nil
}

func (s *session) setSchemaVersion(version graph.SchemaVersion) *Error {
	node, _ := get(s.top, "schema_version")
	if node == nil || node.Kind != yaml.ScalarNode {
		return fail(CodeParse, "schema_version is not a plain number in the file", "fix the YAML text")
	}
	node.Tag, node.Value = "!!int", strconv.Itoa(int(version))
	s.want.SchemaVersion = version
	return nil
}

// setEdgeSelect sets or clears the select of one existing edge or graph input
// binding. The validator judges the result exactly as can_connect judges a new
// connection, so a pointer that is not valid, a source that is not json, or a
// clear that leaves mismatched types is refused with the validator's reason.
func (s *session) setEdgeSelect(op Op) *Error {
	pointer := op.selectText()
	graphInput := parseGraphInputRef(op.From)
	after, found := s.selectAfter(op.From, op.To, pointer)
	if !found {
		code := CodeEdgeNotFound
		if graphInput {
			code = CodeBindingNotFound
		}
		return &Error{Code: code, Message: fmt.Sprintf("there is no binding %s", edgeLabel(op.From, op.To)), OpIndex: -1, Edge: edgeLabel(op.From, op.To)}
	}
	if verdict := connectionVerdict(connectionBaseline(s.want), after); !verdict.OK {
		return &Error{Code: CodeCannotConnect, Message: verdict.Message, OpIndex: -1, Edge: edgeLabel(op.From, op.To), Suggestion: "the validator refused this select (" + verdict.Code + "); use an RFC 6901 pointer on a json source and a target of the selected type"}
	}
	s.want.Edges, s.want.GraphInputBindings = after.Edges, after.GraphInputBindings
	key := "edges"
	if graphInput {
		key = "graph_input_bindings"
	}
	return s.writeSelect(key, op.From, op.To, pointer)
}

// selectAfter is the definition with the named binding's select replaced: a
// graph input binding for inputs.NAME, an edge otherwise. The schema version is
// raised when a select is set, as syncSchemaVersion will.
func (s *session) selectAfter(from, to, pointer string) (*graph.Definition, bool) {
	after := *s.want
	if pointer != "" {
		after.SchemaVersion = graph.SchemaVersionV1
	}
	var found bool
	if parseGraphInputRef(from) {
		after.GraphInputBindings, found = bindingsWithSelect(s.want.GraphInputBindings, from, to, pointer)
	} else {
		after.Edges, found = edgesWithSelect(s.want.Edges, from, to, pointer)
	}
	return &after, found
}

func edgesWithSelect(edges []graph.EdgeDefinition, from, to, pointer string) ([]graph.EdgeDefinition, bool) {
	out := append([]graph.EdgeDefinition(nil), edges...)
	found := false
	for i, edge := range out {
		if string(edge.From) == from && string(edge.To) == to {
			out[i].Select, found = pointer, true
		}
	}
	return out, found
}

func bindingsWithSelect(bindings []graph.GraphInputBindingDefinition, from, to, pointer string) ([]graph.GraphInputBindingDefinition, bool) {
	out := append([]graph.GraphInputBindingDefinition(nil), bindings...)
	found := false
	for i, binding := range out {
		if string(binding.From) == from && string(binding.To) == to {
			out[i].Select, found = pointer, true
		}
	}
	return out, found
}

// writeSelect sets, replaces or removes the select key of every item of the
// top-level list key that joins from to to.
func (s *session) writeSelect(key, from, to, pointer string) *Error {
	seq, _ := get(s.top, key)
	if seq == nil || seq.Kind != yaml.SequenceNode {
		return fail(CodeParse, key+" is not a list", "fix the YAML text")
	}
	for _, item := range seq.Content {
		itemFrom, _ := get(item, "from")
		itemTo, _ := get(item, "to")
		if itemFrom == nil || itemTo == nil || itemFrom.Value != from || itemTo.Value != to {
			continue
		}
		if pointer == "" {
			remove(item, "select")
			continue
		}
		if value, _ := get(item, "select"); value != nil {
			value.Kind, value.Tag, value.Style, value.Value = yaml.ScalarNode, "!!str", 0, pointer
			continue
		}
		item.Content = append(item.Content, str("select"), str(pointer))
	}
	return nil
}
