package art

import (
	"strings"
	"testing"
)

func TestSanitizeHTMLStripsScriptPreservesRichText(t *testing.T) {
	got := SanitizeHTML(`<p>ok</p><script>alert(1)</script><img src="/a.jpg" onerror="x">`)
	if strings.Contains(got, "<script") || strings.Contains(got, "onerror") {
		t.Fatalf("sanitizer leaked script/event: %q", got)
	}
	if !strings.Contains(got, "<p>ok</p>") || !strings.Contains(got, `<img src="/a.jpg">`) {
		t.Fatalf("sanitizer lost rich text: %q", got)
	}
}

func TestSanitizeHTMLRejectsControlCharSchemeAndVoidDataLoss(t *testing.T) {
	got := SanitizeHTML(`<a href="java&#x09;script:alert(1)">x</a>`)
	if strings.Contains(got, "javascript") {
		t.Fatalf("sanitizer leaked control-char scheme: %q", got)
	}
	got = SanitizeHTML(`<img src="data:text/html,<script>x</script>">`)
	if strings.Contains(got, "data:") {
		t.Fatalf("sanitizer leaked data: URL: %q", got)
	}
	got = SanitizeHTML(`<p>before</p><input type="text"><p>after</p>`)
	if !strings.Contains(got, "<p>before</p>") || !strings.Contains(got, "<p>after</p>") {
		t.Fatalf("sanitizer swallowed content after void element: %q", got)
	}
}

func TestSanitizeHTMLWhitelistSchemeAndSelfClosing(t *testing.T) {
	got := SanitizeHTML(`<a href="ftp://x">a</a><img src="file:///etc/passwd"><a href="mailto:a@b">m</a><a href="https://ok/x">h</a>`)
	if strings.Contains(got, "ftp:") || strings.Contains(got, "file:") || strings.Contains(got, "mailto:") {
		t.Fatalf("sanitizer leaked non-whitelisted scheme: %q", got)
	}
	if !strings.Contains(got, "https://ok/x") {
		t.Fatalf("sanitizer dropped whitelisted scheme: %q", got)
	}
	got = SanitizeHTML(`<p>before</p><iframe/><p>after</p>`)
	if !strings.Contains(got, "<p>before</p>") || !strings.Contains(got, "<p>after</p>") {
		t.Fatalf("sanitizer swallowed content after self-closing iframe: %q", got)
	}
}
