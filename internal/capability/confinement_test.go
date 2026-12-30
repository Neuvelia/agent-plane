package capability

import (
	"context"
	"testing"
	"time"
)

func confinementRow(t *testing.T, d Detector) Tool {
	t.Helper()
	tools := d.Detect(context.Background()).Tools
	last := tools[len(tools)-1]
	if last.ID != "check_confinement" || last.Kind != "tool" || last.Version != "" {
		t.Fatalf("last row %+v of %+v", last, tools)
	}
	return last
}

// The row is available only after the probe passed, and otherwise has a fixed
// reason.
//
// roadmap: F3.9f-AC5
func TestCheckConfinementRowSaysWhatTheProbeFound(t *testing.T) {
	for name, c := range map[string]struct {
		found  Confinement
		status Status
		reason string
	}{
		"held":          {Confinement{Localhost: true}, StatusAvailable, ReasonNone},
		"no localhost":  {Confinement{}, StatusAvailable, ReasonLocalhostUnavailable},
		"no writes":     {Confinement{Missing: ReasonNoWriteLimit, Localhost: true}, StatusError, ReasonNoWriteLimit},
		"no network":    {Confinement{Missing: ReasonNoNetworkLimit}, StatusError, ReasonNoNetworkLimit},
		"no list":       {Confinement{Missing: ReasonNoCredentialLimit}, StatusError, ReasonNoCredentialLimit},
		"other":         {Confinement{Missing: ReasonProbeFailed}, StatusError, ReasonProbeFailed},
		"unknown words": {Confinement{Missing: "/home/someone/.ssh"}, StatusError, ReasonProbeFailed},
	} {
		t.Run(name, func(t *testing.T) {
			d := Detector{GOOS: "linux", CheckConfinement: func(context.Context) Confinement { return c.found }}
			if got := confinementRow(t, d); got.Status != c.status || got.Reason != c.reason {
				t.Fatalf("row %+v, want %s %s", got, c.status, c.reason)
			}
		})
	}
}

// roadmap: F3.9f-AC5
func TestCheckConfinementIsNotProbedOffLinux(t *testing.T) {
	for _, goos := range []string{"darwin", "windows"} {
		d := Detector{GOOS: goos, CheckConfinement: func(context.Context) Confinement {
			t.Errorf("probed on %s", goos)
			return Confinement{}
		}}
		if got := confinementRow(t, d); got.Status != StatusUnsupportedPlatform || got.Reason != ReasonPlatformNotSupported {
			t.Fatalf("%s: row %+v", goos, got)
		}
	}
}

// A probe that does not answer in time is not a passed one.
//
// roadmap: F3.9f-AC5
func TestCheckConfinementProbeHasATimeLimit(t *testing.T) {
	d := Detector{GOOS: "linux", Timeout: time.Millisecond, CheckConfinement: func(ctx context.Context) Confinement {
		<-ctx.Done()
		return Confinement{Localhost: true}
	}}
	if got := confinementRow(t, d); got.Status != StatusError || got.Reason != ReasonProbeTimeout {
		t.Fatalf("row %+v", got)
	}
}

// Once the profile has passed, only the localhost question can run out of time.
//
// roadmap: F3.9f-AC5
func TestProvenProfileStaysAvailableWhenTheProbeRunsOutOfTime(t *testing.T) {
	d := Detector{GOOS: "linux", Timeout: time.Millisecond, CheckConfinement: func(ctx context.Context) Confinement {
		<-ctx.Done()
		return Confinement{Proven: true}
	}}
	if got := confinementRow(t, d); got.Status != StatusAvailable || got.Reason != ReasonLocalhostUnavailable {
		t.Fatalf("row %+v", got)
	}
}

// An engine that stops during the probe has no answer to give.
//
// roadmap: F3.9f-AC5
func TestProbeOfAStoppingEngineIsNotAPass(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d := Detector{GOOS: "linux", CheckConfinement: func(context.Context) Confinement {
		return Confinement{Proven: true, Localhost: true}
	}}
	tools := d.Detect(ctx).Tools
	if got := tools[len(tools)-1]; got.Status != StatusError || got.Reason != ReasonProbeFailed {
		t.Fatalf("row %+v", got)
	}
}

func TestDetectorWithoutAConfinementProbeHasNoRow(t *testing.T) {
	for _, tool := range (Detector{GOOS: "linux"}).Detect(context.Background()).Tools {
		if tool.ID == "check_confinement" {
			t.Fatalf("row %+v", tool)
		}
	}
}
