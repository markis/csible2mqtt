package decoder

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// JSON payload decoding errors.
var (
	ErrEmptyPayload   = errors.New("empty payload")
	ErrInvalidJSON    = errors.New("invalid JSON payload")
	ErrEmptyJSONValue = errors.New("empty JSON value")
	ErrNullJSONValue  = errors.New("null JSON value")
	ErrNoJSONValues   = errors.New("payload object has no decodable values")
	ErrJSONDelimiter  = errors.New("unexpected JSON delimiter")
	ErrJSONObjectKey  = errors.New("unexpected JSON object key")
)

// valueKind classifies a decoded JSON value from a device payload.
type valueKind int

// Decoded JSON value kinds.
const (
	valueInt valueKind = iota + 1
	// valueBytes holds JSON strings (as raw bytes) and byte arrays.
	valueBytes
	// valueArray holds JSON arrays.
	valueArray
	// valueObject holds JSON objects (key/value pairs).
	valueObject
)

// value is a decoded JSON value from a device payload. It mirrors the
// decoding rules of CsBlePacketTransport::TryDecodeJsonValue: numbers and
// booleans become integers (with uint32 wraparound preserved), strings
// become byte arrays, and arrays/objects keep their structure.
type value struct {
	kind   valueKind
	intVal int32
	bytes  []byte
	array  []value
	object map[string]value
}

// isArrayOfInt reports whether the value is an array of integers.
func (v value) isArrayOfInt() bool {
	if v.kind != valueArray {
		return false
	}
	for _, item := range v.array {
		if item.kind != valueInt {
			return false
		}
	}
	return true
}

// intArray returns the value as an int32 slice.
func (v value) intArray() []int32 {
	result := make([]int32, 0, len(v.array))
	for _, item := range v.array {
		if item.kind == valueInt {
			result = append(result, item.intVal)
		}
	}
	return result
}

// change is a single decoded key/value pair from a device payload.
type change struct {
	key   string
	value value
}

// decodePayload decodes a reassembled UTF-8 JSON payload into changes. The
// payload must be a JSON object; each key becomes a change, in payload
// order (key order matters: for example firmware version arrives before
// salt values that scale by it). Values follow the CsBlePacketTransport
// decoding rules described on value.
func decodePayload(payload []byte) ([]change, error) {
	if len(payload) == 0 {
		return nil, ErrEmptyPayload
	}

	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.UseNumber()

	// Expect the opening object brace.
	if err := expectObjectStart(decoder); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidJSON, err)
	}

	changes := make([]change, 0, 8)
	for decoder.More() {
		next, skipped, err := decodeObjectField(decoder)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidJSON, err)
		}
		if skipped {
			continue
		}
		changes = append(changes, *next)
	}

	if len(changes) == 0 {
		return nil, ErrNoJSONValues
	}
	return changes, nil
}

// expectObjectStart consumes the opening brace of the payload object.
func expectObjectStart(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return fmt.Errorf("failed to read object start: %w", err)
	}
	delim, ok := token.(json.Delim)
	if !ok || delim != '{' {
		return fmt.Errorf("%w: got %v", ErrJSONDelimiter, token)
	}
	return nil
}

// decodeObjectField decodes one key/value pair of the payload object. It
// reports skipped=true when the value could not be decoded and should be
// ignored, mirroring the C++ per-value error handling.
func decodeObjectField(decoder *json.Decoder) (*change, bool, error) {
	keyToken, err := decoder.Token()
	if err != nil {
		return nil, false, fmt.Errorf("failed to read object key: %w", err)
	}
	key, ok := keyToken.(string)
	if !ok {
		return nil, false, fmt.Errorf("%w: got %v", ErrJSONObjectKey, keyToken)
	}

	var raw json.RawMessage
	if err := decoder.Decode(&raw); err != nil {
		return nil, false, fmt.Errorf("failed to read value for key %s: %w", key, err)
	}

	v, valueErr := decodeJSONValue(raw)
	if valueErr != nil {
		// Undecodable values (like null) are skipped, mirroring the C++
		// TryDecodeJsonValue behavior of reporting failure for the value.
		return nil, true, nil //nolint:nilerr // skipping undecodable values is intended
	}
	return &change{key: key, value: v}, false, nil
}

// decodeJSONValue decodes a raw JSON value into a protocol value.
func decodeJSONValue(raw json.RawMessage) (value, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return value{}, ErrEmptyJSONValue
	}

	switch trimmed[0] {
	case 't', 'f', '"':
		return decodeJSONScalar(trimmed)
	case '[', '{':
		return decodeJSONContainer(trimmed)
	case 'n':
		return value{}, ErrNullJSONValue
	default:
		return decodeJSONNumber(trimmed)
	}
}

// decodeJSONScalar decodes a boolean or string JSON value.
func decodeJSONScalar(trimmed []byte) (value, error) {
	switch trimmed[0] {
	case 't', 'f': // true/false
		var b bool
		if err := json.Unmarshal(trimmed, &b); err != nil {
			return value{}, fmt.Errorf("failed to decode bool: %w", err)
		}
		v := value{kind: valueInt}
		if b {
			v.intVal = 1
		}
		return v, nil

	default: // '"': string -> byte array
		var s string
		if err := json.Unmarshal(trimmed, &s); err != nil {
			return value{}, fmt.Errorf("failed to decode string: %w", err)
		}
		return value{kind: valueBytes, bytes: []byte(s)}, nil
	}
}

// decodeJSONContainer decodes an array or object JSON value.
func decodeJSONContainer(trimmed []byte) (value, error) {
	switch trimmed[0] {
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(trimmed, &items); err != nil {
			return value{}, fmt.Errorf("failed to decode array: %w", err)
		}
		v := value{kind: valueArray, array: make([]value, 0, len(items))}
		for _, item := range items {
			child, err := decodeJSONValue(item)
			if err != nil {
				return value{}, fmt.Errorf("failed to decode array item: %w", err)
			}
			v.array = append(v.array, child)
		}
		return v, nil

	default: // '{': object
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &fields); err != nil {
			return value{}, fmt.Errorf("failed to decode object: %w", err)
		}
		v := value{kind: valueObject, object: make(map[string]value, len(fields))}
		for key, rawVal := range fields {
			child, err := decodeJSONValue(rawVal)
			if err != nil {
				return value{}, fmt.Errorf("failed to decode object field %s: %w", key, err)
			}
			v.object[key] = child
		}
		return v, nil
	}
}

// decodeJSONNumber converts a JSON number to an int32 following the C++
// decoding rules: values in (INT32_MAX, UINT32_MAX] wrap through uint32 to
// preserve the device's unsigned counters. Non-integer numbers truncate
// like cJSON's valueint.
func decodeJSONNumber(trimmed []byte) (value, error) {
	var num json.Number
	if err := json.Unmarshal(trimmed, &num); err != nil {
		return value{}, fmt.Errorf("failed to decode number: %w", err)
	}

	f, err := num.Float64()
	if err != nil {
		return value{}, fmt.Errorf("failed to parse number: %w", err)
	}

	const maxInt32 = 2147483647.0
	const maxUint32 = 4294967295.0

	if f > maxInt32 && f <= maxUint32 {
		return value{kind: valueInt, intVal: int32(uint32(f))}, nil //nolint:gosec // protocol-defined wraparound
	}

	i, err := num.Int64()
	if err != nil {
		// Non-integer numbers truncate toward zero, like cJSON's valueint.
		return value{kind: valueInt, intVal: int32(f)}, nil //nolint:nilerr // protocol-defined truncation
	}
	return value{kind: valueInt, intVal: int32(i)}, nil //nolint:gosec // protocol-defined narrowing
}
