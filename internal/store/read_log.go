package store

import (
	"bytes"
	"errors"
	"fmt"
	"io"
)

// logChunk is the first read from the end of the log; each further one doubles,
// so a long torn line is not copied over and over.
const logChunk = 64 << 10

// readableLog returns the log as it stands now: its complete lines, then the
// final line without a newline, if any. size is the current length of log.
//
// A complete line never changes, but Reopening.Proceed removes a torn one and
// the resumed run writes in its place. Reading on over that spot would join the
// torn bytes to the middle of a new line. So the end of the complete lines is
// found first, and the torn line comes from memory: it holds no newline, so it
// can never become an event.
func readableLog(log io.ReaderAt, size int64) (io.Reader, error) {
	var torn []byte
	length := int64(logChunk)
	for end := size; end > 0; length *= 2 {
		start := max(end-length, 0)
		chunk := make([]byte, end-start)
		n, err := log.ReadAt(chunk, start)
		// io.EOF: the torn line was removed after size was taken.
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("read event log: %w", err)
		}
		chunk = chunk[:n]
		newline := bytes.LastIndexByte(chunk, '\n')
		torn = append(chunk[newline+1:], torn...)
		if newline >= 0 {
			complete := io.NewSectionReader(log, 0, start+int64(newline)+1)
			return io.MultiReader(complete, bytes.NewReader(torn)), nil
		}
		end = start
	}
	return bytes.NewReader(torn), nil
}
