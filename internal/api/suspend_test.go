package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
)

// droppedValues accepts every value and keeps none.
type droppedValues struct{}

func (droppedValues) KeepValue(graph.Value) (string, error) { return strings.Repeat("0", 64), nil }

// A hangup suspends a resumable run (ADR-0091): it has no run_finished, yet its
// streams end, it reads as interrupted and a cancel finds it no longer active.
//
// roadmap: F3.4-AC2
func TestSuspendedRunEndsItsStreamAndReadsAsInterrupted(t *testing.T) {
	f := newCancelFixture(t, true)
	f.values = droppedValues{}
	id, _ := f.startRun(t)
	f.interrupt(run.CancelCause{Reason: run.CancelInterrupt, Hangup: true})
	close(f.node.release)
	f.awaitEnd(t, id)

	resp, stream := do(t, f.ts, "GET", "/runs/"+id+"/events", "", true)
	if resp.StatusCode != http.StatusOK || !strings.Contains(stream, "event: end") || !strings.Contains(stream, string(events.RunInterrupted)) || strings.Contains(stream, string(events.RunFinished)) {
		t.Fatalf("%d %s", resp.StatusCode, stream)
	}
	if _, body := do(t, f.ts, "GET", "/runs", "", true); !strings.Contains(body, `"status":"interrupted"`) {
		t.Fatalf("list %s", body)
	}
	var doc struct{ Run inactiveRun }
	resp, body := do(t, f.ts, "POST", "/runs/"+id+"/cancel", "", true)
	if err := json.Unmarshal([]byte(body), &doc); err != nil || resp.StatusCode != http.StatusConflict || doc.Run != (inactiveRun{ID: id, Status: "interrupted"}) {
		t.Fatalf("cancel: %d %s %v", resp.StatusCode, body, err)
	}
}
