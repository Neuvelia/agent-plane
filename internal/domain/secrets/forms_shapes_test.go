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

func TestFormsOfAValueWithSurroundingWhiteSpace(t *testing.T) {
	const key = "fake key/0123456789"
	for name, value := range map[string]string{
		"trailing space": key + " ", "carriage return": key + "\r", "CRLF": key + "\r\n",
		"newline": key + "\n", "leading tab": "\t" + key,
	} {
		forms := Forms(value)
		for _, want := range append(Forms(key), []byte(value)) {
			if !has(forms, string(want)) {
				t.Errorf("%s: a form of %d bytes is missing", name, len(want))
			}
		}
		if len(forms) > MaxForms {
			t.Errorf("%s: %d forms exceed the bound", name, len(forms))
		}
	}
}

// A short remainder would mask ordinary text, so it gets no form of its own.
func TestFormsAddNoShortValueWithoutItsWhiteSpace(t *testing.T) {
	forms := Forms("  main    ")
	for _, unwanted := range []string{"main", "  main", "main    ", "6d61696e"} {
		if has(forms, unwanted) {
			t.Errorf("form %q would mask ordinary output", unwanted)
		}
	}
}

// Without surrounding white space the set is what it was: no part of the value
// is a form of its own.
func TestFormsOfAValueWithoutSurroundingWhiteSpaceAreNotWidened(t *testing.T) {
	const key = "fake key/0123456789"
	forms := Forms(key)
	if len(forms) > 17 {
		t.Fatalf("%d forms", len(forms))
	}
	for _, unwanted := range []string{"fake key", "0123456789", "key/0123456789"} {
		if has(forms, unwanted) {
			t.Errorf("form %q would mask ordinary output", unwanted)
		}
	}
}
