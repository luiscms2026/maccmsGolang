package render

import "testing"

func TestPrefixPath(t *testing.T) {
	cases := []struct {
		url, lang, want string
	}{
		{"/art/1.html", "en", "/en/art/1.html"},
		{"/art/1/2", "en", "/en/art/1/2"},
		{"/type/news.html", "en", "/en/type/news.html"},
		{"/", "en", "/en"},
		{"/?page=2", "en", "/en?page=2"},
		{"/#top", "en", "/en#top"},
		{"//cdn.example.com/x.jpg", "en", "//cdn.example.com/x.jpg"}, // protocol-relative untouched
		{"https://example.com/x", "en", "https://example.com/x"},     // absolute untouched
		{"/api/arts/1/password", "en", "/api/arts/1/password"},       // non-route segment untouched
	}
	for _, c := range cases {
		if got := prefixPath(c.url, c.lang); got != c.want {
			t.Errorf("prefixPath(%q, %q) = %q, want %q", c.url, c.lang, got, c.want)
		}
	}
}

func TestLangPrefixLinks(t *testing.T) {
	html := `<a href="/art/1.html">x</a><a href="/type/news.html">y</a><form action="/search"><input></form><link rel="canonical" href="/art/1.html"><link rel="alternate" hreflang="zh-Hans" href="/art/1.html"><script>var s = 'href="/art/9"';</script>`
	got := langPrefixLinks(html, "en")

	for _, want := range []string{`href="/en/art/1.html"`, `href="/en/type/news.html"`, `action="/en/search"`} {
		if !contains(got, want) {
			t.Errorf("langPrefixLinks missing %q in:\n%s", want, got)
		}
	}
	// No double-quote corruption.
	if contains(got, `"/en/art/1.html""`) || contains(got, `""</a>`) {
		t.Errorf("langPrefixLinks emitted malformed double quotes:\n%s", got)
	}
	// <link> canonical/hreflang must NOT be re-prefixed.
	if contains(got, `<link rel="canonical" href="/en/art/1.html">`) || contains(got, `<link rel="alternate" hreflang="zh-Hans" href="/en/art/1.html">`) {
		t.Errorf("langPrefixLinks re-prefixed a <link> tag:\n%s", got)
	}
	// <script> string literals must NOT be touched.
	if contains(got, `'href="/en/art/9"'`) {
		t.Errorf("langPrefixLinks rewrote a <script> string literal:\n%s", got)
	}
	// Default language is a no-op.
	if got := langPrefixLinks(html, "zh-Hans"); got != html {
		t.Errorf("langPrefixLinks(zh-Hans) changed output:\n%s", got)
	}
}

func TestLangPrefixPostFormActionUntouched(t *testing.T) {
	html := `<form method="post" action="/api/arts/1/password"><input></form><form method="get" action="/search"></form>`
	got := langPrefixLinks(html, "en")
	if contains(got, `method="post" action="/en/api/arts/1/password"`) {
		t.Errorf("langPrefixLinks rewrote a POST form action:\n%s", got)
	}
	if !contains(got, `method="get" action="/en/search"`) {
		t.Errorf("langPrefixLinks did not rewrite a GET form action:\n%s", got)
	}
}

func contains(s, sub string) bool {
	if sub == "" {
		return true
	}
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
