package typesafe

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// decodeJSON decodes exactly one JSON value into out. Numbers in free-form
// content stay [json.Number], so that decoding it does not impose float64's
// precision or range.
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

// parseBody decodes a JSON body and returns any other body as text. The bytes
// decide, because a proxy may return JSON without a content type.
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
