package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"go.yaml.in/yaml/v3"
)

// Paths of the registry files relative to the repository root (ADR-0038).
const (
	featuresPath = "docs/roadmap/features.yaml"
	phasesPath   = "docs/roadmap/phases.yaml"
	statusPath   = "docs/roadmap/STATUS.md"
)

type registry struct {
	SchemaVersion int            `yaml:"schema_version"`
	NeedsDecision []decisionItem `yaml:"needs_decision"`
	Features      []feature      `yaml:"features"`
}

type decisionItem struct {
	ID      string `yaml:"id"`
	Text    string `yaml:"text"`
	Feature string `yaml:"feature"`
}

type feature struct {
	ID           string       `yaml:"id"`
	Name         string       `yaml:"name"`
	Kind         string       `yaml:"kind"`
	Parent       string       `yaml:"parent"`
	Phase        *int         `yaml:"phase"`
	Priority     string       `yaml:"priority"`
	Status       string       `yaml:"status"`
	OwnerPackage string       `yaml:"owner_package"`
	Spec         string       `yaml:"spec"`
	DependsOn    []string     `yaml:"depends_on"`
	Acceptance   []criterion  `yaml:"acceptance"`
	Evidence     []string     `yaml:"evidence"`
	OutOfScope   []string     `yaml:"out_of_scope"`
	Decisions    []string     `yaml:"decisions"`
	Divergences  []divergence `yaml:"divergences"`
	Tasks        []int        `yaml:"tasks"`
	Note         string       `yaml:"note"`
	// line is where the entry starts in features.yaml, for messages.
	line int
}

// location names the registry file, the line and the entry.
func (f feature) location() string {
	return fmt.Sprintf("%s:%d %s", featuresPath, f.line, f.ID)
}

type criterion struct {
	ID       string   `yaml:"id"`
	Text     string   `yaml:"text"`
	Status   string   `yaml:"status"`
	Evidence []string `yaml:"evidence"`
	Issue    int      `yaml:"issue"`
	Note     string   `yaml:"note"`
}

type divergence struct {
	Text       string `yaml:"text"`
	ADR        string `yaml:"adr"`
	Issue      int    `yaml:"issue"`
	DeferredTo string `yaml:"deferred_to"`
}

type phasesFile = phaseList[phase]

type phaseList[T any] struct {
	SchemaVersion int    `yaml:"schema_version"`
	Phases        []T    `yaml:"phases"`
	Demos         []demo `yaml:"demos"`
}

// Keep the public fields as YAML nodes until their types are checked. The
// decoder otherwise treats a missing id as phase zero and coerces numbers
// and booleans to strings.
type phaseRecord struct {
	ID      yaml.Node `yaml:"id"`
	Name    yaml.Node `yaml:"name"`
	Goal    yaml.Node `yaml:"goal"`
	Release yaml.Node `yaml:"release"`
	Details phase     `yaml:",inline"`
}

type phase struct {
	ID            int      `yaml:"-" json:"id"`
	Name          string   `yaml:"-" json:"name"`
	Release       string   `yaml:"-" json:"release"`
	Goal          string   `yaml:"-" json:"goal"`
	ExitCriterion string   `yaml:"exit_criterion" json:"exit_criterion"`
	ExitStatus    string   `yaml:"exit_status" json:"exit_status"`
	ExitEvidence  []string `yaml:"exit_evidence" json:"exit_evidence"`
	Note          string   `yaml:"note" json:"note"`
}

type demo struct {
	ID       string   `yaml:"id"`
	Name     string   `yaml:"name"`
	Text     string   `yaml:"text"`
	Features []string `yaml:"features"`
	Status   string   `yaml:"status"`
	Evidence []string `yaml:"evidence"`
	Note     string   `yaml:"note"`
}

// decodeStrict rejects unknown fields so a typo in the registry is an error,
// not a silently ignored key.
func decodeStrict(root, rel string, target any) error {
	data, err := os.ReadFile(filepath.Join(root, rel))
	if err != nil {
		return fmt.Errorf("read %s: %w", rel, err)
	}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("parse %s: %w", rel, err)
	}
	var extra yaml.Node
	switch err := decoder.Decode(&extra); {
	case errors.Is(err, io.EOF):
		return nil
	case err == nil:
		return fmt.Errorf("parse %s: expected exactly one YAML document", rel)
	default:
		return fmt.Errorf("parse %s: %w", rel, err)
	}
}

func loadRegistry(root string) (registry, phasesFile, error) {
	var features registry
	if err := decodeStrict(root, featuresPath, &features); err != nil {
		return registry{}, phasesFile{}, err
	}
	if err := recordLines(root, &features); err != nil {
		return registry{}, phasesFile{}, err
	}
	// YAML drops null sequence entries for struct slices. Keep their indexes.
	var records phaseList[*phaseRecord]
	if err := decodeStrict(root, phasesPath, &records); err != nil {
		return registry{}, phasesFile{}, err
	}
	phases := phasesFile{SchemaVersion: records.SchemaVersion, Demos: records.Demos}
	for index, record := range records.Phases {
		if record == nil {
			return registry{}, phasesFile{}, fmt.Errorf("%s: phases[%d]: phase cannot be null", phasesPath, index)
		}
		item := record.Details
		if record.ID.ShortTag() != "!!int" || record.ID.Decode(&item.ID) != nil {
			return registry{}, phasesFile{}, fmt.Errorf("%s: phases[%d]: integer id is required", phasesPath, index)
		}
		item.Name = phaseText(record.Name)
		item.Goal = phaseText(record.Goal)
		item.Release = phaseText(record.Release)
		phases.Phases = append(phases.Phases, item)
	}
	return features, phases, nil
}

func phaseText(node yaml.Node) string {
	if node.Kind == yaml.AliasNode {
		node = *node.Alias
	}
	if node.Kind == yaml.ScalarNode && node.ShortTag() == "!!str" {
		return node.Value
	}
	return ""
}

// recordLines notes where each feature entry starts.
func recordLines(root string, reg *registry) error {
	data, err := os.ReadFile(filepath.Join(root, featuresPath))
	if err != nil {
		return fmt.Errorf("read %s: %w", featuresPath, err)
	}
	var nodes struct {
		Features []yaml.Node `yaml:"features"`
	}
	if err := yaml.Unmarshal(data, &nodes); err != nil {
		return fmt.Errorf("parse %s: %w", featuresPath, err)
	}
	for i := range nodes.Features {
		reg.Features[i].line = nodes.Features[i].Line
	}
	return nil
}
