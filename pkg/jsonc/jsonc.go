// Package jsonc reads JSON with // and /* */ comments and trailing commas,
// the format of the applications' configuration files.
package jsonc

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/tidwall/jsonc"
)

// Unmarshal is json.Unmarshal for JSON with comments. Its errors name the line.
func Unmarshal(data []byte, v any) error {
	return withLine(data, json.Unmarshal(jsonc.ToJSON(data), v))
}

// UnmarshalStrict also refuses names that v does not have.
func UnmarshalStrict(data []byte, v any) error {
	// The decoder stops at the end of the first value; this reads to the end.
	var all json.RawMessage
	if err := Unmarshal(data, &all); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(jsonc.ToJSON(data)))
	decoder.DisallowUnknownFields()
	return withLine(data, decoder.Decode(v))
}

func withLine(data []byte, err error) error {
	var syntaxError *json.SyntaxError
	var typeError *json.UnmarshalTypeError
	var offset int64
	switch {
	case errors.As(err, &syntaxError):
		offset = syntaxError.Offset
	case errors.As(err, &typeError):
		offset = typeError.Offset
	default:
		return err
	}
	// Comments are replaced by spaces, so offsets are those in the file.
	offset = max(0, min(offset, int64(len(data))))
	return fmt.Errorf("line %d: %w", 1+bytes.Count(data[:offset], []byte("\n")), err)
}
