//go:build linux || darwin

package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"

	"github.com/Neuvelia/tarmind/internal/store"
)

// hungServer is `serve --resumable` as a process of its own with one held run.
type hungServer struct {
	liveCommand
	s  store.Store
	id string
}

// startHungServer starts the server with stdin as its input and one run of a
// held node. prepare, when given, changes the command.
func startHungServer(t *testing.T, stdin *os.File, prepare func(*exec.Cmd)) hungServer {
	t.Helper()
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = read.Close(), write.Close() })
	server := hungServer{s: store.Store{Dir: t.TempDir()}}
	server.liveCommand = startCommand(t, func(cmd *exec.Cmd) {
		cmd.Stdin, cmd.Stdout = stdin, write
		if prepare != nil {
			prepare(cmd)
		}
	}, "serve", "--store-dir", server.s.Dir, "--resumable")
	_ = write.Close() // the read below ends if the server does
	line, err := bufio.NewReader(read).ReadBytes('\n')
	if err != nil {
		t.Fatalf("no announcement: %v", err)
	}
	var announced struct {
		Port  int    `json:"port"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(line, &announced); err != nil {
		t.Fatal(err)
	}
	held := newHold(t)
	graph := graphFile(t, "schema_version: 0\nid: hangup-serve\ninputs: {}\nnodes:\n"+shellNode(t.TempDir(), "held", held.script())+"edges: []\noutputs: {}\n")
	api := &servedAPI{base: fmt.Sprintf("http://127.0.0.1:%d", announced.Port), token: announced.Token}
	if status, body := api.call(t, "POST", "/runs", `{"graph_path":`+quote(graph)+`}`); status != http.StatusAccepted {
		t.Fatalf("%d %s", status, body)
	}
	held.await(t, nil)
	server.id = onlyRunID(t, server.s.Dir)
	return server
}

// requireServerExit requires the exit code 0 that every ordered stop has.
func (h hungServer) requireServerExit(t *testing.T) {
	t.Helper()
	if err := h.command.Wait(); err != nil {
		t.Fatalf("serve: %v\n%s", err, h.stderr)
	}
}

// Validation 8 of ADR-0091: a signal suspends the runs of the server, the end of
// a stdin pipe, which is how the desktop stops it, still cancels them.
//
// roadmap: F3.4-AC2, F3.3-AC2
func TestHangupOfServeInterruptsItsResumableRuns(t *testing.T) {
	stops := map[string]struct {
		stop    func(*testing.T, hungServer, *os.File)
		require func(*testing.T, store.Store, string)
	}{
		"signal": {
			func(t *testing.T, h hungServer, _ *os.File) { h.signal(t, syscall.SIGHUP) },
			func(t *testing.T, s store.Store, id string) { requireHungUp(t, s, id, "process_terminated held") },
		},
		"closed pipe": {
			func(t *testing.T, _ hungServer, input *os.File) {
				if err := input.Close(); err != nil {
					t.Fatal(err)
				}
			},
			requireCancelled,
		},
	}
	for name, tc := range stops {
		t.Run(name, func(t *testing.T) {
			stdin, input, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _, _ = stdin.Close(), input.Close() })
			server := startHungServer(t, stdin, nil)
			tc.stop(t, server, input)
			server.requireServerExit(t)
			tc.require(t, server.s, server.id)
			if strings.Contains(server.stderr.String(), "panic") {
				t.Fatal(server.stderr)
			}
		})
	}
}
