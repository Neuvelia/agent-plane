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

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

const loginValue = "sk-ant-fake-secret-env-value"

func granted(pairs map[string]string) secrets.Env {
	var bindings []secrets.Binding
	for variable, value := range pairs {
		bindings = append(bindings, secrets.Binding{Variable: variable, Secret: "login", Value: secrets.NewValue(value)})
	}
	return secrets.NewEnv(bindings)
}

// recordedRun executes a recording stand-in with the input and returns the
// directory it recorded into.
func recordedRun(t *testing.T, in agent.AgentExecutionInput) (string, error) {
	t.Helper()
	records := t.TempDir()
	script := recordingFake(t, records)
	in.EnvironmentRefs = append(in.EnvironmentRefs, "RECORD_DIR")
	in.Task = "t"
	if in.Workspace == "" {
		in.Workspace = repo(t)
	}
	_, err := Adapter{Workspaces: testWorkspaces{}, Binary: script}.Execute(context.Background(), in)
	return records, err
}

func requireOnlyInEnvironment(t *testing.T, records, variable string) {
	t.Helper()
	if got := recordedEnvironment(t, records)[variable]; got != loginValue {
		t.Fatalf("%s = %q", variable, got)
	}
	for _, name := range []string{"argv", "stdin", "homefiles"} {
		if bytes.Contains(readRecord(t, records, name), []byte(loginValue)) {
			t.Fatalf("the value reached %s", name)
		}
	}
}

// roadmap: F3.8-AC4
// roadmap: F3.8-AC6
func TestSecretEnvAPIKeyKeepsTheAPIKeyInvocation(t *testing.T) {
	records, err := recordedRun(t, agent.AgentExecutionInput{SecretEnv: granted(map[string]string{apiKeyName: loginValue})})
	if err != nil {
		t.Fatal(err)
	}
	if got := recordedArgv(t, records); !reflect.DeepEqual(got, apiKeyArgv) {
		t.Fatalf("argv %q", got)
	}
	requireOnlyInEnvironment(t, records, apiKeyName)
}

// roadmap: F3.8-AC6
func TestSecretEnvAccountTokenSelectsAccountTokenMode(t *testing.T) {
	records, err := recordedRun(t, agent.AgentExecutionInput{SecretEnv: granted(map[string]string{accountTokenName: loginValue})})
	if err != nil {
		t.Fatal(err)
	}
	want := append(append([]string{}, apiKeyArgv[:len(apiKeyArgv)-1]...), "--setting-sources", "")
	if got := recordedArgv(t, records); !reflect.DeepEqual(got, want) {
		t.Fatalf("argv %q", got)
	}
	if recordedEnvironment(t, records)["CLAUDE_CODE_DISABLE_CLAUDE_MDS"] != "1" {
		t.Fatal("CLAUDE.md files are not switched off")
	}
	requireOnlyInEnvironment(t, records, accountTokenName)
}

// roadmap: F3.8-AC6
func TestSecretEnvKeepsTheLoginRules(t *testing.T) {
	withSettings := repo(t)
	if err := os.MkdirAll(filepath.Join(withSettings, ".claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(withSettings, ".claude", "settings.json"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(apiKeyName, loginValue)
	t.Setenv(accountTokenName, loginValue)
	token := map[string]string{accountTokenName: loginValue}
	for name, c := range map[string]struct {
		in   agent.AgentExecutionInput
		want string
	}{
		"both in secret_env": {agent.AgentExecutionInput{SecretEnv: granted(map[string]string{apiKeyName: loginValue, accountTokenName: loginValue})}, "environment_refs and secret_env name both"},
		"one in each field":  {agent.AgentExecutionInput{EnvironmentRefs: []string{apiKeyName}, SecretEnv: granted(token)}, "environment_refs and secret_env name both"},
		"other field each":   {agent.AgentExecutionInput{EnvironmentRefs: []string{accountTokenName}, SecretEnv: granted(map[string]string{apiKeyName: loginValue})}, "environment_refs and secret_env name both"},
		"blank token":        {agent.AgentExecutionInput{SecretEnv: granted(map[string]string{accountTokenName: " \n"})}, "is set but empty"},
		"project settings":   {agent.AgentExecutionInput{Workspace: withSettings, SecretEnv: granted(token)}, ".claude/settings.json"},
		"reserved variable":  {agent.AgentExecutionInput{SecretEnv: granted(map[string]string{"HOME": loginValue})}, "secret_env must name"},
		"set by both fields": {agent.AgentExecutionInput{EnvironmentRefs: []string{apiKeyName}, SecretEnv: granted(map[string]string{apiKeyName: loginValue})}, "secret_env must name"},
	} {
		t.Run(name, func(t *testing.T) {
			records, err := recordedRun(t, c.in)
			requireKind(t, err, "claude_environment")
			if !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), loginValue) {
				t.Fatalf("error = %v", err)
			}
			if _, statErr := os.Stat(filepath.Join(records, "argv")); !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("the child started: %v", statErr)
			}
		})
	}
}

// The guard reads the delivered value: a runner variable of the same name does
// not stand in for a blank one from secret_env, and a blank runner variable does
// not refuse a good one.
//
// roadmap: F3.8-AC6
func TestEmptyTokenGuardReadsTheDeliveredValue(t *testing.T) {
	t.Setenv(accountTokenName, loginValue)
	_, err := recordedRun(t, agent.AgentExecutionInput{SecretEnv: granted(map[string]string{accountTokenName: "  "})})
	requireKind(t, err, "claude_environment")
	t.Setenv(accountTokenName, "")
	if _, err := recordedRun(t, agent.AgentExecutionInput{SecretEnv: granted(map[string]string{accountTokenName: loginValue})}); err != nil {
		t.Fatal(err)
	}
}

// roadmap: F3.8-AC5
func TestAdapterAcceptsOnlyItsTwoLoginNames(t *testing.T) {
	for _, variable := range []string{"ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN"} {
		if !(Adapter{}).AcceptsSecret(variable) {
			t.Errorf("%s refused", variable)
		}
	}
	for _, variable := range []string{"anthropic_api_key", "ANTHROPIC_AUTH_TOKEN", "HOME", "PATH", "OPENAI_API_KEY", ""} {
		if (Adapter{}).AcceptsSecret(variable) {
			t.Errorf("%q accepted", variable)
		}
	}
}
