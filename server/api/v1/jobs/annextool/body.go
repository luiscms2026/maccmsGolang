package annextool

import (
	"bytes"
	"encoding/json"
	"net/http"

	"github.com/gin-gonic/gin"
)

// readBody decodes the request body as a JSON object of raw fields. An empty
// or non-object body is 422 validation_failed (the required fields are all
// missing in that case).
func readBody(c *gin.Context) (map[string]json.RawMessage, bool) {
	data, err := c.GetRawData()
	if err != nil {
		writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(data, &body); err != nil {
		writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return nil, false
	}
	return body, true
}

// isJSONNull reports whether raw is the JSON literal null.
func isJSONNull(raw json.RawMessage) bool {
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// requiredPositiveInt returns the value of a required positive-integer body
// key, or fails with 422 validation_failed (v11 require|integer|egt:1).
func requiredPositiveInt(c *gin.Context, body map[string]json.RawMessage, key string) (int64, bool) {
	raw, present := body[key]
	if !present || isJSONNull(raw) {
		writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	var n int64
	if err := json.Unmarshal(raw, &n); err != nil || n < 1 {
		writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return 0, false
	}
	return n, true
}

// requiredString returns the value of a required non-empty string body key
// restricted to the allowed set, or fails with 422 validation_failed
// (v11 require|in:...). A nil allowed set accepts any non-empty string.
func requiredString(c *gin.Context, body map[string]json.RawMessage, key string, allowed map[string]bool) (string, bool) {
	raw, present := body[key]
	if !present || isJSONNull(raw) {
		writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil || s == "" {
		writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	if allowed != nil && !allowed[s] {
		writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	return s, true
}

// optionalString returns the value of an optional string body key, defaulting
// to "" when absent or null (v11 date is optional unless scope=date requires
// it).
func optionalString(c *gin.Context, body map[string]json.RawMessage, key string) (string, bool) {
	raw, present := body[key]
	if !present || isJSONNull(raw) {
		return "", true
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		writeError(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return "", false
	}
	return s, true
}
