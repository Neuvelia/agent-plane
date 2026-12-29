package claudecode

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

const tokenValue = "sk-ant-oat01-account-token-value"

// apiKeyArgv is the ADR-0051 argv as it was before account tokens (ADR-0081):
// the API-key mode must keep it byte for byte.
var apiKeyArgv = []string{
	"-p",
	"--output-format", "stream-json", "--verbose", "--input-format", "text",
	"--json-schema", resultSchema,
	"--no-session-persistence",
	"--permission-mode", "acceptEdits", "--permission-prompts", "none",
	"--tools", "Read,Edit,Write,Glob,Grep",
	"--strict-mcp-config", "--disable-slash-commands",
	"--bare",
}

// recordingFake is a fake CLI that records its argv (NUL-separated), its
// environment, its stdin and every file under its HOME into RECORD_DIR.
func recordingFake(t *testing.T, records string) string {
	t.Helper()
	testenv.RequireExecutable(t, "/usr/bin/env")
	testenv.RequireExecutable(t, "/usr/bin/find")
	t.Setenv("RECORD_DIR", records)
	body := `printf '%s\000' "$@" >"$RECORD_DIR/argv"
/usr/bin/env >"$RECORD_DIR/env"
/usr/bin/find "$HOME" -type f -exec /bin/cat {} + >"$RECORD_DIR/homefiles"
` + emit(recResult)
	script := fake(t, body)
	b, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	b = bytes.Replace(b, []byte("cat >/dev/null"), []byte("cat >\"$RECORD_DIR/stdin\""), 1)
	if err := os.WriteFile(script, b, 0o700); err != nil {
		t.Fatal(err)
	}
	return script
}

func readRecord(t *testing.T, records, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(records, name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// recordedArgv splits the NUL-terminated argv record.
func recordedArgv(t *testing.T, records string) []string {
	t.Helper()
	return strings.Split(strings.TrimSuffix(string(readRecord(t, records, "argv")), "\x00"), "\x00")
}

// recordedEnvironment parses the env record without the variables the
// recording shell adds itself.
func recordedEnvironment(t *testing.T, records string) map[string]string {
	t.Helper()
	got := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(readRecord(t, records, "env"))), "\n") {
		if name, value, ok := strings.Cut(line, "="); ok && !shellAdded[name] {
			got[name] = value
		}
	}
	return got
}

// roadmap: F1.2b-AC12
// Naming CLAUDE_CODE_OAUTH_TOKEN selects account-token mode: --bare (which
// never reads OAuth) is replaced by --setting-sources "" next to
// --strict-mcp-config, CLAUDE.md files are switched off, and the token reaches
// the child only through its environment: never argv, stdin or a file in the
// private HOME.
func TestAccountTokenModeDeliversTheTokenOnlyThroughTheEnvironment(t *testing.T) {
	records := t.TempDir()
	script := recordingFake(t, records)
	t.Setenv(accountTokenName, tokenValue)
	in := agent.AgentExecutionInput{Workspace: repo(t), Task: "t", EnvironmentRefs: []string{"RECORD_DIR", accountTokenName}}
	if _, err := (Adapter{Workspaces: testWorkspaces{}, Binary: script}).Execute(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	want := append(append([]string{}, apiKeyArgv[:len(apiKeyArgv)-1]...), "--setting-sources", "")
	if got := recordedArgv(t, records); !reflect.DeepEqual(got, want) {
		t.Fatalf("argv\ngot  %q\nwant %q", got, want)
	}
	env := recordedEnvironment(t, records)
	home := env["HOME"]
	wantEnv := map[string]string{
		"RECORD_DIR": records, accountTokenName: tokenValue,
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1", "DISABLE_AUTOUPDATER": "1",
		"CLAUDE_CODE_DISABLE_CLAUDE_MDS": "1",
		"HOME":                           home, "CLAUDE_CONFIG_DIR": filepath.Join(home, "config"),
	}
	if home == "" || !reflect.DeepEqual(env, wantEnv) {
		t.Fatalf("child environment\ngot  %v\nwant %v", env, wantEnv)
	}
	for _, name := range []string{"argv", "stdin", "homefiles"} {
		if bytes.Contains(readRecord(t, records, name), []byte(tokenValue)) {
			t.Fatalf("the token reached %s", name)
		}
	}
}

// roadmap: F1.2b-AC13
// Without the account token the argv is the ADR-0051 argv byte for byte,
// whether the API key or no credential is named, and the environment gains
// nothing.
func TestAPIKeyModeKeepsTheADR0051Invocation(t *testing.T) {
	for name, refs := range map[string][]string{"api key": {"RECORD_DIR", apiKeyName}, "no credential": {"RECORD_DIR"}} {
		t.Run(name, func(t *testing.T) {
			records := t.TempDir()
			script := recordingFake(t, records)
			t.Setenv(apiKeyName, "api-key-value")
			in := agent.AgentExecutionInput{Workspace: repo(t), Task: "t", EnvironmentRefs: refs}
			if _, err := (Adapter{Workspaces: testWorkspaces{}, Binary: script}).Execute(context.Background(), in); err != nil {
				t.Fatal(err)
			}
			if got := recordedArgv(t, records); !reflect.DeepEqual(got, apiKeyArgv) {
				t.Fatalf("argv\ngot  %q\nwant %q", got, apiKeyArgv)
			}
			env := recordedEnvironment(t, records)
			if _, ok := env["CLAUDE_CODE_DISABLE_CLAUDE_MDS"]; ok || len(env) != len(refs)+4 {
				t.Fatalf("API-key mode environment changed: %v", env)
			}
		})
	}
}

// roadmap: F1.2b-AC13
// Naming both credentials is refused before the child starts, because the
// CLI's own precedence, not the graph, would pick one.
func TestBothCredentialsAreRefusedBeforeTheChildStarts(t *testing.T) {
	records := t.TempDir()
	t.Setenv("RECORD_DIR", records)
	t.Setenv(apiKeyName, "api-key-value")
	t.Setenv(accountTokenName, tokenValue)
	script := fake(t, `: >"$RECORD_DIR/started"`+"\n"+emit(recResult))
	in := agent.AgentExecutionInput{Workspace: repo(t), Task: "t", EnvironmentRefs: []string{"RECORD_DIR", accountTokenName, apiKeyName}}
	_, err := Adapter{Workspaces: testWorkspaces{}, Binary: script}.Execute(context.Background(), in)
	requireKind(t, err, "claude_environment")
	if !strings.Contains(err.Error(), apiKeyName) || !strings.Contains(err.Error(), accountTokenName) || strings.Contains(err.Error(), tokenValue) {
		t.Fatalf("error does not name both variables, or carries a value: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(records, "started")); !errors.Is(statErr, os.ErrNotExist) {
		t.Fatalf("the child started: %v", statErr)
	}
}

// roadmap: F1.2b-AC13
// Detection cannot know the mode, so it requires the isolation flags of both:
// a CLI without --setting-sources fails closed.
func TestDetectRequiresTheFlagsOfBothModes(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the Claude Code adapter")
	without := strings.Join(requiredFlags[:len(requiredFlags)-1], " ")
	if requiredFlags[len(requiredFlags)-1] != "--setting-sources" || !strings.Contains(without, "--bare") {
		t.Fatalf("requiredFlags = %v", requiredFlags)
	}
	p := filepath.Join(t.TempDir(), "claude")
	script := "#!/bin/sh\ncase \"$*\" in *--version*) echo '2.1.355 (Claude Code)';; *) echo '" + without + "';; esac\n"
	if err := os.WriteFile(p, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err := Adapter{Workspaces: testWorkspaces{}, Binary: p}.Detect(ctx)
	var typed *agent.ExecutionError
	if !errors.As(err, &typed) || typed.Kind != "claude_unsupported_capability" {
		t.Fatalf("a CLI without --setting-sources was accepted: %v", err)
	}
}
