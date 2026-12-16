package adclick

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"testing"

	adclicksvc "github.com/flipped-aurora/gin-vue-admin/server/service/builder/adclick"
	"github.com/gin-gonic/gin"
)

// testSecret mirrors the service package's test secret (a raw 64-hex string,
// SHA-256'd into the AES key by the token code).
const testSecret = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// memLinks is the in-memory LinkResolver double: it answers from a
// slot\0id -> link map and can be forced to fail.
type memLinks struct {
	links map[string]string
	err   error
}

func newMemLinks() *memLinks { return &memLinks{links: map[string]string{}} }

func (m *memLinks) set(slot string, id int64, link string) {
	m.links[slot+"\x00"+strconv.FormatInt(id, 10)] = link
}

func (m *memLinks) AdRowLink(_ context.Context, slot string, id int64) (string, error) {
	if m.err != nil {
		return "", m.err
	}
	return m.links[slot+"\x00"+strconv.FormatInt(id, 10)], nil
}

// memEvents is the in-memory StatEventWriter double: it records every call and
// can be forced to fail.
type memEvents struct {
	records []adclicksvc.EventRecord
	err     error
}

func (m *memEvents) RecordAdClick(_ context.Context, rec adclicksvc.EventRecord) error {
	if m.err != nil {
		return m.err
	}
	m.records = append(m.records, rec)
	return nil
}

// newTestAPI wires a real adclick.Service over the doubles and wraps it in the
// HTTP adapter, returning the events double so tests can observe the service's
// behaviour (防空跑: the handler must actually reach the service, not fabricate
// a 302).
func newTestAPI(links adclicksvc.LinkResolver, events *memEvents) (*AdClickApi, *memEvents) {
	svc := adclicksvc.New(testSecret, links, events)
	return NewAdClickApi(svc), events
}

// newRouter builds a test engine with the endpoint mounted on the public
// (empty-prefix) group, exactly the URL the rendered ad slot points at.
func newRouter(api *AdClickApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitAdClickRouter(r.Group(""), api)
	return r
}

// doClick issues GET /ad/click with the given query values, percent-encoding
// them exactly as a real browser would (a token's base64 "+/=" must survive the
// query string intact).
func doClick(t *testing.T, r *gin.Engine, values url.Values) *httptest.ResponseRecorder {
	t.Helper()
	path := ClickPath
	if len(values) > 0 {
		path += "?" + values.Encode()
	}
	req := httptest.NewRequest(http.MethodGet, path, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func validToken(t *testing.T, id int64, slot string, ts int64) string {
	t.Helper()
	tok, err := adclicksvc.Encrypt(testSecret, adclicksvc.Payload{ID: id, Slot: slot, TS: ts})
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	return tok
}

// TestD06 is the domain-06 builder entry for the HTTP layer of the ad-click
// redirect (trace.tsv V25072). The service-level rules (token parse, link
// resolution, stat_event failure) are covered in service/builder/adclick; these
// subtests assert the HTTP mapping only: the 302 status, the Location target,
// the Cache-Control: no-store header and the request-context forwarding.
func TestD06(t *testing.T) {
	t.Run("V25072", func(t *testing.T) {
		t.Run("invalid_token_redirects_home_zero_events", testV25072InvalidToken)
		t.Run("valid_token_redirects_configured_link_no_store", testV25072ValidToken)
		t.Run("stat_event_failure_still_redirects", testV25072StatEventFailure)
		t.Run("request_context_forwarded", testV25072ContextForwarded)
	})
}

func testV25072InvalidToken(t *testing.T) {
	links := newMemLinks()
	links.set("home_grid_h", 42, "https://promo.example.com/landing")
	events := &memEvents{}
	api, ev := newTestAPI(links, events)
	r := newRouter(api)

	cases := []struct {
		name   string
		values url.Values
	}{
		{"no_t_param", nil},
		{"empty_t", url.Values{"t": {""}}},
		{"plain_string", url.Values{"t": {"not-a-token"}}},
		{"bad_base64", url.Values{"t": {adclicksvc.Prefix + "!!!not-base64!!!"}}},
	}
	// A structurally-valid but wrong-secret ciphertext must also fall back.
	wrongSecret, err := adclicksvc.Encrypt("a-different-secret", adclicksvc.Payload{ID: 42, Slot: "home_grid_h", TS: 1750000020})
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	cases = append(cases, struct {
		name   string
		values url.Values
	}{"wrong_secret", url.Values{"t": {wrongSecret}}})

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := doClick(t, r, tc.values)
			if w.Code != http.StatusFound {
				t.Fatalf("status = %d, want 302", w.Code)
			}
			if loc := w.Header().Get("Location"); loc != "/" {
				t.Fatalf("Location = %q, want /", loc)
			}
			if len(ev.records) != 0 {
				t.Fatalf("stat_event records = %d, want 0 (invalid token must not write)", len(ev.records))
			}
		})
	}
}

func testV25072ValidToken(t *testing.T) {
	const (
		slot = "home_grid_h"
		id   = int64(42)
		ts   = int64(1750000020)
		link = "https://promo.example.com/landing"
	)
	links := newMemLinks()
	links.set(slot, id, link)
	events := &memEvents{}
	api, ev := newTestAPI(links, events)
	r := newRouter(api)

	tok := validToken(t, id, slot, ts)
	w := doClick(t, r, url.Values{"t": {tok}})

	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != link {
		t.Fatalf("Location = %q, want %q", loc, link)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", cc)
	}
	if len(ev.records) != 1 {
		t.Fatalf("stat_event records = %d, want 1", len(ev.records))
	}
	if got := ev.records[0].Event; got.Slot != slot || got.RowID != id || got.LinkTS != ts {
		t.Fatalf("event = %#v, want slot=%q row_id=%d link_ts=%d", got, slot, id, ts)
	}
}

func testV25072StatEventFailure(t *testing.T) {
	const link = "https://promo.example.com/landing"
	links := newMemLinks()
	links.set("home_grid_h", 42, link)
	events := &memEvents{err: context.Canceled}
	api, _ := newTestAPI(links, events)
	r := newRouter(api)

	tok := validToken(t, 42, "home_grid_h", 1750000020)
	w := doClick(t, r, url.Values{"t": {tok}})

	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302 (stat_event failure must not change the redirect)", w.Code)
	}
	if loc := w.Header().Get("Location"); loc != link {
		t.Fatalf("Location = %q, want %q", loc, link)
	}
	if cc := w.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", cc)
	}
}

func testV25072ContextForwarded(t *testing.T) {
	const link = "https://promo.example.com/landing"
	links := newMemLinks()
	links.set("home_grid_h", 42, link)
	events := &memEvents{}
	api, ev := newTestAPI(links, events)
	r := newRouter(api)

	tok := validToken(t, 42, "home_grid_h", 1750000020)
	req := httptest.NewRequest(http.MethodGet, ClickPath+"?t="+url.QueryEscape(tok), nil)
	req.RemoteAddr = "1.2.3.4:5678"
	req.Header.Set("User-Agent", "test-agent")
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: "sid-1"})
	req.AddCookie(&http.Cookie{Name: visitorCookie, Value: "vid-1"})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusFound {
		t.Fatalf("status = %d, want 302", w.Code)
	}
	if len(ev.records) != 1 {
		t.Fatalf("stat_event records = %d, want 1", len(ev.records))
	}
	rec := ev.records[0]
	if rec.IP != "1.2.3.4" {
		t.Errorf("record ip = %q, want 1.2.3.4 (RemoteIP, not forwarded headers)", rec.IP)
	}
	if rec.UserAgent != "test-agent" {
		t.Errorf("record ua = %q, want test-agent", rec.UserAgent)
	}
	if rec.SessionID == nil || *rec.SessionID != "sid-1" {
		t.Errorf("record session_id = %v, want sid-1", rec.SessionID)
	}
	if rec.VisitorID == nil || *rec.VisitorID != "vid-1" {
		t.Errorf("record visitor_id = %v, want vid-1", rec.VisitorID)
	}
	if rec.UserID != 0 {
		t.Errorf("record user_id = %d, want 0 (guest: member resolution out of scope)", rec.UserID)
	}
}
