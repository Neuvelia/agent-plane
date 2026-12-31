package confine

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
)

// The helper's argv is exactly these two entries; everything else arrives over
// the launch pipe.
const (
	helperName     = "tarmind-confined-launch"
	helperProtocol = "v1"
)

// The descriptors the runner passes to the helper. With a write limit a closed
// directory and the granted ones follow, launch.Grants of them, the node's
// scratch directory first.
const (
	launchFD = 3 + iota
	statusFD
	closedFD
	firstGrantFD
)

// What the helper writes to the status pipe. The pipe closes when the command
// starts, so a status that holds only statusConfined means a started command.
const (
	statusConfined = "confined\n"
	// statusLocalhost stands before statusConfined when the command got a
	// localhost of its own.
	statusLocalhost = "localhost\n"
	statusExec      = "exec: "
	statusNetwork   = "network: " // starts a refusal of the network limit
	// statusCredentials starts a refusal of the credential limit.
	statusCredentials = "credentials: "
	maxStatus         = 4096
)

// launch is the command the helper becomes. Env can hold secret values: it goes
// through the pipe only, never into argv, the helper's environment or an error.
// The texts are bytes because JSON strings cannot carry what is not UTF-8.
type launch struct {
	Path   []byte   `json:"path"`
	Args   [][]byte `json:"args"`
	Env    [][]byte `json:"env"`
	Grants int      `json:"grants"`
	// Offline says that the helper was started in its own namespaces and has to
	// prove it and give up its capabilities there.
	Offline bool `json:"offline,omitempty"`
	// Localhost asks for the loopback of the new namespace to be brought up,
	// where the system allows it.
	Localhost bool `json:"localhost,omitempty"`
	// Credentials asks for the credential list of a HOME to be unreadable.
	Credentials *launchCredentials `json:"credentials,omitempty"`
	// Probe marks a probe. Without a Path it asks for the proof alone.
	Probe bool `json:"probe,omitempty"`
}

type launchCredentials struct {
	Home []byte `json:"home"`
}

func toBytes(texts []string) [][]byte {
	out := make([][]byte, len(texts))
	for i, text := range texts {
		out[i] = []byte(text)
	}
	return out
}

func toStrings(texts [][]byte) []string {
	out := make([]string, len(texts))
	for i, text := range texts {
		out[i] = string(text)
	}
	return out
}

func (l launch) validate() error {
	command := filepath.IsAbs(string(l.Path)) && len(l.Args) > 0
	limited := l.Grants > 0 || l.Offline
	if l.Grants < 0 || !limited || l.Localhost && !l.Offline || l.Credentials != nil && l.Grants == 0 || !command && !l.Probe || l.Probe && !l.Offline {
		return errors.New("incomplete launch request")
	}
	return nil
}

// readLaunch reads one complete request and refuses anything else.
func readLaunch(r io.Reader) (launch, error) {
	decoder := json.NewDecoder(r)
	decoder.DisallowUnknownFields()
	var request launch
	if err := decoder.Decode(&request); err != nil {
		return launch{}, errors.New("unreadable launch request")
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return launch{}, errors.New("unexpected data after the launch request")
	}
	return request, request.validate()
}

// parseStatus turns the closed status pipe into the outcome of the launch, as
// Await returns it.
func parseStatus(status string) (confined bool, err error) {
	rest, confined := strings.CutPrefix(status, statusConfined)
	switch {
	case strings.HasPrefix(status, statusNetwork):
		return false, networkRefusal{refusal{strings.TrimSpace(strings.TrimPrefix(status, statusNetwork))}}
	case strings.HasPrefix(status, statusCredentials):
		return false, credentialRefusal{refusal{strings.TrimSpace(strings.TrimPrefix(status, statusCredentials))}}
	case !confined && status == "":
		return false, errors.New("the confinement helper ended without an answer")
	case !confined:
		return false, fmt.Errorf("the confinement helper refused: %s", strings.TrimSpace(status))
	case rest == "":
		return true, nil
	}
	return true, errors.New(strings.TrimSpace(rest))
}

// refusal is a helper that could not apply or prove one element of the limits.
type refusal struct{ reason string }

func (r refusal) Error() string { return "the confinement helper refused: " + r.reason }

// networkRefusal is a helper that could not show that the command would have
// no network. Its Network method tells the runner which permission failed.
type networkRefusal struct{ refusal }

// Network reports that the network limit is what could not be applied.
func (networkRefusal) Network() bool { return true }

// credentialRefusal is a helper that could not keep the credential list
// unreadable.
type credentialRefusal struct{ refusal }

// Credentials reports that the credential limit is what could not be applied.
func (credentialRefusal) Credentials() bool { return true }
