package cliproc_test

import (
	"io"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent/cliproc"
)

func TestCaptureLimitCannotBeBypassedByIOCopy(t *testing.T) {
	b := cliproc.NewLimitedBuffer(3)
	if _, e := io.Copy(b, io.LimitReader(strings.NewReader("12345"), 5)); e != nil {
		t.Fatal(e)
	}
	if b.Len() != 3 || !b.Overflow() || b.String() != "123" {
		t.Fatalf("capture length=%d overflow=%v value=%q", b.Len(), b.Overflow(), b.String())
	}
}

func TestLimitedBufferWithinLimitDoesNotOverflow(t *testing.T) {
	b := cliproc.NewLimitedBuffer(5)
	if n, e := b.Write([]byte("12345")); n != 5 || e != nil || b.Overflow() || string(b.Bytes()) != "12345" {
		t.Fatalf("n=%d err=%v overflow=%v", n, e, b.Overflow())
	}
}

func TestUniqueJSONAcceptsAndRejects(t *testing.T) {
	deep := strings.Repeat("[", 70) + strings.Repeat("]", 70)
	cases := map[string]bool{
		`{"a":1,"b":[true,null,{"c":"d"}]}`: true,
		`"scalar"`:                          true,
		`{"a":1,"a":2}`:                     false,
		`{"a":{"b":1,"b":2}}`:               false,
		"\"\xff\"":                          false,
		`{"a":1} {"b":2}`:                   false,
		`{"a":`:                             false,
		deep:                                false,
	}
	for input, ok := range cases {
		if err := cliproc.UniqueJSON([]byte(input)); (err == nil) != ok {
			t.Errorf("%.40q: err=%v, want ok=%v", input, err, ok)
		}
	}
}

// Diagnostic is the single stage-to-code mapping both CLI adapters use; the
// wording matches what the Codex adapter reported before the extraction.
func TestDiagnosticMapsEveryStage(t *testing.T) {
	cases := map[cliproc.Stage][2]string{
		cliproc.StageStart:       {"start", "cannot start Codex CLI"},
		cliproc.StageShutdown:    {"shutdown", "cannot terminate owned process group"},
		cliproc.StageCancelled:   {"cancelled", "execution cancelled"},
		cliproc.StageUnsupported: {"unsupported_platform", "Codex process ownership requires Darwin or Linux"},
	}
	for stage, want := range cases {
		code, message := (&cliproc.Error{Stage: stage}).Diagnostic("Codex")
		if code != want[0] || message != want[1] {
			t.Errorf("%s: got %q %q, want %q %q", stage, code, message, want[0], want[1])
		}
	}
}
