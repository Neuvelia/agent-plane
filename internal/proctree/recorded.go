package proctree

import "errors"

// ErrProofLost means that a recorded process group can no longer be proven to be
// the recorded one: its number may belong to another program now. Nothing more
// is signalled after it (ADR-0083 decision 5).
var ErrProofLost = errors.New("proctree: the process group can no longer be proven to be the recorded one")

// ErrRefused means that a recorded group is one that is never signalled, or that
// this cannot be ruled out. Nothing was sent.
var ErrRefused = errors.New("proctree: the process group may not be signalled")
