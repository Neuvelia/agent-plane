package yamlguard_test

import (
	"encoding/binary"
	"errors"
	"testing"
	"unicode/utf16"

	"github.com/Neuvelia/tarmind/internal/yamlguard"
)

const directive = "%TAG !e! tag:example.com,2026:"

func inUTF16(order binary.ByteOrder, text string) string {
	out := []byte{0, 0}
	order.PutUint16(out, 0xfeff)
	for _, unit := range utf16.Encode([]rune(text)) {
		out = binary.BigEndian.AppendUint16(out, 0)
		order.PutUint16(out[len(out)-2:], unit)
	}
	return string(out)
}

// roadmap: F0.1-AC1
func TestCheckDirectivesRefusesTagDirectives(t *testing.T) {
	plain := directive + "\n---\na: 1\n"
	for name, test := range map[string]struct {
		text string
		line int
	}{
		"first line":            {plain, 1},
		"after a BOM":           {"\ufeff" + plain, 1},
		"UTF-16 little endian":  {inUTF16(binary.LittleEndian, plain), 1},
		"UTF-16 big endian":     {inUTF16(binary.BigEndian, plain), 1},
		"CR LF":                 {"# c\r\n" + directive + "\r\n---\r\n", 2},
		"CR":                    {"# c\r" + directive + "\r---\r", 2},
		"NEL":                   {"# c\u0085" + directive + "\u0085---", 2},
		"LS and PS":             {"# c\u2028" + directive + "\u2029---", 2},
		"tab, trailing comment": {"%TAG\t!e! x # why\n--- !e!a\n", 1},
		"comments between":      {directive + "\n\n  # c\n\t\n%YAML 1.1\n--- {}\n", 1},
		"second document":       {"a: 1\n...\n" + directive + "\n---\nb: 2\n", 3},
		"no end marker":         {"a: 1\n" + directive + "\n---\nb: 2\n", 2},
		"tab after the marker":  {directive + "\n---\ta\n", 1},
		"BOM before the marker": {directive + "\n\ufeff\n---\na: 1\n", 1},
		"third document":        {"a: 1\n---\nb: 2\n" + directive + "\n---\n", 4},
	} {
		t.Run(name, func(t *testing.T) {
			var found *yamlguard.TagDirectiveError
			if err := yamlguard.CheckDirectives([]byte(test.text)); !errors.As(err, &found) || found.Line != test.line {
				t.Fatalf("err = %v, want a %%TAG directive on line %d", err, test.line)
			}
		})
	}
}

// roadmap: F0.1-AC1
func TestCheckDirectivesKeepsTextThatOnlyLooksLikeOne(t *testing.T) {
	for name, text := range map[string]string{
		"block text":           "a: |\n  " + directive + "\n  ---\nb: 1\n",
		"root text":            "---\n" + directive + "\n",
		"quoted text":          "a: \"x\n" + directive + "\ny\"\n",
		"flow text":            "{a: x\n" + directive + "\n}\n",
		"comment":              "# " + directive + "\n---\na: 1\n",
		"value":                "a: '" + directive + "'\n---\n",
		"indented":             " " + directive + "\n---\n",
		"other name":           "%TAGS x y\n---\n",
		"version directive":    "%YAML 1.1\n---\na: 1\n",
		"marker-like text":     directive + "\n---x\n",
		"text before a marker": "---\n" + directive + "\nx\n---\na: 1\n",
		"empty":                "",
	} {
		t.Run(name, func(t *testing.T) {
			if err := yamlguard.CheckDirectives([]byte(text)); err != nil {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestUTF8IsTheTextWithoutAByteOrderMark(t *testing.T) {
	const text = "a: ż\n"
	for name, data := range map[string]string{
		"UTF-8":                        text,
		"UTF-8 with a byte order mark": "\ufeff" + text,
		"UTF-16, low byte first":       inUTF16(binary.LittleEndian, text),
		"UTF-16, high byte first":      inUTF16(binary.BigEndian, text),
	} {
		if got := string(yamlguard.UTF8([]byte(data))); got != text {
			t.Errorf("%s: %q", name, got)
		}
	}
}
