package pwa

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// --- fakes ---

type fakeSiteName struct {
	name string
	err  error
}

func (f *fakeSiteName) SiteName(context.Context, *int64) (string, error) {
	return f.name, f.err
}

type fakeMaskable struct {
	exists bool
	err    error
}

func (f *fakeMaskable) MaskableIconExists(context.Context) (bool, error) {
	return f.exists, f.err
}

func hexSHA1(b []byte) string {
	s := sha1.Sum(b)
	return hex.EncodeToString(s[:])
}

// --- ETag / If-None-Match ---

func TestETagIsQuotedSHA1(t *testing.T) {
	body := []byte("hello")
	want := `"` + hexSHA1(body) + `"`
	if got := ETag(body); got != want {
		t.Fatalf("ETag = %q, want %q", got, want)
	}
}

func TestIfNoneMatchHitsWeakComparison(t *testing.T) {
	etag := `"abc123"`

	// Strong match, weak candidate (W/ prefix stripped), star, and a list
	// containing the weak form — all hit.
	for _, h := range []string{
		`"abc123"`,
		`W/"abc123"`,
		`*`,
		`W/"dead", "abc123"`,
		`  W/"abc123"  `,
	} {
		if !IfNoneMatchHits(h, etag) {
			t.Fatalf("IfNoneMatchHits(%q, %q) = false, want true", h, etag)
		}
	}

	// Mismatches must not hit.
	for _, h := range []string{
		`"abc1234"`,
		`W/"abc12"`,
		``,
		`W/"other"`,
	} {
		if IfNoneMatchHits(h, etag) {
			t.Fatalf("IfNoneMatchHits(%q, %q) = true, want false", h, etag)
		}
	}
}

// --- Manifest ---

func TestManifestDefaultSiteRootDir(t *testing.T) {
	svc := New(nil, Langs{}, nil)
	body, etag, err := svc.Manifest(context.Background(), nil, "")
	if err != nil {
		t.Fatalf("Manifest: %v", err)
	}
	if etag != `"`+hexSHA1(body)+`"` {
		t.Fatalf("etag = %q, want sha1(body)", etag)
	}

	want := `{"name":"maccms","short_name":"maccms","id":"/","scope":"/","start_url":"/?utm_source=pwa",` +
		`"display":"standalone","handle_links":"not-preferred","capture_links":"none",` +
		`"theme_color":"#40cc92","background_color":"#ffffff",` +
		`"icons":[{"src":"/theme/default/images/pwa/icon-192.png","sizes":"192x192","type":"image/png","purpose":"any"},` +
		`{"src":"/theme/default/images/pwa/icon-512.png","sizes":"512x512","type":"image/png","purpose":"any"}]}`
	if string(body) != want {
		t.Fatalf("manifest body mismatch:\n got: %s\nwant: %s", body, want)
	}
}

func TestManifestSiteNameFromProviderAndTruncation(t *testing.T) {
	long := "这是一个非常长的站点名称超过十二个字符"
	svc := New(&fakeSiteName{name: long}, Langs{}, nil)

	body, _, err := svc.Manifest(context.Background(), int64Ptr(7), "/")
	if err != nil {
		t.Fatalf("Manifest: %v", err)
	}
	var m manifest
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if m.Name != long {
		t.Fatalf("name = %q, want %q", m.Name, long)
	}
	if got := []rune(m.ShortName); len(got) != 12 || string(got) != string([]rune(long)[:12]) {
		t.Fatalf("short_name = %q (len %d), want first 12 runes %q", m.ShortName, len(got), string([]rune(long)[:12]))
	}
}

func TestManifestInstallDirPrefix(t *testing.T) {
	svc := New(nil, Langs{}, &fakeMaskable{exists: true})
	body, _, err := svc.Manifest(context.Background(), nil, "/a/")
	if err != nil {
		t.Fatalf("Manifest: %v", err)
	}
	var m manifest
	if err := json.Unmarshal(body, &m); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if m.ID != "/a/" || m.Scope != "/a/" || m.StartURL != "/a/?utm_source=pwa" {
		t.Fatalf("id/scope/start_url = %q/%q/%q, want /a/ /a/ /a/?utm_source=pwa", m.ID, m.Scope, m.StartURL)
	}
	if len(m.Icons) != 3 {
		t.Fatalf("icons = %d, want 3 (maskable present)", len(m.Icons))
	}
	wantSrc := []string{
		"/a/theme/default/images/pwa/icon-192.png",
		"/a/theme/default/images/pwa/icon-512.png",
		"/a/theme/default/images/pwa/icon-512-maskable.png",
	}
	for i, ic := range m.Icons {
		if ic.Src != wantSrc[i] {
			t.Fatalf("icons[%d].src = %q, want %q", i, ic.Src, wantSrc[i])
		}
	}
	if m.Icons[2].Purpose != "maskable" {
		t.Fatalf("icons[2].purpose = %q, want maskable", m.Icons[2].Purpose)
	}
}

func TestManifestProviderErrorSurfaces(t *testing.T) {
	svc := New(&fakeSiteName{err: errors.New("db down")}, Langs{}, nil)
	if _, _, err := svc.Manifest(context.Background(), nil, "/"); err == nil {
		t.Fatal("Manifest with failing site provider returned nil error")
	}
	svc2 := New(nil, Langs{}, &fakeMaskable{err: errors.New("fs down")})
	if _, _, err := svc2.Manifest(context.Background(), nil, "/"); err == nil {
		t.Fatal("Manifest with failing maskable provider returned nil error")
	}
}

// --- ServiceWorker ---

func TestServiceWorkerTemplateFaithfulAndInjected(t *testing.T) {
	// Byte-faithfulness lock: sha1 of the embedded template must equal the
	// v11 PwaServiceWorkerTemplate::SOURCE digest (see the PHP reference).
	const wantSourceSHA1 = "be1ee87ead59b9bdfe6ae7fb878103ee3f90a1d2"
	if got := sha1Hex(serviceWorkerSource); got != wantSourceSHA1 {
		t.Fatalf("serviceWorkerSource sha1 = %s, want %s (template transcription drifted)", got, wantSourceSHA1)
	}

	svc := New(nil, Langs{}, nil)
	body, etag, err := svc.ServiceWorker("/")
	if err != nil {
		t.Fatalf("ServiceWorker: %v", err)
	}
	if etag != `"`+hexSHA1(body)+`"` {
		t.Fatalf("etag = %q, want sha1(body)", etag)
	}

	content := string(body)
	if strings.Contains(content, versionPlaceholder) || strings.Contains(content, pathPlaceholder) {
		t.Fatalf("content still contains a placeholder")
	}
	// Version = first 12 hex chars of sha1(template), injected as the
	// CACHE_VERSION literal (CACHE_NAME is assembled at runtime).
	if wantVersion := wantSourceSHA1[:12]; !strings.Contains(content, "var CACHE_VERSION = '"+wantVersion+"';") {
		t.Fatalf("content missing injected cache version %q", wantVersion)
	}
	// Root dir → MAC_PATH = "/".
	if !strings.Contains(content, "var MAC_PATH = '/';") {
		t.Fatalf("content missing MAC_PATH '/' for root dir")
	}
}

func TestServiceWorkerSubdirPath(t *testing.T) {
	svc := New(nil, Langs{}, nil)
	body, _, err := svc.ServiceWorker("/sub/")
	if err != nil {
		t.Fatalf("ServiceWorker: %v", err)
	}
	content := string(body)
	if !strings.Contains(content, "var MAC_PATH = '/sub/';") {
		t.Fatalf("content missing MAC_PATH '/sub/'")
	}
	if !strings.Contains(content, "var OFFLINE_URL = '/sub/pwa/offline';") {
		t.Fatalf("content missing prefixed OFFLINE_URL")
	}
}

// --- OfflineHtml / ResolveLang ---

func TestOfflineHtmlDefaultLang(t *testing.T) {
	svc := New(nil, Langs{Allowed: allLangs(), Default: "zh-Hans"}, nil)
	body, etag, err := svc.OfflineHtml("")
	if err != nil {
		t.Fatalf("OfflineHtml: %v", err)
	}
	if etag != `"`+hexSHA1(body)+`"` {
		t.Fatalf("etag = %q, want sha1(body)", etag)
	}
	s := string(body)
	if !strings.Contains(s, `<html lang="zh-Hans">`) {
		t.Fatalf("missing zh-Hans lang attribute")
	}
	if !strings.Contains(s, "当前无法连接网络") || !strings.Contains(s, "返回首页") {
		t.Fatalf("missing zh-Hans texts")
	}
	if strings.Contains(s, "<script") || strings.Contains(s, "serviceWorker") {
		t.Fatalf("offline shell must have no script / SW registration")
	}
}

func TestOfflineHtmlRequestedLang(t *testing.T) {
	svc := New(nil, Langs{Allowed: allLangs(), Default: "zh-Hans"}, nil)
	body, _, err := svc.OfflineHtml("en")
	if err != nil {
		t.Fatalf("OfflineHtml: %v", err)
	}
	s := string(body)
	if !strings.Contains(s, `<html lang="en">`) || !strings.Contains(s, "You are offline") {
		t.Fatalf("missing en lang/texts: %s", s)
	}
}

func TestOfflineHtmlEscapesTexts(t *testing.T) {
	// A malicious site name would not flow here (texts are fixed), but the
	// escape path is exercised through the lang attribute and texts: assert
	// the PHP htmlspecialchars(ENT_QUOTES) mapping holds on the renderer.
	got := escapeHTML(`<a href="x" onclick='y'>&</a>`)
	want := `&lt;a href=&quot;x&quot; onclick=&#039;y&#039;&gt;&amp;&lt;/a&gt;`
	if got != want {
		t.Fatalf("escapeHTML = %q, want %q", got, want)
	}
}

func TestResolveLangFallbacks(t *testing.T) {
	allowed := allLangs()
	svc := New(nil, Langs{Allowed: allowed, Default: "en", DefaultLang: "zh-Hans"}, nil)

	if got := svc.ResolveLang("ja"); got != "ja" {
		t.Fatalf("ResolveLang(ja) = %q, want ja", got)
	}
	if got := svc.ResolveLang("evil"); got != "en" {
		t.Fatalf("ResolveLang(evil) = %q, want default en", got)
	}
	if got := svc.ResolveLang(""); got != "en" {
		t.Fatalf("ResolveLang(\"\") = %q, want default en", got)
	}

	// Default itself disallowed → fall back to DefaultLang.
	svc2 := New(nil, Langs{Allowed: []string{"en", "ja"}, Default: "pt", DefaultLang: "zh-Hans"}, nil)
	if got := svc2.ResolveLang("ko"); got != "zh-Hans" {
		t.Fatalf("ResolveLang(ko) with disallowed default = %q, want zh-Hans", got)
	}

	// No DefaultLang configured → DefaultLang constant.
	svc3 := New(nil, Langs{Allowed: []string{"en"}, Default: "ja"}, nil)
	if got := svc3.ResolveLang("de"); got != DefaultLang {
		t.Fatalf("ResolveLang(de) with empty DefaultLang = %q, want %q", got, DefaultLang)
	}
}

func allLangs() []string {
	return []string{"zh-Hans", "zh-Hant", "en", "ja", "ko", "de", "es", "fr", "pt"}
}

func int64Ptr(v int64) *int64 { return &v }
