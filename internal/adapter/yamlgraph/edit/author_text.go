package edit

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// Messages of refused operations reach the desktop editor and logs, so they
// follow the rule of the graph validator (F3.8 criterion 18): an id, name or
// reference of the request or the file is shown only when it matches the
// identifier grammar, because anything else may be a pasted secret. The Node,
// Edge and Path fields address the element for the client and stay whole.

// nameText shows a name unquoted.
func nameText(name string) string {
	if graph.ValidIdentifier(name) {
		return graph.ShownName(name)
	}
	return graph.InvalidIdentifierText
}

// quotedName shows a name in quotes.
func quotedName(name string) string {
	if graph.ValidIdentifier(name) {
		return strconv.Quote(graph.ShownName(name))
	}
	return graph.InvalidIdentifierText
}

// validRef reports whether ref has the form of a graph or loop reference:
// OWNER.outputs.PORT, OWNER.inputs.PORT or inputs.NAME.
func validRef(ref string) bool {
	return parseRef(ref, "outputs") || parseRef(ref, "inputs") || parseGraphInputRef(ref)
}

// refText shows a reference unquoted.
func refText(ref string) string {
	if validRef(ref) {
		return graph.ShownName(ref)
	}
	return graph.InvalidIdentifierText
}

// quotedRef shows a reference in quotes.
func quotedRef(ref string) string {
	if validRef(ref) {
		return strconv.Quote(graph.ShownName(ref))
	}
	return graph.InvalidIdentifierText
}

// connectionText shows both ends of an edge or binding.
func connectionText(from, to string) string { return refText(from) + " -> " + refText(to) }

// pathText shows the keys of a config path.
func pathText(keys []string) string {
	shown := make([]string, len(keys))
	for i, key := range keys {
		shown[i] = nameText(key)
	}
	return strings.Join(shown, ".")
}

// decodeText is what the JSON decoder says about operations that do not
// decode, without the field names and numbers it copies from the request.
func decodeText(err error) string {
	var mismatch *json.UnmarshalTypeError
	if errors.As(err, &mismatch) {
		kind, _, _ := strings.Cut(mismatch.Value, " ") // "number 1.5" is a kind and a literal
		return fmt.Sprintf("a JSON %s does not fit its field", kind)
	}
	const unknownField = "json: unknown field "
	if quoted, found := strings.CutPrefix(err.Error(), unknownField); found {
		name, unquoteErr := strconv.Unquote(quoted)
		if unquoteErr != nil {
			name = "" // not an identifier: shown as one that is invalid
		}
		return unknownField + quotedName(name)
	}
	return err.Error()
}
