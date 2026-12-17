package seopush

import (
	"encoding/json"
	"io"
	"strconv"

	seopushsvc "github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seopush"
	"github.com/gin-gonic/gin"
)

// createKeys is the POST /admin/seo-push body whitelist (v11
// SeoPushService::ALLOWED_CREATE_KEYS = endpoint, url).
var createKeys = map[string]bool{"endpoint": true, "url": true}

// batchKeys is the POST /admin/seo-push/batch body whitelist (v11
// SeoPushService::ALLOWED_BATCH_KEYS = endpoint, module, scope, limit, page,
// ids, all_pages).
var batchKeys = map[string]bool{
	"endpoint": true, "module": true, "scope": true,
	"limit": true, "page": true, "ids": true, "all_pages": true,
}

// listKeys is the GET /admin/seo-push query whitelist (v11
// SeoPushService::ALLOWED_LIST_KEYS = page, per_page, status, endpoint).
var listKeys = map[string]bool{"page": true, "per_page": true, "status": true, "endpoint": true}

// decodeJSONObject reads the request body as a JSON object with numbers as
// json.Number (so integer ids/limit/page keep exactness). It returns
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

// parseCreate validates the POST /admin/seo-push body against the endpoint/url
// whitelist. endpoint/url must be JSON strings (absent → "" → service-side
// 422, matching v11's null-coalescing to the empty string); unknown keys and
// wrong JSON types are 422.
func (a *SeoPushApi) parseCreate(c *gin.Context) (seopushsvc.RegisterInput, bool) {
	var in seopushsvc.RegisterInput
	body, ok := decodeJSONObject(c)
	if !ok {
		a.invalid(c)
		return in, false
	}
	for k := range body {
		if !createKeys[k] {
			a.invalid(c)
			return in, false
		}
	}
	if v, present := body["endpoint"]; present {
		s, ok := stringField(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Endpoint = s
	}
	if v, present := body["url"]; present {
		s, ok := stringField(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.URL = s
	}
	return in, true
}

// parseBatch validates the POST /admin/seo-push/batch body against
// AdminSeoPushBatchValidate + the controller's unknown-key check. endpoint and
// module are required strings; scope/limit/page/ids/all_pages are optional
// (defaults applied by the service). Strict integer/bool typing mirrors the
// validate's ConcernsStrictIntegers (ids.*) and the service's is_bool check:
// a string, float or null where an integer/bool is expected is 422.
func (a *SeoPushApi) parseBatch(c *gin.Context) (seopushsvc.BatchInput, bool) {
	var in seopushsvc.BatchInput
	body, ok := decodeJSONObject(c)
	if !ok {
		a.invalid(c)
		return in, false
	}
	for k := range body {
		if !batchKeys[k] {
			a.invalid(c)
			return in, false
		}
	}

	if v, present := body["endpoint"]; present {
		s, ok := stringField(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Endpoint = s
	}
	if v, present := body["module"]; present {
		s, ok := stringField(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Module = s
	}
	if v, present := body["scope"]; present {
		s, ok := stringField(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Scope = s
	}
	if v, present := body["limit"]; present {
		n, ok := intField(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Limit = n
	}
	if v, present := body["page"]; present {
		n, ok := intField(v)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.Page = n
	}
	if v, present := body["ids"]; present {
		arr, ok := v.([]any)
		if !ok {
			a.invalid(c)
			return in, false
		}
		ids := make([]int64, 0, len(arr))
		for _, e := range arr {
			n, ok := int64Field(e)
			if !ok || n < 1 {
				a.invalid(c)
				return in, false
			}
			ids = append(ids, n)
		}
		in.IDs = ids
	}
	if v, present := body["all_pages"]; present {
		b, ok := v.(bool)
		if !ok {
			a.invalid(c)
			return in, false
		}
		in.AllPages = b
	}
	return in, true
}

// parseListQuery validates the GET /admin/seo-push query string against the
// whitelist (page/per_page/status/endpoint). Unknown keys, out-of-range
// page/per_page, and invalid status/endpoint values are 422 (status/endpoint
// are checked here against the seopush registry so an empty or unknown filter
// value 422s exactly like v11 statusToInt/isRegistered, before any service
// call). Returns the ListInput plus the normalized page/per_page for the
// pagination echo.
func (a *SeoPushApi) parseListQuery(c *gin.Context) (seopushsvc.ListInput, int, int, bool) {
	var in seopushsvc.ListInput
	q := c.Request.URL.Query()
	for k := range q {
		if !listKeys[k] {
			a.invalid(c)
			return in, 0, 0, false
		}
	}

	page, perPage := 1, 20
	if v, present := q["page"]; present {
		n, err := strconv.Atoi(v[0])
		if err != nil || n < 1 || n > pageMax {
			a.invalid(c)
			return in, 0, 0, false
		}
		page = n
	}
	if v, present := q["per_page"]; present {
		n, err := strconv.Atoi(v[0])
		if err != nil || n < 1 || n > perPageMax {
			a.invalid(c)
			return in, 0, 0, false
		}
		perPage = n
	}
	if v, present := q["status"]; present {
		if _, ok := seopushsvc.ParseStatusLabel(v[0]); !ok {
			a.invalid(c)
			return in, 0, 0, false
		}
		in.Status = v[0]
	}
	if v, present := q["endpoint"]; present {
		if !seopushsvc.IsRegisteredEndpoint(v[0]) {
			a.invalid(c)
			return in, 0, 0, false
		}
		in.Endpoint = v[0]
	}
	in.Page = page
	in.PerPage = perPage
	return in, page, perPage, true
}

// pathID parses and validates the :id path parameter (strict positive int64).
// v11 patterns the route as \d+ so a non-numeric id never matches; the Go
// router always matches :id, so a non-integer or non-positive id maps to 422
// (the sibling admin/sites + admin/pushqueue adapters use the same judgment).
func (a *SeoPushApi) pathID(c *gin.Context) (int64, bool) {
	raw := c.Param("id")
	n, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || n < 1 {
		a.invalid(c)
		return 0, false
	}
	return n, true
}

// stringField extracts a JSON string value.
func stringField(v any) (string, bool) {
	s, ok := v.(string)
	return s, ok
}

// intField parses a JSON value as an exact integer (json.Number, no fractional
// part, fits in int). ok=false otherwise.
func intField(v any) (int, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil {
		return 0, false
	}
	if int64(int(i)) != i {
		return 0, false
	}
	return int(i), true
}

// int64Field parses a JSON value as an exact int64 (json.Number).
func int64Field(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil {
		return 0, false
	}
	return i, true
}
