package typesafe

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// Free-form content belongs to the caller. Decoding it must not impose
// float64's precision or range, or accept a valid prefix of an invalid body.
func decodeJSON(data []byte, out any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(out); err != nil {
		return err
	}
	var extra json.RawMessage
	err := decoder.Decode(&extra)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil {
		return errors.New("unexpected JSON value after the first value")
	}
	return err
}

// A proxy may return JSON without a content type, or replace it with text.
// Both error reporting and debug logging preserve the complete body.
func parseBody(raw []byte) any {
	if len(raw) == 0 {
		return nil
	}
	var value any
	if err := decodeJSON(raw, &value); err == nil {
		return value
	}
	return string(raw)
}
