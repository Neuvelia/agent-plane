package agentctl

import (
	"strconv"
	"strings"
)

// shownLimit bounds how much of a source name a location or message carries.
const shownLimit = 64

// identifier maps a source name to the schema v0 identifier grammar: lower
// case, every other character replaced by "-", and prefix added when the result
// does not start with a letter. A name without any ASCII letter or digit has no
// identifier.
func identifier(name, prefix string) (string, bool) {
	id, ok := sanitized(name)
	if ok && (id[0] < 'a' || id[0] > 'z') {
		id = prefix + id
	}
	return id, ok
}

// sanitized is name in the characters of an identifier, without the rule for
// the first one.
func sanitized(name string) (string, bool) {
	var b strings.Builder
	meaningful := false
	for _, r := range strings.ToLower(name) {
		switch {
		case isLowerOrDigit(r):
			meaningful = true
		case r != '_' && r != '-':
			r = '-'
		}
		b.WriteRune(r)
	}
	if !meaningful {
		return "", false
	}
	return b.String(), true
}

// envPart is an identifier as part of an environment variable name.
func envPart(id string) string {
	return strings.ToUpper(strings.ReplaceAll(id, "-", "_"))
}

// plainName reports whether a source name is short and harmless enough to be
// repeated in a location or a message.
func plainName(name string) bool {
	if name == "" || len(name) > shownLimit {
		return false
	}
	return strings.IndexFunc(name, unusual) < 0
}

func unusual(r rune) bool {
	upper := r >= 'A' && r <= 'Z'
	if upper || isLowerOrDigit(r) {
		return false
	}
	return !strings.ContainsRune("_-.", r)
}

// isLowerOrDigit reports an ASCII lower-case letter or digit.
func isLowerOrDigit(r rune) bool {
	return r >= 'a' && r <= 'z' || r >= '0' && r <= '9'
}

// shownName is name when it is plain, else a positional stand-in.
func shownName(name, kind string, position int) string {
	if plainName(name) {
		return name
	}
	return kind + "#" + strconv.Itoa(position)
}
