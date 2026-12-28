package agentctl

import (
	"cmp"
	"slices"
	"strings"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// Translation is one decision the importer took: what the source says and what
// the graph says instead.
type Translation struct {
	Location string `json:"location"`
	Source   string `json:"source"`
	Target   string `json:"target"`
}

// Warning does not block an import. Code is set for graph validator warnings.
// Expected marks one that the mapping itself causes (ADR-0069, decision 3).
type Warning struct {
	Code     string `json:"code,omitempty"`
	Location string `json:"location,omitempty"`
	Message  string `json:"message"`
	Expected bool   `json:"expected,omitempty"`
}

// IsOrderingInput reports whether an edge ends at the input that only orders
// two nodes. No script reads it, so the validator warns that it is unused.
func IsOrderingInput(edge graph.EdgeDefinition) bool {
	return strings.Contains(string(edge.To), ".inputs."+orderingPrefix)
}

// Unsupported is a construct the importer refuses, with the feature that would
// enable it, when there is one.
type Unsupported struct {
	Location string `json:"location"`
	Reason   string `json:"reason"`
	Feature  string `json:"feature,omitempty"`
}

// Weakened is a source restriction the graph does not enforce.
type Weakened struct {
	Location string `json:"location"`
	Dropped  string `json:"dropped"`
}

// Report lists every finding of one import.
type Report struct {
	Translations []Translation
	Warnings     []Warning
	Unsupported  []Unsupported
	Weakened     []Weakened
}

func (r *Report) translate(location, source, target string) {
	r.Translations = append(r.Translations, Translation{Location: location, Source: source, Target: target})
}

func (r *Report) warn(location, message string) {
	r.Warnings = append(r.Warnings, Warning{Location: location, Message: message})
}

func (r *Report) refuse(location, reason, feature string) {
	r.Unsupported = append(r.Unsupported, Unsupported{Location: location, Reason: reason, Feature: feature})
}

func (r *Report) weaken(location, dropped string) {
	r.Weakened = append(r.Weakened, Weakened{Location: location, Dropped: dropped})
}

// Sort orders every list and removes identical entries, so the report does not
// depend on the order in which the importer met the findings.
func (r *Report) Sort() {
	r.Translations = sortedUnique(r.Translations, func(a, b Translation) int {
		return cmp.Or(strings.Compare(a.Location, b.Location), strings.Compare(a.Source, b.Source), strings.Compare(a.Target, b.Target))
	})
	r.Warnings = sortedUnique(r.Warnings, func(a, b Warning) int {
		return cmp.Or(strings.Compare(a.Location, b.Location), strings.Compare(a.Code, b.Code), strings.Compare(a.Message, b.Message))
	})
	r.Unsupported = sortedUnique(r.Unsupported, func(a, b Unsupported) int {
		return cmp.Or(strings.Compare(a.Location, b.Location), strings.Compare(a.Reason, b.Reason), strings.Compare(a.Feature, b.Feature))
	})
	r.Weakened = sortedUnique(r.Weakened, func(a, b Weakened) int {
		return cmp.Or(strings.Compare(a.Location, b.Location), strings.Compare(a.Dropped, b.Dropped))
	})
}

func sortedUnique[T comparable](values []T, compare func(a, b T) int) []T {
	slices.SortFunc(values, compare)
	return slices.Compact(values)
}
