package meilihttp

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/gateway"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/meilisync"
)

// clientForServer builds a Client pointed at an httptest.Server, filling the
// scheme/host/port from its URL so production config plumbing is still
// exercised end-to-end.
func clientForServer(t *testing.T, srv *httptest.Server, cfg Config) *Client {
	t.Helper()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatalf("parse server url: %v", err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatalf("parse server port: %v", err)
	}
	cfg.Scheme = u.Scheme
	cfg.Host = u.Hostname()
	cfg.Port = port
	return New(cfg)
}

// recorded is the shape one test server writes to a buffered channel so the
// test can assert method/path/headers/body.
type recorded struct {
	method  string
	path    string
	auth    string
	accept  string
	content string
	body    []byte
}

// newRecorderServer returns an httptest server that records each request and
// responds with the given status/body.
func newRecorderServer(t *testing.T, status int, body string, respond func(r *recorded) (int, string)) (*httptest.Server, chan recorded) {
	t.Helper()
	ch := make(chan recorded, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bodyBytes, _ := readBody(r)
		rec := recorded{
			method:  r.Method,
			path:    r.URL.RequestURI(),
			auth:    r.Header.Get("Authorization"),
			accept:  r.Header.Get("Accept"),
			content: r.Header.Get("Content-Type"),
			body:    bodyBytes,
		}
		ch <- rec
		st, bd := status, body
		if respond != nil {
			st, bd = respond(&rec)
		}
		w.WriteHeader(st)
		if bd != "" {
			_, _ = w.Write([]byte(bd))
		}
	}))
	t.Cleanup(srv.Close)
	return srv, ch
}

func readBody(r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	return io.ReadAll(r.Body)
}

// searchResponseJSON is a representative Meili /search envelope with three
// hits in a deliberately non-trivial order plus an estimatedTotalHits.
const searchResponseJSON = `{"hits":[{"mid":2,"rid":10},{"mid":1,"rid":5},{"mid":12,"rid":7}],"estimatedTotalHits":42,"processingTimeMs":1,"query":"x"}`

func TestSearchPathBodyAndOrderedHits(t *testing.T) {
	srv, ch := newRecorderServer(t, http.StatusOK, searchResponseJSON, nil)
	c := clientForServer(t, srv, Config{APIKey: "test-key"})

	resp, err := c.Search(context.Background(), "content_zh-hans", gateway.SearchParams{
		Q:                    "hëllo",
		Filter:               "(mid = 1 OR mid = 2) AND NOT ((mid = 1 OR mid = 2) AND type_id IN [5, 7])",
		Limit:                20,
		Offset:               10,
		AttributesToRetrieve: []string{"mid", "rid"},
	})
	if err != nil {
		t.Fatalf("Search error = %v, want nil", err)
	}

	// Ordered {mid,id} recall is preserved (Meili relevance order).
	wantHits := []gateway.RawHit{{Mid: 2, Rid: 10}, {Mid: 1, Rid: 5}, {Mid: 12, Rid: 7}}
	if !reflect.DeepEqual(resp.Hits, wantHits) {
		t.Fatalf("Hits = %+v, want %+v", resp.Hits, wantHits)
	}
	if resp.EstimatedTotalHits == nil || *resp.EstimatedTotalHits != 42 {
		t.Fatalf("EstimatedTotalHits = %v, want 42", resp.EstimatedTotalHits)
	}

	// Request path and body must match the v11 MeiliClient shape.
	rec := <-ch
	if rec.method != http.MethodPost {
		t.Fatalf("method = %q, want POST", rec.method)
	}
	if rec.path != "/indexes/content_zh-hans/search" {
		t.Fatalf("path = %q, want /indexes/content_zh-hans/search", rec.path)
	}
	if rec.auth != "Bearer test-key" {
		t.Fatalf("Authorization = %q, want Bearer test-key", rec.auth)
	}
	if rec.accept != "application/json" {
		t.Fatalf("Accept = %q, want application/json", rec.accept)
	}
	if rec.content != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", rec.content)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.body, &body); err != nil {
		t.Fatalf("body not decodable JSON: %v (%s)", err, rec.body)
	}
	if body["q"] != "hëllo" || body["filter"] != "(mid = 1 OR mid = 2) AND NOT ((mid = 1 OR mid = 2) AND type_id IN [5, 7])" {
		t.Fatalf("body q/filter = %v / %v, want exact Meili keys", body["q"], body["filter"])
	}
	if body["limit"] != float64(20) || body["offset"] != float64(10) {
		t.Fatalf("body limit/offset = %v / %v, want 20 / 10", body["limit"], body["offset"])
	}
	wantAttrs := []any{"mid", "rid"}
	if !reflect.DeepEqual(body["attributesToRetrieve"], wantAttrs) {
		t.Fatalf("attributesToRetrieve = %v, want [mid rid]", body["attributesToRetrieve"])
	}
}

func TestSearchUnreachableReturnsError(t *testing.T) {
	// Port 1 on loopback is not listening → connection refused.
	c := New(Config{Scheme: "http", Host: "127.0.0.1", Port: 1, Timeout: 2 * time.Second})

	_, err := c.Search(context.Background(), "u", gateway.SearchParams{Q: "x"})
	if err == nil {
		t.Fatalf("Search error = nil, want non-nil (unreachable)")
	}
}

func TestSearchNon2xxReturnsError(t *testing.T) {
	srv, _ := newRecorderServer(t, http.StatusInternalServerError, `{"message":"boom"}`, nil)
	c := clientForServer(t, srv, Config{})

	_, err := c.Search(context.Background(), "u", gateway.SearchParams{Q: "x"})
	if err == nil {
		t.Fatalf("Search error = nil, want non-nil (500)")
	}
	if !strings.Contains(err.Error(), "500") {
		t.Fatalf("error = %v, want it to mention status 500", err)
	}
}

func TestSearchUndecodableBodyReturnsError(t *testing.T) {
	srv, _ := newRecorderServer(t, http.StatusOK, "not-json", nil)
	c := clientForServer(t, srv, Config{})

	_, err := c.Search(context.Background(), "u", gateway.SearchParams{Q: "x"})
	if err == nil {
		t.Fatalf("Search error = nil, want non-nil (undecodable body)")
	}
}

func TestSearchEmptyBodyReturnsError(t *testing.T) {
	srv, _ := newRecorderServer(t, http.StatusOK, "", nil)
	c := clientForServer(t, srv, Config{})

	_, err := c.Search(context.Background(), "u", gateway.SearchParams{Q: "x"})
	if err == nil {
		t.Fatalf("Search error = nil, want non-nil (empty body)")
	}
}

func TestSearchTimeoutReturnsError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"hits":[]}`))
	}))
	t.Cleanup(srv.Close)
	c := clientForServer(t, srv, Config{Timeout: 50 * time.Millisecond})

	start := time.Now()
	_, err := c.Search(context.Background(), "u", gateway.SearchParams{Q: "x"})
	if err == nil {
		t.Fatalf("Search error = nil, want non-nil (timeout)")
	}
	if elapsed := time.Since(start); elapsed > 400*time.Millisecond {
		t.Fatalf("timeout took %v, want ~50ms (client timeout not honored)", elapsed)
	}
}

func TestAddOrUpdateDocumentsPathAndBody(t *testing.T) {
	srv, ch := newRecorderServer(t, http.StatusAccepted, `{"taskUid":1,"status":"enqueued"}`, nil)
	c := clientForServer(t, srv, Config{APIKey: "k"})

	docs := []map[string]any{
		{"id": "1_7", "mid": 1, "rid": 7, "name": "电影"},
		{"id": "2_3", "mid": 2, "rid": 3, "name": "文章"},
	}
	if err := c.AddOrUpdateDocuments(context.Background(), "content_zh-hans", docs); err != nil {
		t.Fatalf("AddOrUpdateDocuments error = %v, want nil", err)
	}

	rec := <-ch
	if rec.method != http.MethodPost {
		t.Fatalf("method = %q, want POST", rec.method)
	}
	if rec.path != "/indexes/content_zh-hans/documents?primaryKey=id" {
		t.Fatalf("path = %q, want /indexes/content_zh-hans/documents?primaryKey=id", rec.path)
	}
	if rec.content != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", rec.content)
	}
	var body []map[string]any
	if err := json.Unmarshal(rec.body, &body); err != nil {
		t.Fatalf("body not decodable JSON: %v (%s)", err, rec.body)
	}
	if len(body) != 2 || body[0]["rid"] != float64(7) || body[1]["rid"] != float64(3) {
		t.Fatalf("body = %v, want the two docs in order", body)
	}
}

func TestDeleteDocumentsPathAndBody(t *testing.T) {
	srv, ch := newRecorderServer(t, http.StatusAccepted, `{"taskUid":2,"status":"enqueued"}`, nil)
	c := clientForServer(t, srv, Config{})

	ids := []string{"1_2", "1_3", "1_4"}
	if err := c.DeleteDocuments(context.Background(), "content_zh-hans", ids); err != nil {
		t.Fatalf("DeleteDocuments error = %v, want nil", err)
	}

	rec := <-ch
	if rec.method != http.MethodPost {
		t.Fatalf("method = %q, want POST", rec.method)
	}
	if rec.path != "/indexes/content_zh-hans/documents/delete-batch" {
		t.Fatalf("path = %q, want /indexes/content_zh-hans/documents/delete-batch", rec.path)
	}
	var body []string
	if err := json.Unmarshal(rec.body, &body); err != nil {
		t.Fatalf("body not decodable JSON: %v (%s)", err, rec.body)
	}
	if !reflect.DeepEqual(body, ids) {
		t.Fatalf("body = %v, want %v", body, ids)
	}
}

// The no-op contract: empty docs/ids must make zero HTTP requests. We point the
// client at an unreachable address so any accidental request would return a
// non-nil error — a nil error therefore proves no request was attempted.
func TestEmptyDocsAndIDsAreNoOp(t *testing.T) {
	c := New(Config{Scheme: "http", Host: "127.0.0.1", Port: 1, Timeout: time.Second})
	ctx := context.Background()

	if err := c.AddOrUpdateDocuments(ctx, "u", nil); err != nil {
		t.Fatalf("nil docs = %v, want nil no-op", err)
	}
	if err := c.AddOrUpdateDocuments(ctx, "u", []map[string]any{}); err != nil {
		t.Fatalf("empty docs = %v, want nil no-op", err)
	}
	if err := c.DeleteDocuments(ctx, "u", nil); err != nil {
		t.Fatalf("nil ids = %v, want nil no-op", err)
	}
	if err := c.DeleteDocuments(ctx, "u", []string{}); err != nil {
		t.Fatalf("empty ids = %v, want nil no-op", err)
	}
}

// The same no-op contract, asserted via a counting server so zero requests is
// observed directly (not just inferred from a nil error).
func TestEmptyDocsAndIDsSendZeroRequests(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	c := clientForServer(t, srv, Config{})

	_ = c.AddOrUpdateDocuments(context.Background(), "u", nil)
	_ = c.AddOrUpdateDocuments(context.Background(), "u", []map[string]any{})
	_ = c.DeleteDocuments(context.Background(), "u", nil)
	_ = c.DeleteDocuments(context.Background(), "u", []string{})

	mu.Lock()
	defer mu.Unlock()
	if hits != 0 {
		t.Fatalf("server received %d requests, want 0 (empty docs/ids must be no-op)", hits)
	}
}

func TestAddOrUpdateDocumentsNon2xxReturnsError(t *testing.T) {
	srv, _ := newRecorderServer(t, http.StatusBadRequest, `{"message":"bad"}`, nil)
	c := clientForServer(t, srv, Config{})

	err := c.AddOrUpdateDocuments(context.Background(), "u", []map[string]any{{"id": "1_1"}})
	if err == nil {
		t.Fatalf("error = nil, want non-nil (400)")
	}
}

func TestDeleteDocumentsUndecodableBodyReturnsError(t *testing.T) {
	srv, _ := newRecorderServer(t, http.StatusAccepted, "not-json", nil)
	c := clientForServer(t, srv, Config{})

	err := c.DeleteDocuments(context.Background(), "u", []string{"1_1"})
	if err == nil {
		t.Fatalf("error = nil, want non-nil (undecodable body)")
	}
}

func TestNoAuthHeaderWhenKeyEmpty(t *testing.T) {
	srv, ch := newRecorderServer(t, http.StatusOK, searchResponseJSON, nil)
	c := clientForServer(t, srv, Config{})

	_, err := c.Search(context.Background(), "u", gateway.SearchParams{Q: "x"})
	if err != nil {
		t.Fatalf("Search error = %v, want nil", err)
	}
	rec := <-ch
	if rec.auth != "" {
		t.Fatalf("Authorization = %q, want empty (no key configured)", rec.auth)
	}
}

func TestBaseURLOf(t *testing.T) {
	cases := []struct {
		name string
		cfg  Config
		want string
	}{
		{"defaults", Config{}, "http://127.0.0.1:7700"},
		{"https", Config{Scheme: "https", Host: "meili.internal", Port: 8800}, "https://meili.internal:8800"},
		{"scheme fallback", Config{Scheme: "ftp", Host: "h", Port: 1}, "http://h:1"},
	}
	for _, cse := range cases {
		t.Run(cse.name, func(t *testing.T) {
			if got := baseURLOf(cse.cfg); got != cse.want {
				t.Fatalf("baseURLOf(%+v) = %q, want %q", cse.cfg, got, cse.want)
			}
		})
	}
}

// The adapter must satisfy both client boundaries; the compile-time assertions
// in client.go already prove it, and this test pins the shapes explicitly so a
// future signature drift fails the package tests rather than a distant caller.
func TestClientSatisfiesBothInterfaces(t *testing.T) {
	var c *Client
	var _ gateway.Client = c
	var _ meilisync.Client = c
	_ = fmt.Sprint(c) // keep c referenced
}

// memStore is a minimal in-memory gateway.Store for wiring the adapter into the
// real gateway.Search call path in TestGatewaySearchEndToEnd (breaker stays
// closed, success only clears the failure counter).
type memStore struct{}

func (memStore) Eval(context.Context, string, []string, ...any) (int64, error) { return 0, nil }
func (memStore) Exists(context.Context, string) (bool, error)                  { return false, nil }
func (memStore) Del(context.Context, string) error                             { return nil }

// TestGatewaySearchEndToEnd wires the production HTTP adapter into the real
// gateway.MeiliGateway and proves the full acceptance path: a httptest Meili
// stand-in returning {hits, estimatedTotalHits} becomes an ordered {mid,id}
// recall (rid → id) with ok=true, so the caller would take the Meili branch
// rather than fall back to MySQL.
func TestGatewaySearchEndToEnd(t *testing.T) {
	srv, _ := newRecorderServer(t, http.StatusOK, searchResponseJSON, nil)
	c := clientForServer(t, srv, Config{})

	breaker := gateway.NewBreaker(memStore{}, gateway.BreakerConfig{Threshold: 3, Cooldown: 60 * time.Second})
	g := gateway.NewGateway(
		func() gateway.Config { return gateway.Config{Enabled: true, IndexUID: "content_zh-hans"} },
		breaker,
		c,
		nil,
	)

	hits, ok := g.Search(context.Background(), "x", []int{1, 2, 12}, 20, 0, true, nil)
	if !ok || hits == nil {
		t.Fatalf("gateway.Search = %v, %v want result, true", hits, ok)
	}
	want := []gateway.Hit{{Mid: 2, ID: 10}, {Mid: 1, ID: 5}, {Mid: 12, ID: 7}}
	if !reflect.DeepEqual(hits.Items, want) {
		t.Fatalf("Items = %+v, want ordered %+v", hits.Items, want)
	}
	if hits.Total != 42 {
		t.Fatalf("Total = %d, want 42 (estimatedTotalHits)", hits.Total)
	}
}
