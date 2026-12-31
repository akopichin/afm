// Package jsonstrict holds transport-level primitives for strictly decoding a model's JSON answer.
// It knows no domain schema and is not a general JSON repair library.
package jsonstrict

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

var ErrMarkdownFence = errors.New("result is wrapped in a markdown code fence; expected bare JSON")

var ErrTooLarge = errors.New("result exceeds byte limit")

var ErrTrailingContent = errors.New("trailing content after JSON document")

var ErrDuplicateKey = errors.New("duplicate key in the same JSON object")

// EnforceMaxBytes must be called on the full, untrimmed input before any parsing.
func EnforceMaxBytes(raw []byte, maxBytes int) error {
	if len(raw) > maxBytes {
		return fmt.Errorf("%w: %d byte limit (got %d)", ErrTooLarge, maxBytes, len(raw))
	}
	return nil
}

// RejectFence must be called before any repair: a fence must never be stripped silently.
func RejectFence(trimmed []byte) error {
	if bytes.HasPrefix(trimmed, []byte("```")) {
		return ErrMarkdownFence
	}
	return nil
}

// DecodeDisallowUnknown decodes exactly one JSON document and rejects unknown fields.
func DecodeDisallowUnknown(raw []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		kind := Classify(err)
		if kind == RefusalIssue {
			kind = StructureIssue
		}
		return NewIssue(kind, fmt.Errorf("parse JSON: %w", err))
	}
	if _, err := dec.Token(); err != io.EOF {
		return ErrTrailingContent
	}
	return nil
}

// DecodeNoDuplicates rejects a key repeated within one object at any depth.
func DecodeNoDuplicates(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	return checkDuplicateValue(dec)
}

func checkDuplicateValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil // scalar — nothing to check inside it
	}

	switch delim {
	case '{':
		seen := make(map[string]struct{})
		for dec.More() {
			keyTok, err := dec.Token()
			if err != nil {
				return err
			}
			key, _ := keyTok.(string)
			if _, dup := seen[key]; dup {
				return fmt.Errorf("%w: key %q appears more than once", ErrDuplicateKey, key)
			}
			seen[key] = struct{}{}
			if err := checkDuplicateValue(dec); err != nil {
				return err
			}
		}
		_, err := dec.Token() // closing '}'
		return err
	case '[':
		for dec.More() {
			if err := checkDuplicateValue(dec); err != nil {
				return err
			}
		}
		_, err := dec.Token() // closing ']'
		return err
	}
	return nil
}

// RepairRawNewlines escapes raw control bytes inside string literals only: models paste multi-line quotes unescaped.
func RepairRawNewlines(data []byte) ([]byte, bool) {
	const hexdigits = "0123456789abcdef"
	out := make([]byte, 0, len(data)+8)
	inString := false
	escaped := false
	changed := false
	for _, b := range data {
		if inString {
			if escaped {
				out = append(out, b)
				escaped = false
				continue
			}
			switch {
			case b == '\\':
				escaped = true
			case b == '"':
				inString = false
			case b < 0x20:
				switch b {
				case '\n':
					out = append(out, '\\', 'n')
				case '\r':
					out = append(out, '\\', 'r')
				case '\t':
					out = append(out, '\\', 't')
				default:
					out = append(out, '\\', 'u', '0', '0', hexdigits[b>>4], hexdigits[b&0xf])
				}
				changed = true
				continue
			default:
			}
			out = append(out, b)
			continue
		}
		if b == '"' {
			inString = true
		}
		out = append(out, b)
	}
	if !changed {
		return data, false
	}
	return out, true
}
