package graph

import (
	"errors"
	"strings"
	"testing"
)

// roadmap: F2.3b-AC7
func TestPointerEscapesSelectTheRightKeys(t *testing.T) {
	document := []byte(`{"a/b": 1, "m~n": 2, "~1": 3, "": 4, "x": {"y": [10, 20]}, "k~": 5}`)
	cases := []struct {
		pointer string
		want    string
	}{
		{"/a~1b", "1"},
		{"/m~0n", "2"},
		{"/~01", "3"},
		{"/", "4"},
		{"/x/y/1", "20"},
		{"/x/y/0", "10"},
		{"", string(document)},
	}
	for _, c := range cases {
		pointer, err := ParsePointer(c.pointer)
		if err != nil {
			t.Fatalf("ParsePointer(%q) = %v", c.pointer, err)
		}
		selected, err := pointer.Resolve(document)
		if err != nil || string(selected.Raw) != c.want {
			t.Errorf("Resolve(%q) = %s, %v; want %s", c.pointer, selected.Raw, err, c.want)
		}
	}
}

func TestPointerGrammarRejectsInvalidText(t *testing.T) {
	for _, text := range []string{"a", "/~", "/~2", "/a~", strings.Repeat("/a", MaxPointerTokens+1), "/" + strings.Repeat("a", MaxPointerBytes)} {
		if _, err := ParsePointer(text); !errors.Is(err, ErrPointerInvalid) {
			t.Errorf("ParsePointer(%.20q) error = %v, want ErrPointerInvalid", text, err)
		}
	}
}

func TestPointerMissingPathsAreErrors(t *testing.T) {
	document := []byte(`{"list": [1, 2], "scalar": 3}`)
	for _, text := range []string{"/nope", "/list/2", "/list/-", "/list/01", "/list/x", "/scalar/deeper"} {
		pointer, err := ParsePointer(text)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := pointer.Resolve(document); err == nil {
			t.Errorf("Resolve(%q) error = nil, want a missing path", text)
		}
	}
}

func TestSelectedTextIsClassifiedWithoutConversion(t *testing.T) {
	document := []byte(`{"s": "1", "n": 1.50, "b": false, "o": {"k": 1}, "a": [], "z": null}`)
	want := map[string]ValueType{"/s": ValueTypeString, "/n": ValueTypeNumber, "/b": ValueTypeBoolean, "/o": ValueTypeJSON, "/a": ValueTypeJSON, "/z": ValueTypeJSON}
	for text, valueType := range want {
		pointer, _ := ParsePointer(text)
		selected, err := pointer.Resolve(document)
		if err != nil || selected.Type != valueType {
			t.Fatalf("Resolve(%q) = %v, %v; want %s", text, selected.Type, err, valueType)
		}
		value, err := selected.Value()
		if err != nil || value.Type() != valueType {
			t.Fatalf("Value(%q) = %v, %v", text, value.Type(), err)
		}
	}
	pointer, _ := ParsePointer("/n")
	selected, _ := pointer.Resolve(document)
	value, _ := selected.Value()
	if number, _ := value.AsNumber(); number != "1.50" {
		t.Fatalf("a selected number keeps its decimal text, got %q", number)
	}
}

func TestPointerMissReportsTheEscapedPrefixReached(t *testing.T) {
	pointer, _ := ParsePointer("/a~1b/m~0n/x")
	_, err := pointer.Resolve([]byte(`{"a/b": {"m~n": 5}}`))
	var miss *PointerMissError
	if !errors.As(err, &miss) || miss.Reached != "/a~1b/m~0n" || miss.Kind != "a number" {
		t.Fatalf("err = %v", err)
	}
}
