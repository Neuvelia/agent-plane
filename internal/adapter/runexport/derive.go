package runexport

import (
	"unicode/utf8"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// MaxReasonCodeBytes bounds Attempt reason codes (F3.7 requirement 4).
const MaxReasonCodeBytes = 256

const (
	verdictRed   = "red"
	verdictGreen = "green"
)

// named returns the check named by attempt_finished.check_id, if present.
func (a Attempt) named() (Check, bool) {
	if a.CheckID == "" {
		return Check{}, false
	}
	for _, c := range a.Checks {
		if c.CheckID == a.CheckID {
			return c, true
		}
	}
	return Check{}, false
}

// unfinishedSearch returns the attached secret search that was not finished.
func (a Attempt) unfinishedSearch() (Check, bool) {
	for _, c := range a.Checks {
		if events.IsUnfinishedSecretSearch(events.CheckKind(c.Kind), c.Reason) {
			return c, true
		}
	}
	return Check{}, false
}

// Verdict is the verdict of the check named by attempt_finished.check_id;
// otherwise red if any attached check is red, else green if any is attached,
// else empty (unknown).
func (a Attempt) Verdict() string {
	if c, ok := a.named(); ok {
		return c.Verdict
	}
	verdict := ""
	for _, c := range a.Checks {
		if c.Verdict == verdictRed {
			return verdictRed
		}
		verdict = verdictGreen
	}
	return verdict
}

// ReasonCode is the reason of the check Verdict uses, else the node's
// failure kind (never for an attempt of an abandoned node run), else empty. It
// is empty when the check is green and the node succeeded, and is cut at
// MaxReasonCodeBytes on a UTF-8 boundary. A green verdict that rests on a secret
// search that was not finished always has the reason of that search, even in
// place of a failure kind: that verdict is never shown alone (ADR-0029,
// "secrets on Windows", S5).
func (n Node) ReasonCode(a Attempt) string {
	reason := n.FailureKind
	if a.abandoned {
		reason = ""
	}
	if c, ok := a.named(); ok {
		if c.Verdict == verdictGreen && n.Status == "succeeded" {
			return ""
		}
		reason = c.Reason
	} else if c, ok := a.unfinishedSearch(); ok && a.Verdict() == verdictGreen {
		reason = c.Reason
	}
	return cutUTF8(reason, MaxReasonCodeBytes)
}

func cutUTF8(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	end := limit
	for end > 0 && !utf8.RuneStart(s[end]) {
		end--
	}
	return s[:end]
}
