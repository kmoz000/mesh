package calibration

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
)

// Run reads one complete campaign and emits independent directional decisions.
func Run(input io.Reader, output io.Writer) error {
	const maxBytes = 4 << 20
	b, err := io.ReadAll(io.LimitReader(input, maxBytes+1))
	if err != nil {
		return err
	}
	if len(b) > maxBytes {
		return errors.New("calibration input exceeds 4 MiB")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var c Campaign
	if err = dec.Decode(&c); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("trailing campaign data")
	}
	r, err := Evaluate(c)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(output)
	enc.SetIndent("", "  ")
	return enc.Encode(r)
}
