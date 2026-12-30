package capability

import (
	"context"
	"errors"
	"slices"
)

const (
	checkConfinementID = "check_confinement"
	kindTool           = "tool"
)

// Confinement is what the probe of check confinement found (F3.9f).
type Confinement struct {
	// Missing is the reason code of the element this machine lacks, and empty
	// when the whole profile can be applied.
	Missing string
	// Proven says that the whole profile passed. What runs out of time after
	// that can only be the question about the localhost.
	Proven bool
	// Localhost says that a confined check gets a localhost of its own.
	Localhost bool
}

// missingElements are the reasons a probe may give.
var missingElements = []string{ReasonProbeFailed, ReasonNoWriteLimit, ReasonNoNetworkLimit, ReasonNoCredentialLimit}

// confinement is the check_confinement row: available only after the probe
// passed, within the probe's time limit.
func (d Detector) confinement(ctx context.Context, goos string) Tool {
	t := Tool{ID: checkConfinementID, Kind: kindTool}
	if goos != "linux" {
		t.Status, t.Reason = StatusUnsupportedPlatform, ReasonPlatformNotSupported
		return t
	}
	pctx, cancel := context.WithTimeout(ctx, d.probeTimeout())
	defer cancel()
	found := d.CheckConfinement(pctx)
	switch {
	case ctx.Err() == nil && !found.Proven && errors.Is(pctx.Err(), context.DeadlineExceeded):
		t.Status, t.Reason = StatusError, ReasonProbeTimeout
	case ctx.Err() != nil:
		t.Status, t.Reason = StatusError, ReasonProbeFailed
	case found.Missing != "":
		t.Status, t.Reason = StatusError, ReasonProbeFailed
		if slices.Contains(missingElements, found.Missing) {
			t.Reason = found.Missing
		}
	case !found.Localhost:
		t.Status, t.Reason = StatusAvailable, ReasonLocalhostUnavailable
	default:
		t.Status = StatusAvailable
	}
	return t
}
