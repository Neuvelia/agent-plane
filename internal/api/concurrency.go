package api

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"strconv"
)

// concurrencyField is the raw max_concurrency of a POST /runs body. It keeps
// the JSON text so startRun can check it after the graph fields, in the order
// ADR-0064 decision 2 fixes, instead of failing the whole body on decode.
type concurrencyField []byte

// UnmarshalJSON keeps a copy of the value's JSON text, null included.
func (f *concurrencyField) UnmarshalJSON(data []byte) error {
	*f = append((*f)[:0], data...)
	return nil
}

// concurrencyRefusal is a refused max_concurrency: HTTP status, reason code
// and message.
type concurrencyRefusal struct {
	status        int
	code, message string
}

// check returns the per-run value the request chose, or zero for the default
// when the field is absent or null. A non-integer or a value below 1 is 400
// bad_request; one above limit is 422 max_concurrency_above_limit.
func (f concurrencyField) check(limit int) (int, *concurrencyRefusal) {
	if len(f) == 0 || bytes.Equal(f, []byte("null")) {
		return 0, nil
	}
	// The body decoder already checked the JSON syntax, so f is one JSON value
	// without surrounding space; only a plain integer literal parses. A float
	// literal (2.0, 1e3) is not an integer. An integer literal too large for int
	// is still an integer: it is out of range, below 1 or above the limit.
	value, err := strconv.Atoi(string(f))
	switch {
	case errors.Is(err, strconv.ErrRange) && f[0] == '-':
		return 0, belowOne()
	case errors.Is(err, strconv.ErrRange):
		return 0, aboveLimit(limit)
	case err != nil:
		return 0, &concurrencyRefusal{http.StatusBadRequest, "bad_request", "max_concurrency must be an integer"}
	case value < 1:
		return 0, belowOne()
	case value > limit:
		return 0, aboveLimit(limit)
	}
	return value, nil
}

func belowOne() *concurrencyRefusal {
	return &concurrencyRefusal{http.StatusBadRequest, "bad_request", "max_concurrency must be at least 1"}
}

func aboveLimit(limit int) *concurrencyRefusal {
	message := fmt.Sprintf("max_concurrency must be at most %d (serve --max-concurrency)", limit)
	return &concurrencyRefusal{http.StatusUnprocessableEntity, "max_concurrency_above_limit", message}
}
