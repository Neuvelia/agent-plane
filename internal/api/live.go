package api

import (
	"encoding/json"

	"github.com/Neuvelia/tarmind/internal/store"
)

// What the routes that read runs add from the runs this server executes.

// StoppedError reports a resume that appended to the run and then started no
// node: the run stays interrupted, and Message says why.
type StoppedError struct{ Message string }

func (e *StoppedError) Error() string { return e.Message }

// describeLive adds to a stored summary what only the live run knows.
func describeLive(summary *store.Summary, live *LiveRun) {
	switch msg, stopped := live.Err(), live.Stopped(); {
	case msg != "":
		summary.Error = "run stopped: could not be stored (" + msg + ")"
	case stopped != "":
		summary.Error = stopped
	case !live.Finished():
		summary.Status = "running"
	}
}

// streamFailure is the payload of the error event of a run stream.
type streamFailure struct {
	Code    string `json:"code,omitempty"`
	Message string `json:"message"`
}

// streamError is the data of the error event that ends the stream of a run
// that will not finish; nil for any other run.
func streamError(live *LiveRun) []byte {
	var data streamFailure
	switch {
	case live.Err() != "":
		data = streamFailure{Message: "the run was stopped because it could not be stored"}
	case live.Stopped() != "":
		data = streamFailure{Code: "resume_stopped", Message: live.Stopped()}
	default:
		return nil
	}
	body, _ := json.Marshal(data) // two strings always marshal
	return body
}
