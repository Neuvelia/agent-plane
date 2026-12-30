package graph

import (
	"fmt"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// BaselineRequireRed is the only value of loop.baseline.require: the check must
// fail on the untouched input before a correction loop can prove anything
// (ADR-0067).
const BaselineRequireRed = "red"

// baselineCandidateCode reports a Gate that cannot run before attempt 1.
const baselineCandidateCode = "E_BASELINE_NEEDS_CANDIDATE"

// LoopBaseline asks for one run of the loop's Gate before attempt 1 (F1.4c).
type LoopBaseline struct {
	Require string
	// GoldenPatch names a unified diff file that must turn a red check green in
	// a temporary worktree before attempt 1; empty asks for no proof.
	GoldenPatch string
}

// GoldenPatch returns the patch file of the loop's golden proof, or "" when the
// loop, which may be nil, asks for none.
func (l *LoopDefinition) GoldenPatch() string {
	if l == nil || l.Baseline == nil {
		return ""
	}
	return l.Baseline.GoldenPatch
}

// CheckConfinementRequired reports that the loop, which may be nil, asks for
// its test_command Gate to be confined (F3.9f, ADR-0068).
func (l *LoopDefinition) CheckConfinementRequired() bool {
	return l != nil && l.Gate.Config["kind"] == gateKindTestCommand && l.Gate.Config[GateConfinementKey] == ConfinementRequired
}

// The key of a test_command Gate that asks for confinement, and its values. An
// absent key means ConfinementNone.
const (
	GateConfinementKey  = "confinement"
	ConfinementNone     = "none"
	ConfinementRequired = "required"
)

// BaselineBindings returns the loop bindings a baseline can resolve: the
// producer's own inputs. No candidate exists before attempt 1.
func (l *LoopDefinition) BaselineBindings() []LoopBinding {
	var bindings []LoopBinding
	for _, b := range l.Bindings {
		if strings.HasPrefix(b.From, "node.inputs.") {
			bindings = append(bindings, b)
		}
	}
	return bindings
}

func (v *definitionValidator) validateLoopBaseline(id string, loop *LoopDefinition) {
	if loop.Baseline == nil {
		return
	}
	location := func(suffix string) DiagnosticLocation {
		return DiagnosticLocation{NodeID: id, Path: mapPath("nodes", id) + ".loop." + suffix}
	}
	if loop.Baseline.Require != BaselineRequireRed {
		v.error("E_LOOP_INVALID", "loop baseline requires the value red", location("baseline.require"), "set require: red, the only supported value")
	}
	if patch := loop.Baseline.GoldenPatch; patch != "" && !validCleanAbsolutePath(patch) {
		v.error("E_LOOP_INVALID", "golden_patch must be a canonical absolute path", location("baseline.golden_patch"), "name the unified diff file by its absolute path, without . or .. segments, doubled or trailing separators")
	}
	if loop.Gate.Config["kind"] != gateKindTestCommand {
		v.error("E_LOOP_INVALID", "loop baseline requires a test_command Gate", location("baseline"), "remove baseline or use a test_command Gate")
		return
	}
	v.validateBaselineInputs(loop, location)
}

// validateBaselineInputs refuses a required Gate input that only a candidate
// output feeds. An input without any binding is reported by validateLoops.
func (v *definitionValidator) validateBaselineInputs(loop *LoopDefinition, location func(string) DiagnosticLocation) {
	for _, b := range loop.Bindings {
		name, isInput := strings.CutPrefix(b.To, "gate.inputs.")
		if !isInput || !validIdentifier(name) || !strings.HasPrefix(b.From, "candidate.outputs.") || !loop.Gate.Inputs[name].Required {
			continue
		}
		v.error(baselineCandidateCode, fmt.Sprintf("required Gate input %q is bound to a candidate output, which does not exist before attempt 1", ShownName(name)),
			location(mapPath("gate.inputs", name)), "bind the required input from node.inputs.PORT and keep the candidate on an input without required")
	}
}

// validCleanAbsolutePath accepts a cleaned "/x/y" or "X:\x\y" (either
// separator), whatever system validates the graph. It refuses UNC, stream and
// control character forms.
func validCleanAbsolutePath(name string) bool {
	if !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
		return false
	}
	if rest, ok := strings.CutPrefix(name, "/"); ok {
		return rest != "" && path.Clean(name) == name
	}
	rest, ok := cutDrivePrefix(name)
	return ok && !strings.Contains(rest, ":") && cleanSegments(rest)
}

// cleanSegments reports whether every segment of a relative path, separated by
// either separator, names an entry.
func cleanSegments(rest string) bool {
	for _, segment := range strings.Split(strings.ReplaceAll(rest, `\`, "/"), "/") {
		if segment == "" || segment == "." || segment == ".." {
			return false
		}
	}
	return true
}
