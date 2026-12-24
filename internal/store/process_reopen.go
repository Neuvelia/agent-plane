package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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
		r.standAside(err)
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

// standAside ends recording for a runner that could not join or cannot number
// its entries. It never removes the record: ADR-0083 decision 1 allows that only
// when nothing of any segment may be left. A runner that did not get its line in
// tries a bare runner line, which reads as a runner that cannot be verified; if
// that fails too, the file is left as it is. It needs mu.
func (r *ProcessRecord) standAside(cause error) {
	reason := writeFailed
	if errors.Is(cause, errProcessRecordFull) {
		reason = sizeCap
	}
	if !r.begun {
		r.keep = true
		if r.write(processLine{Type: runnerLine}, maxProcessRecordBytes) != nil {
			r.leave(reason, cause)
			return
		}
	}
	r.stop(reason, cause)
}

// leave gives up a record this runner has no line in: nothing more is written to
// it, not even at the end of the run. It needs mu.
func (r *ProcessRecord) leave(reason incompleteReason, cause error) {
	if r.file != nil {
		_ = r.file.Close() // nothing of this runner is in it
		r.file = nil
	}
	r.stopped = reason
	r.notify(fmt.Sprintf("was left as it is (%s%s): it does not show this runner; processes started from now on will not be found after a crash, "+
		"and if this runner also loses its event log, a later resume cannot see that it is still running", reason, causeText(cause)))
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

// highestEntry is the highest entry number of the lines that decode, those the
// reader rejects included. A half-written line does not decode and names none;
// the reader drops it too.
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
