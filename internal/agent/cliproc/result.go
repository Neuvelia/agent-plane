package cliproc

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/agent"
)

// ResultContract validates the `{summary, artifacts}` result object every CLI
// adapter accepts: exactly `summary` (nonempty string) and `artifacts` (array
// of objects with a nonempty `ref` and an optional string `name`). Usage and
// raw metadata stay absent. Where the object comes from (a `structured_output`
// field or the final assistant message) stays with the adapter, which also
// names the result in the two envelope messages.
type ResultContract struct {
	// MaxBytes bounds the raw object and each artifact record.
	MaxBytes int
	// Missing is the message for an empty, oversized or ambiguous object.
	Missing string
	// Fields is the message for an object without exactly the two fields.
	Fields string
	// Fail builds the adapter's typed error; only the "result" code is used.
	Fail Fail
}

// Parse validates raw against the contract and returns the output.
func (c ResultContract) Parse(raw json.RawMessage) (agent.AgentExecutionOutput, error) {
	var out agent.AgentExecutionOutput
	fields, err := c.strictObject(raw, c.Missing)
	if err != nil {
		return out, err
	}
	if !onlyKeys(fields, "summary", "artifacts") || fields["summary"] == nil || fields["artifacts"] == nil {
		return out, c.Fail("result", c.Fields, nil)
	}
	summary, err := parseString(fields["summary"])
	if err != nil || strings.TrimSpace(summary) == "" {
		return out, c.Fail("result", "final summary must be a nonempty string", nil)
	}
	artifacts, err := c.parseArtifacts(fields["artifacts"])
	if err != nil {
		return out, err
	}
	return agent.AgentExecutionOutput{Summary: summary, Artifacts: artifacts}, nil
}

// strictObject decodes one bounded, unambiguous JSON object (no duplicate keys,
// valid UTF-8, not null). A failure carries message as a result error.
func (c ResultContract) strictObject(raw json.RawMessage, message string) (map[string]json.RawMessage, error) {
	if len(raw) == 0 || len(raw) > c.MaxBytes || UniqueJSON(raw) != nil {
		return nil, c.Fail("result", message, nil)
	}
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil || object == nil {
		return nil, c.Fail("result", message, nil)
	}
	return object, nil
}

func (c ResultContract) parseArtifacts(raw json.RawMessage) ([]agent.ArtifactReference, error) {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || items == nil {
		return nil, c.Fail("result", "final artifacts must be an array", nil)
	}
	artifacts := make([]agent.ArtifactReference, 0, len(items))
	for _, item := range items {
		artifact, err := c.parseArtifact(item)
		if err != nil {
			return nil, err
		}
		artifacts = append(artifacts, artifact)
	}
	return artifacts, nil
}

func (c ResultContract) parseArtifact(raw json.RawMessage) (agent.ArtifactReference, error) {
	const shape = "artifact requires ref and optional name"
	record, err := c.strictObject(raw, shape)
	if err != nil {
		return agent.ArtifactReference{}, err
	}
	if !onlyKeys(record, "ref", "name") || record["ref"] == nil {
		return agent.ArtifactReference{}, c.Fail("result", shape, nil)
	}
	ref, err := parseString(record["ref"])
	if err != nil || strings.TrimSpace(ref) == "" {
		return agent.ArtifactReference{}, c.Fail("result", "artifact reference must be nonempty", nil)
	}
	name := ""
	if rawName, ok := record["name"]; ok {
		if name, err = parseString(rawName); err != nil {
			return agent.ArtifactReference{}, c.Fail("result", "artifact name must be a string", nil)
		}
	}
	return agent.ArtifactReference{Ref: ref, Name: name}, nil
}

// onlyKeys reports whether every key of object is one of allowed.
func onlyKeys(object map[string]json.RawMessage, allowed ...string) bool {
	for key := range object {
		if !slices.Contains(allowed, key) {
			return false
		}
	}
	return true
}

// parseString accepts only a JSON string; null and other types are rejected.
func parseString(raw json.RawMessage) (string, error) {
	var text string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &text) != nil {
		return "", errors.New("expected string")
	}
	return text, nil
}
