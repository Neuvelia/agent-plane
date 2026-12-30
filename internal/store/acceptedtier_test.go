package store

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// tierLog builds the events of one run in sequence order.
type tierLog struct{ events []events.Event }

func newTierLog() *tierLog {
	return &tierLog{events: []events.Event{started(runA, reopenAt)}}
}

func (l *tierLog) add(node string, nodeRun events.NodeRunID, attempt events.AttemptID, typ events.Type, p events.Payload) *tierLog {
	e := ev(runA, uint64(len(l.events)+1), typ, p, reopenAt)
	e.NodeID, e.NodeRunID, e.AttemptID = node, nodeRun, attempt
	l.events = append(l.events, e)
	return l
}

// attempt adds one attempt of node run node+"-1"; tier 0 is a loop without tiers.
func (l *tierLog) attempt(node string, number, tier int, outcome string) *tierLog {
	return l.attemptOf(node, events.NodeRunID(node+"-1"), number, tier, outcome)
}

func (l *tierLog) attemptOf(node string, nodeRun events.NodeRunID, number, tier int, outcome string) *tierLog {
	start := events.AttemptStartedPayload{Number: number, MaxAttempts: 4, Tier: tier}
	if tier > 0 {
		start.Adapter = "codex"
	}
	id := events.AttemptID(string(nodeRun) + "-a" + string(rune('0'+number)))
	l.add(node, nodeRun, id, events.AttemptStarted, start)
	return l.add(node, nodeRun, id, events.AttemptFinished, events.AttemptFinishedPayload{Outcome: outcome, CheckID: "c"})
}

func (l *tierLog) end(node, status string) *tierLog {
	return l.endOf(node, events.NodeRunID(node+"-1"), status)
}

func (l *tierLog) endOf(node string, nodeRun events.NodeRunID, status string) *tierLog {
	return l.add(node, nodeRun, "", events.NodeFinished, events.NodeFinishedPayload{Status: status})
}

func (l *tierLog) finish() []events.Event {
	return append(l.events, finished(runA, uint64(len(l.events)+1), "succeeded", reopenAt))
}

func TestAcceptedTierIsDerivedFromTheLog(t *testing.T) {
	escalated := func() *tierLog {
		return newTierLog().attempt("work", 1, 1, "rejected").attempt("work", 2, 1, "rejected").attempt("work", 3, 2, "accepted")
	}
	cases := map[string]struct {
		log  *tierLog
		want map[string]int
	}{
		"first tier":           {newTierLog().attempt("work", 1, 1, "accepted").end("work", "succeeded"), map[string]int{"work": 1}},
		"after escalation":     {escalated().end("work", "succeeded"), map[string]int{"work": 2}},
		"each node on its own": {newTierLog().attempt("a", 1, 1, "accepted").attempt("b", 1, 1, "rejected").attempt("b", 2, 2, "accepted").end("a", "succeeded").end("b", "succeeded"), map[string]int{"a": 1, "b": 2}},
		"loop without tiers":   {newTierLog().attempt("work", 1, 0, "accepted").end("work", "succeeded"), nil},
		"node without a loop":  {newTierLog().end("work", "succeeded"), nil},
		"needs intervention":   {newTierLog().attempt("work", 1, 1, "rejected").attempt("work", 2, 2, "needs_intervention").end("work", "failed"), nil},
		"cancelled attempt":    {newTierLog().attempt("work", 1, 1, "cancelled").end("work", "cancelled"), nil},
		"green, node failed":   {escalated().end("work", "failed"), nil},
		"green, node not ended": {
			escalated(), nil,
		},
		"accepted outcome of another attempt": {
			newTierLog().
				add("work", "work-1", "a1", events.AttemptStarted, events.AttemptStartedPayload{Number: 1, MaxAttempts: 4, Tier: 1, Adapter: "codex"}).
				add("work", "work-1", "a2", events.AttemptFinished, events.AttemptFinishedPayload{Outcome: "accepted", CheckID: "c"}).
				end("work", "succeeded"),
			nil,
		},
		"succeeded, attempt not accepted": {newTierLog().attempt("work", 1, 1, "execution_error").end("work", "succeeded"), nil},
		"a later attempt replaces an accepted one": {
			newTierLog().attempt("work", 1, 1, "accepted").attempt("work", 2, 2, "execution_error").end("work", "succeeded"), nil,
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := Store{Dir: t.TempDir()}
			write(t, s, runA, c.log.finish()...)
			rec, err := s.Read(runA)
			if err != nil || !reflect.DeepEqual(rec.Summary.AcceptedTiers, c.want) {
				t.Fatalf("log: %v %v, want %v", err, rec.Summary.AcceptedTiers, c.want)
			}
			if live := readSnapshot(t, s, runA); !reflect.DeepEqual(live.AcceptedTiers, c.want) {
				t.Fatalf("live snapshot %v, want %v", live.AcceptedTiers, c.want)
			}
			data, err := os.ReadFile(snapshotPath(s, runA))
			if err != nil || strings.Contains(string(data), "accepted_tiers") != (c.want != nil) {
				t.Fatalf("snapshot text: %v %s", err, data)
			}
		})
	}
}

// A resume keeps a succeeded node and runs a cut-off one again under a new node
// run (F3.3). Only the attempt of the node run that succeeded counts, also when
// the earlier one had a green attempt.
func TestReopenedWriterContinuesTheAcceptedTiers(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	l := newTierLog().attempt("a", 1, 1, "rejected").attempt("a", 2, 2, "accepted").end("a", "succeeded").
		attempt("b", 1, 1, "rejected").attempt("b", 2, 2, "accepted")
	write(t, s, runA, l.events...)
	w := proceed(t, s)
	before := len(l.events)
	l.add("", "", "", events.RunResumed, resumed(runA, 0).Payload).
		attemptOf("b", "b-2", 1, 1, "accepted").endOf("b", "b-2", "succeeded")
	appendAll(t, w, l.finish()[before:]...)
	want := map[string]int{"a": 2, "b": 1}
	if got := readSnapshot(t, s, runA).AcceptedTiers; !reflect.DeepEqual(got, want) {
		t.Fatalf("live snapshot %v, want %v", got, want)
	}
	if rec, err := s.Read(runA); err != nil || !reflect.DeepEqual(rec.Summary.AcceptedTiers, want) {
		t.Fatalf("log: %v %v", err, rec.Summary.AcceptedTiers)
	}
}

func TestRebuiltSnapshotHoldsTheSameAcceptedTiers(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	write(t, s, runA, newTierLog().attempt("work", 1, 1, "rejected").attempt("work", 2, 2, "accepted").end("work", "succeeded").finish()...)
	live := readSnapshot(t, s, runA)
	if err := os.Remove(snapshotPath(s, runA)); err != nil {
		t.Fatal(err)
	}
	rebuilt, err := s.List()
	if err != nil || len(rebuilt) != 1 {
		t.Fatalf("%v %+v", err, rebuilt)
	}
	if got := readSnapshot(t, s, runA); !reflect.DeepEqual(got, live) {
		t.Fatalf("rebuilt %+v, live %+v", got, live)
	}
	parsed := parseCounter(&s)
	trusted, err := s.List()
	if err != nil || len(*parsed) != 0 || !reflect.DeepEqual(trusted[0].AcceptedTiers, map[string]int{"work": 2}) {
		t.Fatalf("%v parsed %v: %+v", err, *parsed, trusted)
	}
	// The whole summary, reduction state included: none of it outlives the run.
	if rec, err := s.Read(runA); err != nil || !reflect.DeepEqual(rec.Summary, trusted[0]) {
		t.Fatalf("%v log %+v, snapshot %+v", err, rec.Summary, trusted[0])
	}
}

// A snapshot of an older build has no accepted_tiers. It is read as it is: no
// tier is made up.
func TestSnapshotWithoutAcceptedTiersGainsNone(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	write(t, s, runA, newTierLog().attempt("work", 1, 1, "accepted").end("work", "succeeded").finish()...)
	rewriteSnapshot(t, s, runA, func(r *snapshotRecord) { r.AcceptedTiers = nil })
	list, err := s.List()
	if err != nil || len(list) != 1 || list[0].AcceptedTiers != nil {
		t.Fatalf("%v %+v", err, list)
	}
}

func TestInspectKeepsNoTierFacts(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	l := newTierLog().attempt("a", 1, 1, "accepted").end("a", "succeeded").attempt("b", 1, 1, "accepted")
	write(t, s, runA, l.events...)
	scan, err := s.scanPlain(context.Background(), runA)
	if err != nil {
		t.Fatalf("%v %+v", err, scan.summary)
	}
	if scan.summary.LastSequence != uint64(len(l.events)) || scan.summary.AcceptedTiers != nil || scan.summary.tierAttempts != nil {
		t.Fatalf("Inspect kept tier facts: %+v", scan.summary)
	}
}

// A reader accepts no snapshot over maxSnapshotBytes, so none is written: a
// listing would otherwise write and sync it every time.
func TestOversizedSnapshotIsNotWritten(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	node := strings.Repeat("n", maxSnapshotBytes)
	write(t, s, runA, newTierLog().attempt(node, 1, 1, "accepted").end(node, "succeeded").finish()...)
	parsed := parseCounter(&s)
	for range 2 {
		list, err := s.List()
		if err != nil || len(list) != 1 || list[0].AcceptedTiers[node] != 1 {
			t.Fatalf("%v, %d runs", err, len(list))
		}
		if _, err := os.Stat(snapshotPath(s, runA)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("an oversized snapshot was written: %v", err)
		}
	}
	if len(*parsed) != 2 {
		t.Fatalf("parsed %v", *parsed)
	}
}
