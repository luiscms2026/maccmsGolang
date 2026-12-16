package meilisync

// MeiliIndexSettings is the v11 index settings payload (searchable/filterable/
// sortable/rankingRules/typoTolerance), mirroring MeiliIndexSettings.php. The
// field set corresponds to the document structure produced by
// MeiliDocumentMapper. Synonyms and stop words stay "not done" (v11 scope
// decision); typoTolerance keeps Meili's default min-word sizes but is declared
// explicitly rather than relying on the implicit default.
//
// The zero value is ready to use; N047's setup/reindex call ToArray().
type MeiliIndexSettings struct{}

// SearchableAttributes returns the ordered searchable attributes. The order is
// the Meili attribute ranking weight: primary name fields → persons/tags →
// pinyin → simplified/traditional variants → blurb/content text (v11
// MeiliIndexSettings::searchableAttributes).
func (MeiliIndexSettings) SearchableAttributes() []string {
	return []string{
		"name", "sub", "en",
		"actors", "directors", "writers", "crew",
		"tags",
		"name_py", "name_initials", "sub_py", "sub_initials",
		"extra_py", "extra_initials", "tags_py", "tags_initials",
		"name_t2s", "name_s2t", "sub_t2s", "sub_s2t", "tags_t2s", "tags_s2t",
		"blurb", "content_text",
	}
}

// FilterableAttributes returns the filterable attributes (v11
// MeiliIndexSettings::filterableAttributes).
func (MeiliIndexSettings) FilterableAttributes() []string {
	return []string{
		"mid", "type_id", "type_id_1", "letter", "level", "status", "is_locked",
		"area", "content_lang", "year", "state", "version", "serial", "weekday",
		"is_end", "copyright", "sex", "vod_id", "actor_id", "sort", "mid_scope",
		"age_rating", "orientation", "is_vip",
		"tags", "classes", "actors", "directors", "writers", "crew",
	}
}

// SortableAttributes returns the sortable attributes (v11
// MeiliIndexSettings::sortableAttributes).
func (MeiliIndexSettings) SortableAttributes() []string {
	return []string{
		"level", "score", "hits", "hits_day", "hits_week", "hits_month",
		"created_at", "updated_at", "year", "sort", "total",
	}
}

// RankingRules returns the ranking rules: the Meili default six followed by the
// two v11 fallback tie-breakers level:desc / hits:desc (v11
// MeiliIndexSettings::rankingRules).
func (MeiliIndexSettings) RankingRules() []string {
	return []string{"words", "typo", "proximity", "attribute", "sort", "exactness", "level:desc", "hits:desc"}
}

// TypoToleranceMinWordSize returns Meili's default min-word-size map
// {oneTypo:5, twoTypos:9}, declared explicitly (v11
// MeiliIndexSettings::typoToleranceMinWordSize).
func (MeiliIndexSettings) TypoToleranceMinWordSize() map[string]int {
	return map[string]int{"oneTypo": 5, "twoTypos": 9}
}

// ToArray returns the `PATCH /indexes/{uid}/settings` request body (v11
// MeiliIndexSettings::toArray).
func (s MeiliIndexSettings) ToArray() map[string]any {
	return map[string]any{
		"searchableAttributes": s.SearchableAttributes(),
		"filterableAttributes": s.FilterableAttributes(),
		"sortableAttributes":   s.SortableAttributes(),
		"rankingRules":         s.RankingRules(),
		"typoTolerance": map[string]any{
			"enabled":             true,
			"minWordSizeForTypos": s.TypoToleranceMinWordSize(),
		},
	}
}
