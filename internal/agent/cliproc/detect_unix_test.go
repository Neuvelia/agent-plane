//go:build darwin || linux

package cliproc_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
	"github.com/Neuvelia/tarmind/internal/proctree"
)

// fakeCLI is a hand-written probe runner: it answers --version and the help
// probe with fixed text and records every Spec it was given.
type fakeCLI struct {
	version, help string
	err           error
	specs         []cliproc.Spec
	deadlines     []time.Duration
}

func (f *fakeCLI) run(ctx context.Context, spec cliproc.Spec) error {
	f.specs = append(f.specs, spec)
	if deadline, ok := ctx.Deadline(); ok {
		f.deadlines = append(f.deadlines, time.Until(deadline))
	}
	if f.err != nil {
		return f.err
	}
	out := f.help
	if len(spec.Args) == 1 && spec.Args[0] == "--version" {
		out = f.version
	}
	_, err := spec.Stdout.Write([]byte(out))
	return err
}

// homes is a fake private-HOME port that records what it created and removed.
type homes struct{ created, removed []string }

func (h *homes) create(workspace string) (string, error) {
	if workspace != "" {
		return "", errors.New("probes have no workspace")
	}
	h.created = append(h.created, "/private/home")
	return "/private/home", nil
}

func (h *homes) remove(home string) error {
	h.removed = append(h.removed, home)
	return nil
}

func executable(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-cli")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

// detector returns a Detector over fakes; calls records every fail call.
func detector(t *testing.T, cli *fakeCLI, home *homes, calls *[]failCall) cliproc.Detector {
	t.Helper()
	return cliproc.Detector{
		Binary:      executable(t),
		Policy:      proctree.Policy{Grace: 7 * time.Millisecond},
		Name:        "Fake",
		DisplayName: "Fake CLI",
		BinaryFlag:  "--fake-bin",
		Fail:        recordingFail(calls),
		Run:         cli.run,
		NewHome:     home.create,
		RemoveHome:  home.remove,
		Environment: func(home string) []string { return []string{"HOME=" + home} },
		Version:     regexp.MustCompile(`^v([0-9.]+)\s*$`),
		FlagChecks: []cliproc.FlagCheck{
			{Flags: []string{"--safe"}, Message: "Fake cannot be made safe"},
			{Flags: []string{"--safe", "--json"}, Message: "Fake lacks required flags"},
		},
		Remedy: "use a standalone binary",
	}
}

func TestDetectorReportsTheVersionFromBoundedProbesInThePrivateHome(t *testing.T) {
	cli, home, calls := &fakeCLI{version: "v1.2.3\n", help: "--safe, --json"}, &homes{}, []failCall{}
	d := detector(t, cli, home, &calls)
	report, err := d.Detect(context.Background())
	if err != nil || !report.Available || report.Version == nil || *report.Version != "1.2.3" || report.DisplayName != "Fake CLI" {
		t.Fatalf("report=%+v err=%v", report, err)
	}
	if !*report.CorrectionFeedback || !*report.Cancellation || report.Streaming != nil || !*report.Workspace || *report.UsageReporting {
		t.Fatalf("capabilities=%+v", report)
	}
	if len(cli.specs) != 2 || cli.specs[0].Args[0] != "--version" || strings.Join(cli.specs[1].Args, " ") != "--help" {
		t.Fatalf("probes=%+v", cli.specs)
	}
	for i, spec := range cli.specs {
		if spec.Binary != d.Binary || spec.Dir != "/private/home" || strings.Join(spec.Env, " ") != "HOME=/private/home" || spec.Policy != d.Policy {
			t.Fatalf("probe spec=%+v", spec)
		}
		if cli.deadlines[i] <= 0 || cli.deadlines[i] > 10*time.Second {
			t.Fatalf("probe deadline=%v", cli.deadlines[i])
		}
	}
	if strings.Join(home.removed, " ") != "/private/home" {
		t.Fatalf("home removed=%v", home.removed)
	}
}

func TestDetectorUsesTheConfiguredHelpProbeAndVersionText(t *testing.T) {
	cli, calls := &fakeCLI{version: "v2.0\ncommit abc\n", help: "--safe --json"}, []failCall{}
	d := detector(t, cli, &homes{}, &calls)
	d.HelpArgs = []string{"run", "--help"}
	d.VersionText = func(output string) string { first, _, _ := strings.Cut(output, "\n"); return first }
	report, err := d.Detect(context.Background())
	if err != nil || *report.Version != "2.0" || strings.Join(cli.specs[1].Args, " ") != "run --help" {
		t.Fatalf("report=%+v err=%v probes=%+v", report, err, cli.specs)
	}
}

func TestDetectorMissingBinaryIsUnavailableWithoutProbing(t *testing.T) {
	cli, calls := &fakeCLI{}, []failCall{}
	d := detector(t, cli, &homes{}, &calls)
	d.Binary = filepath.Join(t.TempDir(), "absent")
	report, err := d.Detect(context.Background())
	if err != nil || report.Available || len(cli.specs) != 0 || report.DisplayName != "Fake CLI" {
		t.Fatalf("report=%+v err=%v probes=%d", report, err, len(cli.specs))
	}
}

func TestDetectorRejectsAnUnusableBinary(t *testing.T) {
	notExecutable := filepath.Join(t.TempDir(), "plain")
	if err := os.WriteFile(notExecutable, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct{ binary, message string }{
		"relative":       {"fake-cli", "configure an absolute --fake-bin path"},
		"not executable": {notExecutable, "Fake binary must be an executable file"},
		"directory":      {t.TempDir(), "Fake binary must be an executable file"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			cli, calls := &fakeCLI{}, []failCall{}
			d := detector(t, cli, &homes{}, &calls)
			d.Binary = c.binary
			if _, err := d.Detect(context.Background()); err == nil || len(calls) != 1 || calls[0].code != "detection" || calls[0].message != c.message || len(cli.specs) != 0 {
				t.Fatalf("err=%v calls=%+v probes=%d", err, calls, len(cli.specs))
			}
		})
	}
}

func TestDetectorRejectsAnUnsupportedVersionBeforeTheHelpProbe(t *testing.T) {
	cli, home, calls := &fakeCLI{version: "1.2.3", help: "--safe --json"}, &homes{}, []failCall{}
	report, err := detector(t, cli, home, &calls).Detect(context.Background())
	if err == nil || report.Available || len(cli.specs) != 1 || len(calls) != 1 || calls[0].code != "detection" || calls[0].message != "Fake version response is unsupported" {
		t.Fatalf("err=%v calls=%+v probes=%d", err, calls, len(cli.specs))
	}
	if len(home.removed) != 1 {
		t.Fatalf("home not removed: %v", home.removed)
	}
}

func TestDetectorFailsClosedWithTheFirstFailingFlagCheck(t *testing.T) {
	cases := map[string]struct{ help, message string }{
		"first check":  {"--json", "Fake cannot be made safe"},
		"second check": {"--safe, other", "Fake lacks required flags"},
		"prefix only":  {"--safer --json", "Fake cannot be made safe"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			cli, calls := &fakeCLI{version: "v1.0", help: c.help}, []failCall{}
			report, err := detector(t, cli, &homes{}, &calls).Detect(context.Background())
			if err == nil || report.Available || report.Version != nil || len(calls) != 1 || calls[0].code != "unsupported_capability" || calls[0].message != c.message {
				t.Fatalf("report=%+v err=%v calls=%+v", report, err, calls)
			}
		})
	}
}

func TestDetectorProbeFailureCarriesTheRemedyAndCause(t *testing.T) {
	cause := errors.New("exit status 127")
	cli, home, calls := &fakeCLI{err: cause}, &homes{}, []failCall{}
	_, err := detector(t, cli, home, &calls).Detect(context.Background())
	want := "Fake capability probe failed or exceeded bounds; use a standalone binary"
	if err == nil || len(calls) != 1 || calls[0].code != "detection" || calls[0].message != want || !errors.Is(calls[0].cause, cause) {
		t.Fatalf("err=%v calls=%+v", err, calls)
	}
	if len(home.removed) != 1 {
		t.Fatalf("home not removed: %v", home.removed)
	}
}

func TestDetectorOversizedProbeOutputFailsClosed(t *testing.T) {
	cli, calls := &fakeCLI{version: "v1.0 " + strings.Repeat("x", 1<<20)}, []failCall{}
	_, err := detector(t, cli, &homes{}, &calls).Detect(context.Background())
	if err == nil || len(calls) != 1 || !strings.HasPrefix(calls[0].message, "Fake capability probe failed or exceeded bounds") || calls[0].cause != nil {
		t.Fatalf("err=%v calls=%+v", err, calls)
	}
}
