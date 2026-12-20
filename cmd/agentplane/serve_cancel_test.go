//go:build unix

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"agentplane/internal/domain/events"
	"agentplane/internal/store"
	"agentplane/internal/testenv"
)

// stubbornTree is a Shell node process that ignores SIGTERM and starts a
// grandchild that ignores it too; the grandchild publishes its PID atomically.
const stubbornTree = `trap '' TERM
/bin/sh -c 'trap "" TERM; echo $$ >"$1.tmp" && /bin/mv "$1.tmp" "$1"; while :; do /bin/sleep 1; done' grandchild "$1" &
wait
`

func stubbornGraph(t *testing.T, pidFile string) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "stubborn.sh")
	if err := os.WriteFile(script, []byte(stubbornTree), 0o600); err != nil {
		t.Fatal(err)
	}
	return graphFile(t, `schema_version: 0
id: served-cancel
inputs: {}
nodes:
  work:
    type: shell
    config:
      command: /bin/sh
      args: [`+quote(script)+`, `+quote(pidFile)+`]
    outputs:
      stdout: {type: string}
edges: []
outputs: {}
`)
}

// awaitServedEnd waits until the hub holds the run's end.
func awaitServedEnd(t *testing.T, s *servedAPI, id string) {
	t.Helper()
	live, ok := s.hub.Live(id)
	if !ok {
		t.Fatalf("run %s is not live", id)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for {
		_, done, changed := live.From(0)
		if done {
			return
		}
		select {
		case <-changed:
		case <-ctx.Done():
			t.Fatal("the cancelled run did not end")
		}
	}
}

// A served run cancelled through POST /runs/{id}/cancel ends cancelled with
// reason user_cancel; its stored log holds cancel_requested{api} before
// process_terminated, the node terminal and run_finished (F3.4 D6), and the
// TERM-ignoring process tree is gone (forced after the grace).
//
// roadmap: F3.4-AC1, F3.4-AC2
func TestServedCancelRecordsUserCancelFirstAndLeavesNoProcess(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh", "/bin/sleep", "/bin/mv")
	s := startServe(t, "--cancel-grace", "300ms")
	pidFile := filepath.Join(t.TempDir(), "grandchild.pid")
	_, body := s.call(t, "POST", "/runs", `{"graph_path":`+quote(stubbornGraph(t, pidFile))+`}`)
	var started struct {
		RunID string `json:"run_id"`
	}
	if err := json.Unmarshal([]byte(body), &started); err != nil || started.RunID == "" {
		t.Fatalf("POST /runs answered %q (%v)", body, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	awaitFile(ctx, t, pidFile)
	pidText, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(pidText)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if process, err := os.FindProcess(pid); err == nil {
			_ = process.Kill()
		}
	})
	code, answer := s.call(t, "POST", "/runs/"+started.RunID+"/cancel", "")
	if code != http.StatusAccepted || !strings.Contains(answer, `"reason":"user_cancel"`) || !strings.Contains(answer, `"already_requested":false`) {
		t.Fatalf("cancel answered %d %s", code, answer)
	}
	awaitServedEnd(t, s, started.RunID)
	record, err := store.Store{Dir: s.dir}.Read(started.RunID)
	if err != nil {
		t.Fatal(err)
	}
	facts := reduceDurable(wireOfTyped(t, record.Events))
	if facts.RunStatus != "cancelled" || facts.RunReason != "user_cancel" || facts.Nodes["work"] != (nodeFact{"cancelled", "", "user_cancel"}) || facts.Leaked != 0 {
		t.Fatalf("stored facts %+v", facts)
	}
	assertDurableOrder(t, facts.Types, true)
	assertSingleAPICancel(t, record.Events)
	if testenv.ProcessAlive(pid) {
		t.Fatalf("the TERM-ignoring grandchild %d survived the cancel", pid)
	}
}

func assertSingleAPICancel(t *testing.T, evs []events.Event) {
	t.Helper()
	want := events.CancelRequestedPayload{Scope: events.CancelScopeRun, Reason: events.ReasonUserCancel, Source: events.CancelSourceAPI}
	var got []events.CancelRequestedPayload
	for _, e := range evs {
		if p, ok := e.Payload.(events.CancelRequestedPayload); ok {
			got = append(got, p)
		}
	}
	if len(got) != 1 || got[0] != want {
		t.Fatalf("stored cancel_requested %+v, want exactly %+v", got, want)
	}
}
