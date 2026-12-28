package yamlgraph_test

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
)

// Pinned on main before the additive secrets fields existed. A graph without
// them must keep its normalized bytes and its semantic hash exactly.
// demo-vertical was pinned again by ADR-0092: its script names TARMIND_ATTEMPT.
var secretsAbsentGolden = map[string]struct{ Marshal, Semantic string }{
	"demo-vertical.yaml":  {"7b6d6401f7dd5764029291dc403cb79c0f6e1a8645cb77f9e73abddd1cbee833", "sha256-v0:39f524884ad919c8ca877286c8d00d0c4a0f5a9605e2e7b4ee35b85f967e20eb"},
	"hello-parallel.yaml": {"3ef09602ec5f741f85b944f0de6d42196dbffdebf2e6422e3706eb5976844a58", "sha256-v0:397ec99bf8ba80835955967cd7470b4227f56a8cdb46a7ed049f012034529010"},
	"phase0-cli.yaml":     {"ec805370a519e9af0aab0a06a39b765101a5416afd43a16a87f23151bc6a7661", "sha256-v0:4c2397b3eb18f5efb48c7962f26eb5046399cbbee8f55eb2e0f55edf1fa1e4bb"},
}

func TestGraphWithoutSecretsOrPolicyIsByteIdentical(t *testing.T) {
	paths, err := filepath.Glob("../../../.agents/graphs/*.yaml")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no example graphs: %v", err)
	}
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		definition, err := yamlgraph.Parse(data)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		marshaled, err := yamlgraph.Marshal(definition)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		semantic, err := yamlgraph.SemanticVersion(definition)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		got := struct{ Marshal, Semantic string }{fmt.Sprintf("%x", sha256.Sum256(marshaled)), semantic}
		name := filepath.Base(path)
		if want, ok := secretsAbsentGolden[name]; !ok || want != got {
			t.Errorf("%s: normalized bytes or semantic hash changed: got %+v, want %+v", name, got, want)
		}
		if definition.Policy != nil {
			t.Errorf("%s: a graph without policy parsed one: %v", name, definition.Policy)
		}
		checkPolicyIsSemantic(t, name, data, semantic)
	}
}

// checkPolicyIsSemantic proves the other half of F3.9 criterion 1: an empty
// policy block is the same graph as none, while a declared policy changes the
// semantic hash and survives a round trip.
func checkPolicyIsSemantic(t *testing.T, name string, data []byte, semantic string) {
	t.Helper()
	for block, same := range map[string]bool{"policy: {}\n": true, "policy:\n": true, "policy: {mode: enforce}\n": false} {
		definition, err := yamlgraph.Parse(append(append([]byte{}, data...), block...))
		if err != nil {
			t.Fatalf("%s with %q: %v", name, block, err)
		}
		got, err := yamlgraph.SemanticVersion(definition)
		if err != nil {
			t.Fatal(err)
		}
		if (got == semantic) != same {
			t.Errorf("%s with %q: semantic hash equal to the policy-free graph = %v, want %v", name, block, got == semantic, same)
		}
		marshaled, err := yamlgraph.Marshal(definition)
		if err != nil {
			t.Fatal(err)
		}
		again, err := yamlgraph.Parse(marshaled)
		if err != nil {
			t.Fatal(err)
		}
		if roundTrip, _ := yamlgraph.SemanticVersion(again); roundTrip != got {
			t.Errorf("%s with %q: round trip changed the hash", name, block)
		}
	}
}
