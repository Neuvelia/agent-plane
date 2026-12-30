package model

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// Registry holds runner endpoints outside the graph (ADR-0066 decision 4).
type Registry struct {
	endpoints map[string]Endpoint
	// A pointer keeps the variable name out of reflection-based formatting.
	keys map[string]*secrets.Ref
}

// ParseEndpoints reads all --model-endpoint values after flag collection.
// Returning errors directly from flag.Value.Set would echo the raw argument.
func ParseEndpoints(values []string) (Registry, error) {
	endpoints := make(map[string]Endpoint, len(values))
	for index, value := range values {
		name, address, found := strings.Cut(value, "=")
		if !found {
			return Registry{}, fmt.Errorf("--model-endpoint #%d: expected NAME=URL", index+1)
		}
		endpoint, err := NewEndpoint(name, address)
		if err != nil {
			return Registry{}, fmt.Errorf("--model-endpoint #%d: %w", index+1, err)
		}
		if _, exists := endpoints[name]; exists {
			return Registry{}, fmt.Errorf("--model-endpoint #%d: duplicate endpoint name", index+1)
		}
		endpoints[name] = endpoint
	}
	return Registry{endpoints: endpoints}, nil
}

// Lookup requires an exact name, even when only one endpoint is configured.
func (r Registry) Lookup(name string) (Endpoint, error) {
	endpoint, found := r.endpoints[name]
	if !found {
		return Endpoint{}, errors.New("unknown model endpoint: configure it with --model-endpoint NAME=URL")
	}
	return endpoint, nil
}
