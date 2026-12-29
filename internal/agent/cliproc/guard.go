package cliproc

import (
	"context"
	"reflect"

	"github.com/Neuvelia/tarmind/internal/agent"
)

// Guard records the baseline of the Git control files through the Workspaces
// port (ADR-0051 §4). The guard itself is shared by every adapter (gitstate);
// this only reports its failures with the adapter's git code. A port that
// yields no guard fails closed before the child starts.
func (e GitEvidence) Guard(ctx context.Context, root string) (agent.GitGuard, error) {
	guard, err := e.Workspaces.GitGuard(ctx, root)
	if err != nil {
		return nil, e.guardFailure(err)
	}
	if isNilGuard(guard) {
		// Fail closed before the child starts: no guard means no verification.
		return nil, e.Fail("git", "cannot resolve the Git directory (Git 2.5 or later is required)", nil)
	}
	return guard, nil
}

// Verify fails with the adapter's git code when a guarded Git file changed
// during the run.
func (e GitEvidence) Verify(ctx context.Context, guard agent.GitGuard) error {
	if err := guard.Verify(ctx); err != nil {
		return e.guardFailure(err)
	}
	return nil
}

func (e GitEvidence) guardFailure(err error) error {
	message, cause := agent.GuardFailure(err)
	return e.Fail("git", message, cause)
}

// isNilGuard reports a nil interface or one holding a nil pointer. It does not
// see a nil map, func, chan or slice guard, or a non-nil value whose Verify is
// broken; those are composition errors the nil-guard test cannot catch, and
// the adapter-table guard conformance test (cmd/tarmind) covers the wiring.
func isNilGuard(guard agent.GitGuard) bool {
	if guard == nil {
		return true
	}
	value := reflect.ValueOf(guard)
	return value.Kind() == reflect.Ptr && value.IsNil()
}
