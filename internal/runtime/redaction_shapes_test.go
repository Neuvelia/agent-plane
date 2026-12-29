package runtime

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

// A made-up multi-line value: armor lines around body lines, with characters
// that JSON escapes.
const multiLineValue = "-----BEGIN EXAMPLE KEY-----\n" +
	"Zm9vYmFyYmF6cXV4MDEyMzQ1Njc4OWFiY2RlZg\n" +
	"c2Vjb25kbGluZW9mdGhlZmFrZWtleTk4NzY1NDM\n" +
	"with \"quotes\" <and> & back\\slash\n" +
	"-----END EXAMPLE KEY-----\n"

// The rule: a value is masked however a tool commonly prints it.
func multiLineRenderings(t *testing.T) map[string]string {
	t.Helper()
	crlf := strings.ReplaceAll(multiLineValue, "\n", "\r\n")
	var plain bytes.Buffer
	encoder := json.NewEncoder(&plain)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(multiLineValue); err != nil {
		t.Fatal(err)
	}
	escaped, err := json.Marshal(multiLineValue)
	if err != nil {
		t.Fatal(err)
	}
	escapedCRLF, err := json.Marshal(crlf)
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{
		"JSON":            string(escaped),
		"JSON, no HTML":   plain.String(),
		"JSON of CRLF":    string(escapedCRLF),
		"CRLF":            crlf,
		"one line":        "Zm9vYmFyYmF6cXV4MDEyMzQ1Njc4OWFiY2RlZg\n",
		"one line quoted": `{"m":"with \"quotes\" <and> & back\\slash"}`,
	}
}

var multiLineParts = []string{"Zm9vYmFy", "c2Vjb25k", "quotes", "slash"}

func requireMasked(t *testing.T, redactor *logRedactor) {
	t.Helper()
	for name, rendering := range multiLineRenderings(t) {
		for _, cut := range []int{0, 7, len(rendering) / 2} {
			got := string(redactAll(redactor.clone(), []byte(rendering), cut))
			for _, part := range multiLineParts {
				if strings.Contains(got, part) {
					t.Errorf("%s (cut %d): %q is still readable in %q", name, cut, part, got)
				}
			}
		}
	}
}

// roadmap: F3.8-AC1
func TestResolvedMultiLineSecretIsMaskedInCommonRenderings(t *testing.T) {
	requireMasked(t, mustRedactionSet(t, nil, resolvedSecret{name: "key", value: multiLineValue}))
}

func TestRedactEnvValueGetsTheSameForms(t *testing.T) {
	requireMasked(t, mustRedactionSet(t, []string{multiLineValue}))
}

func TestArmorLinesAloneStayReadable(t *testing.T) {
	redactor := mustRedactionSet(t, nil, resolvedSecret{name: "key", value: multiLineValue})
	const output = "-----BEGIN EXAMPLE KEY-----\n-----END EXAMPLE KEY-----\n"
	if got := string(redactAll(redactor, []byte(output), 0)); got != output {
		t.Errorf("armor lines of an unrelated output changed: %q", got)
	}
}

func TestSecretWithTooManyLinesFailsPreflight(t *testing.T) {
	var value strings.Builder
	for i := 0; i < secrets.MaxForms; i++ {
		fmt.Fprintf(&value, "line-number-%04d\n", i)
	}
	for name, build := range map[string]func() error{
		"resolved": func() error {
			_, err := newRedactionSet(nil, []resolvedSecret{{name: "many_lines", value: value.String()}})
			return err
		},
		"redact-env": func() error { _, err := newRedactionSet([]string{value.String()}, nil); return err },
	} {
		err := build()
		var pre *run.PreflightError
		if !errors.As(err, &pre) || pre.Diagnostics.Diagnostics[0].Code != "secret_redaction_bound_exceeded" {
			t.Errorf("%s: want the redaction bound diagnostic, got %v", name, err)
		}
		if err != nil && strings.Contains(err.Error(), "line-number") {
			t.Errorf("%s: the diagnostic carries the value: %v", name, err)
		}
	}
}

// A long private key is about 100 lines, which is within the bound.
func TestLongArmoredKeyIsWithinTheBound(t *testing.T) {
	var value strings.Builder
	value.WriteString("-----BEGIN EXAMPLE KEY-----\n")
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&value, "%064d\n", i)
	}
	value.WriteString("-----END EXAMPLE KEY-----\n")
	mustRedactionSet(t, nil, resolvedSecret{name: "key", value: value.String()})
}
