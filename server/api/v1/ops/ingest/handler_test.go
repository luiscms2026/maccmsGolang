package ingest

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	ingestsvc "github.com/flipped-aurora/gin-vue-admin/server/service/ops/ingest"
	"github.com/gin-gonic/gin"
)

// newTestAPI wires a MemoryStore as both limiter and buffer, mirroring the
// service package's test helper, and returns the store so tests can observe
// the buffered writes (防空跑: the handler must actually reach the service).
func newTestAPI(cfg ingestsvc.Config) (*IngestApi, *ingestsvc.MemoryStore) {
	store := ingestsvc.NewMemoryStore()
	svc := ingestsvc.New(cfg, store, store)
	return NewIngestApi(svc, cfg), store
}

// newRouter builds a test engine with the three beacon endpoints mounted on
// the public (empty-prefix) group, exactly the URLs the front-end uses.
func newRouter(api *IngestApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitIngestRouter(r.Group(""), api)
	return r
}

// frontEnvelope is the v11 front-end envelope (status/data or
// status/error/message, both with trace_id) for decoding.
type frontEnvelope struct {
	Status  string          `json:"status"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
	TraceID string          `json:"trace_id"`
}

func doJSON(t *testing.T, r *gin.Engine, method, path, body, remoteIP string, headers map[string]string) (*httptest.ResponseRecorder, frontEnvelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	if remoteIP != "" {
		req.RemoteAddr = remoteIP + ":1234"
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env frontEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

// decodeSessionData decodes the success data envelope as {session_id}.
func decodeSessionData(t *testing.T, env frontEnvelope) sessionData {
	t.Helper()
	var d sessionData
	if err := json.Unmarshal(env.Data, &d); err != nil {
		t.Fatalf("decode data %s: %v", string(env.Data), err)
	}
	return d
}

// decodeEventsData decodes the success data envelope as {session_id, accepted}.
func decodeEventsData(t *testing.T, env frontEnvelope) eventsData {
	t.Helper()
	var d eventsData
	if err := json.Unmarshal(env.Data, &d); err != nil {
		t.Fatalf("decode data %s: %v", string(env.Data), err)
	}
	return d
}

func mustValidSessionID(t *testing.T) string {
	t.Helper()
	s := ingestsvc.GenerateSessionID()
	if !ingestsvc.IsValidSessionID(s) {
		t.Fatalf("GenerateSessionID() = %q, want valid", s)
	}
	return s
}

// TestD15 is the D15 domain entry for the HTTP layer of the three anonymous
// beacon endpoints (trace.tsv V32366/V32458/V32526). The service-level rules
// (whitelist, session_id, bot, rate buckets) are covered in
// service/ops/ingest/TestD15; these subtests assert the HTTP mapping only.
func TestD15(t *testing.T) {
	t.Run("V32366", func(t *testing.T) { testPvHTTP(t) })
	t.Run("V32458", func(t *testing.T) { testHeartbeatHTTP(t) })
	t.Run("V32526", func(t *testing.T) { testEventsHTTP(t) })
}

func testPvHTTP(t *testing.T) {
	api, store := newTestAPI(ingestsvc.DefaultConfig())
	r := newRouter(api)

	t.Run("whitelist out key is 422 validation_failed", func(t *testing.T) {
		w, env := doJSON(t, r, http.MethodPost, PvPath, `{"foo":"x","route":"/"}`, "", nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		if env.Status != "error" || env.Error != "validation_failed" {
			t.Fatalf("envelope = %#v, want error/validation_failed", env)
		}
		if store.PageviewCount() != 0 {
			t.Fatalf("pageview buffer = %d, want 0 (rejected must not write)", store.PageviewCount())
		}
	})

	t.Run("bad session_id is 422 validation_failed", func(t *testing.T) {
		w, env := doJSON(t, r, http.MethodPost, PvPath, `{"session_id":"bad!","route":"/"}`, "", nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		if env.Error != "validation_failed" {
			t.Fatalf("error = %q, want validation_failed", env.Error)
		}
	})

	t.Run("missing route is 422 validation_failed", func(t *testing.T) {
		w, env := doJSON(t, r, http.MethodPost, PvPath, `{"session_id":"`+mustValidSessionID(t)+`"}`, "", nil)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d, want 422", w.Code)
		}
		if env.Error != "validation_failed" {
			t.Fatalf("error = %q, want validation_failed", env.Error)
		}
	})

	t.Run("legal returns 200 session_id and writes one pageview", func(t *testing.T) {
		sid := mustValidSessionID(t)
		w, env := doJSON(t, r, http.MethodPost, PvPath,
			`{"session_id":"`+sid+`","route":"/","content_ref":"vod-1","source":"utm_a"}`, "198.51.100.7", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", w.Code)
		}
		if env.Status != "ok" {
			t.Fatalf("status = %q, want ok", env.Status)
		}
		if got := decodeSessionData(t, env).SessionID; got != sid {
			t.Fatalf("session_id = %q, want %q (echo claim)", got, sid)
		}
		if store.PageviewCount() != 1 || store.SessionCount() != 1 {
			t.Fatalf("buffers = (%d pageviews, %d sessions), want (1,1)", store.PageviewCount(), store.SessionCount())
		}
	})

	t.Run("absent session_id generates a fresh valid one", func(t *testing.T) {
		w, env := doJSON(t, r, http.MethodPost, PvPath, `{"route":"/vod/1"}`, "", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", w.Code)
		}
		sid := decodeSessionData(t, env).SessionID
		if !ingestsvc.IsValidSessionID(sid) {
			t.Fatalf("generated session_id = %q, want /^[0-9a-f]{32}$/", sid)
		}
	})

	t.Run("public: no credentials required", func(t *testing.T) {
		// No Authorization header, no cookies: the endpoint is anonymous.
		w, _ := doJSON(t, r, http.MethodPost, PvPath, `{"route":"/"}`, "", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (public group)", w.Code)
		}
	})
}

func testHeartbeatHTTP(t *testing.T) {
	api, store := newTestAPI(ingestsvc.DefaultConfig())
	r := newRouter(api)

	t.Run("whitelist out key is 422 validation_failed", func(t *testing.T) {
		w, env := doJSON(t, r, http.MethodPost, HeartbeatPath, `{"route":"/","content_ref":"x"}`, "", nil)
		if w.Code != http.StatusUnprocessableEntity || env.Error != "validation_failed" {
			t.Fatalf("got (%d, %q), want (422, validation_failed)", w.Code, env.Error)
		}
	})

	t.Run("bad session_id is 422 validation_failed", func(t *testing.T) {
		w, env := doJSON(t, r, http.MethodPost, HeartbeatPath, `{"session_id":"not-hex","route":"/"}`, "", nil)
		if w.Code != http.StatusUnprocessableEntity || env.Error != "validation_failed" {
			t.Fatalf("got (%d, %q), want (422, validation_failed)", w.Code, env.Error)
		}
	})

	t.Run("legal returns 200 session_id and writes one pageview", func(t *testing.T) {
		sid := mustValidSessionID(t)
		w, env := doJSON(t, r, http.MethodPost, HeartbeatPath, `{"session_id":"`+sid+`","route":"/"}`, "", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", w.Code)
		}
		if got := decodeSessionData(t, env).SessionID; got != sid {
			t.Fatalf("session_id = %q, want %q", got, sid)
		}
		if store.PageviewCount() != 1 {
			t.Fatalf("pageview buffer = %d, want 1 (heartbeat writes one stat_pv)", store.PageviewCount())
		}
	})
}

func testEventsHTTP(t *testing.T) {
	api, store := newTestAPI(ingestsvc.DefaultConfig())
	r := newRouter(api)

	t.Run("legal returns 200 session_id and accepted count", func(t *testing.T) {
		sid := mustValidSessionID(t)
		body := `{"session_id":"` + sid + `","events":[{"name":"vod_play_start","properties":{"mid":1}},{"name":"vod_favorite","properties":{"mid":1}}]}`
		w, env := doJSON(t, r, http.MethodPost, EventsPath, body, "", nil)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", w.Code)
		}
		d := decodeEventsData(t, env)
		if d.SessionID != sid {
			t.Fatalf("session_id = %q, want %q", d.SessionID, sid)
		}
		if d.Accepted != 2 {
			t.Fatalf("accepted = %d, want 2", d.Accepted)
		}
		if got := len(store.Events()); got != 2 {
			t.Fatalf("event buffer = %d, want 2", got)
		}
	})

	t.Run("empty events array is 422 validation_failed", func(t *testing.T) {
		w, env := doJSON(t, r, http.MethodPost, EventsPath, `{"events":[]}`, "", nil)
		if w.Code != http.StatusUnprocessableEntity || env.Error != "validation_failed" {
			t.Fatalf("got (%d, %q), want (422, validation_failed)", w.Code, env.Error)
		}
	})

	t.Run("whitelist out key is 422 validation_failed", func(t *testing.T) {
		w, env := doJSON(t, r, http.MethodPost, EventsPath, `{"events":[{"name":"x"}],"extra":1}`, "", nil)
		if w.Code != http.StatusUnprocessableEntity || env.Error != "validation_failed" {
			t.Fatalf("got (%d, %q), want (422, validation_failed)", w.Code, env.Error)
		}
	})

	t.Run("bad session_id is 422 validation_failed", func(t *testing.T) {
		w, env := doJSON(t, r, http.MethodPost, EventsPath, `{"session_id":"UPPER!","events":[{"name":"x"}]}`, "", nil)
		if w.Code != http.StatusUnprocessableEntity || env.Error != "validation_failed" {
			t.Fatalf("got (%d, %q), want (422, validation_failed)", w.Code, env.Error)
		}
	})
}

// TestRateLimit429 covers the too_many_requests mapping: over the source-IP
// bucket the handler returns 429 with a Retry-After header, and a different
// source IP is independently counted.
func TestRateLimit429(t *testing.T) {
	cfg := ingestsvc.Config{RateWindowSec: 60, RateLimitIP: 1}
	api, _ := newTestAPI(cfg)
	r := newRouter(api)

	first := func() *httptest.ResponseRecorder {
		w, _ := doJSON(t, r, http.MethodPost, PvPath, `{"route":"/vod/1"}`, "198.51.100.7", nil)
		return w
	}
	if w := first(); w.Code != http.StatusOK {
		t.Fatalf("first request status = %d, want 200", w.Code)
	}

	w, env := doJSON(t, r, http.MethodPost, PvPath, `{"route":"/vod/1"}`, "198.51.100.7", nil)
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("second request status = %d, want 429", w.Code)
	}
	if env.Status != "error" || env.Error != "too_many_requests" {
		t.Fatalf("envelope = %#v, want error/too_many_requests", env)
	}
	if ra := w.Header().Get("Retry-After"); ra == "" {
		t.Fatalf("Retry-After header missing on 429")
	}

	// Different source IP has its own bucket.
	w2, _ := doJSON(t, r, http.MethodPost, PvPath, `{"route":"/vod/1"}`, "198.51.101.9", nil)
	if w2.Code != http.StatusOK {
		t.Fatalf("different-IP status = %d, want 200", w2.Code)
	}
}

// TestTraceID covers the v11 trace_id contract: a valid X-Trace-Id header is
// reused, an invalid or absent one is regenerated, and the header is written
// back and matches the envelope body.
func TestTraceID(t *testing.T) {
	api, _ := newTestAPI(ingestsvc.DefaultConfig())
	r := newRouter(api)

	const claimed = "0123456789abcdef0123456789abcdef"
	w, env := doJSON(t, r, http.MethodPost, PvPath, `{"route":"/"}`, "", map[string]string{"X-Trace-Id": claimed})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if env.TraceID != claimed {
		t.Fatalf("trace_id = %q, want reused %q", env.TraceID, claimed)
	}
	if got := w.Header().Get("X-Trace-Id"); got != claimed {
		t.Fatalf("X-Trace-Id header = %q, want %q", got, claimed)
	}

	// Invalid header is regenerated (not echoed back).
	w2, env2 := doJSON(t, r, http.MethodPost, PvPath, `{"route":"/"}`, "", map[string]string{"X-Trace-Id": "not-valid"})
	if w2.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w2.Code)
	}
	if env2.TraceID == "not-valid" {
		t.Fatalf("invalid X-Trace-Id was echoed back verbatim")
	}
	if !isValidTraceID(env2.TraceID) {
		t.Fatalf("generated trace_id = %q, want 32 lowercase hex", env2.TraceID)
	}
	if got := w2.Header().Get("X-Trace-Id"); got != env2.TraceID {
		t.Fatalf("X-Trace-Id header %q != body trace_id %q", got, env2.TraceID)
	}

	// Absent header generates one.
	w3, env3 := doJSON(t, r, http.MethodPost, PvPath, `{"route":"/"}`, "", nil)
	if w3.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w3.Code)
	}
	if !isValidTraceID(env3.TraceID) {
		t.Fatalf("generated trace_id = %q, want 32 lowercase hex", env3.TraceID)
	}
}
