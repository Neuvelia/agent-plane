//go:build linux

package proctree

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func init() {
	extraModes["read-host"] = func([]string) {
		if _, err := ReadHost(); err != nil {
			fmt.Println("error", err)
		} else {
			fmt.Println("ok")
		}
		os.Exit(0)
	}
}

const (
	zeroOffsets    = "monotonic           0         0\nboottime            0         0\n"
	shiftedOffsets = "monotonic           0         0\nboottime       100000         0\n"
)

// timeNS builds the three time namespace files of a fake proc; an empty offsets
// leaves that file out, and children says whether the two namespaces are one.
func timeNS(t *testing.T, offsets string, children string) string {
	t.Helper()
	root := fakeProc(t, os.Getpid(), plainProcMount, nil)
	self := filepath.Join(root, strconv.Itoa(os.Getpid()))
	if offsets != "" {
		if err := os.WriteFile(filepath.Join(self, "timens_offsets"), []byte(offsets), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if children == "" {
		return root
	}
	ns := filepath.Join(self, "ns")
	own := filepath.Join(ns, "time")
	if err := os.MkdirAll(ns, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(own, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(ns, "time_for_children")
	var err error
	if children == "same" {
		err = os.Link(own, other)
	} else {
		err = os.WriteFile(other, nil, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestAShiftedTimeNamespaceIsNotComparable(t *testing.T) {
	for name, tc := range map[string]struct {
		offsets, children string
		wantErr           bool
	}{
		"no time namespaces":      {},
		"zero offsets":            {offsets: zeroOffsets, children: "same"},
		"clock by number":         {offsets: "1 0 0\n7 0 0\n", children: "same"},
		"monotonic only shifted":  {offsets: "monotonic 5 0\nboottime 0 0\n", children: "same"},
		"boot time shifted":       {offsets: shiftedOffsets, children: "same", wantErr: true},
		"shifted back":            {offsets: "boottime -5 0\n", children: "same", wantErr: true},
		"nanoseconds only":        {offsets: "boottime 0 1\n", children: "same", wantErr: true},
		"children elsewhere":      {offsets: zeroOffsets, children: "other", wantErr: true},
		"no boot time line":       {offsets: "monotonic 0 0\n", children: "same", wantErr: true},
		"malformed":               {offsets: "garbage\n", children: "same", wantErr: true},
		"offsets missing":         {children: "same", wantErr: true},
		"namespace links missing": {offsets: zeroOffsets, wantErr: true},
	} {
		if err := checkTimeNamespace(timeNS(t, tc.offsets, tc.children)); (err != nil) != tc.wantErr {
			t.Errorf("%s: error = %v; want error %v", name, err, tc.wantErr)
		}
	}
	unreadable := timeNS(t, "", "same")
	if err := os.Mkdir(filepath.Join(unreadable, "self", "timens_offsets"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := checkTimeNamespace(unreadable); err == nil {
		t.Error("an unreadable offsets file must be an error")
	}
}

// The real thing, where the host lets an unprivileged user make namespaces.
func TestHostCannotBeReadInAShiftedTimeNamespace(t *testing.T) {
	unshare := []string{"-r", "-T", "--fork", "--boottime", "100000"}
	if err := exec.Command("unshare", append(unshare, "true")...).Run(); err != nil {
		t.Skipf("cannot make a time namespace here: %v", err)
	}
	helper := helperCmd("read-host")
	cmd := exec.Command("unshare", append(unshare, helper.Args...)...)
	cmd.Env = helper.Env
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.HasPrefix(string(out), "error process start times are shifted") {
		t.Fatalf("%q %v", out, err)
	}
}
