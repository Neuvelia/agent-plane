package main

import (
	"bytes"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/testenv"
)

// The F3.7 criterion 7 tests: a Shell node granted an F3.8 env-provider secret
// echoes it in plain text and Base64, the run is stored and exported, and
// neither export format holds any form of the value (raw, JSON-escaped, hex,
// percent-encoded, Base64 at every alignment; testenv.SecretForms).

// exportLeakNode echoes its secret to stdout, stderr and Base64-encoded, and
// declares stdout as an output bound to a graph output, so with
// --record-values the value reaches a value_recorded event. tail ends the
// command, e.g. with a failing exit.
func exportLeakNode(tail string) string {
	return "  leaker:\n    type: shell\n    config: {command: /bin/sh, args: [-c, 'echo \"token=$GH_TOKEN\"; echo \"token=$GH_TOKEN\" >&2; echo \"$GH_TOKEN\" | /usr/bin/base64" + tail + "'], secret_env: {GH_TOKEN: tok}}\n" +
		"    outputs:\n      stdout: {type: string, required: true}\n"
}

func exportLeakGraph(tail string) string {
	text := secretGraphText(exportLeakNode(tail))
	return strings.Replace(text, "outputs: {}\n", "outputs:\n  out: {from: leaker.outputs.stdout}\n", 1)
}

// storeLeakingRun runs the leaking graph into a fresh store with the secret
// set and returns the store and the run id.
func storeLeakingRun(t *testing.T, tail string, extra ...string) (string, string) {
	t.Helper()
	// The fixture needs a POSIX shell; RequireExecutable skips where
	// /bin/sh is not expected (Windows) and fails where it is but is missing.
	testenv.RequireExecutable(t, "/bin/sh", "/usr/bin/base64")
	t.Setenv(deliveryEnvName, deliveryValue)
	storeDir := t.TempDir()
	args := append([]string{"run", writeGraph(t, exportLeakGraph(tail)), "--store-dir", storeDir}, extra...)
	exit, out, errout := cli(t, args...)
	if wantFailure := tail != ""; (exit != 0) != wantFailure {
		t.Fatalf("exit=%d (failure expected: %v) stdout=%s stderr=%s", exit, wantFailure, out, errout)
	}
	return storeDir, onlyRunID(t, storeDir)
}

// requireValueRecorded proves the --record-values run exercised the recorded
// value path the export must not copy: the stdout value was recorded and
// redacted, so the secret reached it.
func requireValueRecorded(t *testing.T, storeDir, runID string) {
	t.Helper()
	log, err := os.ReadFile(filepath.Join(storeDir, runID, "events.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), `"value_recorded"`) || !strings.Contains(string(log), `"port":"stdout"`) || !strings.Contains(string(log), `"redacted":true`) {
		t.Fatal("the run recorded no redacted stdout value; the scan would not cover recorded values")
	}
}

// roadmap: F3.8-AC1, F3.7-AC2
func TestRunsExportHoldsNoFormOfAShellSecret(t *testing.T) {
	cases := map[string]struct {
		tail  string
		extra []string
	}{
		"succeeded":                        {},
		"succeeded with --record-values":   {extra: []string{"--record-values"}},
		"failed node":                      {tail: "; exit 3"},
		"failed node with --record-values": {tail: "; exit 3", extra: []string{"--record-values"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			storeDir, runID := storeLeakingRun(t, tc.tail, tc.extra...)
			if len(tc.extra) > 0 && tc.tail == "" {
				requireValueRecorded(t, storeDir, runID)
			}
			for _, format := range []string{"json", "csv"} {
				doc := string(exportRun(t, storeDir, runID, format))
				if !strings.Contains(doc, runID) || !strings.Contains(doc, "leaker") {
					t.Fatalf("%s export does not describe the run, so the scan proves nothing:\n%s", format, doc)
				}
				testenv.AssertNoSecretText(t, format+" export", doc, deliveryValue)
			}
		})
	}
}

// roadmap: F3.8-AC1
func TestRunsExportFileHoldsNoFormOfAShellSecret(t *testing.T) {
	storeDir, runID := storeLeakingRun(t, "", "--record-values")
	outDir := t.TempDir()
	for _, format := range []string{"json", "csv"} {
		output := filepath.Join(outDir, "export."+format)
		if exit, out, errout := cli(t, "runs", "export", runID, "--format", format, "--output", output, "--store-dir", storeDir); exit != 0 {
			t.Fatalf("exit=%d stdout=%s stderr=%s", exit, out, errout)
		}
	}
	testenv.AssertNoSecretBytes(t, outDir, deliveryValue)
	testenv.AssertNoSecretBytes(t, storeDir, deliveryValue)
}

// leakRecorder is a hand-written testing.TB fake that counts the scan's errors.
type leakRecorder struct {
	testing.TB
	errors int
}

func (*leakRecorder) Helper()                 {}
func (r *leakRecorder) Errorf(string, ...any) { r.errors++ }

// The negative control of the two tests above: the same scan over the same
// export documents, with the value spliced in the way each writer would
// encode a leaked string (a JSON string escaped by encoding/json, a CSV cell
// quoted by encoding/csv, Base64 inside either), reports a leak. A scan that
// only matched the raw value would miss the Base64 cases. The canary holds no
// character JSON or CSV quoting rewrites, so its escaped and quoted forms keep
// the raw bytes.
// roadmap: F3.8-AC1
func TestRunsExportSecretScanFindsEachEncodedFormOfALeak(t *testing.T) {
	storeDir, runID := storeLeakingRun(t, "", "--record-values")
	encoded := base64.StdEncoding.EncodeToString([]byte("log " + deliveryValue + "\n"))
	jsonString := func(text string) string {
		raw, err := json.Marshal("reason \"q\" " + text)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	csvCell := func(text string) string {
		var buf bytes.Buffer
		w := csv.NewWriter(&buf)
		if err := w.Write([]string{"leaker", "reason, \"q\" " + text}); err != nil {
			t.Fatal(err)
		}
		w.Flush()
		return buf.String()
	}
	leaks := map[string]struct{ format, splice string }{
		"json escaped string": {"json", `"leak": ` + jsonString(deliveryValue) + ",\n"},
		"json base64 string":  {"json", `"leak": ` + jsonString(encoded) + ",\n"},
		"csv quoted cell":     {"csv", csvCell(deliveryValue)},
		"csv quoted base64":   {"csv", csvCell(encoded)},
	}
	for name, leak := range leaks {
		t.Run(name, func(t *testing.T) {
			doc := string(exportRun(t, storeDir, runID, leak.format))
			cut := strings.Index(doc, "\n") + 1
			r := &leakRecorder{TB: t}
			testenv.AssertNoSecretText(r, leak.format+" export", doc[:cut]+leak.splice+doc[cut:], deliveryValue)
			if r.errors == 0 {
				t.Errorf("the scan missed the %s leak in the %s export", name, leak.format)
			}
		})
	}
}
