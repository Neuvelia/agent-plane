package secrets

import (
	"strings"
	"testing"
)

func TestFormsOfAMultiLineValue(t *testing.T) {
	value := "-----BEGIN EXAMPLE-----\r\n  first-line-of-body  \r\nshort\r\nsay \"<hello>\"\r\n-----END EXAMPLE-----"
	forms := Forms(value)
	for _, want := range []string{
		strings.ReplaceAll(value, "\r\n", "\n"),
		"first-line-of-body",
		`say \"<hello>\"`,
		`say \"\u003chello\u003e\"`,
	} {
		if !has(forms, want) {
			t.Errorf("missing form %q", want)
		}
	}
	for _, unwanted := range []string{"-----BEGIN EXAMPLE-----", "-----END EXAMPLE-----", "short"} {
		if has(forms, unwanted) {
			t.Errorf("form %q would mask ordinary output", unwanted)
		}
	}
}
