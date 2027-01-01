//go:build linux || darwin

package main

import (
	"os"
	"syscall"
	"testing"
)

// roadmap: F3.7b-AC5
func TestRunsArtifactFIFOOutputIsRefused(t *testing.T) {
	dir, id, _ := finishedArtifact(t, binaryContent)
	for name, prepare := range map[string]func(t *testing.T, output string){
		"fifo": func(t *testing.T, output string) {
			if err := syscall.Mkfifo(output, 0o600); err != nil {
				t.Fatal(err)
			}
		},
		// A link, so that a command that replaced it would leave the device alone.
		"link to a device": func(t *testing.T, output string) { symlink(t, os.DevNull, output) },
	} {
		t.Run(name, func(t *testing.T) {
			output := outputPath(t)
			prepare(t, output)
			assertNotAFile(t, dir, id, output, "not a regular file")
		})
	}
}

// The umask belongs to the whole process, so this test does not call
// t.Parallel: a sequential test runs while the parallel ones are paused.
//
// roadmap: F3.7b-AC6
func TestRunsArtifactOutputIsPrivateWhateverTheUmask(t *testing.T) {
	dir, id, _ := finishedArtifact(t, binaryContent)
	output := outputPath(t)
	old := syscall.Umask(0o277)
	t.Cleanup(func() { syscall.Umask(old) })
	if code, _, stderr := runArtifactCLI(t, dir, id, output); code != exitOK {
		t.Fatalf("code=%d stderr=%q", code, stderr)
	}
	if info, err := os.Stat(output); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", info.Mode(), err)
	}
}
