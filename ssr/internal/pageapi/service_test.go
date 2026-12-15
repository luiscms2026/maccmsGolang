package pageapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/pageapi"
)

func TestAuthenticatedPageAPI(t *testing.T) {
	token := strings.Repeat("ab", 32)
	for _, base := range []string{"http://example.invalid", "http://127.0.0.1@other.invalid", "https://user@example.invalid"} {
		if _, err := pageapi.NewAuthenticated(base, time.Second, token); err == nil {
			t.Fatal("expected transport configuration rejection")
		}
	}
	if _, err := pageapi.NewAuthenticated("http://127.0.0.1", time.Second, ""); err == nil {
		t.Fatal("empty configuration accepted")
	}
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("missing service identity")
			w.WriteHeader(401)
			return
		}
		count.Add(1)
		switch r.URL.Path {
		case "/internal/v1/pages/resolve":
			_, _ = w.Write([]byte(`{"kind":"miss","license":{"version":7}}`))
		case "/internal/v1/pages/cache":
			var got struct {
				License   json.RawMessage
				Body      []byte
				Cacheable bool
			}
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil || string(got.License) != `{"version":7}` || string(got.Body) != "page" || !got.Cacheable {
				t.Error("cache wire mismatch")
			}
		default:
			t.Error("unexpected endpoint")
		}
	}))
	defer srv.Close()
	client, err := pageapi.NewAuthenticated(srv.URL, time.Second, token)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Resolve(context.Background(), pageapi.ResolveRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if err := client.Cache(context.Background(), resp.License, []byte("page")); err != nil {
		t.Fatal(err)
	}
	if err := client.Cache(context.Background(), nil, []byte("private")); err != nil || count.Load() != 2 {
		t.Fatal("unexpected licence handling")
	}
}
