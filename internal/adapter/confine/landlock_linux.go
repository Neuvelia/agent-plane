package confine

import (
	"errors"
	"fmt"
	"unsafe"

	"golang.org/x/sys/unix"
)

// writeRights are all file system rights of MinimumABI that change something.
// Reading and executing stay unrestricted.
const writeRights = unix.LANDLOCK_ACCESS_FS_WRITE_FILE | unix.LANDLOCK_ACCESS_FS_TRUNCATE |
	unix.LANDLOCK_ACCESS_FS_REMOVE_DIR | unix.LANDLOCK_ACCESS_FS_REMOVE_FILE |
	unix.LANDLOCK_ACCESS_FS_MAKE_CHAR | unix.LANDLOCK_ACCESS_FS_MAKE_DIR |
	unix.LANDLOCK_ACCESS_FS_MAKE_REG | unix.LANDLOCK_ACCESS_FS_MAKE_SOCK |
	unix.LANDLOCK_ACCESS_FS_MAKE_FIFO | unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK |
	unix.LANDLOCK_ACCESS_FS_MAKE_SYM | unix.LANDLOCK_ACCESS_FS_REFER

// directoryRights are what a granted directory allows. A device node is not
// among it: an administrator's step could otherwise make one there and write to
// the disk through it.
const directoryRights = writeRights &^ (unix.LANDLOCK_ACCESS_FS_MAKE_CHAR | unix.LANDLOCK_ACCESS_FS_MAKE_BLOCK)

// deviceRights are what a harmless device allows, as far as the ruleset handles it.
const deviceRights = unix.LANDLOCK_ACCESS_FS_WRITE_FILE | unix.LANDLOCK_ACCESS_FS_TRUNCATE | unix.LANDLOCK_ACCESS_FS_IOCTL_DEV

// ioctlABI is the first version that also refuses commands (ioctl) to devices
// opened later (Linux 6.10), so to every terminal.
const ioctlABI = 5

// handledRights are the rights a kernel with this version restricts.
func handledRights(abi int) uint64 {
	if abi >= ioctlABI {
		return writeRights | unix.LANDLOCK_ACCESS_FS_IOCTL_DEV
	}
	return writeRights
}

// harmlessDevices are the devices ordinary commands write to; what is written
// to them is not kept anywhere.
var harmlessDevices = []string{"/dev/null", "/dev/zero", "/dev/full"}

// isHarmlessDevice tells by the device number, not by the name.
func isHarmlessDevice(stat *unix.Stat_t) bool {
	if stat.Mode&unix.S_IFMT != unix.S_IFCHR {
		return false
	}
	switch uint64(stat.Rdev) { //nolint:unconvert // its type differs per architecture
	case unix.Mkdev(1, 3), unix.Mkdev(1, 5), unix.Mkdev(1, 7): // null, zero, full
		return true
	}
	return false
}

// Available reports whether this kernel offers what the helper needs.
func Available() error {
	_, err := landlockABI()
	return err
}

// landlockABI returns the kernel's Landlock version, at least MinimumABI.
func landlockABI() (int, error) {
	abi, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, unix.LANDLOCK_CREATE_RULESET_VERSION)
	return usableABI(int(abi), errno)
}

// usableABI accepts what the kernel answered to the question for its version.
func usableABI(abi int, errno unix.Errno) (int, error) {
	if errno != 0 {
		return 0, fmt.Errorf("the kernel offers no Landlock: %w", errno)
	}
	if abi < MinimumABI {
		return 0, fmt.Errorf("the kernel offers Landlock version %d, and version %d is needed", abi, MinimumABI)
	}
	return abi, nil
}

// rights are what one ruleset restricts and what its rules give back.
type rights struct{ handled, directory, device uint64 }

// writeLimitRights are the rights of a write limit on a kernel of this version.
func writeLimitRights(abi int) rights {
	handled := handledRights(abi)
	return rights{handled: handled, directory: directoryRights, device: deviceRights & handled}
}

// protectingReads adds reading file contents: it is restricted too, and granted
// directories and devices give it back.
func (r rights) protectingReads() rights {
	const read = unix.LANDLOCK_ACCESS_FS_READ_FILE
	return rights{handled: r.handled | read, directory: r.directory | read, device: r.device | read}
}

// restrictWrites denies the calling thread, and all it will start, every write
// outside directories and the harmless devices, and commands to other devices
// where the kernel can refuse them. It cannot be undone.
func restrictWrites(directories []int) error {
	abi, err := landlockABI()
	if err != nil {
		return err
	}
	return applyRuleset(directories, writeLimitRights(abi), nil)
}

// restrictReadsAndWrites is restrictWrites that also denies reading file
// contents below the places of the shield.
func restrictReadsAndWrites(directories []int, s *shield) error {
	abi, err := landlockABI()
	if err != nil {
		return err
	}
	return applyRuleset(directories, writeLimitRights(abi).protectingReads(), s)
}

// applyRuleset restricts the calling thread; s adds read rules when it is set.
func applyRuleset(directories []int, allowed rights, s *shield) error {
	attributes := unix.LandlockRulesetAttr{Handled_access_fs: allowed.handled}
	// Only the first field: a kernel refuses a longer struct with bits it does not know.
	ruleset, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, uintptr(unsafe.Pointer(&attributes)), unsafe.Sizeof(attributes.Handled_access_fs), 0)
	if errno != 0 {
		return fmt.Errorf("create the ruleset: %w", errno)
	}
	defer func() { _ = unix.Close(int(ruleset)) }()
	for _, directory := range directories {
		if err := grant(int(ruleset), directory, allowed.directory); err != nil {
			return err
		}
	}
	if err := grantDevices(int(ruleset), allowed.device); err != nil {
		return err
	}
	if s != nil {
		if err := s.allowReads(int(ruleset)); err != nil {
			return fmt.Errorf("%s%w", statusCredentials, err)
		}
	}
	if err := giveUpNewPrivileges(); err != nil {
		return err
	}
	if _, _, errno := unix.Syscall(unix.SYS_LANDLOCK_RESTRICT_SELF, ruleset, 0, 0); errno != 0 {
		return fmt.Errorf("apply the ruleset: %w", errno)
	}
	return nil
}

func grant(ruleset, target int, rights uint64) error {
	rule := unix.LandlockPathBeneathAttr{Allowed_access: rights, Parent_fd: int32(target)}
	_, _, errno := unix.Syscall6(unix.SYS_LANDLOCK_ADD_RULE, uintptr(ruleset), unix.LANDLOCK_RULE_PATH_BENEATH, uintptr(unsafe.Pointer(&rule)), 0, 0, 0)
	if errno != 0 {
		return fmt.Errorf("add a rule: %w", errno)
	}
	return nil
}

// grantDevices allows writing to the harmless devices. A path that is missing
// or is another device gets no rule.
func grantDevices(ruleset int, rights uint64) error {
	for _, path := range harmlessDevices {
		device, err := unix.Open(path, unix.O_PATH|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		if err != nil {
			continue
		}
		var stat unix.Stat_t
		if unix.Fstat(device, &stat) == nil && isHarmlessDevice(&stat) {
			err = grant(ruleset, device, rights)
		}
		_ = unix.Close(device)
		if err != nil {
			return err
		}
	}
	return nil
}

const probeName = "probe"

// verifyConfined proves the restriction by trying it: a file can be created in
// the granted directory open and not in closed, which the same user owns and
// which differs from open only in having no rule.
func verifyConfined(open, closed int) error {
	if err := createProbe(open); err != nil {
		return fmt.Errorf("the scratch directory is not writable: %w", err)
	}
	switch err := createProbe(closed); {
	case err == nil:
		return errors.New("a write outside the granted directories was not refused; the runner's temporary directory may lie inside one of them")
	case !errors.Is(err, unix.EACCES):
		return fmt.Errorf("the restriction could not be confirmed: %w", err)
	}
	return verifyNoNewPrivileges()
}

func giveUpNewPrivileges() error {
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("give up new privileges: %w", err)
	}
	return nil
}

func verifyNoNewPrivileges() error {
	privileges, err := unix.PrctlRetInt(unix.PR_GET_NO_NEW_PRIVS, 0, 0, 0, 0)
	if err != nil || privileges != 1 {
		return errors.New("the process could still gain privileges")
	}
	return nil
}

func createProbe(directory int) error {
	file, err := unix.Openat(directory, probeName, unix.O_CREAT|unix.O_EXCL|unix.O_WRONLY|unix.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	_ = unix.Close(file)
	return unix.Unlinkat(directory, probeName, 0)
}
