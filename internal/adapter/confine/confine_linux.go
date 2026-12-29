package confine

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// selfExecutable is this very binary, also after its file was replaced.
const selfExecutable = "/proc/self/exe"

// Confine rewrites command, which has not started, so that it starts held to
// limits. The binary's main must call RunHelper.
//
// A write limit confines it to the directories below Root and to a private
// scratch directory its TMPDIR names. Root is the command's directory as the
// preflight resolved it: it must still be that directory and hold no symbolic
// link, or a neighbour could have moved the grant elsewhere. A directory that
// does not exist is created, since the kernel can only grant what exists; a
// symbolic link below Root is refused.
//
// Offline starts it in new user and network namespaces, where it has no
// network interface and no capability.
func Confine(command *exec.Cmd, limits Limits) (*Start, error) {
	if limits.Writes == nil && !limits.Offline {
		return nil, errors.New("nothing to hold the command to")
	}
	if limits.Writes != nil {
		if err := Available(); err != nil {
			return nil, err
		}
	}
	start := &Start{}
	if err := start.prepare(command, limits); err != nil {
		return nil, errors.Join(err, start.Close())
	}
	return start, nil
}

// Start owns what one confined start needs beside the process.
type Start struct {
	base    string     // private temporary directory: scratch and closed
	request []byte     // what the helper reads
	launch  *os.File   // runner's end of the launch pipe
	status  *os.File   // runner's end of the status pipe
	child   []*os.File // the helper's descriptors, in order
}

func (s *Start) prepare(command *exec.Cmd, limits Limits) error {
	if err := s.openPipes(); err != nil {
		return err
	}
	content := launch{Path: []byte(command.Path), Args: toBytes(command.Args), Offline: limits.Offline}
	environment := command.Environ()
	if writes := limits.Writes; writes != nil {
		if err := s.openDirectories(command.Dir, writes.Root, writes.Directories); err != nil {
			return err
		}
		content.Grants = len(s.child) - (firstGrantFD - launchFD)
		environment = withVariable(environment, "TMPDIR", filepath.Join(s.base, "scratch"))
	}
	content.Env = toBytes(environment)
	request, err := json.Marshal(content)
	if err != nil {
		return errors.New("encode the launch request")
	}
	s.request = request
	command.Path, command.Args = selfExecutable, []string{helperName, helperProtocol}
	command.Env, command.ExtraFiles = []string{}, s.child
	if limits.Offline {
		command.SysProcAttr = inOwnNamespaces(command.SysProcAttr)
	}
	return nil
}

func (s *Start) openPipes() error {
	launchRead, launchWrite, err := os.Pipe()
	if err != nil {
		return err
	}
	s.launch, s.child = launchWrite, []*os.File{launchRead}
	statusRead, statusWrite, err := os.Pipe()
	if err != nil {
		return err
	}
	s.status, s.child = statusRead, append(s.child, statusWrite)
	return nil
}

// openDirectories opens, in the helper's order, the closed directory, the
// scratch directory and every granted directory. Nothing is created below root
// until every directory that exists has been accepted.
func (s *Start) openDirectories(cwd, root string, directories []string) error {
	base, err := makeBase()
	if err != nil {
		return err
	}
	s.base = base
	own, err := unix.Open(base, directoryFlags|unix.O_NOFOLLOW, 0)
	if err != nil {
		return fmt.Errorf("open the scratch directory: %w", err)
	}
	defer func() { _ = unix.Close(own) }()
	if err := s.grant(own, []string{"closed", "scratch"}); err != nil {
		return err
	}
	resolved, err := openRoot(cwd, root)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(resolved) }()
	for _, directory := range directories {
		if err := checkBelow(resolved, directory); err != nil {
			return err
		}
	}
	return s.grant(resolved, directories)
}

// makeBase makes the private directory. Its path is absolute, because the command
// gets it in TMPDIR and starts in another directory than the runner. The error
// is shown with the node, so it does not quote a path of the runner.
func makeBase() (string, error) {
	parent, err := filepath.Abs(os.TempDir())
	if err != nil {
		return "", errNoScratch
	}
	base, err := os.MkdirTemp(parent, "tarmind-node-")
	if err != nil {
		return "", errNoScratch
	}
	return base, nil
}

var errNoScratch = errors.New("the scratch directory cannot be created; check that the runner's TMPDIR names a directory it can write to")

func (s *Start) grant(root int, directories []string) error {
	for _, directory := range directories {
		fd, err := openBelow(root, directory, true)
		if err != nil {
			return err
		}
		s.child = append(s.child, os.NewFile(uintptr(fd), "granted directory"))
	}
	return nil
}

const directoryFlags = unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC

// openRoot opens root without following a symbolic link anywhere in it and
// checks that cwd still leads to the same directory.
func openRoot(cwd, root string) (int, error) {
	if !filepath.IsAbs(root) {
		return -1, errors.New("the node's directory was not resolved")
	}
	fd, err := unix.Openat2(unix.AT_FDCWD, root, &unix.OpenHow{Flags: directoryFlags, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return -1, fmt.Errorf("open the node's directory: %w", err)
	}
	var opened, current unix.Stat_t
	err = errors.Join(unix.Fstat(fd, &opened), unix.Stat(cmp.Or(cwd, "."), &current))
	if err != nil || opened.Dev != current.Dev || opened.Ino != current.Ino {
		_ = unix.Close(fd)
		return -1, errors.New("the node's cwd does not lead to the directory that was checked before the run")
	}
	return fd, nil
}

// checkBelow refuses a directory that openBelow would refuse for what exists
// now, and creates nothing.
func checkBelow(root int, directory string) error {
	fd, err := openBelow(root, directory, false)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err == nil {
		_ = unix.Close(fd)
	}
	return err
}

// openBelow opens directory below root one element at a time and follows no
// symbolic link. With create it makes what is missing.
func openBelow(root int, directory string, create bool) (int, error) {
	current, err := unix.Openat(root, ".", directoryFlags, 0)
	if err != nil {
		return -1, fmt.Errorf("open the node's directory: %w", err)
	}
	for element := range strings.SplitSeq(filepath.ToSlash(filepath.Clean(directory)), "/") {
		if element == "." {
			continue
		}
		next, err := openElement(current, element, create)
		_ = unix.Close(current)
		if err != nil {
			return -1, err
		}
		current = next
	}
	return current, nil
}

func openElement(parent int, element string, create bool) (int, error) {
	if element == ".." || element == "" {
		return -1, errors.New("a granted directory leaves the node's directory")
	}
	if create {
		if err := unix.Mkdirat(parent, element, 0o777); err != nil && !errors.Is(err, unix.EEXIST) {
			return -1, fmt.Errorf("create a granted directory: %w", err)
		}
	}
	fd, err := unix.Openat(parent, element, directoryFlags|unix.O_NOFOLLOW, 0)
	if err != nil {
		return -1, fmt.Errorf("a granted directory is not a plain directory: %w", err)
	}
	return fd, nil
}

// withVariable returns environment with name set to value and no other entry
// for name.
func withVariable(environment []string, name, value string) []string {
	kept := make([]string, 0, len(environment)+1)
	for _, entry := range environment {
		if !strings.HasPrefix(entry, name+"=") {
			kept = append(kept, entry)
		}
	}
	return append(kept, name+"="+value)
}

// Await hands the command to the started helper and returns once the command
// runs confined, or did not run: confined with an error means that the confined
// command could not be executed. Ending the process ends the wait.
func (s *Start) Await() (confined bool, err error) {
	closeAll(s.child)
	_, writeErr := s.launch.Write(s.request)
	s.request = nil
	_ = s.launch.Close()
	status, err := io.ReadAll(io.LimitReader(s.status, maxStatus))
	if err != nil {
		return false, fmt.Errorf("read the confinement status: %w", err)
	}
	if len(status) == 0 && writeErr != nil {
		return false, fmt.Errorf("the confinement helper took no launch request: %w", writeErr)
	}
	return parseStatus(string(status))
}

// Close releases what is still open and removes the scratch directory. What
// cannot be removed stays, and the error says so.
func (s *Start) Close() error {
	closeAll(append(s.child, s.launch, s.status))
	if s.base == "" {
		return nil
	}
	if os.RemoveAll(s.base) == nil {
		return nil
	}
	makeRemovable(s.base)
	if err := os.RemoveAll(s.base); err != nil {
		return fmt.Errorf("remove the scratch directory: %w", err)
	}
	return nil
}

// makeRemovable gives every directory below base its write permission back; a
// Go module cache, for one, is read-only. It works through os.Root, so a link
// that a leftover process puts there cannot lead outside. What it cannot change
// stays for RemoveAll to report.
func makeRemovable(base string) {
	root, err := os.OpenRoot(base)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	_ = fs.WalkDir(root.FS(), ".", func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			_ = root.Chmod(path, 0o700)
		}
		return nil
	})
}

// closeAll closes files; closing one twice or a nil one is harmless.
func closeAll(files []*os.File) {
	for _, file := range files {
		if file != nil {
			_ = file.Close()
		}
	}
}
