package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ArtifactState is what a read of a stored artifact found.
type ArtifactState string

// The states a reader reports (F3.5 requirement 9). "expired" is reserved for a
// future artifact-only retention and is never produced here.
const (
	ArtifactAvailable ArtifactState = "available"
	ArtifactMissing   ArtifactState = "missing"
	ArtifactCorrupt   ArtifactState = "corrupt"
)

// ErrArtifactUnsafe means the artifacts directory or the file is not a plain
// directory or regular file (a symlink, a device), or changed between the check
// and the open. The caller answers as if the artifact did not exist and never
// echoes a path.
var ErrArtifactUnsafe = errors.New("artifact path is not a plain file")

// ArtifactStateOf classifies an artifact without reading it: missing when no
// file exists, corrupt when its size differs from the recorded size, else
// available. It is the cheap listing check; only OpenArtifact proves the hash.
func (s Store) ArtifactStateOf(runID, artifactID string, wantSize int64) (ArtifactState, error) {
	path, err := s.artifactPath(runID, artifactID)
	if err != nil {
		return "", err
	}
	info, state, err := lstatArtifact(path)
	if err != nil || state != "" {
		return state, err
	}
	if info.Size() != wantSize {
		return ArtifactCorrupt, nil
	}
	return ArtifactAvailable, nil
}

// OpenArtifact opens a stored artifact for serving. It checks, in order: both
// path levels are plain (Lstat), the file size equals wantSize, the opened handle is
// the same file Lstat saw (os.SameFile), and the whole
// file hashes to the id. Only then does it rewind and return the handle, so a
// caller sends no header before the hash is known. On missing or corrupt the
// handle is nil; ErrArtifactUnsafe is returned for a symlink or a swapped file.
// The caller closes the file.
//
// Residual window on Windows: os.Lstat keeps only the path there and SameFile
// loads the file id by reopening it, so lstatArtifact loads the id right after
// the Lstat (narrowing, not closing, the window). A content swap between regular
// files is still caught by the hash; a reparse point swapped in between the pin
// and the open is not fully closed (that needs FILE_FLAG_OPEN_REPARSE_POINT;
// recorded for T4, which serves the file).
func (s Store) OpenArtifact(runID, artifactID string, wantSize int64) (*os.File, ArtifactState, error) {
	path, err := s.artifactPath(runID, artifactID)
	if err != nil {
		return nil, "", err
	}
	info, state, err := lstatArtifact(path)
	if err != nil || state != "" {
		return nil, state, err
	}
	if info.Size() != wantSize || info.Size() > MaxArtifactBytes {
		return nil, ArtifactCorrupt, nil
	}
	if s.afterLstat != nil {
		s.afterLstat() // test hook: swap the file between Lstat and Open
	}
	return openVerified(path, info, strings.TrimPrefix(artifactID, artifactIDPrefix))
}

// openVerified opens path and returns the handle only when it passes verifyOpened.
func openVerified(path string, lstat os.FileInfo, wantHex string) (*os.File, ArtifactState, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ArtifactMissing, nil
	}
	if err != nil {
		return nil, "", err
	}
	state, err := verifyOpened(f, lstat, wantHex)
	if err != nil || state != ArtifactAvailable {
		_ = f.Close()
		return nil, state, err
	}
	return f, ArtifactAvailable, nil
}

// verifyOpened checks the handle against the earlier Lstat and the hash, then rewinds.
func verifyOpened(f *os.File, lstat os.FileInfo, wantHex string) (ArtifactState, error) {
	opened, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !os.SameFile(lstat, opened) || !opened.Mode().IsRegular() {
		return "", ErrArtifactUnsafe
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.LimitReader(f, MaxArtifactBytes+1)); err != nil {
		return "", err
	}
	if hex.EncodeToString(h.Sum(nil)) != wantHex {
		return ArtifactCorrupt, nil
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	return ArtifactAvailable, nil
}

// artifactPath validates both ids and builds the file path; it never accepts a
// client-supplied path.
func (s Store) artifactPath(runID, artifactID string) (string, error) {
	if !ValidRunID(runID) {
		return "", fmt.Errorf("invalid run id %q", runID)
	}
	if !ValidArtifactID(artifactID) {
		return "", fmt.Errorf("invalid artifact id %q", artifactID)
	}
	return filepath.Join(s.Dir, runID, artifactsDir, strings.TrimPrefix(artifactID, artifactIDPrefix)), nil
}

// lstatArtifact checks that artifacts/ is a plain directory and the file a
// regular file. A non-empty state (missing) means there is nothing to open.
func lstatArtifact(path string) (os.FileInfo, ArtifactState, error) {
	dirInfo, err := os.Lstat(filepath.Dir(path))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ArtifactMissing, nil
	}
	if err != nil {
		return nil, "", err
	}
	if !dirInfo.IsDir() {
		return nil, "", ErrArtifactUnsafe
	}
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ArtifactMissing, nil
	}
	if err != nil {
		return nil, "", err
	}
	if !info.Mode().IsRegular() {
		return nil, "", ErrArtifactUnsafe
	}
	// On Windows SameFile loads the file id lazily from the path; load it now,
	// before the open, so a later swap is compared against this file.
	_ = os.SameFile(info, info)
	return info, "", nil
}
