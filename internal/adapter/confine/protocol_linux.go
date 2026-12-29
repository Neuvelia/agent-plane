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

// The descriptors the runner passes to the helper. The granted directories
// follow, launch.Grants of them, the node's scratch directory first.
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
	statusExec     = "exec: "
	maxStatus      = 4096
)

// launch is the command the helper becomes. Env can hold secret values: it goes
// through the pipe only, never into argv, the helper's environment or an error.
// The texts are bytes because JSON strings cannot carry what is not UTF-8.
type launch struct {
	Path   []byte   `json:"path"`
	Args   [][]byte `json:"args"`
	Env    [][]byte `json:"env"`
	Grants int      `json:"grants"`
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
	if !filepath.IsAbs(string(l.Path)) || len(l.Args) == 0 || l.Grants < 1 {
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
	case !confined && status == "":
		return false, errors.New("the confinement helper ended without an answer")
	case !confined:
		return false, fmt.Errorf("the confinement helper refused: %s", strings.TrimSpace(status))
	case rest == "":
		return true, nil
	}
	return true, errors.New(strings.TrimSpace(rest))
}
