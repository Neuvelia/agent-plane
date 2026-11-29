package graph

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

// JSON Pointer bounds (F2.3b, ADR-0040). A selector is authored text in a
// graph file; the limits keep validation and resolution cheap and bounded.
const (
	MaxPointerBytes  = 1024
	MaxPointerTokens = 32
)

// ErrPointerInvalid reports a selector that is not an RFC 6901 JSON Pointer
// within MaxPointerBytes and MaxPointerTokens.
var ErrPointerInvalid = errors.New("invalid JSON Pointer")

// Pointer is a parsed RFC 6901 JSON Pointer. The empty pointer selects the
// whole document.
type Pointer struct {
	tokens []string
}

// ParsePointer parses text as an RFC 6901 JSON Pointer: empty, or "/" followed
// by reference tokens separated by "/", where "~0" spells "~" and "~1" spells
// "/". Any other "~" sequence is invalid.
func ParsePointer(text string) (Pointer, error) {
	if text == "" {
		return Pointer{}, nil
	}
	if len(text) > MaxPointerBytes {
		return Pointer{}, ErrPointerInvalid
	}
	if text[0] != '/' {
		return Pointer{}, ErrPointerInvalid
	}
	raw := strings.Split(text[1:], "/")
	if len(raw) > MaxPointerTokens {
		return Pointer{}, ErrPointerInvalid
	}
	tokens := make([]string, 0, len(raw))
	for _, token := range raw {
		decoded, ok := unescapePointerToken(token)
		if !ok {
			return Pointer{}, ErrPointerInvalid
		}
		tokens = append(tokens, decoded)
	}
	return Pointer{tokens: tokens}, nil
}

func unescapePointerToken(token string) (string, bool) {
	if !strings.Contains(token, "~") {
		return token, true
	}
	var out strings.Builder
	for i := 0; i < len(token); i++ {
		if token[i] != '~' {
			out.WriteByte(token[i])
			continue
		}
		if i+1 == len(token) {
			return "", false
		}
		switch token[i+1] {
		case '0':
			out.WriteByte('~')
		case '1':
			out.WriteByte('/')
		default:
			return "", false
		}
		i++
	}
	return out.String(), true
}

// SelectedValue is the outcome of resolving a pointer: the exact JSON text of
// the selected member and the declared type it would have as a graph value.
type SelectedValue struct {
	Raw  json.RawMessage
	Type ValueType
}

// errPointerMissing reports a reference token that names no member or element.
var errPointerMissing = errors.New("path not found")

// Resolve walks document along the pointer and returns the exact JSON text it
// selects. It never converts between types; Type classifies the selected text
// as string, number, boolean or json (objects, arrays and null).
func (p Pointer) Resolve(document json.RawMessage) (SelectedValue, error) {
	current := bytes.TrimSpace(document)
	for _, token := range p.tokens {
		next, err := selectMember(current, token)
		if err != nil {
			return SelectedValue{}, err
		}
		current = bytes.TrimSpace(next)
	}
	return SelectedValue{Raw: append(json.RawMessage(nil), current...), Type: jsonValueType(current)}, nil
}

func selectMember(current []byte, token string) (json.RawMessage, error) {
	switch jsonKind(current) {
	case '{':
		var members map[string]json.RawMessage
		if err := json.Unmarshal(current, &members); err != nil {
			return nil, err
		}
		member, ok := members[token]
		if !ok {
			return nil, errPointerMissing
		}
		return member, nil
	case '[':
		var elements []json.RawMessage
		if err := json.Unmarshal(current, &elements); err != nil {
			return nil, err
		}
		index, ok := arrayIndex(token)
		if !ok || index >= len(elements) {
			return nil, errPointerMissing
		}
		return elements[index], nil
	}
	return nil, errPointerMissing
}

// arrayIndex accepts the RFC 6901 array index grammar: "0" or a decimal number
// without a leading zero. "-" (past the end) never names an existing element.
func arrayIndex(token string) (int, bool) {
	if token == "" || (len(token) > 1 && token[0] == '0') {
		return 0, false
	}
	for _, character := range token {
		if character < '0' || character > '9' {
			return 0, false
		}
	}
	index, err := strconv.Atoi(token)
	return index, err == nil
}

func jsonKind(text []byte) byte {
	if len(text) == 0 {
		return 0
	}
	return text[0]
}

func jsonValueType(text []byte) ValueType {
	switch jsonKind(text) {
	case '"':
		return ValueTypeString
	case 't', 'f':
		return ValueTypeBoolean
	case '{', '[', 'n':
		return ValueTypeJSON
	}
	return ValueTypeNumber
}

// Value converts the selected text to a graph value of its own type.
func (s SelectedValue) Value() (Value, error) {
	switch s.Type {
	case ValueTypeString:
		var text string
		if err := json.Unmarshal(s.Raw, &text); err != nil {
			return Value{}, err
		}
		return NewStringValue(text), nil
	case ValueTypeBoolean:
		return NewBooleanValue(string(s.Raw) == "true"), nil
	case ValueTypeNumber:
		return NewNumberValue(json.Number(s.Raw))
	}
	return NewJSONValue(s.Raw)
}
