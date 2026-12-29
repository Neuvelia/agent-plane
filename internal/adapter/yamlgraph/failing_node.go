package yamlgraph

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// The wording of the YAML library that names a failing node. The library gives
// no position but the line in this text, so a node is found by rendering every
// node the way the library would and comparing. The tests of this file and the
// ParseErrorColumn tests pin the wording.
const (
	mismatchWord   = "cannot unmarshal "
	mismatchType   = " into "
	unknownType    = " not found in type "
	repeatedType   = " already set in type "
	taggedWord     = "yaml: cannot decode "
	collectionKeys = "a list or a mapping as a key"
)

// place is a node of the document and the way to it from the root.
type place struct {
	node    *yaml.Node
	parent  *place
	segment string
	isKey   bool
}

// placeIndex maps the library's rendering of a node to its place. Nodes that
// render the same share a nil entry: a position is never guessed.
type placeIndex map[string]*place

func indexPlaces(data []byte) placeIndex {
	index := placeIndex{}
	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil || len(document.Content) == 0 {
		return index
	}
	index.visit(&place{node: document.Content[0]})
	return index
}

// visit does not follow aliases: the library names the line of the anchor.
func (x placeIndex) visit(p *place) {
	n := p.node
	if n.Kind == yaml.AliasNode {
		return
	}
	x.add(renderValue(n), p)
	if n.Style&yaml.TaggedStyle != 0 && n.Kind == yaml.ScalarNode {
		x.add(renderTagged(n), p)
	}
	for i, child := range n.Content {
		next := &place{node: child, parent: p}
		switch {
		case n.Kind == yaml.SequenceNode:
			next.segment = fmt.Sprintf("[%d]", i)
		case i%2 == 1:
			next.segment = decodedKey(n.Content[i-1])
		default:
			next.isKey = true
			x.addKey(next)
		}
		x.visit(next)
	}
}

func (x placeIndex) addKey(p *place) {
	x.add(fmt.Sprintf("line %d: field %s", p.node.Line, decodedKey(p.node)), p)
	if p.node.Kind == yaml.SequenceNode || p.node.Kind == yaml.MappingNode {
		x.add(collectionKeys, p)
	}
}

func (x placeIndex) add(rendering string, p *place) {
	if _, taken := x[rendering]; taken {
		p = nil
	}
	x[rendering] = p
}

// decodedKey is the text the library reads for a key, which is also what it
// prints: an alias stands for its value and binary data is decoded.
func decodedKey(key *yaml.Node) string {
	key = resolveAlias(key)
	if key.ShortTag() != "!!binary" {
		return key.Value
	}
	decoded, err := base64.StdEncoding.DecodeString(key.Value)
	if err != nil {
		return "" // the library refuses the file without naming this key
	}
	return string(decoded)
}

// renderValue is the library's text for a value of the wrong kind or type. The
// tag, not the kind, decides whether a value is printed: a list tagged as text
// has an empty one.
func renderValue(n *yaml.Node) string {
	tag := n.ShortTag()
	text := fmt.Sprintf("line %d: %s%s", n.Line, mismatchWord, tag)
	if tag == "!!seq" || tag == "!!map" {
		return text
	}
	value := n.Value
	if len(value) > 10 {
		value = value[:7] + "..."
	}
	return text + " `" + value + "`"
}

// renderTagged is the end of the library's text for a scalar that does not fit
// its explicit tag; that text names no line.
func renderTagged(n *yaml.Node) string {
	return "`" + n.Value + "` as a " + n.ShortTag()
}

// path is the dotted path of a place, or "" when it cannot be named: the root,
// a key, a value shared through an anchor (the failing use may be elsewhere),
// or a key outside the identifier grammar, which may be a pasted secret and is
// not echoed (F3.8 criterion 18).
func (p *place) path() string {
	if p == nil || p.isKey {
		return ""
	}
	var segments []string
	for ; p.parent != nil; p = p.parent {
		if p.node.Anchor != "" {
			return ""
		}
		if p.parent.node.Kind != yaml.SequenceNode {
			if !graph.ValidIdentifier(p.segment) {
				return ""
			}
			segments = append(segments, "."+p.segment)
			continue
		}
		segments = append(segments, p.segment)
	}
	if p.node.Anchor != "" {
		return ""
	}
	var path strings.Builder
	for i := len(segments) - 1; i >= 0; i-- {
		path.WriteString(segments[i])
	}
	return strings.TrimPrefix(path.String(), ".")
}

// FailingNode returns the node of data that the first type error or unknown
// field in an error of Parse names, or nil when the error names none or more
// than one node fits.
func FailingNode(data []byte, err error) *yaml.Node {
	var types *yaml.TypeError
	if !errors.As(err, &types) || len(types.Errors) == 0 {
		return nil
	}
	subject, _, ok := splitEntry(types.Errors[0])
	if !ok {
		return nil
	}
	if found := indexPlaces(data)[subject]; found != nil {
		return found.node
	}
	return nil
}

// splitEntry separates the node a library entry names from the Go type it ends
// with. The last separator counts: the text before it quotes the file, and a
// type name holds none.
func splitEntry(entry string) (subject, typeName string, ok bool) {
	_, rest, _ := strings.Cut(entry, ": ")
	separators := []string{unknownType, repeatedType}
	switch {
	case strings.HasPrefix(rest, mismatchWord):
		separators = []string{mismatchType}
	case !strings.HasPrefix(rest, "field "):
		return "", "", false
	}
	for _, separator := range separators {
		if i := strings.LastIndex(entry, separator); i >= 0 {
			return entry[:i], entry[i+len(separator):], true
		}
	}
	return "", "", false
}
