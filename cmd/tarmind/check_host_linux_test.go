package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/confine"
	"github.com/Neuvelia/tarmind/internal/domain/events"
)

// This test runs even on restricted Linux hosts. A missing namespace may
// prevent the run, but losing only the loopback must leave the check usable.
//
// roadmap: F3.9f-AC4, F3.9f-AC9
func TestRequiredCheckOnThisLinuxHost(t *testing.T) {
	home, cwd := fakeHome(t), canonicalDir(t)
	marker := filepath.Join(cwd, "started")
	graph := confinedGraph(t, confinedNodeYAML("a", cwd, "echo done >started; printf done"))
	profile := confine.ProfileAvailable(t.Context(), home, cwd)
	exit, stdout, stderr := cli(t, "run", graph, "--json")
	var document confinedJSON
	if err := json.Unmarshal([]byte(stdout), &document); err != nil {
		t.Fatalf("exit %d: %v, %s", exit, err, stderr)
	}
	_, markerErr := os.Stat(marker)
	if profile != nil {
		if exit != exitGraph || !os.IsNotExist(markerErr) || len(document.Events) != 0 ||
			len(document.Diagnostics) != 1 || document.Diagnostics[0].Code != "E_CONFINEMENT_UNAVAILABLE" {
			t.Fatalf("missing profile: exit %d, producer marker %v, report %+v", exit, markerErr, document)
		}
		t.Logf("profile refused before producer: %s", document.Diagnostics[0].Message)
		return
	}
	if exit != exitOK || markerErr != nil {
		// The events say which step failed and why. CI is the only place with
		// this host's restrictions, so the failure has to carry them (#735).
		t.Fatalf("profile available: exit %d, producer marker %v, stderr %q, localhost probe %v, report %s",
			exit, markerErr, stderr, confine.LocalhostAvailable(t.Context()), stdout)
	}
	requireLocalhostReport(t, document)
}

func requireLocalhostReport(t *testing.T, document confinedJSON) {
	t.Helper()
	missing := confine.LocalhostAvailable(t.Context()) != nil
	want := "private"
	if missing {
		want = "unavailable"
	}
	warned := false
	for _, diagnostic := range document.Diagnostics {
		warned = warned || diagnostic.Code == noLocalhostCode
	}
	if warned != missing {
		t.Fatalf("localhost %s, diagnostics %+v", want, document.Diagnostics)
	}
	for _, event := range document.Events {
		if check, ok := event.Payload.(events.GateCheckPayload); ok {
			if check.Verdict != events.CheckGreen || !strings.HasSuffix(check.Reason, "; confinement: network, writes, credentials; localhost: "+want) {
				t.Fatalf("localhost %s, check %+v", want, check)
			}
			t.Log(check.Reason)
			return
		}
	}
	t.Fatal("no gate result")
}
