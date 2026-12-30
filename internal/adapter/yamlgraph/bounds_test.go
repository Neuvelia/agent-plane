package yamlgraph_test

import (
	"context"
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
)

// parseInTime runs Parse under a deadline, so a walk that does not end fails the
// test instead of the whole run.
func parseInTime(t *testing.T, text string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	result := make(chan error, 1)
	go func() {
		_, err := yamlgraph.Parse([]byte(text))
		result <- err
	}()
	select {
	case err := <-result:
		return err
	case <-ctx.Done():
		t.Fatal("parse did not finish in time")
		return nil
	}
}

// nestedMerges builds levels of mappings, each merging the previous one nine
// times, without the key the parser looks up.
func nestedMerges(levels int) string {
	var b strings.Builder
	b.WriteString("schema_version: 0\nmetadata:\n  a0: &a0 {x: 1}\n")
	for i := 1; i <= levels; i++ {
		refs := strings.TrimSuffix(strings.Repeat(fmt.Sprintf("*a%d, ", i-1), 9), ", ")
		fmt.Fprintf(&b, "  a%d: &a%d {<<: [%s]}\n", i, i, refs)
	}
	fmt.Fprintf(&b, "limits: *a%d\n", levels)
	return b.String()
}

func aliasChain(levels int) string {
	var b strings.Builder
	b.WriteString("schema_version: 0\nmetadata:\n  a0: &a0 [x]\n")
	for i := 1; i <= levels; i++ {
		fmt.Fprintf(&b, "  a%d: &a%d [*a%d]\n", i, i, i-1)
	}
	return b.String()
}

// roadmap: F0.1-AC1
func TestParseBoundsAliasesAndNesting(t *testing.T) {
	located := regexp.MustCompile(`line \d+: `)
	cases := map[string]struct{ text, want string }{
		"self merge in limits": {"schema_version: 0\nlimits: &l {<<: *l}\n", "contains itself"},
		"self merge at root":   {"&r\nschema_version: 0\n<<: *r\n", "contains itself"},
		"self merge in a list": {"schema_version: 0\nnodes: &n {<<: [*n]}\n", "contains itself"},
		"self alias in a list": {"schema_version: 0\nunits: &u [*u]\n", "contains itself"},
		"nested merges":        {nestedMerges(11), "expand to too many values"},
		"repeated text":        {repeatedKey(strings.Repeat("a", 300_000), 2_000), "aliases repeat too much text (limit 8 MB)"},
		"repeated binary text": {repeatedKey(binaryText(300_000), 2_000), "aliases repeat too much text (limit 8 MB)"},
		"repeated tag":         {repeatedNode("!"+strings.Repeat("a", 300_000)+" x", 2_000), "aliases repeat too much text (limit 8 MB)"},
		"repeated mapping tag": {repeatedNode("!"+strings.Repeat("a", 300_000)+" {}", 2_000), "aliases repeat too much text (limit 8 MB)"},
		"long alias chain":     {aliasChain(5000), "nested too deeply"},
		"deep flow nesting": {"schema_version: 0\nmetadata: {a: " +
			strings.Repeat("[", 5000) + strings.Repeat("]", 5000) + "}\n", "nested too deeply"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := parseInTime(t, tc.text)
			if err == nil || !strings.Contains(err.Error(), tc.want) || !located.MatchString(err.Error()) {
				t.Fatalf("err = %v, want a located error containing %q", err, tc.want)
			}
		})
	}
}

// repeatedKey uses one text as the key of many mappings.
func repeatedKey(text string, uses int) string {
	return "schema_version: 0\nmetadata:\n  k: &k " + text + "\n  l:\n" + strings.Repeat("  - {*k : 1}\n", uses)
}

// repeatedNode uses one value as many graph nodes, each of them an error.
func repeatedNode(value string, uses int) string {
	var b strings.Builder
	b.WriteString("schema_version: 0\nmetadata: {k: &k " + value + "}\nnodes:\n")
	for i := range uses {
		fmt.Fprintf(&b, "  n%d: *k\n", i)
	}
	return b.String()
}

func binaryText(length int) string {
	return "!!binary " + base64.StdEncoding.EncodeToString([]byte(strings.Repeat("a", length)))
}

// The library copies some repeated text at every use, so the limit has to come
// before it decodes anything.
//
// roadmap: F0.1-AC1
func TestReadingRepeatedTextCostsBoundedMemory(t *testing.T) {
	const perUse = 100_000
	for name, test := range map[string]struct {
		text    string
		refused bool
	}{
		"just under the limit": {repeatedKey(binaryText(perUse), 60), false},
		"over the limit":       {repeatedKey(binaryText(perUse), 5_000), true},
		"tags over the limit":  {repeatedNode("!"+strings.Repeat("a", perUse)+" x", 5_000), true},
		"in a second document": {"schema_version: 0\n---\n" + repeatedKey(binaryText(perUse), 5_000), true},
	} {
		t.Run(name, func(t *testing.T) {
			data := []byte(test.text)
			var err error
			used := allocated(func() { _, err = yamlgraph.Parse(data) })
			if (err != nil) != test.refused {
				t.Fatalf("err = %v, want refused = %t", err, test.refused)
			}
			if limit := int64(96 << 20); used > limit {
				t.Errorf("reading %d KB allocates %d MB", len(data)>>10, used>>20)
			}
		})
	}
}

// An escape can be longer as text than as written ("\L" is three bytes). That is
// not text of an alias, so it leaves the aliases their whole limit.
func TestLongEscapesDoNotCountAsAliasText(t *testing.T) {
	const length, uses, escapes = 104_000, 80, 200_000 // the aliases stay 68 KB below the limit
	text := repeatedKey(strings.Repeat("a", length), uses) + "  m: \"" + strings.Repeat(`\L`, escapes) + "\"\n"
	if _, err := yamlgraph.Parse([]byte(text)); err != nil {
		t.Fatalf("err = %.200v", err)
	}
}

func TestParseKeepsMergeKeys(t *testing.T) {
	text := "schema_version: 0\nid: g\ninputs: {}\n" +
		"metadata:\n  shell: &shell {type: shell, timeout_seconds: 5}\n" +
		"nodes:\n  a: {<<: *shell}\n  b: {<<: [*shell, *shell], timeout_seconds: 9}\nedges: []\noutputs: {}\n"
	def, err := yamlgraph.Parse([]byte(text))
	if err != nil {
		t.Fatal(err)
	}
	a, b := def.Nodes["a"], def.Nodes["b"]
	if a.Type != "shell" || *a.TimeoutSeconds != 5 || b.Type != "shell" || *b.TimeoutSeconds != 9 {
		t.Fatalf("merged nodes = %+v %+v", a, b)
	}
}

// times writes one mapping with n entries of the same key.
func times(entry string, n int) string {
	return "schema_version: 0\nmetadata:\n  m: {" + strings.Repeat(entry+", ", n) + "}\n"
}

// Up to the limit the decoder reports every pair of equal keys as before. Above
// it the file is refused first, with one error on the line of the first repeat.
//
// roadmap: F0.1-AC1
func TestParseBoundsRepeatedKeys(t *testing.T) {
	const refused = "line 4: this key is already in the mapping, and keys are repeated too often to report each one (limit 100)"
	spread := "schema_version: 0\nmetadata:\n  m:\n    ? k\n    : 1\n"
	twoMappings := "schema_version: 0\nmetadata:\n  a: {" + strings.Repeat("k: 1, ", 11) + "}\n  b: {" + strings.Repeat("k: 1, ", 11) + "}\n"
	for name, tc := range map[string]struct{ text, want string }{
		"one repeated key":       {times("k: 1", 2), `line 3: mapping key "k" already defined at line 3`},
		"at the limit":           {times("k: 1", 14), "91 errors:"},
		"over the limit":         {spread + strings.Repeat("    ? k\n    : 1\n", 14), "line 6: this key is already"},
		"quoted and plain":       {times(`1: 1, "1": 2`, 8), "keys are repeated too often"},
		"tagged and plain":       {times(`k: 1, !t k: 2`, 8), "keys are repeated too often"},
		"merge keys":             {times("<<: {}", 15), "keys are repeated too often"},
		"aliases as keys":        {"schema_version: 0\nmetadata:\n  a: &a x\n  m: {" + strings.Repeat("*a : 1, ", 15) + "}\n", refused},
		"lists as keys":          {times("? [x] : 1", 15), "keys are repeated too often"},
		"through aliases":        {"schema_version: 0\nmetadata:\n  a: &a\n    {k: 1, k: 2}\n  l: [" + strings.Repeat("*a, ", 100) + "]\n", refused},
		"over two mappings":      {twoMappings, "keys are repeated too often"},
		"at the root":            {"schema_version: 0\n" + strings.Repeat("k: 1\n", 15), "line 3: this key is already"},
		"an alias is not a text": {"schema_version: 0\nmetadata:\n  a: &a x\n  m: {" + strings.Repeat("? *a : 1, a: 1, ", 1) + "}\n", ""},
	} {
		t.Run(name, func(t *testing.T) {
			err := parseInTime(t, tc.text)
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %.300v, want %q", err, tc.want)
			}
		})
	}
}

// roadmap: F0.1-AC1
func TestParseRefusesTagDirectives(t *testing.T) {
	_, err := yamlgraph.Parse([]byte("%TAG !e! tag:example.com,2026:\n---\nschema_version: 0\n"))
	want := "parse graph definition: line 1: %TAG directives are not accepted; remove the directive and write tags in full"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v", err)
	}
}

// Both shapes are refused while the file is still small in memory. The sizes
// are chosen so that a parser without the guard stays far below 1 GB.
//
// roadmap: F0.1-AC1
func TestRefusingRepeatedKeysAndTagDirectivesCostsBoundedMemory(t *testing.T) {
	directive := "%TAG !e! tag:" + strings.Repeat("a", 100_000) + "\n---\nschema_version: 0\n"
	for name, text := range map[string]string{
		"repeated key":                     times("k: 1", 1_000),
		"tag directive":                    directive + "metadata: {l: [" + strings.Repeat("!e!b x, ", 1_000) + "]}\n",
		"tag directive in second document": "schema_version: 0\n..." + "\n" + directive + "metadata: {l: [" + strings.Repeat("!e!b x, ", 1_000) + "]}\n",
	} {
		t.Run(name, func(t *testing.T) {
			data := []byte(text)
			var err error
			used := allocated(func() { _, err = yamlgraph.Parse(data) })
			if err == nil {
				t.Fatal("accepted")
			}
			if limit := int64(16 << 20); used > limit {
				t.Errorf("refusing %d KB allocates %d MB", len(data)>>10, used>>20)
			}
		})
	}
}
