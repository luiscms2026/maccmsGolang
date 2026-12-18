package ingest

import (
	"bytes"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	collectingest "github.com/flipped-aurora/gin-vue-admin/server/service/collect/ingest"
)

// DecodeItems parses the raw POST body `{"items":[...]}` and returns the item
// objects in input order. It enforces the v11 IngestService::assertValidItems
// shape: the body must be a JSON object carrying an `items` key whose value is
// a non-empty JSON array of at most MaxItems entries. Every rejection maps to
// ErrValidationFailed (422).
func DecodeItems(body []byte) ([]json.RawMessage, error) {
	obj, err := decodeObject(json.RawMessage(body))
	if err != nil {
		return nil, ErrValidationFailed
	}

	raw, ok := obj["items"]
	if !ok {
		return nil, ErrValidationFailed
	}
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '[' {
		return nil, ErrValidationFailed
	}

	var items []json.RawMessage
	if err := json.Unmarshal(t, &items); err != nil {
		return nil, ErrValidationFailed
	}
	if len(items) == 0 || len(items) > MaxItems {
		return nil, ErrValidationFailed
	}
	return items, nil
}

// decodeObject decodes raw as a JSON object, rejecting arrays, null and scalars
// (v11's is_array per-item check).
func decodeObject(raw json.RawMessage) (map[string]json.RawMessage, error) {
	t := bytes.TrimSpace(raw)
	if len(t) == 0 || t[0] != '{' {
		return nil, errors.New("not a JSON object")
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(t, &m); err != nil {
		return nil, err
	}
	return m, nil
}

// decodeItem decodes one raw item (a JSON object) into its top-level type_id
// and its string field map (keys are the raw JSON keys, e.g. "vod_name"; values
// are PHP `(string)`-cast). A non-object item is a validation failure.
func decodeItem(raw json.RawMessage) (typeID int64, fields map[string]string, err error) {
	obj, err := decodeObject(raw)
	if err != nil {
		return 0, nil, ErrValidationFailed
	}

	fields = make(map[string]string, len(obj))
	for k, v := range obj {
		if k == "type_id" {
			continue
		}
		fields[k] = jsonString(v)
	}
	return jsonTypeID(obj["type_id"]), fields, nil
}

// jsonString mirrors the PHP (string) cast of a decoded JSON field (missing
// or null reads as the empty string):
// a string is identity, a JSON null and an absent key are "", a number is its
// literal representation (v11 provide emits vod_year/… as numbers), a boolean
// is "1"/"". Anything else (object/array) is "" (the contract only sends
// string/number/null fields).
func jsonString(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return ""
	}
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		return s
	}
	switch v := decodeAny(raw).(type) {
	case json.Number:
		return v.String()
	case bool:
		if v {
			return "1"
		}
	}
	return ""
}

// jsonTypeID mirrors PHP `(int)($raw['type_id'] ?? 0)` for a decoded JSON value:
// an integer is identity, a float truncates toward zero, a numeric string reads
// its leading digit run, and anything else (including null/absent) is 0.
func jsonTypeID(raw json.RawMessage) int64 {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return 0
	}
	if raw[0] == '"' {
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return 0
		}
		return intval(s)
	}
	switch v := decodeAny(raw).(type) {
	case json.Number:
		if i, err := v.Int64(); err == nil {
			return i
		}
		if f, err := v.Float64(); err == nil {
			return int64(f)
		}
	case float64:
		return int64(v)
	}
	return 0
}

// decodeAny decodes raw as any JSON value with numbers preserved as json.Number
// (so integer literals are not rounded through float64).
func decodeAny(raw json.RawMessage) any {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil
	}
	return v
}

// intval mirrors the PHP (int) cast on a string: optional sign + leading digit
// run; anything without a leading digit is 0.
func intval(s string) int64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0
	}
	i := 0
	neg := false
	if s[0] == '+' || s[0] == '-' {
		neg = s[0] == '-'
		i++
	}
	var n int64
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		n = n*10 + int64(s[i]-'0')
		i++
	}
	if neg {
		return -n
	}
	return n
}

// mapItem maps the `vod_*`/`art_*`/`manga_*` payload fields to the normalized
// collect item (v11 IngestService::mapItem). The field dictionary matches
// CollectSourceClient::normalizeJsonItem but key names carry the type prefix.
// remote_type_id is the already-validated type_id (the binding key).
func mapItem(typ string, typeID int64, fields map[string]string) collectingest.Item {
	prefix := typ + "_"
	get := func(field string) string { return fields[prefix+field] }

	item := collectingest.Item{
		"remote_type_id": strconv.FormatInt(typeID, 10),
		"name":           get("name"),
		"pic":            get("pic"),
		"year":           "",
		"area":           "",
		"lang":           "",
		"remarks":        get("remarks"),
		"actor":          "",
		"director":       "",
		"content":        get("content"),
		"play_from":      "",
		"play_url":       "",
	}
	if typ == "vod" {
		item["year"] = get("year")
		item["area"] = get("area")
		item["lang"] = get("lang")
		item["actor"] = get("actor")
		item["director"] = get("director")
	}
	if typ == "vod" || typ == "manga" {
		item["play_from"] = get("play_from")
		item["play_url"] = get("play_url")
	}
	return item
}
