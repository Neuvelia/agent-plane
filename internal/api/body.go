package api

import (
	"encoding/json"
	"errors"
	"io"
)

var errTrailingData = errors.New("data after the JSON value")

// decodeSingleJSON decodes the one JSON value body holds into v, rejecting
// unknown fields. Only whitespace may follow the value: a request that says more
// than its handler read is refused whole. Every reader of a request body goes
// through it. Decoder.More is not used for the check, because it reports no
// further value before a stray "}" or "]".
func decodeSingleJSON(body io.Reader, v any) error {
	d := json.NewDecoder(body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	switch _, err := d.Token(); {
	case err == nil:
		return errTrailingData
	case errors.Is(err, io.EOF):
		return nil
	default:
		return err // malformed trailing data, or the body cap was reached
	}
}
