package meilisync

import (
	"reflect"
	"testing"
)

func TestMeiliIndexSettingsSearchableAttributes(t *testing.T) {
	want := []string{
		"name", "sub", "en",
		"actors", "directors", "writers", "crew",
		"tags",
		"name_py", "name_initials", "sub_py", "sub_initials",
		"extra_py", "extra_initials", "tags_py", "tags_initials",
		"name_t2s", "name_s2t", "sub_t2s", "sub_s2t", "tags_t2s", "tags_s2t",
		"blurb", "content_text",
	}
	if got := (MeiliIndexSettings{}).SearchableAttributes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("SearchableAttributes() = %v, want %v", got, want)
	}
}

func TestMeiliIndexSettingsFilterableAttributes(t *testing.T) {
	want := []string{
		"mid", "type_id", "type_id_1", "letter", "level", "status", "is_locked",
		"area", "content_lang", "year", "state", "version", "serial", "weekday",
		"is_end", "copyright", "sex", "vod_id", "actor_id", "sort", "mid_scope",
		"age_rating", "orientation", "is_vip",
		"tags", "classes", "actors", "directors", "writers", "crew",
	}
	if got := (MeiliIndexSettings{}).FilterableAttributes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("FilterableAttributes() = %v, want %v", got, want)
	}
}

func TestMeiliIndexSettingsSortableAttributes(t *testing.T) {
	want := []string{
		"level", "score", "hits", "hits_day", "hits_week", "hits_month",
		"created_at", "updated_at", "year", "sort", "total",
	}
	if got := (MeiliIndexSettings{}).SortableAttributes(); !reflect.DeepEqual(got, want) {
		t.Fatalf("SortableAttributes() = %v, want %v", got, want)
	}
}

func TestMeiliIndexSettingsRankingRules(t *testing.T) {
	want := []string{"words", "typo", "proximity", "attribute", "sort", "exactness", "level:desc", "hits:desc"}
	if got := (MeiliIndexSettings{}).RankingRules(); !reflect.DeepEqual(got, want) {
		t.Fatalf("RankingRules() = %v, want %v", got, want)
	}
}

func TestMeiliIndexSettingsToArray(t *testing.T) {
	arr := (MeiliIndexSettings{}).ToArray()

	if len(arr) != 5 {
		t.Fatalf("ToArray() has %d top-level keys, want 5: %v", len(arr), arr)
	}
	for _, key := range []string{"searchableAttributes", "filterableAttributes", "sortableAttributes", "rankingRules", "typoTolerance"} {
		if _, ok := arr[key]; !ok {
			t.Fatalf("ToArray() missing key %q", key)
		}
	}

	typo, ok := arr["typoTolerance"].(map[string]any)
	if !ok {
		t.Fatalf("typoTolerance is %T, want map[string]any", arr["typoTolerance"])
	}
	if enabled, ok := typo["enabled"].(bool); !ok || !enabled {
		t.Fatalf("typoTolerance.enabled = %v, want true", typo["enabled"])
	}
	minWord, ok := typo["minWordSizeForTypos"].(map[string]int)
	if !ok || minWord["oneTypo"] != 5 || minWord["twoTypos"] != 9 {
		t.Fatalf("minWordSizeForTypos = %v, want {oneTypo:5 twoTypos:9}", typo["minWordSizeForTypos"])
	}
}
