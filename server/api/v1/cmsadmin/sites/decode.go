package sites

import (
	"encoding/json"
	"io"

	svcsites "github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sites"
	"github.com/gin-gonic/gin"
)

// decodeJSONObject reads the request body as a JSON object with numbers as
// json.Number (so integer ids/status/sort keep exactness). It returns
// (nil, false) for a malformed body, a non-object top level (array, scalar,
// null) or trailing content after the first JSON value (v11 json_decode
// rejects trailing garbage too).
func decodeJSONObject(c *gin.Context) (map[string]any, bool) {
	dec := json.NewDecoder(c.Request.Body)
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		return nil, false
	}
	if m == nil {
		// JSON null decodes into a nil map without error; it is not an object.
		return nil, false
	}
	// Reject trailing content: a second value or garbage must not be silently
	// ignored (v11 json_decode fails on trailing input). Whitespace-only
	// trailing bytes yield io.EOF here.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, false
	}
	return m, true
}

// optString maps a present JSON value to an Opt[string]. Absent → Absent,
// JSON null → Null, JSON string → Some; any other type → ok=false (the caller
// maps it to 422 validation_failed, mirroring v11 is_string()).
func optString(v any, present bool) (svcsites.Opt[string], bool) {
	if !present {
		return svcsites.Absent[string](), true
	}
	if v == nil {
		return svcsites.Null[string](), true
	}
	s, ok := v.(string)
	if !ok {
		return svcsites.Opt[string]{}, false
	}
	return svcsites.Some(s), true
}

// optInt64 maps a present JSON value to an Opt[int64]. Absent → Absent, JSON
// null → Null, JSON integer → Some; any non-integer (string/bool/float/…) →
// ok=false (mirrors v11 strictPosInt/strictUint rejecting non-integers).
func optInt64(v any, present bool) (svcsites.Opt[int64], bool) {
	if !present {
		return svcsites.Absent[int64](), true
	}
	if v == nil {
		return svcsites.Null[int64](), true
	}
	n, ok := v.(json.Number)
	if !ok {
		return svcsites.Opt[int64]{}, false
	}
	i, err := n.Int64()
	if err != nil {
		return svcsites.Opt[int64]{}, false
	}
	return svcsites.Some(i), true
}

// optInt maps a present JSON value to an Opt[int] with the same semantics as
// optInt64.
func optInt(v any, present bool) (svcsites.Opt[int], bool) {
	if !present {
		return svcsites.Absent[int](), true
	}
	if v == nil {
		return svcsites.Null[int](), true
	}
	n, ok := v.(json.Number)
	if !ok {
		return svcsites.Opt[int]{}, false
	}
	i, err := n.Int64()
	if err != nil {
		return svcsites.Opt[int]{}, false
	}
	return svcsites.Some(int(i)), true
}

// present reports whether key exists in the decoded object.
func present(body map[string]any, key string) bool {
	_, ok := body[key]
	return ok
}
