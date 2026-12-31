package yamlgraph

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

const (
	aMapping     = "a mapping"
	aList        = "a list"
	someText     = "text"
	aWholeNumber = "a whole number"
	trueOrFalse  = "true or false"

	integerTag = "!!int"
	floatTag   = "!!float"
	nullTag    = "!!null"
)

// decodeError is an error of the YAML library in the words of a graph author.
// The library's own text prints Go types, YAML tags and the start of values;
// it stays reachable only as the cause.
type decodeError struct {
	message string
	cause   error
}

func (e *decodeError) Error() string { return e.message }
func (e *decodeError) Unwrap() error { return e.cause }

// foundWords says what kind of value a YAML tag stands for. Other tags come
// from the file and are not echoed.
var foundWords = map[string]string{
	"!!map":       aMapping,
	"!!seq":       aList,
	"!!str":       someText,
	integerTag:    aWholeNumber,
	floatTag:      "a floating-point number",
	"!!bool":      trueOrFalse,
	nullTag:       "an empty value",
	"!!timestamp": "a date",
	"!!binary":    "binary data",
	"!!merge":     "a merge key",
}

func foundWord(tag string) string {
	if word, ok := foundWords[tag]; ok {
		return word
	}
	return "a value with a custom tag"
}

// expectedWords says what a graph file must hold for each Go type the decoder
// can print. It is derived from the DTOs so that a new field cannot be missed.
var expectedWords = expectations(reflect.TypeFor[definitionDTO](), reflect.TypeFor[envelopeDTO]())

func expectations(roots ...reflect.Type) map[string]string {
	words := map[string]string{}
	var visit func(t reflect.Type)
	visit = func(t reflect.Type) {
		if _, seen := words[t.String()]; seen {
			return
		}
		words[t.String()] = expectedWord(t.Kind())
		switch t.Kind() {
		case reflect.Pointer, reflect.Slice:
			visit(t.Elem())
		case reflect.Map:
			visit(t.Key())
			visit(t.Elem())
		case reflect.Struct:
			for i := range t.NumField() {
				visit(t.Field(i).Type)
			}
		}
	}
	for _, root := range roots {
		visit(root)
	}
	return words
}

func expectedWord(kind reflect.Kind) string {
	switch kind {
	case reflect.Struct, reflect.Map:
		return aMapping
	case reflect.Slice:
		return aList
	case reflect.String:
		return someText
	case reflect.Bool:
		return trueOrFalse
	case reflect.Int:
		return aWholeNumber
	default:
		return ""
	}
}

// explainDecodeError rewrites an error of the YAML library for the author of
// data. Syntax errors are returned as they are: their text is fixed and quotes
// nothing of the file.
func explainDecodeError(data []byte, err error) error {
	var types *yaml.TypeError
	if !errors.As(err, &types) {
		return explainValueError(data, err)
	}
	var subjects []string
	for _, entry := range types.Errors {
		if subject, _, ok := splitEntry(entry); ok {
			subjects = append(subjects, subject)
		}
	}
	places := indexPlaces(data, subjects...)
	lines := make([]string, len(types.Errors))
	for i, entry := range types.Errors {
		lines[i] = explainEntry(places, entry)
	}
	message := strings.Join(lines, "\n  ")
	if len(lines) > 1 {
		message = fmt.Sprintf("%d errors:\n  %s", len(lines), message)
	}
	return &decodeError{message: message, cause: err}
}

var entryLine = regexp.MustCompile(`^line \d+: `)

// explainEntry rewrites one entry of a yaml.TypeError and keeps its line.
func explainEntry(places *placeIndex, entry string) string {
	line := entryLine.FindString(entry)
	rest := entry[len(line):]
	if key, isRepeated := strings.CutPrefix(rest, repeatedKeyWord); isRepeated {
		return line + explainRepeatedKey(key)
	}
	subject, typeName, ok := splitEntry(entry)
	if !ok {
		return line + "the value does not fit this field"
	}
	at := places.at(subject)
	if value, mismatch := strings.CutPrefix(rest, mismatchWord); mismatch {
		tag, quoted, _ := strings.Cut(value[:len(subject)-len(line)-len(mismatchWord)], " ")
		return line + at.prefix() + describeMismatch(tag, quoted, typeName)
	}
	if at != nil {
		at = at.parent
	}
	name := nameText(strings.TrimPrefix(subject[len(line):], fieldWord))
	if strings.HasSuffix(entry, repeatedType+typeName) {
		return fmt.Sprintf("%s%sfield %s is set twice", line, at.prefix(), name)
	}
	return fmt.Sprintf("%s%sunknown field %s", line, at.prefix(), name)
}

// explainRepeatedKey rewrites the library's text after repeatedKeyWord: the key
// as a Go string literal, then the line it was first set on.
func explainRepeatedKey(text string) string {
	quoted, err := strconv.QuotedPrefix(text)
	if err != nil {
		return "a mapping key is set twice"
	}
	key, _ := strconv.Unquote(quoted) // QuotedPrefix returns only what can be unquoted
	return repeatedKeyWord + nameText(key) + text[len(quoted):]
}

// nameText quotes a name of the file that matches the identifier grammar. Any
// other name may be a pasted secret and is not echoed (F3.8 criterion 18).
func nameText(name string) string {
	if !graph.ValidIdentifier(name) {
		return graph.InvalidIdentifierText
	}
	return strconv.Quote(shorten(name))
}

func shorten(name string) string {
	if len(name) <= maxNamedLength {
		return name
	}
	return name[:maxNamedLength] + "..."
}

// prefix names a place at the start of a message, as far as it can be named.
func (p *place) prefix() string {
	if p != nil && p.isKey {
		return "mapping key: "
	}
	if path := p.path(); path != "" {
		return path + ": "
	}
	return ""
}

// describeMismatch words a mismatch. The library reports the tag, so a value of
// the expected type is one whose explicit tag hides another kind of value; a
// number out of range is told from it by its quoted text.
func describeMismatch(tag, quoted, typeName string) string {
	expected, found := expectedWords[typeName], foundWord(tag)
	switch {
	case expected == "":
		return "the value does not fit this field; found " + found
	case expected == aWholeNumber && (tag == integerTag || tag == floatTag) && quoted != "``":
		return "expected a whole number, found a number that is out of range"
	case expected == found:
		return "expected " + expected + ", but the explicit type tag does not match the value"
	default:
		return "expected " + expected + ", found " + found
	}
}

// explainValueError covers the errors the library raises for one value without
// a line. The line is added when exactly one value of the file fits.
func explainValueError(data []byte, err error) error {
	if name, ok := unknownAnchor(err); ok {
		return explainUnknownAnchor(data, name, err)
	}
	text := err.Error()
	var subject, message string
	switch {
	case strings.HasPrefix(text, taggedWord):
		var tag string
		tag, subject, _ = strings.Cut(text[len(taggedWord):], " ")
		wanted := subject[strings.LastIndex(subject, " ")+1:]
		message = fmt.Sprintf("expected %s because of the explicit type tag, found %s", foundWord(wanted), foundWord(tag))
	case strings.HasPrefix(text, "yaml: invalid map key: "), strings.HasPrefix(text, "yaml: runtime error: hash of unhashable type"):
		subject, message = collectionKeys, "expected a single value, found a list or a mapping"
	case strings.HasPrefix(text, "yaml: !!binary "):
		message = "a value marked as binary data is not valid base64"
	default:
		return err
	}
	switch at := indexPlaces(data, subject).at(subject); {
	case at != nil:
		message = fmt.Sprintf("line %d: %s%s", at.node.Line, at.prefix(), message)
	case subject == collectionKeys:
		message = "mapping key: " + message
	}
	return &decodeError{message: message, cause: err}
}
