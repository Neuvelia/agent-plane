package yamlgraph

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// The wording of the YAML library that names a failing node. The library gives
// no position but the line in this text, so a node is found by rendering every
// node the way the library would and comparing. The tests of this file and the
// ParseErrorColumn tests pin the wording.
const (
	mismatchWord    = "cannot unmarshal "
	fieldWord       = "field "
	mismatchType    = " into "
	unknownType     = " not found in type "
	repeatedType    = " already set in type "
	repeatedKeyWord = "mapping key "
	taggedWord      = "yaml: cannot decode "
	collectionKeys  = "a list or a mapping as a key"
)

// maxNamedLength bounds the bytes of a path or field name in one message: a file
// can repeat a long name through aliases or in many errors.
const maxNamedLength = 200

// place is a node of the document and the way to it from the root: the key or
// the index it stands under in its parent.
type place struct {
	node   *yaml.Node
	parent *place
	key    *yaml.Node
	index  int
	isKey  bool
}

// sighting is the place of the nodes that render as one subject. Two nodes that
// render the same leave no place: a position is never guessed.
type sighting struct {
	place *place
	seen  bool
}

func (s *sighting) add(p *place) {
	if s == nil {
		return
	}
	if s.seen {
		p = nil
	}
	s.place, s.seen = p, true
}

// fieldSubject is a key by its line and the number of its name. Names are
// numbered so that a key used through many aliases is read only once.
type fieldSubject struct{ line, name int }

// placeIndex finds the places of the subjects the library's errors name. Only
// those are kept, so the index stays small however often a file repeats a key.
type placeIndex struct {
	subjects map[string]*sighting
	fields   map[fieldSubject]*sighting
	lines    map[int]bool
	names    map[string]int
	nameOf   map[*yaml.Node]int
}

func indexPlaces(data []byte, subjects ...string) *placeIndex {
	x := &placeIndex{
		subjects: map[string]*sighting{}, fields: map[fieldSubject]*sighting{}, lines: map[int]bool{},
		names: map[string]int{}, nameOf: map[*yaml.Node]int{},
	}
	for _, subject := range subjects {
		x.want(subject)
	}
	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil || len(document.Content) == 0 {
		return x
	}
	x.visit(&place{node: document.Content[0]})
	return x
}

func (x *placeIndex) want(subject string) {
	if x.subjects[subject] != nil {
		return
	}
	wanted := &sighting{}
	x.subjects[subject] = wanted
	head, rest, _ := strings.Cut(subject, ": ")
	line, err := strconv.Atoi(strings.TrimPrefix(head, "line "))
	if err != nil {
		return
	}
	x.lines[line] = true
	if name, isField := strings.CutPrefix(rest, fieldWord); isField {
		if x.names[name] == 0 {
			x.names[name] = len(x.names) + 1
		}
		x.fields[fieldSubject{line, x.names[name]}] = wanted
	}
}

// at is the place of a wanted subject, or nil.
func (x *placeIndex) at(subject string) *place {
	if found := x.subjects[subject]; found != nil {
		return found.place
	}
	return nil
}

// visit does not follow aliases: the library names the line of the anchor.
func (x *placeIndex) visit(p *place) {
	n := p.node
	if n.Kind == yaml.AliasNode {
		return
	}
	if x.lines[n.Line] {
		x.subjects[renderValue(n)].add(p)
	}
	if n.Style&yaml.TaggedStyle != 0 && n.Kind == yaml.ScalarNode {
		x.subjects[renderTagged(n)].add(p)
	}
	for i, child := range n.Content {
		next := &place{node: child, parent: p, index: i}
		if n.Kind == yaml.MappingNode {
			next.isKey = i%2 == 0
			next.key = n.Content[i-i%2]
		}
		if next.isKey {
			x.addKey(next)
		}
		x.visit(next)
	}
}

func (x *placeIndex) addKey(p *place) {
	key := resolveAlias(p.node)
	if key.Kind == yaml.SequenceNode || key.Kind == yaml.MappingNode {
		x.subjects[collectionKeys].add(p)
	}
	if !x.lines[p.node.Line] || len(x.names) == 0 {
		return
	}
	name, known := x.nameOf[key]
	if !known {
		name = x.names[decodedKey(key)]
		if key.Anchor != "" {
			x.nameOf[key] = name
		}
	}
	if name != 0 {
		x.fields[fieldSubject{p.node.Line, name}].add(p)
	}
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
// a key, a value shared through an anchor (the failing use may be elsewhere), a
// path too long for a message, or a key outside the identifier grammar, which
// may be a pasted secret and is not echoed (F3.8 criterion 18).
func (p *place) path() string {
	if p == nil || p.isKey {
		return ""
	}
	path := ""
	for ; p.parent != nil; p = p.parent {
		segment := p.segment()
		if p.node.Anchor != "" || segment == "" || len(path)+len(segment) > maxNamedLength {
			return ""
		}
		path = segment + path
	}
	if p.node.Anchor != "" {
		return ""
	}
	return strings.TrimPrefix(path, ".")
}

// segment is the step of a path to a place from its parent, or "" when the key
// cannot be named.
func (p *place) segment() string {
	if p.key == nil {
		return fmt.Sprintf("[%d]", p.index)
	}
	// Base64 text is longer than what it encodes, so no short key is lost but
	// one padded with line breaks.
	if len(resolveAlias(p.key).Value) > 2*maxNamedLength {
		return ""
	}
	key := decodedKey(p.key)
	if !graph.ValidIdentifier(key) {
		return ""
	}
	return "." + key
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
	if found := indexPlaces(data, subject).at(subject); found != nil {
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
	case !strings.HasPrefix(rest, fieldWord):
		return "", "", false
	}
	for _, separator := range separators {
		if i := strings.LastIndex(entry, separator); i >= 0 {
			return entry[:i], entry[i+len(separator):], true
		}
	}
	return "", "", false
}
