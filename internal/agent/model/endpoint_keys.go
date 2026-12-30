package model

import (
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// WithKeys binds collected --model-endpoint-key values after parsing all
// endpoints, independent of flag order. It reads no environment variables
// and leaves the original registry unchanged.
func (r Registry) WithKeys(values []string) (Registry, error) {
	keys := make(map[string]*secrets.Ref, len(r.keys)+len(values))
	maps.Copy(keys, r.keys)
	for index, value := range values {
		name, raw, found := strings.Cut(value, "=")
		if !found {
			return Registry{}, fmt.Errorf("--model-endpoint-key #%d: expected NAME=SECRET_REF", index+1)
		}
		if _, err := r.Lookup(name); err != nil {
			return Registry{}, fmt.Errorf("--model-endpoint-key #%d: %w", index+1, err)
		}
		if _, exists := keys[name]; exists {
			return Registry{}, fmt.Errorf("--model-endpoint-key #%d: duplicate endpoint key", index+1)
		}
		reference, err := endpointKey(raw)
		if err != nil {
			return Registry{}, fmt.Errorf("--model-endpoint-key #%d: %w", index+1, err)
		}
		keys[name] = &reference
	}
	r.keys = keys
	return r, nil
}

func endpointKey(raw string) (secrets.Ref, error) {
	reference, err := secrets.ParseRef(raw)
	if err != nil {
		return secrets.Ref{}, fmt.Errorf("parse key reference: %w", err)
	}
	switch secrets.StatusOf(reference.Provider) {
	case secrets.ProviderAvailable:
		return reference, nil
	case secrets.ProviderReserved:
		return secrets.Ref{}, errors.New("reserved provider unavailable: use env/<VARIABLE_NAME>")
	default:
		return secrets.Ref{}, errors.New("unknown provider: use env/<VARIABLE_NAME>")
	}
}

// KeyReference reports the optional F3.8 reference for a configured endpoint.
func (r Registry) KeyReference(name string) (secrets.Ref, bool) {
	reference, found := r.keys[name]
	if !found {
		return secrets.Ref{}, false
	}
	return *reference, true
}
