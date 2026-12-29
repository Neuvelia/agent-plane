package main

import "context"

// configBoundaryKey is the context key of the last ancestor directory the CLI
// adapters' workspace-configuration walk inspects. Only the end-to-end tests
// of this package set it, so a stray entry above their temp directory (for
// example /tmp/.env) cannot fail them. Production never sets it: the walk then
// goes to the filesystem root, skipping only the CLI's user-level entries in
// the real home (ADR-0053 to ADR-0057).
type configBoundaryKey struct{}

// configBoundary is the walk boundary ctx carries; empty means none.
func configBoundary(ctx context.Context) string {
	boundary, _ := ctx.Value(configBoundaryKey{}).(string)
	return boundary
}
