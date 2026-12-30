//go:build linux || darwin

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/store"
)

const (
	firstKey   = "sk-ant-fake-before-the-kill"
	rotatedKey = "sk-ant-fake-after-rotation"
)

// cutAgentRun is a resumable run of two agents with a key, killed while the
// second one ran. keys holds the key each process of a task got, one per line.
type cutAgentRun struct {
	store         store.Store
	id, workspace string
	binary, keys  string
}

// keyedClaude records its key under the first word of its task and holds the
// first process of the HOLD task until it is killed.
func keyedClaude(t *testing.T, records string, h hold) string {
	t.Helper()
	script := "#!/bin/sh\ncase \"$*\" in\n *--version*) echo '2.1.332 (Claude Code)'; exit;;\n *--help*) echo '" + fakeClaudeHelp + "'; exit;;\nesac\n" +
		"rec='" + records + "'\nprompt=$(/bin/cat)\nname=${prompt%%[!A-Z]*}\nprintf '%s\\n' \"$ANTHROPIC_API_KEY\" >>\"$rec/$name\"\n" +
		"if [ \"$name\" = HOLD ] && [ ! -e \"$rec/held\" ]; then : >\"$rec/held\"; " + h.script() + "; fi\n" +
		claudeRecords + `
K="$ANTHROPIC_API_KEY"
encoded=$(printf '%s' "$K" | /usr/bin/base64) || exit 1
start
text "login-$name: $K $encoded"
` +
		"printf '{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"structured_output\":{\"summary\":\"HOLD on\",\"artifacts\":[]}}\\n'\n"
	binary := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return binary
}

// keyedChain is a loop agent whose Gate is red once, feeding a second agent;
// both hold the key.
func keyedChain(t *testing.T, workspace string) string {
	t.Helper()
	marker := filepath.Join(t.TempDir(), "gate.ran")
	gate := fmt.Sprintf("[ -e %q ] || { : >%q; exit 1; }", marker, marker)
	agent := fmt.Sprintf("    type: agent\n    config: {adapter: claude, workspace: %q, secret_env: {ANTHROPIC_API_KEY: login}", workspace)
	text := "schema_version: 0\nid: keyed-chain\nunits: [plan]\ninputs: {}\nsecrets:\n  login: {secret_ref: env/TARMIND_TEST_LOGIN}\nnodes:\n" +
		"  plan:\n" + agent + ", task: PLAN, allowed_paths: [out]}\n    outputs:\n      summary: {type: string, required: true}\n" +
		"    loop:\n      max_attempts: 2\n      gate:\n        inputs:\n          candidate: {type: string, required: true}\n" +
		fmt.Sprintf("        config: {check_id: once, kind: test_command, input: candidate, command: /bin/sh, args: [\"-c\", %q], cwd: %q, side_effects: none}\n", gate, workspace) +
		"      bindings:\n        - {from: candidate.outputs.summary, to: gate.inputs.candidate}\n" +
		"  build:\n" + agent + "}\n    inputs:\n      task: {type: string, required: true}\n" +
		"edges:\n  - {from: plan.outputs.summary, to: build.inputs.task}\noutputs: {}\n"
	path := filepath.Join(t.TempDir(), "graph.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func newCutAgentRun(t *testing.T) cutAgentRun {
	t.Helper()
	h := newHold(t)
	t.Setenv("TARMIND_TEST_LOGIN", firstKey)
	run := cutAgentRun{store: store.Store{Dir: t.TempDir()}, workspace: canonicalDir(t), keys: t.TempDir()}
	isolationGit(t, run.workspace, "init", "-q")
	isolationGit(t, run.workspace, "commit", "--allow-empty", "-qm", "base")
	run.binary = keyedClaude(t, run.keys, h)
	runner := startCrashChild(t, "TestCrashHelperProcess", "cli", false, "run", keyedChain(t, run.workspace), "--adapter", "claude",
		"--claude-bin", run.binary, "--store-dir", run.store.Dir, "--resumable", "--record-values", "--record-diffs")
	pid := h.await(t, nil)
	run.id = onlyRunID(t, run.store.Dir)
	awaitRunning(t, run.store.Dir, run.id, pid)
	runner.kill()
	if code, out, errOut := cli(t, "runs", "orphans", run.id, "--terminate", "--store-dir", run.store.Dir); code != exitOK {
		t.Fatalf("code=%d %s %s", code, out, errOut)
	}
	run.requireKeys(t, "PLAN", firstKey, firstKey) // both attempts
	run.requireKeys(t, "HOLD", firstKey)
	return run
}

func (r cutAgentRun) requireKeys(t *testing.T, task string, want ...string) {
	t.Helper()
	got := strings.Fields(readRecorded(t, filepath.Join(r.keys, task)))
	if !slices.Equal(got, want) {
		t.Fatalf("incorrect login sequence for %s (%d calls, expected %d)", task, len(got), len(want))
	}
}

// requireNothingStored searches the store and texts for both keys, in every
// form and as their SHA-256.
func (r cutAgentRun) requireNothingStored(t *testing.T, texts ...string) {
	t.Helper()
	before, after, resumed := strings.Cut(logBytes(t, r.store, r.id), `"type":"run_resumed"`)
	if !resumed || !strings.Contains(before, "login-PLAN:") || !strings.Contains(after, "login-HOLD:") {
		t.Fatal("expected progress echoing the key on both sides of the restart")
	}
	surfaces := storeSurfaces(t, r.store.Dir)
	for i, text := range texts {
		surfaces[fmt.Sprintf("output %d", i)] = text
	}
	for _, key := range []string{firstKey, rotatedKey} {
		requireNoForm(t, surfaces, key)
		digest := sha256.Sum256([]byte(key))
		for where, text := range surfaces {
			if strings.Contains(text, hex.EncodeToString(digest[:])) {
				t.Errorf("%s holds a hash of the key", where)
			}
		}
	}
}

// missingKeys are the two ways a key can be gone, and their codes.
func missingKeys(t *testing.T, each func(code string)) {
	t.Helper()
	unsetEnv(t, "TARMIND_TEST_LOGIN")
	each("secret_unresolved")
	t.Setenv("TARMIND_TEST_LOGIN", "")
	each("secret_empty")
}

// roadmap: F3.8-AC7, F3.8-AC10
func TestRunsResumeResolvesTheAgentKeyAgain(t *testing.T) {
	run := newCutAgentRun(t)
	before := logBytes(t, run.store, run.id)
	missingKeys(t, func(code string) {
		exit, out, errOut := resumeCLI(t, run.store, run.id, "--retry", "build", "--claude-bin", run.binary, "--json")
		if exit != exitGraph || !strings.Contains(out+errOut, code) || logBytes(t, run.store, run.id) != before {
			t.Fatalf("want %s and an unchanged log: exit=%d %s %s", code, exit, out, errOut)
		}
		run.requireKeys(t, "HOLD", firstKey) // nothing started
	})
	t.Setenv("TARMIND_TEST_LOGIN", rotatedKey)
	exit, out, errOut := resumeCLI(t, run.store, run.id, "--retry", "build", "--claude-bin", run.binary, "--json")
	if exit != exitOK || !strings.Contains(out, "secrets_not_compared") {
		t.Fatalf("exit=%d %s %s", exit, out, errOut)
	}
	run.requireKeys(t, "HOLD", firstKey, rotatedKey)
	run.requireKeys(t, "PLAN", firstKey, firstKey) // the accepted node did not run again
	surfaces := []string{out, errOut}
	for _, format := range []string{"json", "csv"} {
		code, shown, complaint := cli(t, "runs", "export", run.id, "--format", format, "--store-dir", run.store.Dir)
		if code != exitOK || !strings.Contains(shown, run.id) {
			t.Fatalf("no %s export for resumed run, exit %d", format, code)
		}
		surfaces = append(surfaces, shown, complaint)
	}
	run.requireNothingStored(t, surfaces...)
}

// roadmap: F3.8-AC7, F3.8-AC10
func TestServeResumeResolvesTheAgentKeyAgain(t *testing.T) {
	run := newCutAgentRun(t)
	served := serveStore(t, run.store, "--claude-bin", run.binary)
	served.register(t, run.workspace)
	before := logBytes(t, run.store, run.id)
	missingKeys(t, func(code string) {
		answer := postResume(t, served, run.id, `{"retry":["build"]}`)
		if answer.status != http.StatusUnprocessableEntity || !strings.Contains(answer.body, code) || logBytes(t, run.store, run.id) != before {
			t.Fatalf("want %s and an unchanged log: %d %s", code, answer.status, answer.body)
		}
		run.requireKeys(t, "HOLD", firstKey)
	})
	t.Setenv("TARMIND_TEST_LOGIN", rotatedKey)
	answer := postResume(t, served, run.id, `{"retry":["build"]}`)
	if answer.status != http.StatusAccepted {
		t.Fatalf("%d %s", answer.status, answer.body)
	}
	stream := openStream(t, served, run.id)
	stream.until(t, nil)
	run.requireKeys(t, "HOLD", firstKey, rotatedKey)
	_, events := served.call(t, "GET", "/runs/"+run.id+"/events", "")
	_, detail := served.call(t, "GET", "/runs/"+run.id, "")
	if !strings.Contains(detail, `"succeeded"`) {
		t.Fatalf("the resumed run did not succeed: %s", detail)
	}
	if !strings.Contains(events, "login-PLAN:") || !strings.Contains(events, "login-HOLD:") {
		t.Fatal("both processes must have progress in the events response")
	}
	surfaces := []string{answer.body, events, detail}
	for _, format := range []string{"json", "csv"} {
		status, body := served.call(t, "GET", "/runs/"+run.id+"/export?format="+format, "")
		if status != http.StatusOK || !strings.Contains(body, run.id) {
			t.Fatalf("no %s export for resumed run, status %d", format, status)
		}
		surfaces = append(surfaces, body)
	}
	served.closeStdin()
	<-served.exit
	run.requireNothingStored(t, append(surfaces, <-served.rest, served.stderr.String())...)
}
