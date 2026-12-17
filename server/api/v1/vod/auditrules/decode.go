package auditrules

import (
	"encoding/json"
	"io"

	"github.com/gin-gonic/gin"
)

// ruleKeys is the v11 VodAuditRuleService::ALLOWED_KEYS field whitelist
// (name/type/pattern/action/remark/status/sort). Any other key is 422.
var ruleKeys = map[string]bool{
	"name":    true,
	"type":    true,
	"pattern": true,
	"action":  true,
	"remark":  true,
	"status":  true,
	"sort":    true,
}

// decodeJSONObject reads the request body as a JSON object with numbers as
// json.Number (so integer action/status/sort keep exactness). It returns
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
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, false
	}
	return m, true
}

// optStringPtr maps a present JSON value to *string for auditrule.Input.
// Absent → (nil, true); JSON string → (&s, true); JSON null or any other type
// → (nil, false) — the caller maps that to 422 (v11 rejects a null value and
// any non-string type, rather than PHP's `(string)` coercion).
func optStringPtr(v any, present bool) (*string, bool) {
	if !present {
		return nil, true
	}
	s, ok := v.(string)
	if !ok {
		return nil, false
	}
	return &s, true
}

// optIntPtr maps a present JSON value to *int for auditrule.Input. Absent →
// (nil, true); JSON integer → (&n, true); JSON null, a non-integer number
// (1.5 / 1e3) or a non-number type → (nil, false) — the caller maps that to
// 422. The full value is preserved so the service validates action/status/sort
// on the raw submitted int BEFORE any uint8/int32 narrowing (the service's own
// P1 guard).
func optIntPtr(v any, present bool) (*int, bool) {
	if !present {
		return nil, true
	}
	n, ok := v.(json.Number)
	if !ok {
		return nil, false
	}
	i, err := n.Int64()
	if err != nil {
		return nil, false
	}
	iv := int(i)
	return &iv, true
}

// present reports whether key exists in the decoded object.
func present(body map[string]any, key string) bool {
	_, ok := body[key]
	return ok
}
