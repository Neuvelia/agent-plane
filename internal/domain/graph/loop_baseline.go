package graph

import (
	"fmt"
	"strings"
)

// BaselineRequireRed is the only value of loop.baseline.require: the check must
// fail on the untouched input before a correction loop can prove anything
// (ADR-0067).
const BaselineRequireRed = "red"

const (
	// baselineCandidateCode reports a Gate that cannot run before attempt 1.
	baselineCandidateCode = "E_BASELINE_NEEDS_CANDIDATE"
	// baselineGoldenCode reports golden_patch, which no build executes yet.
	baselineGoldenCode = "E_BASELINE_GOLDEN_UNSUPPORTED"
)

// LoopBaseline asks for one run of the loop's Gate before attempt 1 (F1.4c).
type LoopBaseline struct {
	Require string
	// GoldenPatch is refused by validation until the golden proof exists, so a
	// graph never looks proven when it is not.
	GoldenPatch string
}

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
	if loop.Baseline.GoldenPatch != "" {
		v.error(baselineGoldenCode, "golden_patch is not supported yet (F1.4c)", location("baseline.golden_patch"), "remove golden_patch; the baseline itself runs without it")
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
		v.error(baselineCandidateCode, fmt.Sprintf("required Gate input %q is bound to a candidate output, which does not exist before attempt 1", name),
			location("gate.inputs."+name), "bind the required input from node.inputs.PORT and keep the candidate on an input without required")
	}
}
