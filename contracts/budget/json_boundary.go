package budget

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
)

// visits every member, repeats included: encoding/json would keep only the last
func scanObject(data []byte, visit func(key string, raw json.RawMessage) error) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return errors.New("not a JSON object")
	}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return err
		}
		key, _ := tok.(string) // a non-string key is a syntax error from Token
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return err
		}
		if err := visit(key, raw); err != nil {
			return err
		}
	}
	if _, err := dec.Token(); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("unexpected data after the JSON value")
	}
	return nil
}

// Exact keys, once, no null: encoding/json would fold another spelling onto a checked field.
func decodeObject(data []byte, allowed ...string) (map[string]json.RawMessage, error) {
	obj := map[string]json.RawMessage{}
	err := scanObject(data, func(key string, raw json.RawMessage) error {
		if !slices.Contains(allowed, key) {
			return fmt.Errorf("unknown field %q (want %s)", key, strings.Join(allowed, ", "))
		}
		if _, dup := obj[key]; dup {
			return fmt.Errorf("duplicate field %q", key)
		}
		if isJSONNull(raw) {
			return fmt.Errorf("%s must not be null", key)
		}
		obj[key] = raw
		return nil
	})
	if err != nil {
		return nil, err
	}
	return obj, nil
}

// RejectNullField: the budget member may appear once and not as null, which *Spec reads as no budget.
func RejectNullField(data []byte, key string) error {
	if isJSONNull(data) {
		return nil // encoding/json leaves a container untouched by null
	}
	seen := false
	return scanObject(data, func(name string, raw json.RawMessage) error {
		if !strings.EqualFold(name, key) {
			return nil // other members keep the container's own decoding rules
		}
		if seen {
			return fmt.Errorf("%s is given more than once", key)
		}
		seen = true
		if isJSONNull(raw) {
			return fmt.Errorf("%s must not be null: give tokens and/or money, or omit the key", key)
		}
		return nil
	})
}

func isJSONNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }

// strictUnmarshal rejects unknown fields and trailing data.
func strictUnmarshal(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("unexpected data after the JSON value")
	}
	return nil
}
