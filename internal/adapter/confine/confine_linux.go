package confine

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
// symbolic link below Root is refused. With a Cwd, the command's directory must
// still be that one and Root is opened on its own, again following no link.
//
// A credential limit makes the listed places of its HOME unreadable; the helper
// refuses the start when it cannot.
//
// Offline starts it in new user and network namespaces, where it has no
// network interface and no capability. With Localhost the loopback of that
// namespace is up where the system allows it; Localhost of the Start tells
// after Await, and a system that does not allow it is no error.
func Confine(command *exec.Cmd, limits Limits) (*Start, error) {
	return ConfineContext(context.Background(), command, limits)
}

// ConfineContext is Confine under ctx: the probe that Localhost asks for before
// the start ends with it. A caller whose ctx ended must not start the command,
// which would then have no localhost for that reason alone.
func ConfineContext(ctx context.Context, command *exec.Cmd, limits Limits) (*Start, error) {
	if limits.Writes == nil && !limits.Offline {
		return nil, errors.New("nothing to hold the command to")
	}
	if limits.Localhost && !limits.Offline {
		return nil, errors.New("a localhost of its own is for a command without a network")
	}
	if limits.Credentials != nil && limits.Writes == nil {
		return nil, errors.New("a credential limit needs a write limit")
	}
	if limits.Writes != nil {
		if err := Available(); err != nil {
			return nil, err
		}
	}
	start := &Start{}
	if err := start.prepare(ctx, command, limits); err != nil {
		return nil, errors.Join(err, start.Close())
	}
	return start, nil
}

// Start owns what one confined start needs beside the process.
type Start struct {
	probe   bool     // the helper proves the limits and ends
	base    string   // private temporary directory: scratch and closed
	request []byte   // what the helper reads
	launch  *os.File // runner's end of the launch pipe
	status  *os.File // runner's end of the status pipe
	// localhost says that the command got a localhost of its own.
	localhost bool
	child     []*os.File // the helper's descriptors, in order
}

func (s *Start) prepare(ctx context.Context, command *exec.Cmd, limits Limits) error {
	if err := s.openPipes(); err != nil {
		return err
	}
	content := launch{Path: []byte(command.Path), Args: toBytes(command.Args), Offline: limits.Offline, Probe: s.probe}
	content.Localhost = allowsLocalhost(ctx, limits)
	if credentials := limits.Credentials; credentials != nil {
		content.Credentials = &launchCredentials{Home: []byte(credentials.Home)}
	}
	environment := command.Environ()
	if writes := limits.Writes; writes != nil {
		if err := s.openDirectories(command.Dir, *writes); err != nil {
			return err
		}
		content.Grants = len(s.child) - (firstGrantFD - launchFD)
		environment = s.scratchVariables(environment, *writes)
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
	if content.Localhost {
		command.SysProcAttr = withLoopbackPower(command.SysProcAttr)
	}
	return nil
}

// scratchVariables points the command's temporary files, and its build cache
// when the limit asks for that, into the private directory.
func (s *Start) scratchVariables(environment []string, writes WriteLimit) []string {
	scratch := filepath.Join(s.base, "scratch")
	environment = withVariable(environment, "TMPDIR", scratch)
	if writes.BuildCache && !hasVariable(environment, "GOCACHE") {
		environment = withVariable(environment, "GOCACHE", filepath.Join(scratch, "gocache"))
	}
	return environment
}

func hasVariable(environment []string, name string) bool {
	return slices.ContainsFunc(environment, func(entry string) bool { return strings.HasPrefix(entry, name+"=") })
}

// allowsLocalhost asks the system, at this start, whether the command can have
// a localhost of its own. It takes at most the probe's bound.
func allowsLocalhost(ctx context.Context, limits Limits) bool {
	return limits.Localhost && LocalhostAvailable(ctx) == nil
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
func (s *Start) openDirectories(cwd string, writes WriteLimit) error {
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
	resolved, err := openWriteRoot(cwd, writes)
	if err != nil {
		return err
	}
	defer func() { _ = unix.Close(resolved) }()
	for _, directory := range writes.Directories {
		if err := checkBelow(resolved, directory); err != nil {
			return err
		}
	}
	return s.grant(resolved, writes.Directories)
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

// openWriteRoot opens the root of the write limit, after checking that the
// command starts in the directory the limit names for it.
func openWriteRoot(cwd string, writes WriteLimit) (int, error) {
	started, err := openRoot(cwd, cmp.Or(writes.Cwd, writes.Root))
	if err != nil || writes.Cwd == "" {
		return started, err
	}
	_ = unix.Close(started)
	return openResolved(writes.Root)
}

// openResolved opens an absolute directory without following a symbolic link
// anywhere in it.
func openResolved(path string) (int, error) {
	if !filepath.IsAbs(path) {
		return -1, errors.New("the node's directory was not resolved")
	}
	fd, err := unix.Openat2(unix.AT_FDCWD, path, &unix.OpenHow{Flags: directoryFlags, Resolve: unix.RESOLVE_NO_SYMLINKS})
	if err != nil {
		return -1, fmt.Errorf("open the node's directory: %w", err)
	}
	return fd, nil
}

// openRoot opens root without following a symbolic link anywhere in it and
// checks that cwd still leads to the same directory.
func openRoot(cwd, root string) (int, error) {
	fd, err := openResolved(root)
	if err != nil {
		return -1, err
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
	rest, localhost := strings.CutPrefix(string(status), statusLocalhost)
	confined, err = parseStatus(rest)
	s.localhost = localhost && confined
	return confined, err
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
