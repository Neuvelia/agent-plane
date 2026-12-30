//go:build unix

package main

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/testenv"
)

// The byte scan of F3.8-AC7. A stand-in agent puts its key wherever an agent
// can put text, and the scan reads everything Tarmind records or shows. It uses
// the forms of testenv.SecretForms, which are independent of secrets.Forms, so
// a form that the redactor loses is still looked for.

// leakKeys are fake login keys: one a tool name may hold, and one whose percent
// and JSON spellings differ from it.
var leakKeys = map[string]string{
	"plain":      "sk-ant-fake-e2e-Zq9Xk7Lm2Pw4",
	"punctuated": "sk-ant-fake+e2e=Zq9<&>k7Lm2",
}

// Shell functions of each stand-in: text is public progress, note a tool call
// named after the key, wrote a reported file change, answer the result object,
// refused the provider's own failure record.
const (
	claudeRecords = `
text() { printf '{"type":"assistant","message":{"id":"%s","content":[{"type":"text","text":"%s"}]}}\n' "$K" "$1"; }
use() { printf '{"type":"assistant","message":{"id":"m","content":[{"type":"tool_use","id":"%s","name":"%s","input":{"file_path":"%s"}}]}}\n' "$1" "$2" "$3"
 printf '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"%s","content":"%s"}]}}\n' "$1" "$K"; }
note() { use "$K" "$K" x; }
wrote() { use "w-$K" Write "$1"; }
start() { printf '{"type":"system","subtype":"init"}\n'; }
answer() { printf '{"type":"result","subtype":"success","is_error":false,"structured_output":%s}\n' "$1"; }
refused() { printf '{"type":"result","subtype":"error_during_execution","is_error":true,"result":"%s"}\n' "$K"; }
`
	geminiRecords = `
say() { printf '{"type":"message","role":"assistant","content":"%s","delta":false}\n' "$1"; }
text() { say "$1"; }
use() { printf '{"type":"tool_use","tool_name":"%s","tool_id":"%s","parameters":{"file_path":"%s"}}\n' "$2" "$1" "$3"
 printf '{"type":"tool_result","tool_id":"%s","status":"success","output":"%s"}\n' "$1" "$K"; }
note() { use "$K" "$K" x; }
wrote() { use "w-$K" write_file "$1"; }
start() { printf '{"type":"init","session_id":"s","model":"m"}\n'; }
answer() { say "$(printf '%s' "$1" | /usr/bin/sed 's/\\/\\\\/g; s/"/\\"/g')"; printf '{"type":"result","status":"success"}\n'; }
refused() { printf '{"type":"error","severity":"error","message":"%s"}\n{"type":"result","status":"error"}\n' "$K"; }
`
)

// leakScript answers by the first word of its task.
const leakScript = `
prompt=$(/bin/cat)
name=${prompt%%[!A-Z]*}
B=$(printf '%s' "$K" | /usr/bin/base64 | /usr/bin/tr -d '\n')
H=$(printf '%s' "$K" | /usr/bin/od -An -tx1 | /usr/bin/tr -d ' \n')
clean='{"summary":"clean","artifacts":[]}'
files() { /bin/mkdir -p out; printf '%s %s\n' "$K" "$B" >"out/$K"; printf '%s' "$K" >"oos-$H"; }
start
text "key $K $B $H"
printf 'key %s %s\n' "$K" "$B" >&2
case "$name" in
 TALK) [ "$TOOLNAMES" = yes ] && note; files; wrote "out/$K"; answer "$clean";;
 SUMMARY) answer "{\"summary\":\"$K\",\"artifacts\":[]}";;
 ENCODED) answer "{\"summary\":\"$B\",\"artifacts\":[]}";;
 ARTIFACT) answer "{\"summary\":\"clean\",\"artifacts\":[{\"ref\":\"$K\",\"name\":\"$H\"}]}";;
 CHANGED) files; answer "$clean";;
 SHAPE) answer "{\"summary\":\"clean\",\"artifacts\":[],\"$K\":1}";;
 REFUSED) refused; exit 1;;
 DENIED) use d "$K" x; answer "$clean";;
 FAIL) printf 'not a record %s\n' "$K"; exit 1;;
esac
`

// leakAgent is one adapter's stand-in that answers as leakScript says.
func leakAgent(t *testing.T, c loginCase, records, toolNames string) string {
	t.Helper()
	script := "#!/bin/sh\ncase \"$*\" in\n *--version*) echo '" + c.version + "'; exit;;\n *--help*) echo '" + c.help + "'; exit;;\nesac\n" +
		"K=\"$" + c.variable + "\"\nTOOLNAMES=" + toolNames + "\n" + records + leakScript
	binary := filepath.Join(t.TempDir(), c.adapter)
	if err := os.WriteFile(binary, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return binary
}

// leakRun is one run of a graph whose only agent holds a key.
type leakRun struct {
	task, key string
	// succeeds says how the run must end, and records what it must have
	// recorded, so that a scan of an empty record cannot pass.
	succeeds bool
	records  []string
	// scope replaces the test_command Gate with a changed_files_scope Gate,
	// whose evidence lists file names, and runs the agent in a worktree.
	scope bool
}

var refusedOutput = []string{`"diagnostic_codes":["agent_output_holds_secret"]`}

func leakRuns() map[string]leakRun {
	everywhere := []string{`"type":"text_delta"`, `"type":"file_changed"`, `"type":"attempt_diff"`, `"type":"attempt_started"`,
		`"type":"artifact_recorded"`, `"type":"value_recorded"`, `secret_found_in_workspace`, `"type":"policy_violation"`}
	return map[string]leakRun{
		"progress, files and a check": {task: "TALK", key: "plain", succeeds: true, records: everywhere},
		"scope gate in a worktree":    {task: "TALK", key: "plain", scope: true, records: []string{`"check_id":"scope"`, `"path":"oos-`, `"type":"attempt_diff"`}},
		"other spellings":             {task: "TALK", key: "punctuated", succeeds: true, records: everywhere},
		"summary":                     {task: "SUMMARY", key: "punctuated", records: refusedOutput},
		"encoded summary":             {task: "ENCODED", key: "plain", records: refusedOutput},
		"artifacts":                   {task: "ARTIFACT", key: "plain", records: refusedOutput},
		"changed file names":          {task: "CHANGED", key: "plain", records: refusedOutput},
		"result of another shape":     {task: "SHAPE", key: "plain"},
		"provider failure":            {task: "REFUSED", key: "plain"},
		"denied tool":                 {task: "DENIED", key: "plain"},
		"failing exit":                {task: "FAIL", key: "punctuated"},
	}
}

// leakGraph is a loop of one agent with a key, allowed to write below out. Its
// test_command Gate prints what the agent wrote and is red once.
func leakGraph(t *testing.T, c loginCase, workspace string, run leakRun) string {
	t.Helper()
	task := run.task
	marker := filepath.Join(t.TempDir(), "gate.ran")
	gate := fmt.Sprintf("/bin/cat out/* oos-* 2>/dev/null; /bin/ls . out 2>/dev/null; [ -e %q ] || { : >%q; exit 1; }", marker, marker)
	outputs := "      summary: {type: string, required: true}\n"
	switch task {
	case "ARTIFACT":
		outputs += "      artifacts: {type: json, required: true}\n"
	case "CHANGED":
		outputs += "      changed_files: {type: json, required: true}\n"
	}
	check := fmt.Sprintf("{check_id: files, kind: test_command, input: candidate, command: /bin/sh, args: [\"-c\", %q], cwd: %q, side_effects: none}", gate, workspace)
	isolation := ""
	if run.scope {
		check = fmt.Sprintf("{check_id: scope, kind: changed_files_scope, input: candidate, mode: deny, workspace: %q, allowed_paths: [out]}", workspace)
		isolation = "      isolation: worktree\n"
	}
	text := "schema_version: 0\nid: leaks\nunits: [work]\ninputs: {}\nsecrets:\n  login: {secret_ref: env/TARMIND_TEST_LOGIN}\nnodes:\n" +
		fmt.Sprintf("  work:\n    type: agent\n    config:\n      adapter: %s\n      workspace: %q\n      task: %s\n      secret_env: {%s: login}\n      allowed_paths: [out]\n      policy: {paths: {write: [out]}}\n", c.adapter, workspace, task, c.variable) + isolation +
		"    outputs:\n" + outputs +
		"    loop:\n      max_attempts: 2\n      gate:\n        inputs:\n          candidate: {type: string, required: true}\n" +
		"        config: " + check + "\n" +
		"      bindings:\n        - {from: candidate.outputs.summary, to: gate.inputs.candidate}\n" +
		"edges: []\noutputs:\n  said: {from: work.outputs.summary}\n"
	path := filepath.Join(t.TempDir(), "graph.yaml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

var leakFlags = []string{"--record-values", "--record-diffs", "--keep-check-output", "--resumable"}

// leakSetup is a committed repository, the stand-in and the graph of one run.
func leakSetup(t *testing.T, c loginCase, run leakRun) (workspace, graphPath, binary, key string) {
	t.Helper()
	key = leakKeys[run.key]
	t.Setenv("TARMIND_TEST_LOGIN", key)
	workspace = canonicalDir(t)
	isolationGit(t, workspace, "init", "-q")
	isolationGit(t, workspace, "commit", "--allow-empty", "-qm", "base")
	records := claudeRecords
	if c.adapter == "gemini" {
		records = geminiRecords
	}
	// A tool name with other characters is not projected, and Gemini refuses a
	// tool it does not allow (the DENIED task).
	toolNames := "no"
	if c.adapter == "claude" {
		toolNames = "yes"
	}
	return workspace, leakGraph(t, c, workspace, run), leakAgent(t, c, records, toolNames), key
}

// requireStored is requireRecorded for the event logs that the scan reads, so
// that a scan that read nothing cannot pass.
func requireStored(t *testing.T, run leakRun, surfaces map[string]string) {
	t.Helper()
	var logs strings.Builder
	for where, text := range surfaces {
		if strings.HasSuffix(where, "events.jsonl") {
			logs.WriteString(text)
		}
	}
	for _, want := range run.records {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("the scanned event log has no %s", want)
		}
	}
}

// storeSurfaces is every file of the store, by its name below the store and by
// its content.
func storeSurfaces(t *testing.T, store string) map[string]string {
	t.Helper()
	surfaces := map[string]string{}
	err := filepath.WalkDir(store, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name, err := filepath.Rel(store, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		surfaces["store file "+name] = name + "\n" + string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return surfaces
}

func requireNoForm(t *testing.T, surfaces map[string]string, key string) {
	t.Helper()
	for where, text := range surfaces {
		testenv.AssertNoSecretText(t, where, text, key)
	}
}

func requireRecorded(t *testing.T, run leakRun, exit int, recorded string) {
	t.Helper()
	if (exit == 0) != run.succeeds {
		t.Fatalf("exit=%d: %s", exit, recorded)
	}
	for _, want := range run.records {
		if !strings.Contains(recorded, want) {
			t.Errorf("the record has no %s, so the scan proves nothing about it", want)
		}
	}
}

func requireLeakFreeCLIRun(t *testing.T, c loginCase, run leakRun) {
	_, graphPath, binary, key := leakSetup(t, c, run)
	store := t.TempDir()
	args := append([]string{"run", graphPath, "--adapter", c.adapter, "--" + c.adapter + "-bin", binary, "--json", "--store-dir", store}, leakFlags...)
	if run.scope {
		args = append(args, "--worktree-root", filepath.Join(t.TempDir(), "worktrees"))
	}
	exit, out, errOut := cli(t, args...)
	requireRecorded(t, run, exit, out+errOut)
	_, after, _ := strings.Cut(out, `"run_id":"`)
	id, _, _ := strings.Cut(after, `"`)
	surfaces := storeSurfaces(t, store)
	requireStored(t, run, surfaces)
	surfaces["run output"], surfaces["run stderr"] = out, errOut
	for _, command := range [][]string{{"runs", "list"}, {"runs", "show", id}, {"runs", "export", id, "--format", "json"}, {"runs", "export", id, "--format", "csv"}} {
		code, shown, complaint := cli(t, append(command, "--store-dir", store)...)
		if code != 0 || !strings.Contains(shown+complaint, id) {
			t.Fatalf("%v: code=%d %s %s", command, code, shown, complaint)
		}
		surfaces[strings.Join(command, " ")] = shown + complaint
	}
	requireNoForm(t, surfaces, key)
}

// roadmap: F3.8-AC7
func TestNoFormOfAnAgentKeyIsRecordedOrShown(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the CLI Agent adapters")
	for _, adapter := range []string{"claude", "gemini"} {
		c := loginCaseFor(t, adapter)
		for name, run := range leakRuns() {
			if name == "denied tool" && adapter != "gemini" {
				continue // only Gemini refuses a tool by its name
			}
			t.Run(adapter+"/"+name, func(t *testing.T) { requireLeakFreeCLIRun(t, c, run) })
		}
	}
}

// The human event stream of --watch is a second rendering of the same events.
//
// roadmap: F3.8-AC7
func TestWatchShowsNoFormOfAnAgentKey(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the Claude Code adapter")
	c := loginCaseFor(t, "claude")
	_, graphPath, binary, key := leakSetup(t, c, leakRuns()["progress, files and a check"])
	exit, out, errOut := cli(t, append([]string{"run", graphPath, "--adapter", "claude", "--claude-bin", binary, "--watch", "--store-dir", t.TempDir()}, leakFlags...)...)
	if exit != 0 || !strings.Contains(out+errOut, "work text") {
		t.Fatalf("exit=%d %s %s", exit, out, errOut)
	}
	if !strings.Contains(errOut, "only --redact-env and secret-reference values are masked\ntarmind: --keep-check-output") {
		t.Errorf("the --record-diffs notice does not name both kinds of masked values: %s", errOut)
	}
	requireNoForm(t, map[string]string{"watch output": out, "watch stderr": errOut}, key)
}

// serveSurfaces is every response about one finished run.
func serveSurfaces(t *testing.T, s *servedAPI, graphPath string) map[string]string {
	t.Helper()
	id, bodies := startSecretRun(t, s, graphPath)
	surfaces := map[string]string{"POST /runs, events, run, runs and approvals": strings.Join(bodies, "\n")}
	paths := []string{"/runs/" + id + "/export?format=json", "/runs/" + id + "/export?format=csv"}
	var detail struct {
		Artifacts []struct {
			ID string `json:"artifact_id"`
		} `json:"artifacts"`
	}
	if err := json.Unmarshal([]byte(bodies[2]), &detail); err != nil {
		t.Fatal(err)
	}
	for _, artifact := range detail.Artifacts {
		paths = append(paths, "/runs/"+id+"/artifacts/"+artifact.ID)
	}
	for _, path := range paths {
		code, body := s.call(t, "GET", path, "")
		if code != 200 {
			t.Fatalf("GET %s: %d %s", path, code, body)
		}
		surfaces["GET "+path] = body
	}
	code, body := s.call(t, "POST", "/graphs/permissions", `{"graph_path":`+quote(graphPath)+`}`)
	surfaces["POST /graphs/permissions"] = fmt.Sprintf("%d %s", code, body)
	return surfaces
}

// roadmap: F3.8-AC7
func TestServeShowsNoFormOfAnAgentKey(t *testing.T) {
	testenv.RequireDarwinOrLinux(t, "the CLI Agent adapters")
	for _, adapter := range []string{"claude", "gemini"} {
		c := loginCaseFor(t, adapter)
		for _, name := range []string{"progress, files and a check", "summary", "provider failure"} {
			t.Run(adapter+"/"+name, func(t *testing.T) {
				run := leakRuns()[name]
				workspace, graphPath, binary, key := leakSetup(t, c, run)
				s := startServe(t, append([]string{"--" + c.adapter + "-bin", binary}, leakFlags...)...)
				s.register(t, workspace)
				surfaces := serveSurfaces(t, s, graphPath)
				s.closeStdin()
				exit := <-s.exit
				all := surfaces["POST /runs, events, run, runs and approvals"]
				for _, want := range run.records {
					if !strings.Contains(all, want) {
						t.Errorf("the responses have no %s", want)
					}
				}
				stored := storeSurfaces(t, s.dir)
				requireStored(t, run, stored)
				for where, text := range stored {
					surfaces[where] = text
				}
				surfaces["serve output"] = fmt.Sprintf("%d %s %s", exit, <-s.rest, s.stderr.String())
				requireNoForm(t, surfaces, key)
			})
		}
	}
}
