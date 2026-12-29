package copilot

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/testenv"
)

// roadmap: F1.2f-AC4
func TestDetectProbesRunInAPrivateHome(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the Copilot CLI adapter")
	records := t.TempDir()
	script := "#!/bin/sh\n" +
		"printf '%s' \"$HOME\" >" + records + "/home\n" +
		"printf '%s' \"$(pwd -P)\" >" + records + "/pwd\n" +
		": >\"$HOME/x\"\n: >./x\n" +
		"case \"$*\" in *--version*) echo '2025.10.02-abc123';; *--help*) echo '" + helpFlags + "';; esac\n"
	binary := filepath.Join(t.TempDir(), "copilot")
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
	if len(home) == 0 || string(home) != string(pwd) || !strings.HasPrefix(filepath.Base(string(home)), "tarmind-copilot-") {
		t.Fatalf("home=%q pwd=%q: probes must run in the private home", home, pwd)
	}
	if _, err = os.Stat(string(home)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("private home was not removed after Detect: %v", err)
	}
}

// The sentence is the recorded output of the real copilot 1.0.129
// (docs/validation/F1.2f-copilot-cli-spike.md).
// roadmap: F1.2f-AC4
func TestDetectReadsTheRecordedVersionSentence(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the Copilot CLI adapter")
	cases := map[string]struct{ output, version string }{
		"recorded 1.0.129": {"GitHub Copilot CLI 1.0.129.\nRun '\\''copilot update'\\'' to check for updates.", "1.0.129"},
		"another program":  {"Some Other CLI 1.0.129.", ""},
		"no version":       {"GitHub Copilot CLI", ""},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			report, err := newVersionProbe(t, c.output).Detect(context.Background())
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

// newVersionProbe is an adapter over a fake CLI that prints output (the inside
// of a single-quoted shell string) for --version and every required flag for
// --help.
func newVersionProbe(t *testing.T, output string) Adapter {
	t.Helper()
	script := "#!/bin/sh\ncase \"$*\" in *--version*) echo '" + output + "';; *--help*) echo '" + helpFlags + "';; esac\n"
	binary := filepath.Join(t.TempDir(), "copilot")
	if err := os.WriteFile(binary, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	return Adapter{configBoundary: tempRoot(t), Workspaces: testWorkspaces{}, Binary: binary}
}
