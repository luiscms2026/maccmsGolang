package siteshortcut

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// fakeSiteConfig is the test double for SiteConfig.
type fakeSiteConfig struct {
	name string
	url  string
	err  error
}

func (f *fakeSiteConfig) Site(context.Context) (string, string, error) {
	if f.err != nil {
		return "", "", f.err
	}
	return f.name, f.url, nil
}

func TestDownloadValidNameAndURL(t *testing.T) {
	svc := New(nil)
	res, err := svc.Download(context.Background(), "示例站点", "example.com/a?onclick=run", "example.test")
	if err != nil {
		t.Fatalf("Download error = %v", err)
	}

	wantURL := "http://example.com/a?onclick=run"
	if !strings.Contains(res.Content, "URL="+wantURL+"\r\n") {
		t.Fatalf("content URL line missing/mismatched:\n%s", res.Content)
	}
	if want := "[InternetShortcut]\r\nURL=" + wantURL + "\r\nIDList=\r\nIconIndex=1\r\n[{000214A0-0000-0000-C000-000000000046}]\r\nProp3=19,2\r\n"; res.Content != want {
		t.Fatalf("content = %q, want %q", res.Content, want)
	}
	if res.Filename != "示例站点.url" {
		t.Fatalf("filename = %q, want 示例站点.url", res.Filename)
	}
	if want := "attachment; filename=\"download.url\"; filename*=UTF-8''%E7%A4%BA%E4%BE%8B%E7%AB%99%E7%82%B9.url"; res.Disposition != want {
		t.Fatalf("disposition = %q, want %q", res.Disposition, want)
	}
}

func TestDownloadHTTPSchemeCaseSensitivePrefix(t *testing.T) {
	svc := New(nil)
	// v11 `substr($url, 0, 4) !== 'http'` is a byte-level, case-sensitive
	// check: only a lowercase "http" prefix avoids the prepend.
	cases := []struct {
		in, wantURL string
	}{
		{"http://x", "http://x"},
		{"https://x", "https://x"},
		{"http", "http"},
		{"HTTP://x", "http://HTTP://x"},
		{"example.com/a?onclick=run", "http://example.com/a?onclick=run"},
	}
	for _, c := range cases {
		res, err := svc.Download(context.Background(), "n", c.in, "h")
		if err != nil {
			t.Fatalf("Download(%q) error = %v", c.in, err)
		}
		if !strings.Contains(res.Content, "URL="+c.wantURL+"\r\n") {
			t.Fatalf("Download(%q) URL = %q, want URL=%q", c.in, res.Content, c.wantURL)
		}
	}
}

func TestDownloadRejectsControlByteInName(t *testing.T) {
	svc := New(nil)
	for _, name := range []string{"Safe\r\nSet-Cookie:x", "a\x00", "a\x1f", "a\x7f"} {
		_, err := svc.Download(context.Background(), name, "https://example.com/", "h")
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Download(name=%q) err = %v, want ErrValidationFailed", name, err)
		}
		if got := Code(err); got != CodeValidationFailed {
			t.Fatalf("Download(name=%q) code = %q, want %q", name, got, CodeValidationFailed)
		}
	}
}

func TestDownloadRejectsControlByteInURL(t *testing.T) {
	svc := New(nil)
	for _, url := range []string{"https://example.com/a\r\nIconFile=\\\\evil\\x", "x\x00", "x\x1f", "x\x7f"} {
		_, err := svc.Download(context.Background(), "Safe", url, "h")
		if !errors.Is(err, ErrValidationFailed) {
			t.Fatalf("Download(url=%q) err = %v, want ErrValidationFailed", url, err)
		}
		if got := Code(err); got != CodeValidationFailed {
			t.Fatalf("Download(url=%q) code = %q, want %q", url, got, CodeValidationFailed)
		}
	}
}

func TestDownloadEmptyNameFallsBackToSiteConfig(t *testing.T) {
	svc := New(&fakeSiteConfig{name: "站点", url: "https://site.example/"})
	res, err := svc.Download(context.Background(), "", "https://ignored.example", "current.example:8443")
	if err != nil {
		t.Fatalf("Download error = %v", err)
	}
	if !strings.Contains(res.Content, "URL=https://site.example/\r\n") {
		t.Fatalf("content = %q, want URL=https://site.example/", res.Content)
	}
	if res.Filename != "站点.url" {
		t.Fatalf("filename = %q, want 站点.url", res.Filename)
	}
}

func TestDownloadEmptyNameAndEmptySiteURLFallsBackToHost(t *testing.T) {
	svc := New(&fakeSiteConfig{name: "站点", url: ""})
	res, err := svc.Download(context.Background(), "", "", "current.example:8443")
	if err != nil {
		t.Fatalf("Download error = %v", err)
	}
	if !strings.Contains(res.Content, "URL=https://current.example:8443\r\n") {
		t.Fatalf("content = %q, want URL=https://current.example:8443", res.Content)
	}
}

func TestDownloadZeroStringNameIsEmpty(t *testing.T) {
	svc := New(&fakeSiteConfig{name: "站点", url: "https://site.example/"})
	res, err := svc.Download(context.Background(), "0", "https://ignored.example", "h")
	if err != nil {
		t.Fatalf("Download error = %v", err)
	}
	if !strings.Contains(res.Content, "URL=https://site.example/\r\n") {
		t.Fatalf("content = %q, want site URL fallback", res.Content)
	}
}

func TestDownloadEmptyNameStillRejectsPassedURLControlByte(t *testing.T) {
	svc := New(&fakeSiteConfig{name: "站点", url: "https://site.example/"})
	_, err := svc.Download(context.Background(), "", "https://example.com/a\x00", "h")
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("err = %v, want ErrValidationFailed (control byte in url must be rejected before fallback)", err)
	}
}

func TestDownloadFilenameStripsQuotesAndSlashes(t *testing.T) {
	svc := New(nil)
	res, err := svc.Download(context.Background(), `Safe"/\name`, "https://example.com/", "h")
	if err != nil {
		t.Fatalf("Download error = %v", err)
	}
	if res.Filename != "Safename.url" {
		t.Fatalf("filename = %q, want Safename.url", res.Filename)
	}
}

func TestDownloadSanitizedEmptyFilenameFallsBack(t *testing.T) {
	svc := New(nil)
	res, err := svc.Download(context.Background(), `"/\`, "https://example.com/", "h")
	if err != nil {
		t.Fatalf("Download error = %v", err)
	}
	if res.Filename != "download.url" {
		t.Fatalf("filename = %q, want download.url", res.Filename)
	}
	if want := "attachment; filename=\"download.url\"; filename*=UTF-8''download.url"; res.Disposition != want {
		t.Fatalf("disposition = %q, want %q", res.Disposition, want)
	}
}

func TestDownloadNilConfigIsUnsetSite(t *testing.T) {
	svc := New(nil)
	res, err := svc.Download(context.Background(), "", "https://ignored.example", "host.example")
	if err != nil {
		t.Fatalf("Download error = %v", err)
	}
	if !strings.Contains(res.Content, "URL=https://host.example\r\n") {
		t.Fatalf("content = %q, want URL=https://host.example", res.Content)
	}
	if res.Filename != "download.url" {
		t.Fatalf("filename = %q, want download.url", res.Filename)
	}
}

func TestDownloadSiteConfigErrorSurfaced(t *testing.T) {
	want := errors.New("config: read table: boom")
	svc := New(&fakeSiteConfig{err: want})
	_, err := svc.Download(context.Background(), "", "https://x", "h")
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v (config read failure surfaced)", err, want)
	}
	if Code(err) != "" {
		t.Fatalf("code = %q, want empty for non-validation error", Code(err))
	}
}

func TestDownloadRevalidatesSiteConfigValues(t *testing.T) {
	svc := New(&fakeSiteConfig{name: "bad\x00name", url: ""})
	_, err := svc.Download(context.Background(), "", "https://x", "h")
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("err = %v, want ErrValidationFailed (site name with control byte)", err)
	}

	svc = New(&fakeSiteConfig{name: "ok", url: "https://x\x00"})
	_, err = svc.Download(context.Background(), "", "https://x", "h")
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("err = %v, want ErrValidationFailed (site url with control byte)", err)
	}
}

func TestRawURLEncode(t *testing.T) {
	cases := map[string]string{
		"download.url": "download.url",
		"示例站点.url":     "%E7%A4%BA%E4%BE%8B%E7%AB%99%E7%82%B9.url",
		"a b":          "a%20b",
		"a+b":          "a%2Bb",
		"a/b":          "a%2Fb",
		"-_.~":         "-_.~",
		"Aa0":          "Aa0",
	}
	for in, want := range cases {
		if got := rawURLEncode(in); got != want {
			t.Errorf("rawURLEncode(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestD05 is the domain acceptance entry for the site shortcut slice
// (trace V10361, GET /api/site/shortcut). Run with -run '^TestD05$'.
func TestD05(t *testing.T) {
	t.Run("V10361/valid_name_url_renders_internetshortcut", testV10361Valid)
	t.Run("V10361/url_without_http_prefix_prepended", testV10361Prefix)
	t.Run("V10361/control_byte_in_name_422", testV10361NameControl)
	t.Run("V10361/control_byte_in_url_422", testV10361URLControl)
	t.Run("V10361/empty_name_falls_back_to_site_config", testV10361EmptyFallback)
	t.Run("V10361/filename_strips_quotes_and_slashes", testV10361Filename)
}

func testV10361Valid(t *testing.T) {
	svc := New(nil)
	res, err := svc.Download(context.Background(), "示例站点", "example.com/a?onclick=run", "example.test")
	if err != nil {
		t.Fatalf("Download error = %v", err)
	}
	want := "[InternetShortcut]\r\nURL=http://example.com/a?onclick=run\r\nIDList=\r\nIconIndex=1\r\n[{000214A0-0000-0000-C000-000000000046}]\r\nProp3=19,2\r\n"
	if res.Content != want {
		t.Fatalf("content mismatch:\n got: %q\nwant: %q", res.Content, want)
	}
}

func testV10361Prefix(t *testing.T) {
	svc := New(nil)
	res, err := svc.Download(context.Background(), "n", "example.com", "h")
	if err != nil {
		t.Fatalf("Download error = %v", err)
	}
	if !strings.Contains(res.Content, "URL=http://example.com\r\n") {
		t.Fatalf("content = %q, want http:// prefix", res.Content)
	}
}

func testV10361NameControl(t *testing.T) {
	svc := New(nil)
	_, err := svc.Download(context.Background(), "Safe\r\nSet-Cookie:x", "https://example.com/", "h")
	if !errors.Is(err, ErrValidationFailed) || Code(err) != CodeValidationFailed {
		t.Fatalf("err=%v code=%q, want ErrValidationFailed/validation_failed", err, Code(err))
	}
}

func testV10361URLControl(t *testing.T) {
	svc := New(nil)
	_, err := svc.Download(context.Background(), "Safe", "https://example.com/a\r\nIconFile=\\\\evil\\x", "h")
	if !errors.Is(err, ErrValidationFailed) || Code(err) != CodeValidationFailed {
		t.Fatalf("err=%v code=%q, want ErrValidationFailed/validation_failed", err, Code(err))
	}
}

func testV10361EmptyFallback(t *testing.T) {
	svc := New(&fakeSiteConfig{name: "站点", url: "https://site.example/"})
	res, err := svc.Download(context.Background(), "", "https://ignored.example", "current.example:8443")
	if err != nil {
		t.Fatalf("Download error = %v", err)
	}
	if !strings.Contains(res.Content, "URL=https://site.example/\r\n") {
		t.Fatalf("content = %q, want site config fallback", res.Content)
	}

	// site.url unset -> https://host.
	svc = New(&fakeSiteConfig{name: "站点", url: ""})
	res, err = svc.Download(context.Background(), "", "", "current.example:8443")
	if err != nil {
		t.Fatalf("Download error = %v", err)
	}
	if !strings.Contains(res.Content, "URL=https://current.example:8443\r\n") {
		t.Fatalf("content = %q, want host fallback", res.Content)
	}
}

func testV10361Filename(t *testing.T) {
	svc := New(nil)
	res, err := svc.Download(context.Background(), `Safe"/\name`, "https://example.com/", "h")
	if err != nil {
		t.Fatalf("Download error = %v", err)
	}
	if res.Filename != "Safename.url" {
		t.Fatalf("filename = %q, want Safename.url", res.Filename)
	}
}
