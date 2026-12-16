package upload

import (
	"context"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/source"
)

// TestFetchRemoteBlockedURLWritesNothing is G08: the SSRF guard rejects
// loopback and link-local targets before any request is issued, and nothing is
// written to the object bucket or the annex ledger.
func TestFetchRemoteBlockedURLWritesNothing(t *testing.T) {
	tr := &recordingTransport{}
	client := source.NewSafeHTTPClient(tr, publicResolver())
	store, objects, annexSvc := newAnnexFixture()
	svc := NewRemoteUploadService(NewRemoteGetter(client), NewUploadService(annexSvc))

	for _, u := range []string{"http://127.0.0.1/a.jpg", "http://169.254.1.1/a.jpg"} {
		_, err := svc.Fetch(context.Background(), u, 0, 0)
		if Code(err) != CodeRemoteBlocked {
			t.Fatalf("Fetch(%q) err = %v (%q), want upload_remote_blocked", u, err, Code(err))
		}
	}
	if tr.calls != 0 {
		t.Fatalf("transport called %d times, want 0 (blocked before any request)", tr.calls)
	}
	if store.RowCount() != 0 {
		t.Fatalf("ledger rows = %d, want 0 (blocked URL writes no annex)", store.RowCount())
	}
	if objects.Count() != 0 {
		t.Fatalf("object store count = %d, want 0 (blocked URL writes no object)", objects.Count())
	}
}

// TestFetchRemoteHTTPSuccess composes a real SafeHTTPClient (public https URL)
// with StoreRemoteImage: a synthetic JPEG is fetched, recoded and written to
// the annex ledger.
func TestFetchRemoteHTTPSuccess(t *testing.T) {
	data := makeJPEG(t)
	tr := &recordingTransport{fn: func(url string, maxBytes int) (*source.Response, error) {
		return &source.Response{Status: 200, Header: map[string]string{"content-type": "image/jpeg"}, Body: string(data)}, nil
	}}
	client := source.NewSafeHTTPClient(tr, publicResolver())
	store, objects, annexSvc := newAnnexFixture()
	svc := NewRemoteUploadService(NewRemoteGetter(client), NewUploadService(annexSvc))

	rec, err := svc.Fetch(context.Background(), "https://img.example.com/pic.jpg", 0, 0)
	if err != nil {
		t.Fatalf("Fetch err = %v, want nil", err)
	}
	if rec.Ext != "jpg" || rec.MIME != "image/jpeg" {
		t.Fatalf("record ext/mime = %q/%q, want jpg/image/jpeg", rec.Ext, rec.MIME)
	}
	if tr.calls != 1 {
		t.Fatalf("transport calls = %d, want 1", tr.calls)
	}
	if store.RowCount() != 1 || objects.Count() != 1 {
		t.Fatalf("rows/objects = %d/%d, want 1/1", store.RowCount(), objects.Count())
	}
}

// TestFetchRemoteTooLarge drives the real client's over-size abort: a response
// above the configured image cap is upload_too_large and writes nothing.
func TestFetchRemoteTooLarge(t *testing.T) {
	tr := &recordingTransport{fn: func(url string, maxBytes int) (*source.Response, error) {
		body := make([]byte, 512)
		for i := range body {
			body[i] = 'a'
		}
		return &source.Response{Status: 200, Header: map[string]string{"content-type": "application/octet-stream"}, Body: string(body)}, nil
	}}
	client := source.NewSafeHTTPClient(tr, publicResolver())
	_, objects, annexSvc := newAnnexFixture()
	cfg := DefaultConfig()
	cfg.ImageMaxSize = 100 // lower than the response body
	svc := NewRemoteUploadService(NewRemoteGetter(client), NewUploadService(annexSvc), WithConfig(func() Config { return cfg }))

	_, err := svc.Fetch(context.Background(), "https://img.example.com/big.jpg", 0, 0)
	if Code(err) != CodeTooLarge {
		t.Fatalf("err = %v (%q), want upload_too_large", err, Code(err))
	}
	if objects.Count() != 0 {
		t.Fatalf("object store count = %d, want 0", objects.Count())
	}
}

// TestClassifySourceErrRealClient locks the coupling to the source package's
// unexported SSRF-guard sentinels by exercising a real SafeHTTPClient for each
// failure kind.
func TestClassifySourceErrRealClient(t *testing.T) {
	// Blocked: literal loopback IP.
	blocked := source.NewSafeHTTPClient(&recordingTransport{}, publicResolver())
	_, err := blocked.Get(context.Background(), "http://127.0.0.1/x", 100)
	if Code(classifySourceErr(err)) != CodeRemoteBlocked {
		t.Fatalf("blocked classified as %q, want upload_remote_blocked", Code(classifySourceErr(err)))
	}

	// Over-size: response body exceeds the cap.
	over := source.NewSafeHTTPClient(&recordingTransport{fn: func(url string, maxBytes int) (*source.Response, error) {
		return &source.Response{Status: 200, Body: string(make([]byte, 200))}, nil
	}}, publicResolver())
	_, err = over.Get(context.Background(), "https://img.example.com/x", 100)
	if Code(classifySourceErr(err)) != CodeTooLarge {
		t.Fatalf("over-size classified as %q, want upload_too_large", Code(classifySourceErr(err)))
	}

	// Network: 404 response.
	net := source.NewSafeHTTPClient(&recordingTransport{fn: func(url string, maxBytes int) (*source.Response, error) {
		return &source.Response{Status: 404, Body: "not found"}, nil
	}}, publicResolver())
	_, err = net.Get(context.Background(), "https://img.example.com/x", 100)
	if Code(classifySourceErr(err)) != CodeRemoteFetchFailed {
		t.Fatalf("network classified as %q, want upload_remote_fetch_failed", Code(classifySourceErr(err)))
	}
}
