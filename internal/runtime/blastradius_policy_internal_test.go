package runtime

import (
	"reflect"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/blastradius"
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// What one policy_evaluated record says to the approval level (F3.9d T5).
func TestPermissionsOfAPolicyRecord(t *testing.T) {
	permission := func(name string, requested, applied bool, state string, value ...string) events.PolicyPermission {
		return events.PolicyPermission{Name: name, Requested: requested, Applied: applied, State: state, Value: value}
	}
	network := permission("network", true, true, "prevented", "off")
	writes := permission("paths_write", true, true, "prevented", "out/**")
	cases := map[string]struct {
		record events.PolicyEvaluatedPayload
		want   blastradius.Permissions
	}{
		"both held": {events.PolicyEvaluatedPayload{Permissions: []events.PolicyPermission{network, writes}}, blastradius.Permissions{}},
		"secrets only": {events.PolicyEvaluatedPayload{Secrets: []events.PolicySecret{{Name: "token"}}},
			blastradius.Permissions{Secrets: true, Unheld: true}},
		"network absent": {events.PolicyEvaluatedPayload{Permissions: []events.PolicyPermission{permission("network", false, false, "unobserved"), writes}},
			blastradius.Permissions{Unheld: true}},
		"network on, value redacted": {events.PolicyEvaluatedPayload{Permissions: []events.PolicyPermission{permission("network", false, false, "unobserved", "<redacted>"), writes}},
			blastradius.Permissions{Network: true, Unheld: true}},
		"writes root not held": {events.PolicyEvaluatedPayload{Permissions: []events.PolicyPermission{permission("network", true, false, "unobserved", "off"), permission("paths_write", true, false, "unenforceable", "out/**")}},
			blastradius.Permissions{WritesOutsideWorkspace: true, Unheld: true}},
		"shell and commands are no input": {events.PolicyEvaluatedPayload{Permissions: []events.PolicyPermission{permission("commands", true, true, "prevented"), permission("shell", true, true, "prevented", "off")}},
			blastradius.Permissions{Unheld: true}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := permissionsOf(tc.record); got != tc.want {
				t.Fatalf("permissions = %+v, want %+v", got, tc.want)
			}
		})
	}
}

// Only an unread paths.write window is a missing fact; one opened for secrets
// says nothing about the changed files.
func TestOnlyAnUnreadPathsWriteScanIsAMissingFact(t *testing.T) {
	for permission, want := range map[string]bool{events.PolicyPermissionPathsWrite: true, events.PolicyPermissionSecrets: false} {
		var facts policyFacts
		facts.violated(events.PolicyViolationPayload{Permission: permission, Reason: events.PolicyReasonScanUnobserved})
		if facts.unobserved != want {
			t.Errorf("%s: unobserved = %t, want %t", permission, facts.unobserved, want)
		}
	}
}

// Each violation adds its paths and its count; one without paths is remembered.
func TestViolationsKeepTheirCountsAndPathlessness(t *testing.T) {
	var facts policyFacts
	for _, v := range []events.PolicyViolationPayload{{Evidence: []string{"a"}, Omitted: 3}, {Omitted: 2}} {
		v.Reason = events.PolicyReasonOutOfScopeWrite
		facts.violated(v)
	}
	want := &blastradius.OutOfScope{Paths: []string{"a"}, Pathless: true, Omitted: 5}
	if !reflect.DeepEqual(facts.stray, want) {
		t.Fatalf("stray = %+v, want %+v", facts.stray, want)
	}
}
