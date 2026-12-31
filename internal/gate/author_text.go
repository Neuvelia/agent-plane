package gate

import (
	"fmt"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// Configuration errors reach the terminal, logs and API responses before the
// F3.8 guards run, so they quote author text only when it matches the grammar
// of its field, and otherwise name the field and the position. A path is never
// quoted: almost any text, a pasted secret too, is a valid relative path.

// inputText is `input "x"` for the input that config[field] names.
func inputText(field, name string) string {
	if graph.ValidIdentifier(name) {
		return "input " + graph.QuotedIdentifier(name)
	}
	return "input named by config." + field
}

// envText names the entry at index of config.env, by its key when the key
// matches the environment identifier grammar. index counts the keys sorted by
// name, not in the order of the file.
func envText(index int, name string) string {
	if secrets.ValidEnvIdentifier(name) {
		return fmt.Sprintf("env %q", name)
	}
	return fmt.Sprintf("env entry %d", index)
}
