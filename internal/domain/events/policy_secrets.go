package events

import "fmt"

// SchemaPolicySecrets is the first event schema (24, ADR-0086, F3.9a) whose
// policy_violation may carry the permission value secrets (a secret found in a
// workspace, since F3.9a T6b) or the reason scan_unobserved (a scan window that
// could not be read, F3.9a follow-up #448). A reader of schema 23 or older
// rejects a newer log as an unsupported schema (ADR-0027 decision 3), and this
// reader rejects either value in a log stamped below 24.
const SchemaPolicySecrets = 24

// PolicyReasonScanUnobserved names a node run whose scan window could not be
// read although the node holds a secret grant or a detected paths.write: no
// evidence exists either way. Enforce mode blocks the node (fail closed);
// audit mode records it (ADR-0086).
const PolicyReasonScanUnobserved = "scan_unobserved"

// validatePolicyViolationSchema rejects the schema 24 values in an older log,
// as schema 17 did for the executor_abandoned reasons it widened.
func validatePolicyViolationSchema(e Event, p PolicyViolationPayload) error {
	if e.SchemaVersion == 0 || e.SchemaVersion >= SchemaPolicySecrets {
		return nil
	}
	if p.Permission == PolicyPermissionSecrets || p.Reason == PolicyReasonScanUnobserved {
		return fmt.Errorf("policy_violation %s/%s requires schema %d", p.Permission, p.Reason, SchemaPolicySecrets)
	}
	return nil
}

// validPolicyPairing keeps each schema 24 value to the pairs ADR-0086 defines:
// permission secrets only with secret_in_workspace or scan_unobserved, and
// scan_unobserved only for the two permissions a scan window observes.
func validPolicyPairing(permission, reason string) bool {
	switch {
	case permission == PolicyPermissionSecrets:
		return reason == PolicyReasonSecretInWorkspace || reason == PolicyReasonScanUnobserved
	case reason == PolicyReasonScanUnobserved:
		return permission == PolicyPermissionPathsWrite
	}
	return true
}
