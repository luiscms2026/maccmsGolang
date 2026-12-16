package playerconfig

// Options is the decoded options JSON object of a dictionary row. Keys are the
// scalar option keys ("description", "js", "tip", "target", "is_parse",
// "parse_url") plus "i18n". Values are string, int (target/is_parse), or
// map[string]map[string]string (i18n). A nil Options means "no options"
// (NULL/empty JSON), which the formatters treat as all-defaults.
type Options map[string]any

// I18n is the options.i18n shape: language code -> field -> text.
type I18n map[string]map[string]string

// optionsMap interprets the raw options value from a payload: nil and an empty
// list are "empty" (PHP's {} and [] both decode to an empty array), a JSON
// object is a map, and anything else (non-empty list, scalar, null-present) is
// ErrValidationFailed.
func optionsMap(raw any) (map[string]any, error) {
	if raw == nil {
		return nil, nil
	}
	if m, ok := raw.(map[string]any); ok {
		return m, nil
	}
	if list, ok := raw.([]any); ok && len(list) == 0 {
		return nil, nil
	}
	return nil, ErrValidationFailed
}

// normalizeOptions mirrors v11 ConcernsCodeDictionary::normalizeOptions: the
// raw options object is validated against the scalarKeys whitelist (plus the
// fixed "i18n" key), each present scalar is validated/normalized, and i18n is
// normalized against i18nFields. Unknown keys fail 422.
func normalizeOptions(raw any, scalarKeys []string, i18nFields map[string]int, langs LangPolicy) (Options, error) {
	m, err := optionsMap(raw)
	if err != nil {
		return nil, err
	}
	if m == nil {
		return nil, nil
	}

	allowed := make(map[string]bool, len(scalarKeys)+1)
	for _, k := range scalarKeys {
		allowed[k] = true
	}
	allowed["i18n"] = true
	for k := range m {
		if !allowed[k] {
			return nil, ErrValidationFailed
		}
	}

	result := Options{}
	if contains(scalarKeys, "description") {
		if v, ok := m["description"]; ok {
			s, err := assertText(v, maxOptionTextLength)
			if err != nil {
				return nil, err
			}
			result["description"] = s
		}
	}
	if contains(scalarKeys, "js") {
		if v, ok := m["js"]; ok {
			s, err := assertJS(v)
			if err != nil {
				return nil, err
			}
			result["js"] = s
		}
	}
	if contains(scalarKeys, "tip") {
		if v, ok := m["tip"]; ok {
			s, err := assertText(trimIfString(v), maxOptionTextLength)
			if err != nil {
				return nil, err
			}
			result["tip"] = s
		}
	}
	for _, flagKey := range []string{"target", "is_parse"} {
		if contains(scalarKeys, flagKey) {
			if v, ok := m[flagKey]; ok {
				n, err := assertFlag(v)
				if err != nil {
					return nil, err
				}
				result[flagKey] = n
			}
		}
	}
	if contains(scalarKeys, "parse_url") {
		if v, ok := m["parse_url"]; ok {
			s, isStr := v.(string)
			if !isStr || len([]rune(s)) > maxOptionTextLength {
				return nil, ErrValidationFailed
			}
			if err := assertParseURL(s); err != nil {
				return nil, err
			}
			result["parse_url"] = s
		}
	}
	if v, ok := m["i18n"]; ok {
		i18n, err := normalizeI18n(v, i18nFields, langs)
		if err != nil {
			return nil, err
		}
		if i18n != nil {
			result["i18n"] = i18n
		}
	}
	return result, nil
}

// normalizeI18n mirrors v11 ConcernsCodeDictionary::normalizeI18n: the i18n
// object's language keys must be in the enabled list, each entry's keys must be
// in the fields whitelist (and its values strings), the site default language is
// silently dropped, and empty entries are dropped. It accepts both the raw JSON
// form (map[string]any of map[string]any entries) and the already-normalized
// form (I18n / map[string]map[string]string) produced by a stored row or an
// earlier normalization pass.
func normalizeI18n(raw any, fields map[string]int, langs LangPolicy) (I18n, error) {
	// entries is the unified lang -> field -> string view of the input.
	entries := map[string]map[string]string{}
	switch t := raw.(type) {
	case nil:
		return nil, nil
	case I18n:
		entries = t
	case map[string]map[string]string:
		entries = t
	default:
		m, err := optionsMap(raw)
		if err != nil {
			return nil, err
		}
		if m == nil {
			return nil, nil
		}
		for lang, entryAny := range m {
			entry, ok := entryAny.(map[string]any)
			if !ok {
				return nil, ErrValidationFailed
			}
			e := make(map[string]string, len(entry))
			for k, v := range entry {
				s, ok := v.(string)
				if !ok {
					return nil, ErrValidationFailed
				}
				e[k] = s
			}
			entries[lang] = e
		}
	}

	result := I18n{}
	for lang, entry := range entries {
		if !langs.allows(lang) {
			return nil, ErrValidationFailed
		}
		for k := range entry {
			if _, ok := fields[k]; !ok {
				return nil, ErrValidationFailed
			}
		}
		if lang == langs.defaultLang() {
			continue
		}
		clean := map[string]string{}
		for field, maxLen := range fields {
			if v, ok := entry[field]; ok {
				s, err := assertText(v, maxLen)
				if err != nil {
					return nil, err
				}
				clean[field] = s
			}
		}
		if len(clean) > 0 {
			result[lang] = clean
		}
	}
	if len(result) == 0 {
		return nil, nil
	}
	return result, nil
}

// optString reads an option string key, defaulting to "" when absent or not a
// string.
func optString(o Options, key string) string {
	if o == nil {
		return ""
	}
	if v, ok := o[key].(string); ok {
		return v
	}
	return ""
}

// optInt reads an option int key, defaulting to 0 when absent or not an int.
func optInt(o Options, key string) int {
	if o == nil {
		return 0
	}
	if v, ok := o[key].(int); ok {
		return v
	}
	return 0
}

// optI18n reads options.i18n, returning a non-nil empty map when absent so it
// serializes as {} rather than null (v11 `(object)[]`).
func optI18n(o Options) I18n {
	if o == nil {
		return I18n{}
	}
	if v, ok := o["i18n"].(I18n); ok {
		return v
	}
	if v, ok := o["i18n"].(map[string]map[string]string); ok {
		return I18n(v)
	}
	return I18n{}
}

// contains reports whether s is in list.
func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
