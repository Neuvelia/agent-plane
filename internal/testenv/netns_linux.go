package testenv

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
)

// RequireProbedNetworkNamespaces is RequireNetworkNamespaces for what the
// product's own probe says. A probe that says no is checked against the system
// with plain test code: where the system starts a process in a new user and
// network namespace, the test fails, so a probe that stops working is never a
// skip.
func RequireProbedNetworkNamespaces(t *testing.T, probe error) {
	t.Helper()
	if probe != nil && inNewNamespaces(syscall.CLONE_NEWNET, "/bin/true").Run() == nil {
		t.Fatalf("the system starts a process in new user and network namespaces, and the probe says no: %v", probe)
	}
	RequireNetworkNamespaces(t, probe)
}

// inNewNamespaces is a command that starts as root of a new user namespace, with
// the further namespaces of flags.
func inNewNamespaces(flags uintptr, name string, arguments ...string) *exec.Cmd {
	command := exec.Command(name, arguments...)
	command.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | flags,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Geteuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getegid(), Size: 1}},
	}
	return command
}

// RequireNamespacePowers skips a test that acts as root of a user namespace of
// its own, or makes another one inside it, where the system gives an ordinary
// user namespaces without those powers, as Ubuntu 24.04 does. It fails the test
// where RequireNetworkNamespacesVariable is set.
func RequireNamespacePowers(t *testing.T) {
	t.Helper()
	// Writes the limit of the new namespace back as it is.
	const own = "/proc/sys/user/max_user_namespaces"
	command := inNewNamespaces(0, "/bin/sh", "-c", `limit=$(cat `+own+`) && echo "$limit" > `+own)
	var missing error
	if output, err := command.CombinedOutput(); err != nil {
		missing = fmt.Errorf("root of a new user namespace has no powers in it: %w: %s", err, output)
	}
	RequireNetworkNamespaces(t, missing)
}
