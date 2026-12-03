//go:build linux

package testenv

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

const helperEnv = "AGENTPLANE_TESTENV_HELPER"

// With helperEnv=exit-main-thread the test binary reports ready and ends only
// its main thread (SYS_EXIT, not SYS_EXIT_GROUP): /proc/<pid>/stat reads Z
// while the runtime's other threads keep running (#278). Only package
// initialization is guaranteed to run on the main thread.
func init() {
	if os.Getenv(helperEnv) != "exit-main-thread" {
		return
	}
	fmt.Println("ready")
	syscall.RawSyscall(syscall.SYS_EXIT, 0, 0, 0)
}

// roadmap: F3.4-AC1
func TestProcessAliveSeesAProcessWhoseMainThreadExited(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), helperEnv+"=exit-main-thread")
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	if line, err := bufio.NewReader(out).ReadString('\n'); err != nil || strings.TrimSpace(line) != "ready" {
		t.Fatalf("helper did not report ready: %q, %v", line, err)
	}
	pid := cmd.Process.Pid
	deadline := time.Now().Add(10 * time.Second)
	for !leaderStateIsZombie(pid) {
		if time.Now().After(deadline) {
			t.Fatal("the helper's main thread never exited")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !ProcessAlive(pid) {
		t.Fatal("a process whose main thread exited while another thread runs was reported dead")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	if ProcessAlive(pid) {
		t.Fatal("a killed and reaped process was reported alive")
	}
}

func TestAllTasksZombieJudgesEveryThread(t *testing.T) {
	const (
		zombieStat  = "10 (x) Z 1 10 10"
		runningStat = "11 (x) S 1 10 10"
	)
	tests := []struct {
		name                  string
		tasks                 map[string]string // task id -> stat; "" lists the task without a stat
		wantZombie, wantKnown bool
	}{
		{name: "another thread runs", tasks: map[string]string{"10": zombieStat, "11": runningStat}, wantKnown: true},
		{name: "every thread is a zombie", tasks: map[string]string{"10": zombieStat, "11": zombieStat}, wantZombie: true, wantKnown: true},
		{name: "a thread exited while listing", tasks: map[string]string{"10": zombieStat, "11": ""}, wantZombie: true, wantKnown: true},
		{name: "no task directory", tasks: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			writeTaskStats(t, dir, tt.tasks)
			zombie, known := allTasksZombie(dir)
			if zombie != tt.wantZombie || known != tt.wantKnown {
				t.Fatalf("allTasksZombie = (%v, %v), want (%v, %v)", zombie, known, tt.wantZombie, tt.wantKnown)
			}
		})
	}
}

func writeTaskStats(t *testing.T, dir string, tasks map[string]string) {
	t.Helper()
	for id, stat := range tasks {
		taskDir := filepath.Join(dir, "task", id)
		if err := os.MkdirAll(taskDir, 0o700); err != nil {
			t.Fatal(err)
		}
		if stat == "" {
			continue
		}
		if err := os.WriteFile(filepath.Join(taskDir, "stat"), []byte(stat), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func leaderStateIsZombie(pid int) bool {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	zombie, known := stateIsZombie(procStatState(string(data)))
	return known && zombie
}
