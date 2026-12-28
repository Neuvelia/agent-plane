package model

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

func secretValue(text string) secrets.Value { return secrets.NewValue(text) }

func secretTarget(t *testing.T, name, value string) secrets.ScanTarget {
	t.Helper()
	got, err := secrets.NewScanTarget(name, secretValue(value))
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func commandFeedback(stdout string) *run.CorrectionFeedback {
	code := 1
	return &run.CorrectionFeedback{PreviousAttemptID: "attempt-marker", IntendedScope: []string{"scope-marker"},
		CheckResult: events.CheckResult{Version: 1, CheckID: "check", Kind: events.CheckCommand, Verdict: events.CheckRed, Reason: "exit status 1",
			Scope:    events.CheckScope{CheckedInputs: []string{"in"}},
			Evidence: []events.GateEvidence{{Kind: "command", Source: "command", ExitCode: &code, Stdout: []byte(stdout)}}}}
}

// A value that JSON would escape in the body, and in the feedback JSON inside it.
const awkward = "pa\"ss<w&rd\\x\ty-value"

// roadmap: F1.6b-AC5
func TestSecretInOutgoingContentStopsBeforeAnyRequest(t *testing.T) {
	const plain = "plain-secret-value"
	cases := []struct {
		name, value, part, path string
		line                    int
		change                  func(*testing.T, *Call)
	}{
		{"allowed file", plain, "file", "a.txt", 3, func(t *testing.T, c *Call) {
			c.Input.Workspace = tree(t, map[string]string{"a.txt": "one\ntwo\nkey=" + plain + "\n"})
		}},
		{"context file", plain, "context file", "c.txt", 2, func(t *testing.T, c *Call) {
			c.Input.Workspace = tree(t, map[string]string{"c.txt": "x\r\n" + plain + "\r\n"})
			c.Input.ContextRefs = []string{"c.txt"}
		}},
		{"task", plain, "task", "", 2, func(_ *testing.T, c *Call) { c.Input.Task = "use\n" + plain }},
		{"feedback output", plain, "feedback", "", 2, func(_ *testing.T, c *Call) { c.Input.Feedback = commandFeedback("boom\n" + plain) }},
		{"escaped by JSON in a file", awkward, "file", "a.txt", 1, func(t *testing.T, c *Call) {
			c.Input.Workspace = tree(t, map[string]string{"a.txt": awkward})
		}},
		{"escaped twice in feedback", awkward, "feedback", "", 1, func(_ *testing.T, c *Call) { c.Input.Feedback = commandFeedback(awkward) }},
		{"output that is not UTF-8", "bin\xffary-value", "feedback", "", 1, func(_ *testing.T, c *Call) { c.Input.Feedback = commandFeedback("bin\xffary-value") }},
		{"base64 form", plain, "file", "a.txt", 1, func(t *testing.T, c *Call) {
			c.Input.Workspace = tree(t, map[string]string{"a.txt": base64.StdEncoding.EncodeToString([]byte("x:" + plain))})
		}},
		{"short value, raw", "q7#", "task", "", 1, func(_ *testing.T, c *Call) { c.Input.Task = "q7#" }},
		{"file path", "secretdir-value", "a file path", "", 0, func(_ *testing.T, c *Call) {
			c.Input.AllowedPaths = []string{"secretdir-value.txt"}
		}},
		{"model name", plain, "the model name", "", 0, func(_ *testing.T, c *Call) { c.Model = plain }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t, remoteAddr, answer(200, goodResponse))
			c.change(t, &r.call)
			r.call.Secrets = []secrets.ScanTarget{secretTarget(t, "api", c.value)}
			assertRefusedSecret(t, r, EgressError{Code: CodeEgressSecret, Secret: "api", Part: c.part, Path: c.path, Line: c.line}, c.value)
		})
	}
}

func assertRefusedSecret(t *testing.T, r *rig, want EgressError, value string) {
	t.Helper()
	_, err := r.complete()
	var got *EgressError
	if !errors.As(err, &got) || *got != want {
		t.Fatalf("err=%#v", err)
	}
	encoded, marshalErr := json.Marshal(got)
	if marshalErr != nil || strings.Contains(err.Error(), value) || strings.Contains(string(encoded), value) {
		t.Fatalf("the error shows the value: %v %s", err, encoded)
	}
	if n, dials := len(r.provider.seen()), r.dialer.addresses(); n != 0 || len(dials) != 0 {
		t.Fatalf("requests=%d dials=%v", n, dials)
	}
}

func TestEndpointKeyInContentIsASecret(t *testing.T) {
	r := newRig(t, remoteAddr, answer(200, goodResponse))
	endpoint, err := NewEndpoint("e", "https://model.test/v1")
	if err != nil {
		t.Fatal(err)
	}
	r.call.Endpoint, r.call.Key = endpoint, secretValue("sk-0123456789")
	r.call.Input.Task = "the key is sk-0123456789"
	assertRefusedSecret(t, r, EgressError{Code: CodeEgressSecret, Secret: keyTargetName, Part: "task", Line: 1}, "sk-0123456789")
}

func TestValueThatCannotBeScannedFailsClosed(t *testing.T) {
	many := make([]secrets.ScanTarget, secrets.MaxSecrets+1)
	for i := range many {
		many[i] = secretTarget(t, "n", "value-not-present")
	}
	for name, targets := range map[string][]secrets.ScanTarget{
		"zero target": {{}},
		"too large":   {secretTarget(t, "big", strings.Repeat("z", secrets.MaxSecretBytes+1))},
		"too many":    many,
	} {
		r := newRig(t, remoteAddr, answer(200, goodResponse))
		r.call.Secrets = targets
		if _, err := r.complete(); err == nil || len(r.provider.seen()) != 0 {
			t.Errorf("%s: err=%v", name, err)
		}
	}
}

func TestLoopbackEndpointIsNotScanned(t *testing.T) {
	r := newRig(t, "127.0.0.1", answer(200, goodResponse))
	r.call.Input.Task = "plain-secret-value"
	r.call.Secrets = []secrets.ScanTarget{secretTarget(t, "api", "plain-secret-value")}
	if _, err := r.complete(); err != nil || len(r.provider.seen()) != 1 {
		t.Fatalf("err=%v", err)
	}
}

func TestEndpointURLPartsAreScanned(t *testing.T) {
	const value = "plain-secret-value"
	for part, url := range map[string]string{
		"the endpoint URL path": "http://model.test/" + value,
		"the endpoint host":     "http://" + value + ".test/v1",
	} {
		r := newRig(t, remoteAddr, answer(200, goodResponse))
		endpoint, err := NewEndpoint("e", url)
		if err != nil {
			t.Fatal(err)
		}
		r.call.Endpoint, r.call.Secrets = endpoint, []secrets.ScanTarget{secretTarget(t, "api", value)}
		assertRefusedSecret(t, r, EgressError{Code: CodeEgressSecret, Secret: "api", Part: part}, value)
		// The lookup itself would send a host name.
		if wantLookups := map[string]int{"the endpoint host": 0, "the endpoint URL path": 1}[part]; r.resolver.lookups != wantLookups {
			t.Errorf("%s: lookups=%d", part, r.resolver.lookups)
		}
	}
}

// A number is in no plain part, so only the scan of the messages and the body
// can find it.
func TestMessagesAndBodyAreScannedToo(t *testing.T) {
	r := newRig(t, remoteAddr, answer(200, goodResponse))
	r.call.Input.Feedback = commandFeedback("boom")
	r.call.Input.Feedback.CheckResult.DurationNS = 918273645546
	r.call.Secrets = []secrets.ScanTarget{secretTarget(t, "pin", "918273645546")}
	assertRefusedSecret(t, r, EgressError{Code: CodeEgressSecret, Secret: "pin", Part: "the request"}, "918273645546")
}
