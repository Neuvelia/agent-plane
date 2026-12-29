package yamlgraph_test

import (
	"context"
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
