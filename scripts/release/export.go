package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// blob is one file of a commit.
type blob struct {
	path string
	id   string
	mode os.FileMode
}

// export writes the files of the commit into directory, byte for byte from the
// object database. Nothing else of the checkout is compiled or packed: not an
// ignored file, not a file that Git is told to leave unwatched, and no line
// ending or export attribute rewrites a file.
func export(source, commit, directory string) error {
	blobs, err := listBlobs(source, commit)
	if err == nil {
		err = writeBlobs(source, directory, blobs)
	}
	if err != nil {
		return fmt.Errorf("export commit %s: %w", commit, err)
	}
	return nil
}

// gitCommand runs Git on the objects as they are: a replacement ref must not
// change what a commit holds.
func gitCommand(source string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", append([]string{"-C", source}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_NO_REPLACE_OBJECTS=1")
	return cmd
}

// listBlobs lists the files of the commit. Only regular files are accepted: a
// link or a submodule could point the build outside the commit.
func listBlobs(source, commit string) ([]blob, error) {
	cmd := gitCommand(source, "ls-tree", "-r", "-z", "--full-tree", commit)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	listing, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git ls-tree: %w: %s", err, stderr.String())
	}
	var blobs []blob
	for line := range strings.SplitSeq(strings.TrimRight(string(listing), "\x00"), "\x00") {
		meta, path, found := strings.Cut(line, "\t")
		fields := strings.Fields(meta)
		if !found || len(fields) != 3 || !filepath.IsLocal(path) {
			return nil, fmt.Errorf("unexpected tree entry %q", line)
		}
		mode := map[string]os.FileMode{"100644": regularFileMode, "100755": executableMode}[fields[0]]
		if mode == 0 {
			return nil, fmt.Errorf("%s is not a regular file (mode %s)", path, fields[0])
		}
		blobs = append(blobs, blob{path: path, id: fields[2], mode: mode})
	}
	return blobs, nil
}

// writeBlobs writes every blob to its path below directory through one Git
// process.
func writeBlobs(source, directory string, blobs []blob) error {
	var ids strings.Builder
	for _, b := range blobs {
		ids.WriteString(b.id + "\n")
	}
	cmd := gitCommand(source, "cat-file", "--batch")
	cmd.Stdin = strings.NewReader(ids.String())
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	reader := bufio.NewReader(stdout)
	for _, b := range blobs {
		if err := writeBlob(reader, directory, b); err != nil {
			killed := cmd.Process.Kill()
			_ = cmd.Wait() // the status of a killed process says nothing new
			return errors.Join(fmt.Errorf("%s: %w", b.path, err), killed)
		}
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("git cat-file: %w", err)
	}
	return nil
}

// writeBlob reads one answer of `cat-file --batch`: "<id> blob <size>\n", the
// content and a newline.
func writeBlob(reader *bufio.Reader, directory string, b blob) error {
	header, err := reader.ReadString('\n')
	if err != nil {
		return err
	}
	fields := strings.Fields(header)
	if len(fields) != 3 || fields[0] != b.id || fields[1] != "blob" {
		return fmt.Errorf("unexpected object header %q", header)
	}
	size, err := strconv.ParseInt(fields[2], 10, 64)
	if err != nil {
		return err
	}
	content := make([]byte, size+1)
	if _, err := io.ReadFull(reader, content); err != nil {
		return err
	}
	path := filepath.Join(directory, filepath.FromSlash(b.path))
	if err := os.MkdirAll(filepath.Dir(path), directoryMode); err != nil {
		return err
	}
	return os.WriteFile(path, content[:size], b.mode)
}
