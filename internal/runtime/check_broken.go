package runtime

import "github.com/Neuvelia/tarmind/internal/domain/events"

// brokenCheckReason says why the check of an attempt could not run: a red
// test_command Check Result with exit 126 or 127, which no correction can turn
// green (ADR-0042, amendment 2026-12-30). It is "" for every other result. The
// reason has the form of a baseline's check_broken.
func brokenCheckReason(check *events.GateCheckPayload) string {
	if check == nil || check.Kind != events.CheckTestCommand || check.Verdict != events.CheckRed ||
		len(check.Evidence) != 1 || check.Evidence[0].ExitCode == nil ||
		events.ClassifyBaseline(*check.Evidence[0].ExitCode) != events.BaselineCheckBroken {
		return ""
	}
	return brokenReason(check.Evidence[0])
}
