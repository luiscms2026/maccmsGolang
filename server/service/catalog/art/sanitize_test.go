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
