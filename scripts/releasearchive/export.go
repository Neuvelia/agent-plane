package main

import (
	"bufio"
	"context"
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

// export writes the files of the commit into dir, byte for byte from the object
// database, and returns the source that builds from them. Nothing else of the
// checkout reaches a release: not an ignored file, not a file that Git is told
// to leave unwatched, and no line ending or export attribute rewrites a file.
func export(ctx context.Context, src source, dir string) (source, error) {
	blobs, err := listBlobs(ctx, src)
	if err == nil {
		err = writeBlobs(ctx, src.root, dir, blobs)
	}
	if err != nil {
		return source{}, fmt.Errorf("export commit %s: %w", src.commit, err)
	}
	src.root = dir
	return src, nil
}

// listBlobs lists the files of the commit. Only regular files are accepted: a
// link or a submodule could point the build outside the commit.
func listBlobs(ctx context.Context, src source) ([]blob, error) {
	listing, err := git(ctx, src.root, "ls-tree", "-r", "-z", "--full-tree", src.commit)
	if err != nil {
		return nil, err
	}
	var blobs []blob
	for line := range strings.SplitSeq(strings.TrimRight(listing, "\x00"), "\x00") {
		meta, path, found := strings.Cut(line, "\t")
		fields := strings.Fields(meta)
		if !found || len(fields) != 3 || !filepath.IsLocal(path) {
			return nil, fmt.Errorf("unexpected tree entry %q", line)
		}
		mode := map[string]os.FileMode{"100644": 0o644, "100755": 0o755}[fields[0]]
		if mode == 0 {
			return nil, fmt.Errorf("%s is not a regular file (mode %s)", path, fields[0])
		}
		blobs = append(blobs, blob{path: path, id: fields[2], mode: mode})
	}
	return blobs, nil
}

// writeBlobs writes every blob to its path below dir through one Git process.
func writeBlobs(ctx context.Context, root, dir string, blobs []blob) (err error) {
	var ids strings.Builder
	for _, b := range blobs {
		ids.WriteString(b.id + "\n")
	}
	cmd := gitCommand(ctx, root, "cat-file", "--batch")
	cmd.Stdin = strings.NewReader(ids.String())
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, cmd.Process.Kill())
		}
		err = errors.Join(err, waitIgnoringKill(cmd, err))
	}()
	reader := bufio.NewReader(stdout)
	for _, b := range blobs {
		if err := writeBlob(reader, dir, b); err != nil {
			return fmt.Errorf("%s: %w", b.path, err)
		}
	}
	return nil
}

// waitIgnoringKill reaps cmd; the exit status of a process this program killed
// after a failure says nothing new.
func waitIgnoringKill(cmd *exec.Cmd, failure error) error {
	if err := cmd.Wait(); err != nil && failure == nil {
		return fmt.Errorf("git cat-file: %w", err)
	}
	return nil
}

// writeBlob reads one answer of `cat-file --batch`: "<id> blob <size>\n",
// the content and a newline.
func writeBlob(reader *bufio.Reader, dir string, b blob) error {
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
	path := filepath.Join(dir, filepath.FromSlash(b.path))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, content[:size], b.mode)
}
