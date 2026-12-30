package agentctl

import (
	"bytes"
	"errors"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/Neuvelia/tarmind/internal/yamlguard"
)

// MaxSourceBytes bounds an agentctl v1 source.
const MaxSourceBytes = 1 << 20

var yamlLine = regexp.MustCompile(`line [0-9]+`)

// entry is one key of a source mapping.
type entry struct {
	key   string
	value *yaml.Node
}

// readDocument decodes exactly one YAML document and refuses aliases, duplicate
// keys and non-scalar keys anywhere in it.
func readDocument(data []byte, report *Report) *yaml.Node {
	if len(data) > MaxSourceBytes {
		report.refuse("source", "the source is larger than "+strconv.Itoa(MaxSourceBytes)+" bytes", "")
		return nil
	}
	if err := yamlguard.CheckDirectives(data); err != nil {
		report.refuse("source", err.Error(), "")
		return nil
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var document, extra yaml.Node
	if err := decoder.Decode(&document); err != nil {
		report.refuse("source", notYAML(err), "")
		return nil
	}
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		report.refuse("source", "the source must be exactly one YAML document", "")
		return nil
	}
	if len(document.Content) != 1 || !checkTree(document.Content[0], report) {
		return nil
	}
	return document.Content[0]
}

// notYAML keeps only the line of a decoder error: its text may quote the source.
func notYAML(err error) string {
	if line := yamlLine.FindString(err.Error()); line != "" {
		return "the source is not valid YAML (" + line + ")"
	}
	return "the source is not valid YAML"
}

func checkTree(node *yaml.Node, report *Report) bool {
	location := "line " + strconv.Itoa(node.Line)
	if node.Kind == yaml.AliasNode {
		report.refuse(location, "YAML aliases are not accepted", "")
		return false
	}
	if customTag(node) {
		report.refuse(location, "a custom YAML tag on a mapping or list is not accepted", "")
		return false
	}
	if node.Kind == yaml.MappingNode && !checkKeys(node, report) {
		return false
	}
	ok := true
	for _, child := range node.Content {
		ok = checkTree(child, report) && ok
	}
	return ok
}

// customTag reports a mapping or list tagged as something else.
func customTag(node *yaml.Node) bool {
	switch node.Kind {
	case yaml.MappingNode:
		return node.ShortTag() != "!!map"
	case yaml.SequenceNode:
		return node.ShortTag() != "!!seq"
	}
	return false
}

func checkKeys(node *yaml.Node, report *Report) bool {
	seen := map[string]bool{}
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i]
		location := "line " + strconv.Itoa(key.Line)
		if key.Kind != yaml.ScalarNode {
			report.refuse(location, "a mapping key must be a plain string", "")
			return false
		}
		if seen[key.Value] {
			report.refuse(location, "duplicate mapping key", "")
			return false
		}
		seen[key.Value] = true
	}
	return true
}

// entries returns the pairs of a mapping sorted by key, or false for any other
// kind of node.
func entries(node *yaml.Node) ([]entry, bool) {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil, false
	}
	out := make([]entry, 0, len(node.Content)/2)
	for i := 0; i+1 < len(node.Content); i += 2 {
		out = append(out, entry{key: node.Content[i].Value, value: node.Content[i+1]})
	}
	slices.SortFunc(out, func(a, b entry) int { return strings.Compare(a.key, b.key) })
	return out, true
}

func scalar(node *yaml.Node, tag string) (string, bool) {
	if node.Kind != yaml.ScalarNode || node.ShortTag() != tag {
		return "", false
	}
	return node.Value, true
}

func boolean(node *yaml.Node) (bool, bool) {
	var value bool
	if node.Kind != yaml.ScalarNode || node.ShortTag() != "!!bool" || node.Decode(&value) != nil {
		return false, false
	}
	return value, true
}

func integer(node *yaml.Node) (int, bool) {
	var value int
	if node.Kind != yaml.ScalarNode || node.ShortTag() != "!!int" || node.Decode(&value) != nil {
		return 0, false
	}
	return value, true
}

// holds reports whether any string under node, keys included, contains text.
func holds(node *yaml.Node, text string) bool {
	if node.Kind == yaml.ScalarNode {
		return strings.Contains(node.Value, text)
	}
	return slices.ContainsFunc(node.Content, func(child *yaml.Node) bool { return holds(child, text) })
}
