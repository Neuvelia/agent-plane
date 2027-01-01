package store

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"
)

// roadmap: F3.7b-AC3
func TestReadArtifactRefusesWhatTheContentRouteRefuses(t *testing.T) {
	const content = "the whole log"
	rewrite := func(data string) func(*testing.T, string) {
		return func(t *testing.T, path string) {
			if err := os.WriteFile(path, []byte(data), fileMode); err != nil {
				t.Fatal(err)
			}
		}
	}
	remove := func(t *testing.T, path string) {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	cases := map[string]struct {
		damage    func(*testing.T, string)
		extraSize int64
		state     ArtifactState
		err       error
	}{
		"missing file":           {damage: remove, state: ArtifactMissing},
		"one changed byte":       {damage: rewrite("the whole lag"), state: ArtifactCorrupt},
		"one appended byte":      {damage: rewrite(content + "!"), state: ArtifactCorrupt},
		"recorded size too big":  {damage: func(*testing.T, string) {}, extraSize: MaxArtifactBytes, state: ArtifactCorrupt},
		"linked file":            {damage: linkFile, err: ErrArtifactUnsafe},
		"linked artifacts/":      {damage: linkDirectory, err: ErrArtifactUnsafe},
		"directory for the file": {damage: func(t *testing.T, path string) { remove(t, path); mkdir(t, path) }, err: ErrArtifactUnsafe},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			s, a, run := newArtifacts(t, 0, 0)
			res := store1(t, a, content)
			tc.damage(t, filepath.Join(artifactDir(s, run), res.SHA256))
			data, state, err := s.ReadArtifact(run, res.ID, res.Size+tc.extraSize)
			if data != nil || state != tc.state || !errors.Is(err, tc.err) {
				t.Fatalf("data=%q state=%q err=%v, want state %q err %v", data, state, err, tc.state, tc.err)
			}
		})
	}
}

func mkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.Mkdir(path, dirMode); err != nil {
		t.Fatal(err)
	}
}

func linkFile(t *testing.T, path string) {
	t.Helper()
	moveAndLink(t, path, filepath.Join(t.TempDir(), "copy"))
}

func linkDirectory(t *testing.T, path string) {
	t.Helper()
	moveAndLink(t, filepath.Dir(path), filepath.Join(t.TempDir(), "moved"))
}

func moveAndLink(t *testing.T, path, target string) {
	t.Helper()
	if err := os.Rename(path, target); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}

// roadmap: F3.7b-AC3
func TestReadArtifactNeverReturnsBytesChangedAfterTheCheck(t *testing.T) {
	const content = "original bytes"
	for name, changed := range map[string]string{"same size": "tampered bytes", "shorter": "cut", "longer": content + " and more"} {
		t.Run(name, func(t *testing.T) {
			s, a, run := newArtifacts(t, 0, 0)
			res := store1(t, a, content)
			path := filepath.Join(artifactDir(s, run), res.SHA256)
			s.afterVerify = func() {
				if err := os.WriteFile(path, []byte(changed), fileMode); err != nil {
					t.Error(err)
				}
			}
			data, state, err := s.ReadArtifact(run, res.ID, res.Size)
			if err != nil {
				t.Fatal(err)
			}
			// Appended bytes are never read, so the recorded ones are still served.
			if name == "longer" && (state != ArtifactAvailable || string(data) != content) {
				t.Fatalf("data=%q state=%q", data, state)
			}
			if name != "longer" && (state != ArtifactCorrupt || data != nil) {
				t.Fatalf("data=%q state=%q", data, state)
			}
		})
	}
}

// The file has the recorded size and hash, so only the cap refuses it.
//
// roadmap: F3.7b-AC3
func TestReadArtifactRefusesAFileAboveTheSizeCap(t *testing.T) {
	s, a, run := newArtifacts(t, 0, 0)
	store1(t, a, "creates artifacts/")
	const size = MaxArtifactBytes + 1
	h := sha256.New()
	if _, err := io.CopyN(h, zeros{}, size); err != nil {
		t.Fatal(err)
	}
	hexSum := hex.EncodeToString(h.Sum(nil))
	path := filepath.Join(artifactDir(s, run), hexSum)
	if err := errors.Join(os.WriteFile(path, nil, fileMode), os.Truncate(path, size)); err != nil {
		t.Fatal(err)
	}
	data, state, err := s.ReadArtifact(run, ArtifactID(hexSum), size)
	if data != nil || state != ArtifactCorrupt || err != nil {
		t.Fatalf("%d bytes, state=%q err=%v", len(data), state, err)
	}
}

// zeros is an endless stream of zero bytes.
type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}
