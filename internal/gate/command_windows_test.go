//go:build windows

package gate

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Neuvelia/tarmind/internal/domain/graph"
)

func TestWindowsCommandGateComparesInProcess(t *testing.T) {
	big := bytes.Repeat([]byte("0123456789abcdef"), compareChunk/16*3+5)
	bigTail := append([]byte(nil), big...)
	bigTail[len(bigTail)-1] ^= 1
	cases := []struct {
		name        string
		left, right []byte
		match       bool
	}{
		{"equal", []byte("same\n"), []byte("same\n"), true},
		{"same size different content", []byte("left\n"), []byte("rite\n"), false},
		{"different sizes", []byte("a"), []byte("ab"), false},
		{"both empty", nil, nil, true},
		{"one empty", nil, []byte("x"), false},
		{"multi-chunk equal", big, big, true},
		{"multi-chunk differs in last byte", big, bigTail, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n := diffNode(t)
			cwd := n.Config["cwd"].(string)
			for k, v := range map[string][]byte{"left": tc.left, "right": tc.right} {
				if err := os.WriteFile(filepath.Join(cwd, k), v, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			p, err := evaluate(t, n, paths())
			if p == nil || (err == nil) != tc.match {
				t.Fatalf("%+v %v", p, err)
			}
			ev := p.Evidence[0]
			wantReason, wantExit := "files differ", 1
			if tc.match {
				wantReason, wantExit = "files match", 0
			}
			if p.Reason != wantReason || ev.Source != "command" || ev.ExitCode == nil || *ev.ExitCode != wantExit || len(ev.Stdout)+len(ev.Stderr) != 0 {
				t.Fatalf("%+v", p)
			}
		})
	}
}

func TestWindowsCommandGateRejectsNonRegularOperand(t *testing.T) {
	n := diffNode(t)
	cwd := n.Config["cwd"].(string)
	if err := os.Mkdir(filepath.Join(cwd, "left"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, "right"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if p, err := evaluate(t, n, paths()); err == nil || p != nil {
		t.Fatalf("%+v %v", p, err)
	}
}

// cancelAfterFirstRead cancels the context once the first chunk was served.
type cancelAfterFirstRead struct {
	r      io.Reader
	cancel context.CancelFunc
}

func (c *cancelAfterFirstRead) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.cancel()
	return n, err
}

func TestWindowsCompareCancellationIsErrorNotVerdict(t *testing.T) {
	data := bytes.Repeat([]byte("x"), 10*compareChunk)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	l := &cancelAfterFirstRead{r: bytes.NewReader(data), cancel: cancel}
	if exit, err := compareReaders(ctx, l, bytes.NewReader(data), compareChunk); !errors.Is(err, context.Canceled) || exit != 0 {
		t.Fatalf("exit %d err %v", exit, err)
	}
}

func TestWindowsCompareReadFailureIsError(t *testing.T) {
	boom := errors.New("boom")
	if _, err := compareReaders(context.Background(), io.MultiReader(bytes.NewReader([]byte("a")), errReader{boom}), bytes.NewReader([]byte("a")), 8); !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
}

type errReader struct{ err error }

func (e errReader) Read([]byte) (int, error) { return 0, e.err }

// makeJunction creates an NTFS junction (no privilege needed) and removes the
// link itself, never its target, when the test ends.
func makeJunction(t *testing.T, link, target string) {
	t.Helper()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Skipf("cannot create junction: %v: %s", err, out)
	}
	t.Cleanup(func() { _ = os.Remove(link) })
}

func TestWindowsCommandGateRejectsJunctionOperand(t *testing.T) {
	n := diffNode(t)
	cwd := n.Config["cwd"].(string)
	outside := t.TempDir()
	for _, name := range []string{"f", "right"} {
		if err := os.WriteFile(filepath.Join(outside, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(cwd, "right"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	makeJunction(t, filepath.Join(cwd, "j"), outside)
	in := map[string]graph.Value{"left": graph.NewStringValue("j/f"), "right": graph.NewStringValue("right")}
	if p, err := evaluate(t, n, in); err == nil || p != nil || !strings.Contains(err.Error(), "reparse points") {
		t.Fatalf("%+v %v", p, err)
	}
}

func TestWindowsCommandGateRejectsJunctionCwd(t *testing.T) {
	n := diffNode(t)
	real := t.TempDir()
	for _, name := range []string{"left", "right"} {
		if err := os.WriteFile(filepath.Join(real, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// A canonical parent isolates the junction as the only reason to reject.
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(parent, "cwdlink")
	makeJunction(t, link, real)
	n.Config["cwd"] = link
	if p, err := evaluate(t, n, paths()); err == nil || p != nil || !strings.Contains(err.Error(), "reparse points") {
		t.Fatalf("%+v %v", p, err)
	}
}
