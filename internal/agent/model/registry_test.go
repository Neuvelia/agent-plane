package model

import (
	"fmt"
	"strings"
	"testing"
)

func TestEndpointAssignmentsUseExactNames(t *testing.T) {
	registry, err := ParseEndpoints([]string{"local=http://127.0.0.1", "remote=https://example.test/a=b"})
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"local": "http://127.0.0.1", "remote": "https://example.test/a=b"} {
		endpoint, err := registry.Lookup(name)
		if err != nil || endpoint.Name() != name || endpoint.url().String() != want {
			t.Errorf("lookup %q: %v, %v", name, endpoint, err)
		}
	}
	if _, err := registry.Lookup("Local"); err == nil {
		t.Error("wrong case accepted")
	}
}

// roadmap: F1.6b-AC7
func TestEndpointAssignmentErrorsHideArguments(t *testing.T) {
	const first = "local=http://marker.example.test"
	for _, bad := range []string{"marker", "marker =https://host", "remote=http://user:marker@host", "local=https://marker.test"} {
		registry, err := ParseEndpoints([]string{first, bad})
		if err == nil || strings.Contains(err.Error(), "marker") || !strings.Contains(err.Error(), "#2") {
			t.Errorf("unsafe or missing diagnostic: %v", err)
		}
		if _, err := registry.Lookup("local"); err == nil {
			t.Error("partial configuration returned")
		}
	}
	registry, err := ParseEndpoints([]string{first})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(fmt.Sprintf("%#v", registry), "marker") {
		t.Error("registry formatting exposed endpoint URL")
	}
	if _, err := registry.Lookup("marker"); err == nil || strings.Contains(err.Error(), "marker") {
		t.Errorf("unsafe lookup diagnostic: %v", err)
	}
}
