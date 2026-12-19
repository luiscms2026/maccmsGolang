package playerconfig

import (
	"encoding/json"
	"io"
	"math"
	"strconv"
	"unicode/utf8"

	pc "github.com/flipped-aurora/gin-vue-admin/server/service/vod/playerconfig"
	"github.com/gin-gonic/gin"
)

// readObject reads the request body as a JSON object. Numbers decode as float64
// (the service's strictUint / assertFlag accept JSON integral numbers), strings
// as string, nested objects as map[string]any and lists as []any. A malformed
// body, a non-object top level (array, scalar, null), an empty body or trailing
// content after the first JSON value is 422 validation_failed.
func (a *Api) readObject(c *gin.Context) (map[string]any, bool) {
	dec := json.NewDecoder(c.Request.Body)
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		a.writeError(c, 422, "validation_failed", "参数校验失败")
		return nil, false
	}
	if m == nil {
		// JSON null decodes into a nil map without error; it is not an object.
		a.writeError(c, 422, "validation_failed", "参数校验失败")
		return nil, false
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		a.writeError(c, 422, "validation_failed", "参数校验失败")
		return nil, false
	}
	return m, true
}

// codesFrom extracts and validates the `codes` body key of the delete / batch /
// batch-delete endpoints (v11 CodeListDeleteValidate): a non-empty list of at
// most 1000 non-empty strings, each at most 64 runes. A missing key, a
// non-list value (an object), an empty list or a non-string/empty/over-long
// element is 422 validation_failed.
func (a *Api) codesFrom(c *gin.Context, body map[string]any) ([]string, bool) {
	raw, present := body["codes"]
	if !present {
		a.writeError(c, 422, "validation_failed", "参数校验失败")
		return nil, false
	}
	list, ok := raw.([]any)
	if !ok || len(list) == 0 || len(list) > maxCodes {
		a.writeError(c, 422, "validation_failed", "参数校验失败")
		return nil, false
	}
	out := make([]string, 0, len(list))
	for _, e := range list {
		s, ok := e.(string)
		if !ok || s == "" || utf8.RuneCountInString(s) > codeMaxRunes {
			a.writeError(c, 422, "validation_failed", "参数校验失败")
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

// sortsFrom extracts and validates the `items` body key of the sorts endpoint
// (v11 CodeSortListValidate + updateSorts): a non-empty list of at most 1000
// objects, each with exactly the keys `code` (non-empty string ≤ 64 runes) and
// `sort` (a non-negative integer 0..65535, as a JSON integral number or a digit
// string without a leading zero, mirroring the v11 strict_uint rule). Any other
// shape is 422 validation_failed.
func (a *Api) sortsFrom(c *gin.Context, body map[string]any) ([]pc.SortItem, bool) {
	raw, present := body["items"]
	if !present {
		a.writeError(c, 422, "validation_failed", "参数校验失败")
		return nil, false
	}
	list, ok := raw.([]any)
	if !ok || len(list) == 0 || len(list) > maxCodes {
		a.writeError(c, 422, "validation_failed", "参数校验失败")
		return nil, false
	}
	out := make([]pc.SortItem, 0, len(list))
	for _, e := range list {
		item, ok := e.(map[string]any)
		if !ok || len(item) != 2 {
			a.writeError(c, 422, "validation_failed", "参数校验失败")
			return nil, false
		}
		codeRaw, ok := item["code"]
		if !ok {
			a.writeError(c, 422, "validation_failed", "参数校验失败")
			return nil, false
		}
		code, ok := codeRaw.(string)
		if !ok || code == "" || utf8.RuneCountInString(code) > codeMaxRunes {
			a.writeError(c, 422, "validation_failed", "参数校验失败")
			return nil, false
		}
		sortRaw, ok := item["sort"]
		if !ok {
			a.writeError(c, 422, "validation_failed", "参数校验失败")
			return nil, false
		}
		sortVal, ok := sortInt(sortRaw)
		if !ok {
			a.writeError(c, 422, "validation_failed", "参数校验失败")
			return nil, false
		}
		out = append(out, pc.SortItem{Code: code, Sort: sortVal})
	}
	return out, true
}

// sortInt accepts a JSON integral number (float64) or a digit string without a
// leading zero ("0" itself excepted), both in [0, 65535] — the v11
// strict_uint + between:0,65535 rule shared by CodeSortListValidate and
// updateSorts. It returns false for any other value (non-integer numbers,
// non-digit strings, negatives, out-of-range).
func sortInt(v any) (int, bool) {
	switch t := v.(type) {
	case float64:
		if t == math.Trunc(t) && t >= 0 && t <= maxSort {
			return int(t), true
		}
	case string:
		if t != "" && allDigits(t) && (t == "0" || t[0] != '0') {
			n, err := strconv.Atoi(t)
			if err == nil && n >= 0 && n <= maxSort {
				return n, true
			}
		}
	}
	return 0, false
}

// allDigits reports whether s is non-empty and every byte is an ASCII digit.
func allDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
