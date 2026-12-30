package runexport_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/Neuvelia/tarmind/internal/adapter/runexport"
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// roadmap: F3.7-AC2
func TestExportDistinguishesUnknownAttemptTimeFromZero(t *testing.T) {
	for _, test := range []struct {
		name     string
		elapsed  time.Duration
		recorded *int64
		resume   bool
		want     string
	}{
		{"clock moved back", -time.Nanosecond, nil, false, ""},
		{"less than a millisecond", time.Nanosecond, nil, false, "0"},
		{"measured zero", time.Second, i64(0), false, "0"},
		{"another process closed the attempt", time.Second, i64(13), true, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			sequence := &seq{}
			sequence.add(events.Event{Type: events.RunStarted, Payload: events.RunStartedPayload{NodeCount: 1}})
			start := attempt("n", events.AttemptStarted, "a", started(1))
			start.Timestamp = t0.Add(2 * time.Second)
			sequence.add(start)
			if test.resume {
				sequence.add(resumed())
			}
			end := attempt("n", events.AttemptFinished, "a", events.AttemptFinishedPayload{Outcome: "cancelled", DurationMS: test.recorded})
			end.Timestamp = start.Timestamp.Add(test.elapsed)
			sequence.add(end)
			checkAttemptTime(t, mustBuild(t, runexport.Input{Events: sequence.list}), test.want)
		})
	}
}

func checkAttemptTime(t *testing.T, run runexport.Run, want string) {
	t.Helper()
	if got := readCSV(t, render(t, csvWriter, run))[1][7]; got != want {
		t.Errorf("CSV duration = %q, want %q", got, want)
	}
	var document struct {
		Nodes []struct {
			Attempts []map[string]json.RawMessage
		}
	}
	if err := json.Unmarshal(render(t, jsonWriter, run), &document); err != nil {
		t.Fatal(err)
	}
	if got := string(document.Nodes[0].Attempts[0]["duration_ms"]); got != want {
		t.Errorf("JSON duration = %q, want %q", got, want)
	}
}
