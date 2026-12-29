package grok

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/testenv"
)

// roadmap: F1.2e-AC4
func TestDetectProbesRunInAPrivateHome(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the Grok Build adapter")
	records := t.TempDir()
	script := "#!/bin/sh\n" +
		"printf '%s' \"$HOME\" >" + records + "/home\n" +
		"printf '%s' \"$(pwd -P)\" >" + records + "/pwd\n" +
		": >\"$HOME/x\"\n: >./x\n" +
		"case \"$*\" in *--version*) echo 'grok 1.0.92';; *--help*) echo '" + helpFlags + "';; esac\n"
	binary := filepath.Join(t.TempDir(), "grok")
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	caller := t.TempDir()
	previous, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chdir(caller); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(previous) })

	report, err := Adapter{configBoundary: tempRoot(t), Workspaces: testWorkspaces{}, Binary: binary}.Detect(context.Background())
	if err != nil || !report.Available {
		t.Fatalf("detect=%+v err=%v", report, err)
	}
	if _, err = os.Stat(filepath.Join(caller, "x")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a probe wrote into the caller's working directory: %v", err)
	}
	home, _ := os.ReadFile(filepath.Join(records, "home"))
	pwd, _ := os.ReadFile(filepath.Join(records, "pwd"))
	if len(home) == 0 || string(home) != string(pwd) || !strings.HasPrefix(filepath.Base(string(home)), "tarmind-grok-") {
		t.Fatalf("home=%q pwd=%q: probes must run in the private home", home, pwd)
	}
	if _, err = os.Stat(string(home)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("private home was not removed after Detect: %v", err)
	}
}

// The version line is the recorded output of the real grok 1.0.122
// (docs/validation/F1.2e-grok-build-spike.md).
// roadmap: F1.2e-AC4
func TestDetectReadsTheRecordedVersionLine(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the Grok Build adapter")
	cases := map[string]struct{ line, version string }{
		"recorded 1.0.122":  {"grok 1.0.122 (6601fc1d2a9d)", "1.0.122"},
		"text after commit": {"grok 1.0.122 (6601fc1d2a9d) dirty", ""},
		"not a commit":      {"grok 1.0.122 (unsupported build)", ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			report, err := newVersionProbe(t, c.line).Detect(context.Background())
			if c.version == "" {
				if err == nil || report.Available {
					t.Fatalf("detect=%+v err=%v: want a refused version line", report, err)
				}
				return
			}
			if err != nil || report.Version == nil || *report.Version != c.version {
				t.Fatalf("detect=%+v err=%v", report, err)
			}
		})
	}
}

// The recorded version line is read, and the CLI that prints it still has no
// --no-telemetry, so Detect stays closed for it.
// roadmap: F1.2e-AC4
func TestDetectRefusesTheRecordedVersionWithoutTheTelemetrySwitch(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the Grok Build adapter")
	help := strings.ReplaceAll(helpFlags, "--no-telemetry", "")
	script := "#!/bin/sh\ncase \"$*\" in *--version*) echo 'grok 1.0.122 (6601fc1d2a9d)';; *--help*) echo '" + help + "';; esac\n"
	binary := filepath.Join(t.TempDir(), "grok")
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	report, err := Adapter{configBoundary: tempRoot(t), Workspaces: testWorkspaces{}, Binary: binary}.Detect(context.Background())
	var diagnostic *Error
	if report.Available || !errors.As(err, &diagnostic) || diagnostic.Code != "unsupported_capability" {
		t.Fatalf("detect=%+v err=%v: want grok_unsupported_capability", report, err)
	}
}

// newVersionProbe is an adapter over a fake CLI that prints line for --version
// and every required flag for --help.
func newVersionProbe(t *testing.T, line string) Adapter {
	t.Helper()
	script := "#!/bin/sh\ncase \"$*\" in *--version*) echo '" + line + "';; *--help*) echo '" + helpFlags + "';; esac\n"
	binary := filepath.Join(t.TempDir(), "grok")
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return Adapter{configBoundary: tempRoot(t), Workspaces: testWorkspaces{}, Binary: binary}
}
