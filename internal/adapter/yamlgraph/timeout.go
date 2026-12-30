package yamlgraph

import (
	"fmt"
	"maps"
	"slices"

	"go.yaml.in/yaml/v3"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// TimeoutInvalidError reports a timeout field that is not an integer. The typed
// decode would only say "cannot unmarshal", so the parser names the field.
type TimeoutInvalidError struct {
	Path    string
	Message string
}

func (e *TimeoutInvalidError) Error() string {
	return fmt.Sprintf("parse graph definition: E_TIMEOUT_INVALID at %s: %s; use whole seconds from 1 to 86400, or omit the field", e.Path, e.Message)
}

// checkTimeouts runs before the strict decode so a float, string, boolean or
// null timeout is reported with its path. Range is the validator's concern.
func checkTimeouts(data []byte) error {
	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil || len(document.Content) == 0 {
		return nil
	}
	root := document.Content[0]
	if err := checkTimeoutScalar(field(field(root, "limits"), "run_timeout_seconds"), "limits.run_timeout_seconds"); err != nil {
		return err
	}
	nodes := field(root, "nodes")
	if nodes == nil || nodes.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(nodes.Content); i += 2 {
		key := nodes.Content[i]
		if key.ShortTag() == "!!merge" {
			return checkMergedTimeouts(nodes, data)
		}
		if err := checkNodeTimeout(key.Value, nodes.Content[i+1]); err != nil {
			return err
		}
	}
	return nil
}

// Let the decoder apply merge precedence to the node IDs while preserving
// each effective node's raw scalar tags. Decoding straight to *int would
// silently discard null or truncate a fractional timeout.
func checkMergedTimeouts(nodes *yaml.Node, data []byte) error {
	var effective map[string]yaml.Node
	if err := nodes.Decode(&effective); err != nil {
		return fmt.Errorf("parse graph definition: %w", explainDecodeError(data, err))
	}
	for _, id := range slices.Sorted(maps.Keys(effective)) {
		node := effective[id]
		if err := checkNodeTimeout(id, &node); err != nil {
			return err
		}
	}
	return nil
}

func checkNodeTimeout(id string, node *yaml.Node) error {
	// An id outside the grammar may be a pasted secret and is not echoed
	// (F3.8 criterion 18); the path is then the nodes collection.
	path := "nodes"
	if graph.ValidIdentifier(id) {
		path = "nodes." + id + ".timeout_seconds"
	}
	return checkTimeoutScalar(field(node, "timeout_seconds"), path)
}

func checkTimeoutScalar(value *yaml.Node, path string) error {
	if value == nil {
		return nil
	}
	var seconds int
	if value.Kind != yaml.ScalarNode || value.ShortTag() != "!!int" || value.Decode(&seconds) != nil {
		return &TimeoutInvalidError{Path: path, Message: "timeout must be an integer number of seconds"}
	}
	return nil
}
