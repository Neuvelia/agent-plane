//go:build windows

package main

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/app/permissions"
	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// F3.8 on Windows (ADR-0029, amendment "secrets on Windows", steps W-S1 and
// W-S2). The workflow windows-secrets.yml requires every test of this file by
// name, so none of them may skip.

const (
	windowsCmd        = `C:\Windows\System32\cmd.exe`
	windowsPowerShell = `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`
)

// windowsNode is a Shell node; config is the rest of its config after the
// command and its arguments, rest the lines below the config.
func windowsNode(id, command string, args []string, config, rest string) string {
	quoted := make([]string, 0, len(args))
	for _, arg := range args {
		quoted = append(quoted, quote(arg))
	}
	return "  " + id + ":\n    type: shell\n    config: {command: " + quote(command) + ", args: [" + strings.Join(quoted, ", ") + "]" + config + "}\n" + rest
}

// windowsLeakGraph has one node per Windows shell. Each prints its secret to
// both streams, PowerShell also in Base64, and declares stdout as an output
// that reaches the graph's outputs.
func windowsLeakGraph() string {
	const secret, stdout = ", secret_env: {GH_TOKEN: tok}", "    outputs:\n      stdout: {type: string, required: true}\n"
	script := "Write-Output ('token=' + $env:GH_TOKEN); [Console]::Error.WriteLine('token=' + $env:GH_TOKEN); " +
		"Write-Output ([Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($env:GH_TOKEN)))"
	nodes := windowsNode("cmd", windowsCmd, []string{"/d", "/c", "echo token=%GH_TOKEN%& >&2 echo token=%GH_TOKEN%"}, secret, stdout) +
		windowsNode("powershell", windowsPowerShell, []string{"-NoProfile", "-NonInteractive", "-Command", script}, secret, stdout)
	return strings.Replace(secretGraphText(nodes), "outputs: {}\n",
		"outputs:\n  from_cmd: {from: cmd.outputs.stdout}\n  from_powershell: {from: powershell.outputs.stdout}\n", 1)
}

var printedToken = regexp.MustCompile(`token=([^\r\n]+)`)

// requireWindowsLeakWasMasked proves that the searches looked at something:
// both nodes printed a value on both streams and the record holds a shorter
// text in its place. Without its variable cmd.exe prints the literal
// %GH_TOKEN% and PowerShell prints nothing.
func requireWindowsLeakWasMasked(t *testing.T, all []events.Event) {
	t.Helper()
	printed := map[string]string{}
	for _, e := range all {
		if chunk, ok := e.Payload.(events.LogChunkPayload); ok {
			printed[e.NodeID+" "+string(chunk.Stream)] += string(chunk.Data)
		}
	}
	for _, key := range []string{"cmd stdout", "cmd stderr", "powershell stdout", "powershell stderr"} {
		match := printedToken.FindStringSubmatch(printed[key])
		if match == nil || match[1] == "%GH_TOKEN%" || len(match[1]) >= len(deliveryValue) {
			t.Errorf("%s does not hold a masked token; %d bytes were recorded", key, len(printed[key]))
		}
	}
}

func TestWindowsOnlyTheAssignedStepGetsItsSecret(t *testing.T) {
	t.Setenv(deliveryEnvName, deliveryValue)
	dir := t.TempDir()
	dump := func(id, config string) string {
		return windowsNode(id, windowsCmd, []string{"/d", "/c", "set>" + id + ".txt"}, ", cwd: "+quote(dir)+config, "")
	}
	path := writeGraph(t, secretGraphText(dump("assigned", ", secret_env: {GH_TOKEN: tok}")+dump("sibling", "")))
	if exit, out, errout := cli(t, "run", path); exit != exitOK {
		t.Fatalf("exit=%d stdout=%s stderr=%s", exit, out, errout)
	}
	assigned := childEnvironment(t, filepath.Join(dir, "assigned.txt"))
	if got := assigned["GH_TOKEN"]; got != len(deliveryValue) {
		t.Errorf("the assigned node saw GH_TOKEN of length %d, want %d", got, len(deliveryValue))
	}
	for name := range assigned {
		if strings.EqualFold(name, deliveryEnvName) {
			t.Errorf("the assigned node saw the runner's own variable %s", name)
		}
	}
	for name := range childEnvironment(t, filepath.Join(dir, "sibling.txt")) {
		if strings.EqualFold(name, "GH_TOKEN") || strings.EqualFold(name, deliveryEnvName) {
			t.Errorf("the sibling node saw %s", name)
		}
	}
}

// roadmap: F3.8-AC1
func TestWindowsMasksWhatCmdAndPowerShellPrint(t *testing.T) {
	for name, extra := range map[string][]string{"text": nil, "json": {"--json", "--record-values"}} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(deliveryEnvName, deliveryValue)
			store := t.TempDir()
			exit, stdout, stderr := cli(t, append([]string{"run", writeGraph(t, windowsLeakGraph()), "--store-dir", store}, extra...)...)
			testenv.AssertNoSecretText(t, "stdout", stdout, deliveryValue)
			testenv.AssertNoSecretText(t, "stderr", stderr, deliveryValue)
			if exit != exitOK {
				t.Fatalf("exit=%d", exit)
			}
			testenv.AssertNoSecretBytes(t, store, deliveryValue)
			assertStoreHoldsRun(t, store)
			runID, all := onlyRun(t, store)
			requireWindowsLeakWasMasked(t, all)
			if extra != nil {
				requireValueRecorded(t, store, runID)
			}
			for _, format := range []string{"json", "csv"} {
				document := string(exportRun(t, store, runID, format))
				if !strings.Contains(document, runID) || !strings.Contains(document, "powershell") {
					t.Fatalf("the %s export does not describe the run", format)
				}
				testenv.AssertNoSecretText(t, format+" export", document, deliveryValue)
			}
		})
	}
}

// roadmap: F3.8-AC1
func TestWindowsServeReturnsNoFormOfASecret(t *testing.T) {
	t.Setenv(deliveryEnvName, deliveryValue)
	path := writeGraph(t, windowsLeakGraph())
	s := startServe(t)
	_, bodies := startSecretRun(t, s, path)
	for _, body := range bodies {
		testenv.AssertNoSecretText(t, "API response", body, deliveryValue)
	}
	s.closeStdin()
	<-s.exit // the run is closed: its process record is no longer changing
	testenv.AssertNoSecretBytes(t, s.dir, deliveryValue)
	_, all := onlyRun(t, s.dir)
	requireWindowsLeakWasMasked(t, all)
}

// roadmap: F3.8-AC1
func TestWindowsKeptShellLogsHoldNoFormOfASecret(t *testing.T) {
	t.Setenv(deliveryEnvName, deliveryValue)
	store := t.TempDir()
	exit, stdout, stderr := cli(t, "run", writeGraph(t, windowsLeakGraph()), "--store-dir", store, "--keep-shell-logs")
	testenv.AssertNoSecretText(t, "output", stdout+stderr, deliveryValue)
	if exit != exitOK {
		t.Fatalf("exit=%d", exit)
	}
	runID, all := onlyRun(t, store)
	kept := artifactsOf(all)
	if len(kept) != 4 {
		t.Fatalf("%d kept logs, want stdout and stderr of both nodes", len(kept))
	}
	for _, e := range kept {
		log := e.Payload.(events.ArtifactRecordedPayload)
		if !log.RedactionsApplied || !printedToken.Match(readArtifact(t, store, runID, log)) {
			t.Errorf("the kept %s of %s holds no masked token", log.Stream, e.NodeID)
		}
	}
	testenv.AssertNoSecretBytes(t, store, deliveryValue)
}

// windowsWorkTree is a Git work tree root with one commit: on Linux and macOS
// enforce mode admits a secret there, so on Windows only the platform is why
// it does not.
func windowsWorkTree(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, args := range [][]string{{"init", "-q"}, {"commit", "-q", "--allow-empty", "-m", "base"}} {
		git := exec.Command("git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		git.Dir = dir
		if out, err := git.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return dir
}

// secretStepGraph has one node that holds a secret, declares its network and
// runs script in dir.
func secretStepGraph(dir, script string) string {
	config := ", cwd: " + quote(dir) + ", secret_env: {GH_TOKEN: tok}, policy: {network: on}"
	return secretGraphText(windowsNode("w", windowsCmd, []string{"/d", "/c", script}, config, ""))
}

// Enforce mode refuses the whole run before the secret is read: the variable is
// unset and still no secret_unresolved finding appears. Audit mode does read it,
// which shows that the same graph reaches that check.
//
// roadmap: F3.9-AC12
func TestWindowsEnforceRefusesAStepWithASecret(t *testing.T) {
	if err := os.Unsetenv(deliveryEnvName); err != nil {
		t.Fatal(err)
	}
	dir, store := windowsWorkTree(t), t.TempDir()
	path := writeGraph(t, secretStepGraph(dir, "mkdir started"))
	exit, stdout, stderr := cli(t, "run", path, "--store-dir", store, "--policy-mode", "enforce")
	requireWindowsSecretRefusal(t, stdout+stderr)
	if exit != exitGraph {
		t.Errorf("exit = %d, want %d", exit, exitGraph)
	}
	s := startServe(t, "--policy-mode", "enforce")
	status, body := s.call(t, "POST", "/runs", `{"graph_path":`+quote(path)+`}`)
	requireWindowsSecretRefusal(t, body)
	if status != http.StatusUnprocessableEntity {
		t.Errorf("POST /runs = %d, want %d", status, http.StatusUnprocessableEntity)
	}
	if exit, stdout, stderr = cli(t, "run", path, "--store-dir", store); exit == exitOK || !strings.Contains(stdout+stderr, "secret_unresolved") {
		t.Errorf("audit without the variable: exit=%d %s %s", exit, stdout, stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "started")); !os.IsNotExist(err) {
		t.Errorf("the node started: %v", err)
	}
	for _, root := range []string{store, s.dir} {
		if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
			t.Errorf("a refused run left store entries: %v %v", entries, err)
		}
	}
}

func requireWindowsSecretRefusal(t *testing.T, answer string) {
	t.Helper()
	for _, want := range []string{"policy_unenforceable", "nodes.w.config.secret_env", "secret_policy_denied", "its workspace cannot be checked"} {
		if !strings.Contains(answer, want) {
			t.Errorf("the refusal does not name %q: %s", want, answer)
		}
	}
	if strings.Contains(answer, "secret_unresolved") || strings.Contains(answer, "Run started") {
		t.Errorf("the secret was read or the run started: %s", answer)
	}
}

// Audit mode runs the node, records and says that its files were not searched,
// also when it changed none: never as clean and never as a finding.
//
// roadmap: F3.8-AC12, F3.9-AC12
func TestWindowsAuditRecordsThatTheSearchWasNotDone(t *testing.T) {
	for name, script := range map[string]string{"a file holds the secret": "echo %GH_TOKEN%>leak.txt", "nothing changed": "ver"} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(deliveryEnvName, deliveryValue)
			dir, store := windowsWorkTree(t), t.TempDir()
			exit, stdout, stderr := cli(t, "run", writeGraph(t, secretStepGraph(dir, script)), "--store-dir", store)
			if exit != exitOK {
				t.Fatalf("exit=%d stdout=%s stderr=%s", exit, stdout, stderr)
			}
			if leak, err := os.ReadFile(filepath.Join(dir, "leak.txt")); strings.Contains(script, "leak.txt") && !strings.Contains(string(leak), deliveryValue) {
				t.Fatalf("the node left no file with its secret: %v", err)
			}
			checks := secretChecks(t, store)
			if len(checks) != 1 || checks[0].Verdict != events.CheckGreen || checks[0].Reason != events.ReasonSecretScanUnobserved ||
				len(checks[0].Evidence) != 1 || checks[0].Evidence[0].Reference == nil || checks[0].Evidence[0].Reference.Reason != "git_evidence_unavailable" {
				t.Errorf("secret checks = %+v, want one secret_scan_unobserved without Git evidence", checks)
			}
			requireUnobservedSecretViolation(t, store)
			for _, want := range []string{permissions.CodeSecretSearchUnobserved, "w gate secret_in_workspace: not searched for secrets"} {
				if !strings.Contains(stdout+stderr, want) {
					t.Errorf("the run does not say %q: %s %s", want, stdout, stderr)
				}
			}
		})
	}
}

func requireUnobservedSecretViolation(t *testing.T, store string) {
	t.Helper()
	var found []events.PolicyViolationPayload
	_, all := onlyRun(t, store)
	for _, e := range all {
		if violation, ok := e.Payload.(events.PolicyViolationPayload); ok {
			found = append(found, violation)
		}
	}
	if len(found) != 1 || found[0].Permission != events.PolicyPermissionSecrets ||
		found[0].Reason != events.PolicyReasonScanUnobserved || found[0].Outcome != events.PolicyOutcomeRecorded {
		t.Errorf("violations = %+v, want one recorded scan_unobserved of the secret", found)
	}
}
