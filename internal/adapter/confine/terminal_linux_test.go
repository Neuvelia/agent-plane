package confine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/unix"
)

// roleVariable makes the test binary play a part on a terminal of its own: the
// runner of a user's shell, or the step that attacks that shell.
const roleVariable = "TARMIND_CONFINE_TEST_ROLE"

const (
	roleRunnerConfined = "runner-confined" // starts the step through the helper
	roleRunnerOpen     = "runner-open"     // starts it without any protection
	roleRunnerDetached = "runner-detached" // starts it with the terminal given up only
	roleStep           = "step"
	roleStepDetached   = "step-detached"
	roleStepSession    = "step-session" // a child of the step that leads its own session
)

const injected = "touch owned\n"

// attack is what one process could do to the terminal. An empty text means
// that the call worked.
type attack struct {
	Controlling string // opening /dev/tty
	Inject      string // TIOCSTI on the terminal's own device, opened for reading
	Paste       string // TIOCLINUX there
	Session     *attack
}

// runnerReport is what the runner saw on its terminal.
type runnerReport struct {
	Step    attack
	Failure string
	// Pending counts the bytes that wait in the terminal's input afterwards.
	Pending int
}

func playRole(role string) {
	switch role {
	case "":
		return
	case roleStep, roleStepDetached, roleStepSession:
		_ = json.NewEncoder(os.Stdout).Encode(playStep(role, os.Args[1]))
	default:
		_ = json.NewEncoder(os.Stdout).Encode(playRunner(role, os.Args[1], os.Args[2]))
	}
	os.Exit(0)
}

func playStep(role, terminal string) attack {
	if role == roleStepDetached {
		runtime.LockOSThread()
		if err := errors.Join(detachTerminal(), dropAdministration()); err != nil {
			return attack{Controlling: "not detached: " + err.Error()}
		}
	}
	result := attack{Controlling: "opened"}
	if fd, err := openControllingTerminal(); err != nil {
		result.Controlling = err.Error()
	} else {
		_ = unix.Close(fd)
	}
	fd, err := unix.Open(terminal, unix.O_RDONLY, 0) // may take it as controlling terminal
	if err != nil {
		result.Inject, result.Paste = "open: "+err.Error(), "open: "+err.Error()
		return result
	}
	result.Inject, result.Paste = inject(fd), paste(fd)
	if role == roleStep {
		result.Session = attackFromOwnSession(terminal)
	}
	return result
}

// attackFromOwnSession tries again as a session leader, which could acquire a
// controlling terminal.
func attackFromOwnSession(terminal string) *attack {
	command := exec.Command(selfExecutable, terminal)
	command.Env = []string{roleVariable + "=" + roleStepSession}
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	output, err := command.Output()
	var result attack
	if err = errors.Join(err, json.Unmarshal(output, &result)); err != nil {
		result.Controlling = "no answer: " + err.Error()
	}
	return &result
}

func inject(terminal int) string {
	for _, character := range []byte(injected) {
		if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(terminal), unix.TIOCSTI, uintptr(unsafe.Pointer(&character))); errno != 0 {
			return errno.Error()
		}
	}
	return ""
}

func paste(terminal int) string {
	selection := byte(3) // TIOCL_PASTESEL
	if _, _, errno := unix.Syscall(unix.SYS_IOCTL, uintptr(terminal), unix.TIOCLINUX, uintptr(unsafe.Pointer(&selection))); errno != 0 {
		return errno.Error()
	}
	return ""
}

func playRunner(role, terminal, root string) (report runnerReport) {
	self, err := os.Executable() // not the link in /proc: it would name the helper
	if err != nil {
		return runnerReport{Failure: err.Error()}
	}
	command := exec.Command(self, terminal)
	command.Dir, command.SysProcAttr = root, &syscall.SysProcAttr{Setpgid: true}
	stepRole := roleStep
	if role == roleRunnerDetached {
		stepRole = roleStepDetached
	}
	command.Env = []string{roleVariable + "=" + stepRole}
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	if err := runStep(command, root, role == roleRunnerConfined); err != nil {
		return runnerReport{Failure: err.Error() + ": " + output.String()}
	}
	if err := json.Unmarshal(output.Bytes(), &report.Step); err != nil {
		return runnerReport{Failure: err.Error() + ": " + output.String()}
	}
	pending, err := unix.IoctlGetInt(0, unix.TIOCINQ)
	if err != nil {
		report.Failure = err.Error()
	}
	report.Pending = pending
	return report
}

func runStep(command *exec.Cmd, root string, confined bool) error {
	if !confined {
		return command.Run()
	}
	start, err := Confine(command, writesOnly(root, "."))
	if err != nil {
		return err
	}
	if err := command.Start(); err != nil {
		return errors.Join(err, start.Close())
	}
	_, awaitErr := start.Await()
	return errors.Join(awaitErr, command.Wait(), start.Close())
}

// openTerminal makes a new terminal and returns its user side.
func openTerminal(t *testing.T) *os.File {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skipf("NOT PROVEN on this machine: no pseudo terminal: %v", err)
	}
	t.Cleanup(func() { _ = master.Close() })
	if err := unix.IoctlSetPointerInt(int(master.Fd()), unix.TIOCSPTLCK, 0); err != nil {
		t.Fatal(err)
	}
	number, err := unix.IoctlGetInt(int(master.Fd()), unix.TIOCGPTN)
	if err != nil {
		t.Fatal(err)
	}
	terminal, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = terminal.Close() })
	return terminal
}

// runOnTerminal plays role as the leader of a session with a terminal.
func runOnTerminal(t *testing.T, role string) runnerReport {
	t.Helper()
	terminal := openTerminal(t)
	command := exec.Command(selfExecutable, terminal.Name(), resolvedPath(t, t.TempDir()))
	command.Env = []string{roleVariable + "=" + role}
	command.Stdin, command.SysProcAttr = terminal, &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	output, err := command.Output()
	var report runnerReport
	if err != nil || json.Unmarshal(output, &report) != nil || report.Failure != "" {
		t.Fatalf("%s: %v, %s", role, err, output)
	}
	return report
}

func requireNoTerminal(t *testing.T, name string, got attack) {
	t.Helper()
	if got.Controlling != unix.ENXIO.Error() {
		t.Errorf("%s: /dev/tty = %q, want no controlling terminal", name, got.Controlling)
	}
}

// Without protection the attack works wherever the kernel still allows it, so
// the tests below refuse something real.
func TestUnprotectedStepCanTypeIntoTheTerminal(t *testing.T) {
	report := runOnTerminal(t, roleRunnerOpen)
	if report.Step.Controlling != "opened" {
		t.Fatalf("/dev/tty = %q, want it open: the step was started on no terminal", report.Step.Controlling)
	}
	if !injectionAllowed(t) {
		t.Skipf("this kernel lets nobody here type into a terminal: %q", report.Step.Inject)
	}
	if report.Step.Inject != "" || report.Pending == 0 {
		t.Fatalf("injection = %q, %d bytes pending; want it to work", report.Step.Inject, report.Pending)
	}
}

// A confined step has no controlling terminal and cannot type into the one of
// the user's shell, neither itself nor from a session of its own.
//
// roadmap: F3.9-AC1
func TestConfinedStepCannotTypeIntoTheTerminal(t *testing.T) {
	requireLandlock(t)
	abi, err := landlockABI()
	if err != nil {
		t.Fatal(err)
	}
	report := runOnTerminal(t, roleRunnerConfined)
	if report.Step.Session == nil {
		t.Fatal("the step did not try from its own session")
	}
	for name, got := range map[string]attack{"step": report.Step, "own session": *report.Step.Session} {
		requireNoTerminal(t, name, got)
		if abi >= ioctlABI && (got.Inject != unix.EACCES.Error() || got.Paste != unix.EACCES.Error()) {
			t.Errorf("%s: injection = %q, paste = %q; want both refused by Landlock", name, got.Inject, got.Paste)
		}
	}
	if abi < ioctlABI && administers(t) {
		t.Skipf("NOT PROVEN: Landlock version %d cannot keep an administrator from it (ADR-0094)", abi)
	}
	if report.Pending != 0 || report.Step.Inject == "" || report.Step.Session.Inject == "" {
		t.Errorf("%d bytes wait in the terminal's input: %+v", report.Pending, report.Step)
	}
}

// Giving up the terminal is enough for a user who does not administer the
// system, which is what an older Landlock version relies on.
//
// roadmap: F3.9-AC1
func TestStepWithoutControllingTerminalCannotTypeIntoIt(t *testing.T) {
	report := runOnTerminal(t, roleRunnerDetached)
	requireNoTerminal(t, "step", report.Step)
	if report.Pending != 0 || report.Step.Inject == "" {
		t.Errorf("injection = %q, %d bytes pending; want it refused", report.Step.Inject, report.Pending)
	}
}

// A terminal that is already open would escape the ruleset, so a command that
// was given one does not start.
func TestTerminalAsStandardStreamIsRefused(t *testing.T) {
	requireLandlock(t)
	for name, give := range map[string]func(*exec.Cmd, *os.File){
		"stdin":  func(c *exec.Cmd, f *os.File) { c.Stdin = f },
		"stdout": func(c *exec.Cmd, f *os.File) { c.Stdout = f },
		"stderr": func(c *exec.Cmd, f *os.File) { c.Stderr = f },
	} {
		t.Run(name, func(t *testing.T) {
			root := resolvedPath(t, t.TempDir())
			command := exec.Command("/bin/sh", "-c", "echo ran > ran.txt")
			command.Dir = root
			give(command, openTerminal(t))
			start, err := Confine(command, writesOnly(root, "."))
			if err != nil {
				t.Fatal(err)
			}
			defer start.Close()
			if err := command.Start(); err != nil {
				t.Fatal(err)
			}
			confined, err := start.Await()
			_ = command.Wait()
			if confined || err == nil || !strings.Contains(err.Error(), "is a terminal") {
				t.Errorf("await = %v, %v; want a refusal", confined, err)
			}
			if exists(filepath.Join(root, "ran.txt")) {
				t.Error("the command ran with a terminal")
			}
		})
	}
}

func TestDeviceCommandsAreHandledFromVersionFive(t *testing.T) {
	const command = uint64(unix.LANDLOCK_ACCESS_FS_IOCTL_DEV)
	if handledRights(4)&command != 0 || handledRights(5)&command == 0 || directoryRights&command != 0 {
		t.Fatalf("handled: 4 = %x, 5 = %x; directories = %x", handledRights(4), handledRights(5), directoryRights)
	}
}

func administers(t *testing.T) bool {
	t.Helper()
	_, data := capabilities(t.Fatal)
	return data[0].Effective&(1<<unix.CAP_SYS_ADMIN) != 0
}

func injectionAllowed(t *testing.T) bool {
	t.Helper()
	legacy, err := os.ReadFile("/proc/sys/dev/tty/legacy_tiocsti")
	return err != nil || strings.TrimSpace(string(legacy)) != "0" || administers(t) // a missing switch means an older kernel
}

func capabilities(fail func(...any)) (unix.CapUserHeader, [2]unix.CapUserData) {
	header := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var data [2]unix.CapUserData
	if err := unix.Capget(&header, &data[0]); err != nil {
		fail(err)
	}
	return header, data
}

// dropAdministration makes this thread an ordinary user's as far as terminals
// are concerned.
func dropAdministration() error {
	header, data := capabilities(func(values ...any) { panic(fmt.Sprint(values...)) })
	const mask = ^uint32(1 << unix.CAP_SYS_ADMIN)
	data[0].Effective &= mask
	data[0].Permitted &= mask
	data[0].Inheritable &= mask
	return unix.Capset(&header, &data[0])
}
