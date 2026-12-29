//go:build !windows

package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/Neuvelia/tarmind/internal/adapter/system"
	"github.com/Neuvelia/tarmind/internal/adapter/yamlgraph"
	"github.com/Neuvelia/tarmind/internal/domain/run"
	"github.com/Neuvelia/tarmind/internal/proctree"
	"github.com/Neuvelia/tarmind/internal/runtime"
	"github.com/Neuvelia/tarmind/internal/shell"
	"github.com/Neuvelia/tarmind/internal/testenv"
)

// firstLineOnly takes the runner line and then behaves like a full disk.
type firstLineOnly struct {
	*os.File
	written bool
}

func (f *firstLineOnly) Write(data []byte) (int, error) {
	if f.written {
		return 0, syscall.ENOSPC
	}
	f.written = true
	return f.File.Write(data)
}

// Recording never decides whether a node runs (ADR-0083 decision 2).
func TestRunKeepsStartingNodesWhenItsRecordCannotBeWritten(t *testing.T) {
	testenv.RequireExecutable(t, "/bin/sh")
	text := []byte(`schema_version: 0
id: unwritable-record
inputs: {}
nodes:
  a: {type: shell, config: {command: /bin/sh, args: [-c, "printf a"]}, outputs: {stdout: {type: string}}}
  b: {type: shell, inputs: {from: {type: string, required: true}}, config: {command: /bin/sh, args: [-c, "true"]}}
  c: {type: shell, config: {command: /bin/sh, args: [-c, "true"]}}
edges:
  - {from: a.outputs.stdout, to: b.inputs.from}
outputs: {}
`)
	def, err := yamlgraph.Parse(text)
	if err != nil {
		t.Fatal(err)
	}
	s, stderr := Store{Dir: t.TempDir()}, &lockedBuffer{}
	writer := recordingWriter(s, text, stderr)
	create := writer.processes.ops.create
	writer.processes.ops.create = func(path string) (processRecordFile, error) {
		file, err := create(path)
		if err != nil {
			return nil, err
		}
		return &firstLineOnly{File: file.(*os.File)}, nil
	}
	executor := shell.Executor{Recorder: func(node string) proctree.Recorder { return writer.Processes().Recorder(ProcessShell, node) }}
	result, err := runtime.Run(context.Background(), def, nil, executor, runtime.Options{
		GraphVersion: yamlgraph.Marshal, Clock: system.Clock{}, IDs: system.IDs{}, MaxConcurrency: 2, Persist: writer.Append,
	})
	closeWriter(t, writer)
	if err != nil || result.State != run.RunSucceeded || result.PersistError != nil {
		t.Fatalf("state %v, persist %v, err %v", result.State, result.PersistError, err)
	}
	r := &recordedRun{Writer: writer, t: t, store: s, stderr: stderr}
	r.requireOneWarning(string(writeFailed))
	// Every group was seen empty, so even a record that stopped early is removed.
	if _, err := os.Lstat(filepath.Join(s.Dir, string(result.RunID), processesFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("nothing is left to find, yet the record stays", err)
	}
}
