package store

import (
	"errors"
	"io"
	"sync/atomic"

	"github.com/Neuvelia/tarmind/internal/domain/events"
	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

// DeferredWriter appends to a reopened run and changes nothing until its first
// event: a caller that refuses the resume after building it leaves the log
// byte-identical, a torn final line included (F3.3 FR2). Like Writer, it takes
// Append calls one at a time.
type DeferredWriter struct {
	reopening *Reopening
	// writer is set by the first Append; KeepValue may run beside later ones.
	writer atomic.Pointer[Writer]
	// err latches a first Append that could not proceed.
	err error
	// processes is handed to the writer; nil without a process record.
	processes *ProcessRecord
}

// DeferredWriter returns a writer that calls Proceed on its first Append. It
// owns the reopened run from then on: close it, not only the Reopening.
func (r *Reopening) DeferredWriter() *DeferredWriter {
	return &DeferredWriter{reopening: r}
}

// Append writes e. The first call proceeds, after checking that e continues the
// log as run_resumed. A failure releases the run lock and latches.
func (d *DeferredWriter) Append(e events.Event) error {
	if w := d.writer.Load(); w != nil {
		return w.Append(e)
	}
	if d.err != nil {
		return d.err
	}
	w, err := d.proceed(e)
	if err != nil {
		d.err = errors.Join(err, d.reopening.Close())
		return d.err
	}
	w.processes = d.processes
	d.writer.Store(w)
	return w.Append(e)
}

func (d *DeferredWriter) proceed(first events.Event) (*Writer, error) {
	if err := checkContinues(d.reopening.Record.Summary, false, first); err != nil {
		return nil, err
	}
	return d.reopening.Proceed()
}

// RecordProcesses is Writer.RecordProcesses. Call it before the first Append;
// the record is not touched until then.
func (d *DeferredWriter) RecordProcesses(warnings io.Writer) {
	if !recordsProcesses || d.writer.Load() != nil || d.err != nil {
		return
	}
	d.processes = newProcessRecord(warnings)
}

// Processes is the record RecordProcesses switched on; nil without one.
func (d *DeferredWriter) Processes() *ProcessRecord { return d.processes }

// KeepValue is Writer.KeepValue; before the first Append it is an error.
func (d *DeferredWriter) KeepValue(value graph.Value) (string, error) {
	w := d.writer.Load()
	if w == nil {
		return "", errors.New("no event has been appended to the reopened run")
	}
	return w.KeepValue(value)
}

// Close closes the writer, or without an Append releases the lock and leaves
// the log as it was. Like Writer.Close it then gives the line of the process
// record time to appear.
func (d *DeferredWriter) Close() error {
	if w := d.writer.Load(); w != nil {
		return w.Close()
	}
	err := d.reopening.Close()
	d.processes.awaitNotice() // without the run lock
	return err
}
