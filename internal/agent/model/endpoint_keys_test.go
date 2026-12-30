package model

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

func TestEndpointKeysAreOptionalAndBoundByName(t *testing.T) {
	base, err := ParseEndpoints([]string{"local=http://127.0.0.1", "remote=https://example.test"})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := base.WithKeys([]string{"remote=env/PROVIDER_KEY"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := base.KeyReference("remote"); ok {
		t.Error("original registry mutated")
	}
	if _, ok := registry.KeyReference("local"); ok {
		t.Error("key shared with another endpoint")
	}
	ref, ok := registry.KeyReference("remote")
	if !ok || ref.Provider != secrets.ProviderEnv || ref.Name != "PROVIDER_KEY" {
		t.Fatal("missing or incorrect reference")
	}
	if _, err := registry.WithKeys([]string{"remote=env/OTHER"}); err == nil {
		t.Error("existing binding replaced")
	}
}

// roadmap: F1.6b-AC7
func TestEndpointKeyDiagnosticsHideReferences(t *testing.T) {
	base, err := ParseEndpoints([]string{"one=https://one.test", "two=https://two.test"})
	if err != nil {
		t.Fatal(err)
	}
	const first = "one=env/marker"
	for _, bad := range []string{"marker", "two=marker", "two=env/marker/key", "two=local/marker", "two=unknown/marker", "three=env/marker", "one=env/marker"} {
		registry, err := base.WithKeys([]string{first, bad})
		if err == nil || strings.Contains(err.Error(), "marker") || !strings.Contains(err.Error(), "#2") {
			t.Errorf("unsafe or missing diagnostic: %v", err)
		}
		if _, ok := registry.KeyReference("one"); ok {
			t.Error("partial binding returned")
		}
	}
	registry, err := base.WithKeys([]string{first})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fmt.Sprintf("%+v %#v", registry, registry), "marker") {
		t.Error("formatted registry exposed reference")
	}
}
