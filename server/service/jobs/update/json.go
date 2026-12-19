package update

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// JSON helpers for strict object decoding. The protocol requires exact keys and
// strict scalar types; these helpers mirror v11 UpdateManifestVerifier's
// decodeObject/assertExactKeys and the scalar validation, returning an error the
// caller maps onto the appropriate machine code.

// decodeObject unmarshals bytes into a JSON object. A non-object (array,
// scalar, null) is an error. Unknown/duplicate keys are surfaced by the
// caller's exact-key check.
func decodeObject(b []byte) (map[string]json.RawMessage, error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(b, &obj); err != nil {
		return nil, err
	}
	if obj == nil {
		return nil, fmt.Errorf("not an object")
	}
	return obj, nil
}

// assertExactKeys returns an error when obj contains any key outside allowed.
func assertExactKeys(obj map[string]json.RawMessage, allowed []string) error {
	allow := make(map[string]bool, len(allowed))
	for _, k := range allowed {
		allow[k] = true
	}
	for k := range obj {
		if !allow[k] {
			return fmt.Errorf("unknown field %q", k)
		}
	}
	return nil
}

// stringVal returns the JSON string value of raw, or "" when raw is missing,
// null or not a string.
func stringVal(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return ""
	}
	return s
}

// boolVal returns the JSON boolean value of raw and whether raw was a boolean.
func boolVal(raw json.RawMessage) (bool, bool) {
	if len(raw) == 0 {
		return false, false
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return false, false
	}
	return b, true
}

// intVal returns the JSON number value of raw and whether raw was an integer.
func intVal(raw json.RawMessage) (int64, bool) {
	if len(raw) == 0 {
		return 0, false
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err != nil {
		return 0, false
	}
	return n, true
}

// rawSlice returns the JSON array value of raw, or an error when raw is not an
// array.
func rawSlice(raw json.RawMessage) ([]json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("not an array")
	}
	var arr []json.RawMessage
	if err := json.Unmarshal(raw, &arr); err != nil {
		return nil, err
	}
	return arr, nil
}

// sha256Hex returns the lowercase hex SHA-256 of b.
func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
