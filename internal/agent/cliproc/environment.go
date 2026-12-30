package cliproc

import (
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Environment describes the caller-controlled part of a child environment: the
// only variables of a CLI process that the graph decides.
type Environment struct {
	// Refs are the environment_refs: variables read from the runner under the
	// same name.
	Refs []string
	// Secrets are the values the run granted for secret_env (ADR-0099), already
	// reduced to the variables the adapter accepts.
	Secrets secrets.Env
	// Reserved are the names the adapter owns; neither source may set them.
	Reserved map[string]bool
	// ReservedPrefixes are owned by the adapter too: no name may start with one.
	ReservedPrefixes []string
	// Owned, if set, names the adapter's own variables in the refusal of a
	// reference, for an adapter that owns more than a user would guess.
	Owned string
}

// Build returns the NAME=value entries, Refs first, then Secrets. It fails with
// the "environment" code. No message holds a value.
func (e Environment) Build(fail Fail) ([]string, error) {
	env, seen, err := e.referenced(fail)
	if err != nil {
		return nil, err
	}
	for _, name := range e.Secrets.Names() {
		if !e.Settable(name) || seen[name] {
			return nil, fail("environment", "secret_env must name valid, non-reserved variables that environment_refs does not name", nil)
		}
		seen[name] = true
	}
	return append(env, e.Secrets.Environ()...), nil
}

// referenced reads Refs from the runner, each name once, and reports the names
// it took.
func (e Environment) referenced(fail Fail) ([]string, map[string]bool, error) {
	env := make([]string, 0, len(e.Refs)+4)
	seen := map[string]bool{}
	for _, name := range e.Refs {
		if !e.Settable(name) {
			return nil, nil, fail("environment", "environment_refs must contain valid, non-reserved variable names"+e.Owned, nil)
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		value, ok := os.LookupEnv(name)
		if !ok || strings.ContainsRune(value, 0) {
			return nil, nil, fail("environment", "referenced environment variable is missing or invalid", nil)
		}
		env = append(env, name+"="+value)
	}
	return env, seen, nil
}

// Settable reports whether either source may set name: a valid variable name
// that the adapter does not own.
func (e Environment) Settable(name string) bool {
	owned := func(prefix string) bool { return strings.HasPrefix(name, prefix) }
	return envName.MatchString(name) && !e.Reserved[name] && !slices.ContainsFunc(e.ReservedPrefixes, owned)
}

// Value returns the value env delivers under name, and whether it does.
func Value(env []string, name string) (string, bool) {
	for _, entry := range env {
		if key, value, ok := strings.Cut(entry, "="); ok && key == name {
			return value, true
		}
	}
	return "", false
}
