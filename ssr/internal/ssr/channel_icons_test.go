package ssr

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// TestServeChannelIcon proves the SSR serves the five embedded channel_strip
// desktop icons at the public /page-builder-components/channel_strip/icons/
// path, with the image/svg+xml content type, and 404s unknown/unsafe names.
func TestServeChannelIcon(t *testing.T) {
	for _, name := range []string{"channel-hot", "channel-rank", "channel-manga", "channel-art", "channel-topic"} {
		req := httptest.NewRequest(http.MethodGet, "/page-builder-components/channel_strip/icons/"+name+".svg", nil)
		rec := httptest.NewRecorder()
		if !serveChannelIcon(rec, req) {
			t.Fatalf("serveChannelIcon(%s) = false, want handled", name)
		}
		if rec.Code != http.StatusOK {
			t.Fatalf("serveChannelIcon(%s) status = %d, want 200", name, rec.Code)
		}
		if ct := rec.Header().Get("Content-Type"); ct != "image/svg+xml" {
			t.Fatalf("serveChannelIcon(%s) content-type = %q, want image/svg+xml", name, ct)
		}
		if !strings.Contains(rec.Body.String(), "<svg") {
			t.Fatalf("serveChannelIcon(%s) body is not an svg", name)
		}
	}

	// unknown name and path traversal are 404, not 500.
	for _, p := range []string{
		"/page-builder-components/channel_strip/icons/nope.svg",
		"/page-builder-components/channel_strip/icons/../channel-hot.svg",
		"/page-builder-components/channel_strip/icons/channel-hot",
	} {
		req := httptest.NewRequest(http.MethodGet, p, nil)
		rec := httptest.NewRecorder()
		if !serveChannelIcon(rec, req) {
			t.Fatalf("serveChannelIcon(%q) = false, want handled (404)", p)
		}
		if rec.Code != http.StatusNotFound {
			t.Fatalf("serveChannelIcon(%q) status = %d, want 404", p, rec.Code)
		}
	}

	// a non-icon path is not handled.
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	if serveChannelIcon(httptest.NewRecorder(), req) {
		t.Fatal("serveChannelIcon(/) must report not-handled")
	}
}
