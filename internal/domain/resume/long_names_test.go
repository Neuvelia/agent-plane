package resume

import (
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// A refusal about values says a long port name shortened and keeps the value
// itself whole.
//
// roadmap: F0.2-AC6
func TestValueRefusalShortensALongPortName(t *testing.T) {
	long := strings.Repeat("n", 5*graph.MaxNodeIDLength)
	refusal := refuseValues(CodeValuesMissing, "missing", []AffectedValue{{NodeID: "a", Port: long}, {Port: long}})
	if strings.Contains(refusal.Detail, strings.Repeat("n", graph.MaxNodeIDLength+1)) {
		t.Errorf("detail = %.600s", refusal.Detail)
	}
	if refusal.Values[0].Port != long {
		t.Error("the value lost its port name")
	}
}
