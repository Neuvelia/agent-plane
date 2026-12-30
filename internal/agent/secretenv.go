package agent

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// errSecretNotGranted is returned when a node configures secret_env but the run
// granted no value for it, so that no CLI starts with another login by mistake.
var errSecretNotGranted = errors.New("secret_env is configured but no secret value was granted for it; the agent was not started")

// secretVariables reads config.secret_env (variable name -> declared secret
// name; names only) and returns the variables, sorted. The graph validator owns
// the rules (E_SECRET_ENV_*) and checks the declaration. Messages quote no text
// of the graph: an entry may be a pasted value.
func secretVariables(config graph.NodeConfig, environmentRefs []string) ([]string, error) {
	raw, present := config["secret_env"]
	if !present {
		return nil, nil
	}
	entries, ok := secretEntries(raw)
	if !ok {
		return nil, errors.New("config.secret_env must map environment variable names to declared secret names")
	}
	variables := slices.Sorted(maps.Keys(entries))
	seen := map[string]bool{}
	for index, variable := range variables {
		folded := strings.ToUpper(variable)
		taken := func(ref string) bool { return strings.EqualFold(ref, variable) }
		switch {
		case !secrets.ValidEnvName(variable) || !secrets.ValidName(entries[variable]):
			return nil, fmt.Errorf("config.secret_env entry %d must name a variable and a declared secret", index)
		case seen[folded] || slices.ContainsFunc(environmentRefs, taken):
			return nil, fmt.Errorf("config.secret_env entry %d names a variable the node already sets", index)
		}
		seen[folded] = true
	}
	return variables, nil
}

func secretEntries(raw any) (map[string]string, bool) {
	var entries map[string]any
	switch value := raw.(type) {
	case map[string]string:
		return value, true
	case map[string]any:
		entries = value
	case graph.NodeConfig:
		entries = value
	default:
		return nil, false
	}
	names := make(map[string]string, len(entries))
	for variable, item := range entries {
		name, ok := item.(string)
		if !ok {
			return nil, false
		}
		names[variable] = name
	}
	return names, true
}

// AcceptsSecret reports whether the adapter the node names is registered and
// accepts variable as a login secret.
func (e Executor) AcceptsSecret(node graph.NodeDefinition, variable string) bool {
	id, _ := node.Config["adapter"].(string)
	adapter, ok := e.Adapters[AdapterID(id)].(SecretAdapter)
	return ok && adapter.ID() == AdapterID(id) && adapter.AcceptsSecret(variable)
}

// deliveredSecrets is the part of the node's grants that adapter receives: only
// the variables it accepts. Every assigned variable must have been granted; an
// attempt of a tier gets those of its own adapter (ADR-0099).
func deliveredSecrets(assigned []string, granted secrets.Env, adapter AgentAdapter) (secrets.Env, error) {
	bound := granted.Names()
	for _, variable := range assigned {
		if !slices.Contains(bound, variable) {
			return secrets.Env{}, errSecretNotGranted
		}
	}
	receiver, ok := adapter.(SecretAdapter)
	if !ok {
		return secrets.Env{}, nil
	}
	return granted.Select(func(variable string) bool {
		return slices.Contains(assigned, variable) && receiver.AcceptsSecret(variable)
	}), nil
}
