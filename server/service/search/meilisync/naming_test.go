package meilisync

import "testing"

func TestIndexNamingContentIndexUid(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
		want string
	}{
		{"default_lang_zh_hans_lowercased", Config{DefaultLang: "zh-Hans"}, "content_zh-hans"},
		{"default_lang_upper_mixed_lowercased", Config{DefaultLang: "ZH-Hans"}, "content_zh-hans"},
		{"prefix_plus_lang", Config{IndexPrefix: "siteA", DefaultLang: "en"}, "sitea_content_en"},
		{"prefix_cleaned_and_lowercased", Config{IndexPrefix: " SiteA!@#", DefaultLang: "zh-Hans"}, "sitea_content_zh-hans"},
		{"empty_lang_falls_back_default", Config{DefaultLang: ""}, "content_default"},
		{"non_latin_lang_falls_back_default", Config{DefaultLang: "中文"}, "content_default"},
		{"index_uid_override_wins", Config{IndexUID: "My Content", DefaultLang: "zh-Hans"}, "MyContent"},
		{"index_uid_override_keeps_case", Config{IndexUID: "SiteA_index", DefaultLang: "zh-Hans"}, "SiteA_index"},
		{"index_uid_override_strips_invalid", Config{IndexUID: "a b/c*d", DefaultLang: "zh-Hans"}, "abcd"},
		{"empty_index_uid_falls_back_to_scheme", Config{IndexUID: "!!!", DefaultLang: "zh-Hans"}, "content_zh-hans"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			n := NewIndexNaming(func() Config { return c.cfg })
			if got := n.ContentIndexUid(); got != c.want {
				t.Fatalf("ContentIndexUid() = %q, want %q", got, c.want)
			}
		})
	}
}

func TestIndexNamingSanitizedPrefix(t *testing.T) {
	cases := []struct {
		cfg  Config
		want string
	}{
		{Config{IndexPrefix: "SiteA"}, "sitea"},
		{Config{IndexPrefix: " Site A!"}, "sitea"},
		{Config{IndexPrefix: ""}, ""},
		{Config{IndexPrefix: "!!!中文"}, ""},
	}
	for _, c := range cases {
		n := NewIndexNaming(func() Config { return c.cfg })
		if got := n.SanitizedPrefix(); got != c.want {
			t.Fatalf("SanitizedPrefix() = %q, want %q (cfg %+v)", got, c.want, c.cfg)
		}
	}
}

func TestIndexNamingNilConfigProvider(t *testing.T) {
	n := NewIndexNaming(nil)
	if got := n.ContentIndexUid(); got != "content_default" {
		t.Fatalf("ContentIndexUid() with nil provider = %q, want content_default", got)
	}
	if got := n.SanitizedPrefix(); got != "" {
		t.Fatalf("SanitizedPrefix() with nil provider = %q, want empty", got)
	}
}
