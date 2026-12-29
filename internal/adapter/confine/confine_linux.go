package confine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// selfExecutable is this very binary, also after its file was replaced.
const selfExecutable = "/proc/self/exe"

// Confine rewrites command, which has not started, so that it starts confined to
// the directories below root and to a private scratch directory its TMPDIR
// names. A directory that does not exist is created, since the kernel can only
// grant what exists. A symbolic link below root is refused: it could have been
// placed there after the preflight looked. The binary's main must call RunHelper.
func Confine(command *exec.Cmd, root string, directories []string) (*Start, error) {
	if err := Available(); err != nil {
		return nil, err
	}
	start := &Start{}
	if err := start.prepare(command, root, directories); err != nil {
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

func (s *Start) prepare(command *exec.Cmd, root string, directories []string) error {
	if err := s.openPipes(); err != nil {
		return err
	}
	if err := s.openDirectories(root, directories); err != nil {
		return err
	}
	request, err := json.Marshal(launch{
		Path: command.Path, Args: command.Args, Grants: len(s.child) - (firstGrantFD - launchFD),
		Env: withVariable(command.Environ(), "TMPDIR", filepath.Join(s.base, "scratch")),
	})
	if err != nil {
		return errors.New("encode the launch request")
	}
	s.request = request
	command.Path, command.Args = selfExecutable, []string{helperName, helperProtocol}
	command.Env, command.ExtraFiles = []string{}, s.child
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
// scratch directory and every granted directory.
func (s *Start) openDirectories(root string, directories []string) error {
	base, err := os.MkdirTemp("", "tarmind-node-")
	if err != nil {
		return fmt.Errorf("create the scratch directory: %w", err)
	}
	s.base = base
	for _, own := range []string{"closed", "scratch"} {
		if err := s.add(base, own); err != nil {
			return err
		}
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	for _, directory := range directories {
		if err := s.add(absolute, directory); err != nil {
			return err
		}
	}
	return nil
}

func (s *Start) add(root, directory string) error {
	fd, err := openBelow(root, directory)
	if err != nil {
		return err
	}
	s.child = append(s.child, os.NewFile(uintptr(fd), "granted directory"))
	return nil
}

// openBelow opens root/directory one element at a time, creating what is
// missing and following no symbolic link below root.
func openBelow(root, directory string) (int, error) {
	const flags = unix.O_PATH | unix.O_DIRECTORY | unix.O_CLOEXEC
	current, err := unix.Open(root, flags, 0)
	if err != nil {
		return -1, fmt.Errorf("open the node's directory: %w", err)
	}
	for element := range strings.SplitSeq(filepath.ToSlash(filepath.Clean(directory)), "/") {
		if element == "." {
			continue
		}
		if element == ".." || element == "" {
			_ = unix.Close(current)
			return -1, errors.New("a granted directory leaves the node's directory")
		}
		if err := unix.Mkdirat(current, element, 0o777); err != nil && !errors.Is(err, unix.EEXIST) {
			_ = unix.Close(current)
			return -1, fmt.Errorf("create a granted directory: %w", err)
		}
		next, err := unix.Openat(current, element, flags|unix.O_NOFOLLOW, 0)
		_ = unix.Close(current)
		if err != nil {
			return -1, fmt.Errorf("a granted directory is not a plain directory: %w", err)
		}
		current = next
	}
	return current, nil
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

// Close releases what is still open and removes the scratch directory. A file
// the command made undeletable stays, and the error says so.
func (s *Start) Close() error {
	closeAll(append(s.child, s.launch, s.status))
	if s.base == "" {
		return nil
	}
	if err := os.RemoveAll(s.base); err != nil {
		return fmt.Errorf("remove the scratch directory: %w", err)
	}
	return nil
}

// closeAll closes files; closing one twice or a nil one is harmless.
func closeAll(files []*os.File) {
	for _, file := range files {
		if file != nil {
			_ = file.Close()
		}
	}
}
