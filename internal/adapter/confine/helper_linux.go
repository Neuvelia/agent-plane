package confine

import (
	"errors"
	"fmt"
	"math"
	"os"
	"runtime"
	"slices"

	"golang.org/x/sys/unix"
)

// helperFailed is the exit code of a helper that did not become the command.
// The runner decides by the status pipe, not by this code.
const helperFailed = 125

// RunHelper turns this process into the confined command when the runner
// started it as its helper, and does nothing otherwise. main calls it first,
// before signals, flags or files are touched. It only ever gives rights up, so a
// call made by hand gains nothing.
func RunHelper() {
	if len(os.Args) == 0 || os.Args[0] != helperName {
		return
	}
	err := runHelper(os.Args)
	if err == nil {
		os.Exit(0) // a probe without a command to become
	}
	_, _ = fmt.Fprintln(os.Stderr, helperName+":", err)
	os.Exit(helperFailed)
}

// runHelper returns only when this process did not become the command: with an
// error, or with nil after a probe without a command.
func runHelper(argv []string) error {
	if !slices.Equal(argv, []string{helperName, helperProtocol}) {
		return errors.New("this command is started by tarmind only")
	}
	for _, fd := range []int{launchFD, statusFD} {
		if !isPipe(fd) {
			return errors.New("this command is started by tarmind only")
		}
	}
	// The kernel does not restrict a file that is already open, so the command
	// gets no descriptor beyond its standard streams, whoever left it open.
	if err := unix.CloseRange(launchFD, math.MaxUint32, unix.CLOSE_RANGE_CLOEXEC); err != nil {
		return fmt.Errorf("keep open files from the command: %w", err)
	}
	status := os.NewFile(statusFD, "status")
	err := becomeCommand(status)
	if err != nil {
		_, _ = fmt.Fprint(status, err) // a runner that is gone reads nothing
	}
	return err
}

func becomeCommand(status *os.File) error {
	input := os.NewFile(launchFD, "launch")
	request, err := readLaunch(input)
	if err != nil {
		return err
	}
	_ = input.Close()
	localhost, err := restrict(request)
	if err != nil {
		return err
	}
	answer := statusConfined
	if localhost {
		answer = statusLocalhost + answer
	}
	if _, err := status.WriteString(answer); err != nil {
		return err
	}
	if request.Probe && len(request.Path) == 0 {
		return nil // a probe of the limits alone
	}
	err = unix.Exec(string(request.Path), toStrings(request.Args), toStrings(request.Env))
	return errors.New(statusExec + err.Error())
}

// restrict applies and proves every limit of request to the calling thread,
// which it locks: the limits hold for this thread and what it executes. The
// namespaces exist already, since this process was started in them; then the
// capabilities it has there are given up, and the file rules come last. It
// reports whether the command gets a localhost of its own.
func restrict(request launch) (localhost bool, err error) {
	var grants []int
	if request.Grants > 0 {
		if grants, err = inheritedDirectories(request.Grants); err != nil {
			return false, err
		}
	}
	if err := errors.Join(checkStandardStreams(), detachTerminal()); err != nil {
		return false, err
	}
	runtime.LockOSThread()
	if request.Offline {
		if localhost, err = isolate(request.Localhost); err != nil {
			return false, fmt.Errorf("%s%w", statusNetwork, err)
		}
	}
	return localhost, restrictAccess(request, grants)
}

func isolate(localhost bool) (up bool, err error) {
	if localhost {
		return goOfflineWithLocalhost()
	}
	return false, goOffline()
}

func restrictAccess(request launch, grants []int) error {
	if request.Grants == 0 {
		return errors.Join(giveUpNewPrivileges(), verifyNoNewPrivileges())
	}
	if request.Credentials != nil {
		return restrictFilesAndCredentials(grants, string(request.Credentials.Home))
	}
	if err := restrictWrites(grants); err != nil {
		return err
	}
	return verifyConfined(grants[0], closedFD)
}

// restrictFilesAndCredentials applies the write rules together with the read
// rules that leave out the credential list, and proves both.
func restrictFilesAndCredentials(grants []int, home string) error {
	s, err := newShield(home)
	if err != nil {
		return fmt.Errorf("%s%w", statusCredentials, err)
	}
	return s.hold(grants, closedFD)
}

// hold restricts the calling thread and proves it; closed is a directory without
// a rule.
func (s *shield) hold(grants []int, closed int) error {
	credentials := func(err error) error { return fmt.Errorf("%s%w", statusCredentials, err) }
	defer func() { closeAll(s.proofs) }()
	if err := errors.Join(s.refuseDirectories(grants), s.prepareProof()); err != nil {
		return credentials(err)
	}
	if err := restrictReadsAndWrites(grants, s); err != nil {
		return err
	}
	if err := verifyConfined(grants[0], closed); err != nil {
		return err
	}
	if err := s.verify(grants[0]); err != nil {
		return credentials(err)
	}
	return nil
}

func isPipe(fd int) bool {
	var stat unix.Stat_t
	return unix.Fstat(fd, &stat) == nil && stat.Mode&unix.S_IFMT == unix.S_IFIFO
}

// inheritedDirectories returns the granted directories.
func inheritedDirectories(count int) ([]int, error) {
	grants := make([]int, 0, min(count, 64))
	for fd := closedFD; fd < firstGrantFD+count; fd++ {
		var stat unix.Stat_t
		if unix.Fstat(fd, &stat) != nil || stat.Mode&unix.S_IFMT != unix.S_IFDIR {
			return nil, errors.New("a granted directory is missing")
		}
		if fd >= firstGrantFD {
			grants = append(grants, fd)
		}
	}
	return grants, nil
}
