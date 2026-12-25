package api

import (
	"encoding/json"

	"agentplane/internal/store"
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

// streamError is the data of the error event that ends the stream of a run
// that will not finish; nil for any other run.
func streamError(live *LiveRun) []byte {
	var data map[string]string
	switch {
	case live.Err() != "":
		data = map[string]string{"message": "the run was stopped because it could not be stored"}
	case live.Stopped() != "":
		data = map[string]string{"code": "resume_stopped", "message": live.Stopped()}
	default:
		return nil
	}
	body, _ := json.Marshal(data) // a map of strings always marshals
	return body
}
