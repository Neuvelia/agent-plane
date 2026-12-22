package gitstate

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestNewLineEndingsNormalisesValuesAsGitReadsThem(t *testing.T) {
	for _, tc := range []struct{ autoCRLF, eol, want string }{
		{"", "", ""},
		{"TRUE", "", "-c core.autocrlf=true"},
		{"on", "CRLF", "-c core.autocrlf=true -c core.eol=crlf"},
		{"0", "native", "-c core.autocrlf=false -c core.eol=native"},
		{"Input", "lf", "-c core.autocrlf=input -c core.eol=lf"},
		{"", "unknown", ""},
	} {
		got, err := NewLineEndings(tc.autoCRLF, tc.eol)
		if err != nil || strings.Join(got.config(), " ") != tc.want {
			t.Errorf("%q, %q: %q, %v; want %q", tc.autoCRLF, tc.eol, got.config(), err, tc.want)
		}
	}
	if _, err := NewLineEndings("maybe", ""); err == nil {
		t.Error("Git itself rejects this core.autocrlf, so it must not be guessed")
	}
}

// userConfig makes content the global configuration of the test user.
func userConfig(t *testing.T, content string) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "config")
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", file)
}

func TestReadLineEndingsFollowsTheUsersConfiguration(t *testing.T) {
	for _, tc := range []struct{ name, global, local, want string }{
		{"unset", "[user]\n\tname = x\n", "", ""},
		{"global", "[core]\n\tautocrlf = true\n\teol = crlf\n", "", "-c core.autocrlf=true -c core.eol=crlf"},
		{"the repository wins", "[core]\n\tautocrlf = true\n", "input", "-c core.autocrlf=input"},
		{"a key without a value is true", "[core]\n\tautocrlf\n", "", "-c core.autocrlf=true"},
		{"other keys stay out", "[core]\n\tautocrlf = false\n\tsymlinks = false\n", "", "-c core.autocrlf=false"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := runTestRepo(t)
			if tc.local != "" {
				if _, err := Run(context.Background(), dir, RunOptions{}, "config", "core.autocrlf", tc.local); err != nil {
					t.Fatal(err)
				}
			}
			userConfig(t, tc.global)
			got, err := readLineEndings(context.Background(), dir)
			if err != nil || strings.Join(got.config(), " ") != tc.want {
				t.Fatalf("%q, %v; want %q", got.config(), err, tc.want)
			}
		})
	}
}

func TestReadLineEndingsReportsABrokenConfiguration(t *testing.T) {
	dir := runTestRepo(t)
	for _, content := range []string{"[core\n", "[core]\n\tautocrlf = maybe\n"} {
		userConfig(t, content)
		if got, err := readLineEndings(context.Background(), dir); err == nil {
			t.Errorf("%q: got %q, want an error", content, got.config())
		}
	}
}

func TestEffectiveLineEndingsIgnoresUserConfigurationOutsideWindows(t *testing.T) {
	dir := runTestRepo(t)
	userConfig(t, "[core]\n\tautocrlf = true\n")
	want := ""
	if runtime.GOOS == windowsOS {
		want = "-c core.autocrlf=true"
	}
	got, err := EffectiveLineEndings(context.Background(), dir)
	if err != nil || strings.Join(got.config(), " ") != want {
		t.Fatalf("%q, %v; want %q", got.config(), err, want)
	}
}

func TestRunPassesTheLineEndingsOfItsContextOnly(t *testing.T) {
	dir := runTestRepo(t)
	userConfig(t, "[core]\n\tautocrlf = true\n")
	settings, err := NewLineEndings("input", "")
	if err != nil {
		t.Fatal(err)
	}
	if res, err := Run(WithLineEndings(context.Background(), settings), dir, RunOptions{}, "config", "--get", "core.autocrlf"); err != nil || strings.TrimSpace(string(res.Stdout)) != "input" {
		t.Fatalf("%q, %v", res.Stdout, err)
	}
	if res, err := Run(context.Background(), dir, RunOptions{}, "config", "--get", "core.autocrlf"); err == nil {
		t.Fatalf("Run read the user's configuration: %q", res.Stdout)
	}
}
