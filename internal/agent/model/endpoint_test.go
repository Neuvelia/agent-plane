package model

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/agent"
	"github.com/Neuvelia/tarmind/internal/domain/secrets"
)

func TestEndpointURLs(t *testing.T) {
	accepted := map[string]string{
		"http://127.0.0.1:8080":          "http://127.0.0.1:8080/chat/completions",
		"http://127.0.0.1:8080/":         "http://127.0.0.1:8080/chat/completions",
		"https://api.example.test/v1":    "https://api.example.test/v1/chat/completions",
		"https://api.example.test/v1/":   "https://api.example.test/v1/chat/completions",
		"http://[::1]:11434/v1":          "http://[::1]:11434/v1/chat/completions",
		"HTTPS://api.example.test/a%20b": "https://api.example.test/a%20b/chat/completions",
	}
	for raw, want := range accepted {
		e, err := NewEndpoint("local", raw)
		if err != nil || e.completionsURL() != want {
			t.Errorf("%q: url=%v err=%v", raw, e.url(), err)
		}
	}
}

func TestEndpointRefusalsNeverQuoteTheInput(t *testing.T) {
	const marker = "s3cr3tmarker"
	for _, raw := range []string{
		"", marker, "ftp://" + marker + ".test", "http://", "http:///" + marker, "http:" + marker,
		"http://user:" + marker + "@host.test", "http://" + marker + "@host.test",
		"http://host.test/?key=" + marker, "http://host.test/?", "http://host.test/#" + marker, "http://host.test/#",
		"http://host.test:0", "http://host.test:70000", "http://host.test:", "http://host.test:" + marker,
		" http://host.test/" + marker, "http://host.test/%zz" + marker,
	} {
		_, err := NewEndpoint("local", raw)
		if err == nil || strings.Contains(err.Error(), marker) {
			t.Errorf("%q: err=%v", raw, err)
		}
	}
	for _, name := range []string{"", "a=b", "http://x/" + marker, "-a", strings.Repeat("a", 65)} {
		if _, err := NewEndpoint(name, "http://127.0.0.1"); err == nil || strings.Contains(err.Error(), marker) {
			t.Errorf("name %q: err=%v", name, err)
		}
	}
}

func TestCallFormatsWithoutItsInput(t *testing.T) {
	e, err := NewEndpoint("cloud", "https://example.test")
	if err != nil {
		t.Fatal(err)
	}
	call := Call{Endpoint: e, Input: agent.AgentExecutionInput{Task: "task-marker", Workspace: "/workspace-marker"}}
	for _, value := range []any{call, &call, []Call{call}, struct{ Call Call }{call}} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%d"} {
			if text := fmt.Sprintf(verb, value); strings.Contains(text, "marker") {
				t.Errorf("%s of %T shows the input: %s", verb, value, text)
			}
		}
	}
}

// roadmap: F1.6b-AC7
func TestFormattingShowsNeitherURLNorKey(t *testing.T) {
	const marker = "s3cr3tmarker"
	e, err := NewEndpoint("cloud", "https://"+marker+".example.test/"+marker)
	if err != nil {
		t.Fatal(err)
	}
	call := Call{Endpoint: e, Key: secrets.NewValue(marker)}
	hidden := struct {
		endpoint Endpoint
		call     Call
	}{e, call}
	for _, value := range []any{e, &e, call, &call, hidden, &hidden, []Endpoint{e}} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q"} {
			if text := fmt.Sprintf(verb, value); strings.Contains(text, marker) {
				t.Errorf("%s of %T shows the marker: %s", verb, value, text)
			}
		}
	}
	encoded, err := json.Marshal(e)
	if err != nil || string(encoded) != `"cloud"` {
		t.Fatalf("json=%s err=%v", encoded, err)
	}
	if encoded, err = json.Marshal(call); strings.Contains(string(encoded), marker) || strings.Contains(fmt.Sprint(err), marker) {
		t.Fatalf("json=%s err=%v", encoded, err)
	}
}
