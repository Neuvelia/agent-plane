package main

import (
	"errors"
	"io"
)

// keepCheckOutputNotice states, once per run or server start, what
// --keep-check-output stores (F3.5a requirement 1, ADR-0099).
const keepCheckOutputNotice = "tarmind: --keep-check-output stores the complete stdout and stderr of test_command checks in the run store; only --redact-env and secret-reference values are masked\n"

// errKeepCheckOutputWithoutStore refuses the flag where the output has nowhere
// to live.
var errKeepCheckOutputWithoutStore = errors.New("--keep-check-output requires --store-dir")

// announceKeepCheckOutput prints the notice once when the flag is on.
func announceKeepCheckOutput(enabled bool, stderr io.Writer) {
	if enabled {
		_, _ = io.WriteString(stderr, keepCheckOutputNotice)
	}
}
