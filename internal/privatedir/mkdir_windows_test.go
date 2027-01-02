//go:build windows

package privatedir

import (
	"errors"
	"strings"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsARefusedOwnerSaysWhatToDo(t *testing.T) {
	err := withOwnerHint(windows.ERROR_INVALID_OWNER)
	if !errors.Is(err, windows.ERROR_INVALID_OWNER) || !strings.Contains(err.Error(), "create this directory yourself") {
		t.Errorf("refused owner: %v", err)
	}
	if err := withOwnerHint(nil); err != nil {
		t.Errorf("no failure: %v", err)
	}
	if err := withOwnerHint(windows.ERROR_ALREADY_EXISTS); err.Error() != windows.ERROR_ALREADY_EXISTS.Error() {
		t.Errorf("another failure: %v", err)
	}
}
