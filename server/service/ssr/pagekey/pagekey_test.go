package pagekey

import (
	"strconv"
	"strings"
	"testing"
)

// The tests below transcribe v11's PageCacheKeyBuildingTest assertions to Go
// unit level (pure key assembly, no database/cache/network) plus the
// CachePoisoningRegressionTest "missing domainContext" contract. Inputs are
// synthetic only.

func TestBuildKeyIgnoresNonWhitelistedKeys(t *testing.T) {
	withJunk := BuildKey("example.com", "zh-Hans", "/vod/1", map[string]any{"page": "2", "evil": "x"}, []string{"page"}, false, "")
	noJunk := BuildKey("example.com", "zh-Hans", "/vod/1", map[string]any{"page": "2"}, []string{"page"}, false, "")

	if withJunk != noJunk {
		t.Fatalf("junk key = %q, want %q", withJunk, noJunk)
	}
}

func TestBuildKeyJunkValuesConvergeToBaseline(t *testing.T) {
	baseline := BuildKey("example.com", "zh-Hans", "/vod/1", nil, []string{"page"}, false, "")

	for i := 0; i < 50; i++ {
		key := BuildKey("example.com", "zh-Hans", "/vod/1", map[string]any{"junk" + strconv.Itoa(i): "v" + strconv.Itoa(i)}, []string{"page"}, false, "")
		if key != baseline {
			t.Fatalf("junk variant %d = %q, want baseline %q", i, key, baseline)
		}
	}
}

func TestBuildKeySortsWhitelistedKeys(t *testing.T) {
	a := BuildKey("example.com", "zh-Hans", "/list", map[string]any{"b": "2", "a": "1"}, []string{"a", "b"}, false, "")
	b := BuildKey("example.com", "zh-Hans", "/list", map[string]any{"a": "1", "b": "2"}, []string{"a", "b"}, false, "")

	if a != b {
		t.Fatalf("order-dependent keys differ: %q vs %q", a, b)
	}
}

func TestBuildKeyDropsEmptyAndMissingWhitelistedKeys(t *testing.T) {
	withEmpty := BuildKey("example.com", "zh-Hans", "/list", map[string]any{"page": ""}, []string{"page"}, false, "")
	withoutKey := BuildKey("example.com", "zh-Hans", "/list", nil, []string{"page"}, false, "")

	if withEmpty != withoutKey {
		t.Fatalf("empty whitelisted key not dropped: %q vs %q", withEmpty, withoutKey)
	}
}

func TestBuildKeyComponentIsolation(t *testing.T) {
	base := BuildKey("a.example", "zh-Hans", "/home", nil, nil, false, "")

	if k := BuildKey("b.example", "zh-Hans", "/home", nil, nil, false, ""); k == base {
		t.Fatalf("domain change did not change key: %q", k)
	}
	if k := BuildKey("a.example", "en", "/home", nil, nil, false, ""); k == base {
		t.Fatalf("lang change did not change key: %q", k)
	}
	if k := BuildKey("a.example", "zh-Hans", "/other", nil, nil, false, ""); k == base {
		t.Fatalf("route change did not change key: %q", k)
	}
}

func TestBuildKeyAuthBit(t *testing.T) {
	guest := BuildKey("a.example", "zh-Hans", "/home", nil, nil, false, "")
	auth := BuildKey("a.example", "zh-Hans", "/home", nil, nil, true, "")

	if guest == auth {
		t.Fatal("authenticated bit did not change key")
	}
	if !strings.Contains(guest, "auth0") || !strings.Contains(auth, "auth1") {
		t.Fatalf("auth bit missing: guest=%q auth=%q", guest, auth)
	}
}

func TestBuildKeyTemplateComponentIsolation(t *testing.T) {
	base := BuildKey("a.example", "zh-Hans", "/home", nil, nil, false, "default")

	if k := BuildKey("a.example", "zh-Hans", "/home", nil, nil, false, "kanju"); k == base {
		t.Fatalf("template pack change did not change key: %q", k)
	}
	if k := BuildKey("a.example", "zh-Hans", "/home", nil, nil, false, "default#ads=mobile"); k == base {
		t.Fatalf("template ads variant change did not change key: %q", k)
	}
}

func TestBuildKeyReadablePrefix(t *testing.T) {
	key := BuildKey("a.example", "zh-Hans", "/home", nil, nil, false, "")

	if !strings.HasPrefix(key, KeyPrefix) {
		t.Fatalf("short key = %q, want prefix %q", key, KeyPrefix)
	}
	if strings.Contains(key, HashKeyPrefix) {
		t.Fatalf("short key = %q unexpectedly hashed", key)
	}
}

func TestBuildKeyOverLongUsesFixedLengthHash(t *testing.T) {
	longRoute := "/vod/" + strings.Repeat("x", 300)
	key := BuildKey("a.example", "zh-Hans", longRoute, map[string]any{"q": strings.Repeat("y", 100)}, []string{"q"}, false, "")

	if !strings.HasPrefix(key, HashKeyPrefix) {
		t.Fatalf("long key = %q, want prefix %q", key, HashKeyPrefix)
	}
	if n := len(strings.TrimPrefix(key, HashKeyPrefix)); n != 64 {
		t.Fatalf("hash part length = %d, want 64", n)
	}
}

func TestBuildKeyOverLongDeterministic(t *testing.T) {
	longRoute := "/vod/" + strings.Repeat("z", 300)

	first := BuildKey("a.example", "zh-Hans", longRoute, nil, nil, false, "")
	second := BuildKey("a.example", "zh-Hans", longRoute, nil, nil, false, "")

	if first != second {
		t.Fatalf("hash not deterministic: %q vs %q", first, second)
	}
}

// TestBuildKeyHashBoundary pins the exact 200-byte switch: an identity of 189
// bytes (prefix+identity = 200) stays readable, 190 bytes flips to the hash.
func TestBuildKeyHashBoundary(t *testing.T) {
	// With domain="a", lang="", route of N bytes, no query, no template, the
	// identity is N + len("a||")+len("||auth0|tpl") = N + 14 bytes.
	readable := BuildKey("a", "", strings.Repeat("x", 175), nil, nil, false, "")
	hashed := BuildKey("a", "", strings.Repeat("x", 176), nil, nil, false, "")

	if strings.Contains(readable, HashKeyPrefix) {
		t.Fatalf("189-byte identity unexpectedly hashed: %q", readable)
	}
	if !strings.HasPrefix(hashed, HashKeyPrefix) {
		t.Fatalf("190-byte identity not hashed: %q", hashed)
	}
}

func TestNormalizeQuery(t *testing.T) {
	cases := []struct {
		name        string
		rawQuery    map[string]any
		allowedKeys []string
		want        map[string]string
	}{
		{
			name:        "only whitelisted keys survive",
			rawQuery:    map[string]any{"page": "2", "order": "time", "evil": "x"},
			allowedKeys: []string{"page", "order"},
			want:        map[string]string{"page": "2", "order": "time"},
		},
		{
			name:        "null dropped",
			rawQuery:    map[string]any{"page": nil, "order": "time"},
			allowedKeys: []string{"page", "order"},
			want:        map[string]string{"order": "time"},
		},
		{
			name:        "empty string dropped",
			rawQuery:    map[string]any{"page": "", "order": "time"},
			allowedKeys: []string{"page", "order"},
			want:        map[string]string{"order": "time"},
		},
		{
			name:        "missing key skipped",
			rawQuery:    map[string]any{"order": "time"},
			allowedKeys: []string{"page", "order"},
			want:        map[string]string{"order": "time"},
		},
		{
			name:        "scalar coerced to string",
			rawQuery:    map[string]any{"page": 2, "flag": true, "x": 1.5},
			allowedKeys: []string{"page", "flag", "x"},
			want:        map[string]string{"page": "2", "flag": "1", "x": "1.5"},
		},
		{
			name:        "non scalar json encoded",
			rawQuery:    map[string]any{"filter": []string{"a", "b"}},
			allowedKeys: []string{"filter"},
			want:        map[string]string{"filter": `["a","b"]`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := NormalizeQuery(tc.rawQuery, tc.allowedKeys)
			if len(got) != len(tc.want) {
				t.Fatalf("NormalizeQuery() = %v, want %v", got, tc.want)
			}
			for k, v := range tc.want {
				if got[k] != v {
					t.Fatalf("NormalizeQuery()[%q] = %q, want %q", k, got[k], v)
				}
			}
		})
	}
}

func TestQueryStringEncodingMatchesPHP(t *testing.T) {
	// v11 http_build_query (RFC 1738): space → "+", "~" → "%7E", non-ASCII
	// UTF-8 bytes encoded individually and uppercase, keys sorted.
	got := BuildKey("d", "zh-Hans", "/s", map[string]any{"b": "hello world", "a": "~中"}, []string{"a", "b"}, false, "")

	if !strings.Contains(got, "a=%7E%E4%B8%AD&b=hello+world") {
		t.Fatalf("encoded query mismatch: %q", got)
	}
}

func TestTemplateKeyComponent(t *testing.T) {
	cases := []struct {
		name       string
		pack       string
		htmlDir    string
		adsVariant string
		want       string
	}{
		{name: "pack only", pack: "default", want: "default"},
		{name: "pack with html dir", pack: "default", htmlDir: "html", want: "default/html"},
		{name: "empty pack with html dir", pack: "", htmlDir: "html", want: "/html"},
		{name: "ads variant only", pack: "default", adsVariant: "mobile", want: "default#ads=mobile"},
		{name: "pack html dir and ads", pack: "default", htmlDir: "html", adsVariant: "m", want: "default/html#ads=m"},
		{name: "all empty", want: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := TemplateKeyComponent(tc.pack, tc.htmlDir, tc.adsVariant); got != tc.want {
				t.Fatalf("TemplateKeyComponent(%q,%q,%q) = %q, want %q", tc.pack, tc.htmlDir, tc.adsVariant, got, tc.want)
			}
		})
	}
}

func TestKeyFromDomainMissingDomainError(t *testing.T) {
	if _, err := KeyFromDomain("", "zh-Hans", "/whatever", nil, nil, false, ""); err != ErrMissingDomain {
		t.Fatalf("KeyFromDomain(\"\") err = %v, want ErrMissingDomain", err)
	}
	// A present domain builds a key with no error.
	key, err := KeyFromDomain("trusted.example", "zh-Hans", "/whatever", nil, nil, false, "")
	if err != nil {
		t.Fatalf("KeyFromDomain err = %v, want nil", err)
	}
	if !strings.HasPrefix(key, KeyPrefix) {
		t.Fatalf("KeyFromDomain = %q, want prefix %q", key, KeyPrefix)
	}
}
