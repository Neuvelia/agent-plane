package yamlgraph

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"

	"go.yaml.in/yaml/v3"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

var (
	// ErrMissingSchemaVersion identifies a graph document without the required
	// schema_version field.
	ErrMissingSchemaVersion = errors.New("graph definition is missing required schema_version")

	// ErrUnsupportedSchemaVersion identifies a graph document using a schema
	// version this package cannot decode.
	ErrUnsupportedSchemaVersion = errors.New("unsupported graph schema_version")

	// ErrInvalidSchemaVersion identifies a schema_version value that is not a
	// YAML integer.
	ErrInvalidSchemaVersion = errors.New("graph schema_version must be an integer")

	// ErrMultipleDocuments identifies input containing more than one YAML
	// document. One graph definition must be exactly one YAML document.
	ErrMultipleDocuments = errors.New("graph definition must contain exactly one YAML document")
)

// UnsupportedSchemaVersionError reports the exact unsupported version.
type UnsupportedSchemaVersionError struct {
	Version graph.SchemaVersion
}

func (e *UnsupportedSchemaVersionError) Error() string {
	return fmt.Sprintf("unsupported graph schema_version %d (supported: %d, %d)", e.Version, graph.SchemaVersionV0, graph.SchemaVersionV1)
}

func (*UnsupportedSchemaVersionError) Unwrap() error {
	return ErrUnsupportedSchemaVersion
}

// parserLine is the line number at the start of a message of the YAML parser.
var parserLine = regexp.MustCompile(`^(?:yaml: )?line (\d+):`)

// ErrorLines are the lines the YAML parser names in an error of Parse, for a
// caller that must not show the message. Only the start of each parser message
// is read, never what it quotes from the file.
func ErrorLines(err error) []string {
	var messages []string
	var types *yaml.TypeError
	if errors.As(err, &types) {
		messages = types.Errors
	} else {
		for errors.Unwrap(err) != nil {
			err = errors.Unwrap(err)
		}
		messages = []string{err.Error()}
	}
	var lines []string
	for _, message := range messages {
		if match := parserLine.FindStringSubmatch(message); match != nil {
			lines = append(lines, match[1])
		}
	}
	return lines
}

// Parse decodes one YAML graph definition. It performs structural decoding
// only; graph semantics are validated by later features.
func Parse(data []byte) (*graph.Definition, error) {
	if err := checkBounds(data); err != nil {
		return nil, err
	}
	if err := checkSchemaVersion(data); err != nil {
		return nil, err
	}
	if err := checkTimeouts(data); err != nil {
		return nil, err
	}
	var dto definitionDTO
	if err := decodeOneDocument(data, &dto, true); err != nil {
		return nil, fmt.Errorf("parse graph definition: %w", explainDecodeError(data, err))
	}
	definition := dto.toDomain()
	if err := checkPresence(data, definition); err != nil {
		return nil, err
	}
	return definition, nil
}

// envelopeDTO is the part of a document read before its version is known.
type envelopeDTO struct {
	SchemaVersion yaml.Node `yaml:"schema_version"`
}

// checkSchemaVersion reads only the schema_version field so that an unsupported
// document is rejected before its other fields are decoded strictly.
func checkSchemaVersion(data []byte) error {
	var envelope envelopeDTO
	if err := decodeOneDocument(data, &envelope, false); err != nil {
		return fmt.Errorf("parse graph definition: %w", explainDecodeError(data, err))
	}
	version := &envelope.SchemaVersion
	if version.Kind == 0 {
		return fmt.Errorf("parse graph definition: %w", ErrMissingSchemaVersion)
	}
	if version.Kind != yaml.ScalarNode || version.ShortTag() != "!!int" {
		return fmt.Errorf("parse graph definition: %w", ErrInvalidSchemaVersion)
	}
	var schemaVersion graph.SchemaVersion
	if err := version.Decode(&schemaVersion); err != nil {
		return fmt.Errorf("parse graph definition: %w: %w", ErrInvalidSchemaVersion, explainDecodeError(data, err))
	}
	if !supportedSchemaVersion(schemaVersion) {
		return &UnsupportedSchemaVersionError{Version: schemaVersion}
	}
	return nil
}

// checkPresence inspects the YAML tree for facts the typed decode erases: YAML
// null otherwise turns optional values into their zero value.
func checkPresence(data []byte, definition *graph.Definition) error {
	var document yaml.Node
	if err := yaml.Unmarshal(data, &document); err != nil {
		return err
	}
	if len(document.Content) == 0 {
		return nil
	}
	root := document.Content[0]
	if err := checkUnits(field(root, "units")); err != nil {
		return err
	}
	nodes := field(root, "nodes")
	if nodes == nil || nodes.Kind != yaml.MappingNode {
		return nil
	}
	for _, id := range sortedNodeIDs(definition.Nodes) {
		if err := checkLoop(field(field(nodes, id), "loop")); err != nil {
			return err
		}
	}
	return nil
}

func checkUnits(units *yaml.Node) error {
	if units == nil {
		return nil
	}
	if units.Kind != yaml.SequenceNode || len(units.Content) == 0 {
		return errors.New("parse graph definition: units must be a nonempty list of loop Agent or loop Shell node IDs")
	}
	for _, unit := range units.Content {
		unit = resolveAlias(unit)
		if unit.Kind != yaml.ScalarNode || unit.ShortTag() != "!!str" {
			return errors.New("parse graph definition: unit IDs must be strings")
		}
	}
	return nil
}

func checkLoop(loop *yaml.Node) error {
	if loop == nil {
		return nil
	}
	if loop.ShortTag() == "!!null" {
		return errors.New("parse graph definition: loop may not be null")
	}
	if err := checkTiers(field(loop, "tiers")); err != nil {
		return err
	}
	if err := checkBaseline(field(loop, "baseline")); err != nil {
		return err
	}
	budget := field(loop, "max_attempts")
	if budget == nil {
		return nil
	}
	var attempts int
	if budget.Kind != yaml.ScalarNode || budget.ShortTag() != "!!int" || budget.Decode(&attempts) != nil || attempts < 1 || attempts > 10 {
		return errors.New("parse graph definition: max_attempts must be an integer from 1 to 10")
	}
	return nil
}

// checkTiers rejects the spellings the typed decode would turn into a value: a
// null list (the same as none) and a null, quoted or fractional attempts.
func checkTiers(tiers *yaml.Node) error {
	if tiers == nil {
		return nil
	}
	if tiers.Kind != yaml.SequenceNode || len(tiers.Content) == 0 {
		return errors.New("parse graph definition: loop tiers must be a nonempty list of {adapter, attempts}")
	}
	for i, tier := range tiers.Content {
		attempts := field(tier, "attempts")
		if attempts == nil || attempts.Kind != yaml.ScalarNode || attempts.ShortTag() != "!!int" {
			return fmt.Errorf("parse graph definition: loop tiers[%d].attempts must be an integer from 1 to 10", i)
		}
	}
	return nil
}

// checkBaseline rejects the spellings the typed decode would turn into an
// absent value: a null block would run no baseline, and a null or empty
// golden_patch would be dropped without a word (F1.4c).
func checkBaseline(baseline *yaml.Node) error {
	if baseline == nil {
		return nil
	}
	if baseline.Kind != yaml.MappingNode {
		return errors.New("parse graph definition: loop baseline must be a mapping with require: red")
	}
	patch := field(baseline, "golden_patch")
	if patch != nil && (patch.Kind != yaml.ScalarNode || patch.ShortTag() != "!!str" || patch.Value == "") {
		return errors.New("parse graph definition: loop baseline golden_patch must be a nonempty string")
	}
	return nil
}

func resolveAlias(n *yaml.Node) *yaml.Node {
	for n != nil && n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	return n
}

// field returns the value under key in a mapping, following aliases and YAML
// merge keys, or nil when the key is absent.
func field(n *yaml.Node, key string) *yaml.Node {
	n = resolveAlias(n)
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return resolveAlias(n.Content[i+1])
		}
	}
	return fieldFromMerges(n, key)
}

func fieldFromMerges(n *yaml.Node, key string) *yaml.Node {
	for i := 0; i < len(n.Content); i += 2 {
		if n.Content[i].Value != "<<" {
			continue
		}
		merged := resolveAlias(n.Content[i+1])
		if merged.Kind != yaml.SequenceNode {
			if found := field(merged, key); found != nil {
				return found
			}
			continue
		}
		for _, entry := range merged.Content {
			if found := field(entry, key); found != nil {
				return found
			}
		}
	}
	return nil
}

// Marshal encodes a supported graph definition as YAML. It does not validate
// graph semantics.
func Marshal(definition *graph.Definition) ([]byte, error) {
	if definition == nil {
		return nil, errors.New("marshal graph definition: definition is nil")
	}
	if !supportedSchemaVersion(definition.SchemaVersion) {
		return nil, &UnsupportedSchemaVersionError{Version: definition.SchemaVersion}
	}

	data, err := yaml.Marshal(definitionToDTO(definition))
	if err != nil {
		return nil, fmt.Errorf("marshal graph definition: %w", err)
	}
	return data, nil
}

// supportedSchemaVersion accepts v0 and v1. v1 differs only by the optional
// select on bindings (ADR-0040); the validator rejects a select in a v0 graph.
func supportedSchemaVersion(version graph.SchemaVersion) bool {
	return version == graph.SchemaVersionV0 || version == graph.SchemaVersionV1
}

func decodeOneDocument(data []byte, target any, knownFields bool) error {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(knownFields)
	if err := decoder.Decode(target); err != nil {
		return err
	}

	var extra yaml.Node // a node does not expand aliases
	err := decoder.Decode(&extra)
	if err == nil {
		return ErrMultipleDocuments
	}
	if !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func sortedNodeIDs(nodes map[string]graph.NodeDefinition) []string {
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// SemanticVersion is graph.SemanticVersion over the canonical YAML encoding.
func SemanticVersion(definition *graph.Definition) (string, error) {
	return graph.SemanticVersion(definition, Marshal)
}

// EncodeNode renders one node definition as a YAML node with the schema-v0
// field names, for tools that edit a document tree in place.
func EncodeNode(node graph.NodeDefinition) (*yaml.Node, error) {
	var out yaml.Node
	if err := out.Encode(nodeToDTO(node)); err != nil {
		return nil, fmt.Errorf("encode graph node: %w", err)
	}
	return &out, nil
}
