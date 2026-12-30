package runtime

import "github.com/Neuvelia/tarmind/internal/domain/graph"

// SecretReceiver is an optional capability of an Executor: it states which
// assigned variables it hands to the process of a node. An executor that does
// not declare the capability, or not for a variable, would silently drop a
// secret, so preflight fails closed with secret_delivery_unsupported instead
// (F3.8, ADR-0029, ADR-0099). node is one tier of a tiered loop, else the node
// itself; the answer must not depend on any secret value.
type SecretReceiver interface {
	ReceivesSecret(node graph.NodeDefinition, variable string) bool
}
