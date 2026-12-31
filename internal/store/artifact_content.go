package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
)

// ReadArtifact returns the verified bytes of a stored artifact. It makes the
// checks of OpenArtifact and then hashes the bytes it holds in memory, so what
// it returns always matches the id, also when the file changed after the check.
// wantSize is bounded by MaxArtifactBytes, and so is the memory used. The data
// is nil unless the state is ArtifactAvailable.
func (s Store) ReadArtifact(runID, artifactID string, wantSize int64) ([]byte, ArtifactState, error) {
	f, state, err := s.OpenArtifact(runID, artifactID, wantSize)
	if err != nil || state != ArtifactAvailable {
		return nil, state, err
	}
	defer func() { _ = f.Close() }() // read-only handle: a close error changes nothing read
	if s.afterVerify != nil {
		s.afterVerify() // test hook: change the file after the check
	}
	return readVerified(f, artifactID, wantSize)
}

// readVerified reads wantSize bytes and returns them only if they hash to the id.
func readVerified(r io.Reader, artifactID string, wantSize int64) ([]byte, ArtifactState, error) {
	data := make([]byte, wantSize)
	_, err := io.ReadFull(r, data)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return nil, ArtifactCorrupt, nil
	}
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(data)
	if ArtifactID(hex.EncodeToString(sum[:])) != artifactID {
		return nil, ArtifactCorrupt, nil
	}
	return data, ArtifactAvailable, nil
}
