package testenv

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"testing"
)

// RequireNamespacePowers skips a test that acts as root of a user namespace of
// its own, or makes another one inside it, where the system gives an ordinary
// user namespaces without those powers, as Ubuntu 24.04 does. It fails the test
// where RequireNetworkNamespacesVariable is set.
func RequireNamespacePowers(t *testing.T) {
	t.Helper()
	// Writes the limit of the new namespace back as it is.
	const own = "/proc/sys/user/max_user_namespaces"
	command := exec.Command("/bin/sh", "-c", `limit=$(cat `+own+`) && echo "$limit" > `+own)
	command.SysProcAttr = &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Geteuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getegid(), Size: 1}},
	}
	var missing error
	if output, err := command.CombinedOutput(); err != nil {
		missing = fmt.Errorf("root of a new user namespace has no powers in it: %w: %s", err, output)
	}
	RequireNetworkNamespaces(t, missing)
}
