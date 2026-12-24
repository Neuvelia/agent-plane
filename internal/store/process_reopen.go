package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"slices"
)

// Continuing the record of a resumed run (ADR-0083 decision 7): the earlier
// segments stay as they are and this runner adds its own.

// continueIn adds this runner to the record in dir, or creates the record. The
// caller holds the run lock and has not yet written run_resumed. Like every
// method of the record it cannot fail the run.
func (r *ProcessRecord) continueIn(dir string) {
	if r == nil {
		return
	}
	data, info, err := r.ops.read(dir)
	if errors.Is(err, fs.ErrNotExist) {
		r.create(dir, dir)
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runID, r.path = filepath.Base(dir), filepath.Join(dir, processesFile)
	var segments []ProcessSegment
	if err == nil {
		segments = parseProcessRecord(terminated(data))
		r.size = int64(len(data))
		r.torn = len(data) > 0 && data[len(data)-1] != '\n'
		r.file, err = r.ops.appendTo(dir, info)
	}
	if err == nil {
		err = r.join(data, segments)
	}
	if err != nil {
		r.standAside(segments, err)
	}
	r.mark() // recording may have ended before there was a file
}

// join writes the runner line after the earlier segments. It needs mu.
func (r *ProcessRecord) join(data []byte, earlier []ProcessSegment) error {
	runner := r.ops.runner()
	r.keep = mayBeLeft(earlier, runner.BootID)
	if err := r.write(runner, maxProcessLineBytes); err != nil {
		return err
	}
	r.begun = true
	// Numbers rise over the whole file; announcements made before this record
	// was open were never written.
	highest := highestEntry(data)
	if highest > math.MaxUint64/2 {
		return errors.New("entry numbers are used up")
	}
	r.entries += highest
	return nil
}

// standAside ends recording for a runner that could not join. The file must not
// go on saying that the last runner of the run is the one before: a bare runner
// line reads as a runner that cannot be verified, and if even that cannot be
// written the record is removed, which reads as no record. It needs mu.
func (r *ProcessRecord) standAside(earlier []ProcessSegment, cause error) {
	reason := writeFailed
	if errors.Is(cause, errProcessRecordFull) {
		reason = sizeCap
	}
	unverifiable := slices.ContainsFunc(earlier, func(s ProcessSegment) bool { return s.Runner == nil })
	if !r.begun && !unverifiable && r.write(processLine{Type: runnerLine}, maxProcessRecordBytes) != nil {
		r.discard()
	}
	r.stop(reason, cause)
}

// discard removes a record a reader would still use, and lets go of the file. A
// symlink, another kind of file or an oversized one is refused by every reader
// and is left alone. It needs mu.
func (r *ProcessRecord) discard() {
	info, err := os.Lstat(r.path)
	if err == nil && info.Mode().IsRegular() && info.Size() <= maxProcessRecordBytes {
		_ = r.ops.remove(r.path) // nothing is left to try
	}
	if r.file != nil {
		_ = r.file.Close()
		r.file = nil
	}
}

// mayBeLeft reports whether an earlier segment may have left a process: one that
// misses lines, or one of this boot with an entry that is not settled. No process
// is looked at, so a process that ended by itself still keeps the file.
func mayBeLeft(segments []ProcessSegment, bootID string) bool {
	return slices.ContainsFunc(segments, func(s ProcessSegment) bool {
		if !s.Complete {
			return true
		}
		if bootID != "" && s.Runner.Host != nil && s.Runner.Host.BootID != bootID {
			return false // a reboot ended whatever it had started
		}
		return slices.ContainsFunc(s.Entries, func(e ProcessEntry) bool { return !e.Settled() })
	})
}

// highestEntry is the highest entry number any line names, whether or not the
// reader accepts the line.
func highestEntry(data []byte) (highest uint64) {
	for len(data) > 0 {
		text, rest, _ := bytes.Cut(data, []byte{'\n'})
		var line processLine
		// A line that does not decode keeps whatever fields did.
		_ = json.Unmarshal(text, &line)
		highest = max(highest, line.Entry)
		data = rest
	}
	return highest
}

// terminated is data as it reads once a torn last line has its newline.
func terminated(data []byte) []byte {
	if len(data) == 0 || data[len(data)-1] == '\n' {
		return data
	}
	return append(slices.Clone(data), '\n')
}

func readProcessRecord(dir string) ([]byte, os.FileInfo, error) {
	f, data, err := Store{}.openProcessFile(dir)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return data, info, err
}

func appendProcessRecord(dir string, read os.FileInfo) (processRecordFile, error) {
	f, _, err := openRecordToAppend(dir, read)
	if err != nil {
		return nil, err // not f: a nil *os.File in the interface would not be nil
	}
	return f, nil
}
