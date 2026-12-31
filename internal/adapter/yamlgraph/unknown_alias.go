package yamlgraph

import (
	"bytes"
	"fmt"
	"io"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/Neuvelia/tarmind/internal/yamlguard"
)

// The library's text for an alias without an anchor. It names no line.
const (
	unknownAnchorStart = "yaml: unknown anchor '"
	unknownAnchorEnd   = "' referenced"
)

func unknownAnchor(err error) (name string, ok bool) {
	rest, found := strings.CutPrefix(err.Error(), unknownAnchorStart)
	if !found {
		return "", false
	}
	return strings.TrimSuffix(rest, unknownAnchorEnd), true
}

func explainUnknownAnchor(data []byte, name string, err error) error {
	message := fmt.Sprintf("unknown anchor %s referenced", nameText(name))
	if line := unknownAliasLine(data, name); line > 0 {
		message = fmt.Sprintf("line %d: %s", line, message)
	}
	return &decodeError{message: message, cause: err}
}

// maxUnknownNames bounds how often a file is read again to find one alias.
const maxUnknownNames = 10

// unknownAliasLine is the line of the first alias to name, or 0 when it is not
// found because the file has a syntax error after it. The library stops at such
// an alias, so the anchor is defined in a document before the file, and those of
// later aliases as well.
func unknownAliasLine(data []byte, name string) int {
	text := yamlguard.UTF8(data)
	names := []string{name}
	for range maxUnknownNames {
		line, err := firstAliasLine(text, names)
		if err == nil {
			return line
		}
		next, ok := unknownAnchor(err)
		if !ok {
			return 0
		}
		names = append(names, next)
	}
	return 0
}

// firstAliasLine is the line in text of the first alias to the first of names,
// with names defined before text.
func firstAliasLine(text []byte, names []string) (int, error) {
	prelude := "--- [&" + strings.Join(names, " x, &") + " x]\n---\n"
	decoder := yaml.NewDecoder(io.MultiReader(strings.NewReader(prelude), bytes.NewReader(text)))
	var defined yaml.Node
	if err := decoder.Decode(&defined); err != nil {
		return 0, err
	}
	anchor := defined.Content[0].Content[0]
	for {
		var document yaml.Node // a node does not expand aliases
		if err := decoder.Decode(&document); err != nil {
			return 0, err
		}
		if alias := firstAliasTo(anchor, &document); alias != nil {
			return alias.Line - strings.Count(prelude, "\n"), nil
		}
	}
}

func firstAliasTo(anchor, n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.AliasNode && n.Alias == anchor {
		return n
	}
	for _, child := range n.Content {
		if found := firstAliasTo(anchor, child); found != nil {
			return found
		}
	}
	return nil
}
