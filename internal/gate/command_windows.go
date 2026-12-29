//go:build windows

package gate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	rt "github.com/Neuvelia/tarmind/internal/runtime"
)

// compareChunk is the fixed read size; a file is never held in memory whole.
const compareChunk = 64 * 1024

// compareFiles compares the two preopened regular files in process: Windows
// has neither /usr/bin/diff nor /dev/fd/N. The result mirrors diff's exit
// code (0 equal, 1 different) with no stdout or stderr, because there is no
// diff text. ctx bounds the work between chunks.
func (Executor) compareFiles(ctx context.Context, _ config, left, right *os.File, _ rt.ExecutionObservation) (events.GateEvidence, error) {
	exit, err := compareReaders(ctx, left, right, compareChunk)
	if err != nil {
		return events.GateEvidence{}, err
	}
	return events.GateEvidence{Source: "command", ExitCode: &exit}, nil
}

// compareReaders returns 0 when both readers yield the same bytes and 1
// otherwise, reading chunk bytes at a time. Context cancellation between
// chunks and read failures are errors, never a verdict.
func compareReaders(ctx context.Context, l, r io.Reader, chunk int) (int, error) {
	if ls, rs := sizeOf(l), sizeOf(r); ls >= 0 && rs >= 0 && ls != rs {
		return 1, nil
	}
	lb, rb := make([]byte, chunk), make([]byte, chunk)
	for {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		same, done, err := compareChunks(l, r, lb, rb)
		if err != nil {
			return 0, err
		}
		if !same {
			return 1, nil
		}
		if done {
			return 0, nil
		}
	}
}

// compareChunks reads one chunk from each side. same reports equal content,
// done that both sides reached their end together.
func compareChunks(l, r io.Reader, lb, rb []byte) (same, done bool, err error) {
	ln, lerr := io.ReadFull(l, lb)
	rn, rerr := io.ReadFull(r, rb)
	for _, e := range []error{lerr, rerr} {
		if e != nil && !isEnd(e) {
			return false, false, fmt.Errorf("read comparison input: %w", pathCause(e))
		}
	}
	same = bytes.Equal(lb[:ln], rb[:rn]) && isEnd(lerr) == isEnd(rerr)
	return same, isEnd(lerr), nil
}

func isEnd(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF)
}

// sizeOf reports the size of an opened file, or -1 when unknown.
func sizeOf(r io.Reader) int64 {
	f, ok := r.(*os.File)
	if !ok {
		return -1
	}
	s, err := f.Stat()
	if err != nil {
		return -1
	}
	return s.Size()
}
