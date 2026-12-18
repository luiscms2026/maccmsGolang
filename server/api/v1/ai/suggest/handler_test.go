package suggest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	svcsuggest "github.com/flipped-aurora/gin-vue-admin/server/service/aichat/suggest"
	"github.com/gin-gonic/gin"
)

// --- fakes implementing the service's narrow ports ---

type fakeTitles struct {
	rows      []svcsuggest.Title
	err       error
	gotPrefix string
	gotLimit  int
}

func (f *fakeTitles) Titles(_ context.Context, prefix string, limit int) ([]svcsuggest.Title, error) {
	f.gotPrefix = prefix
	f.gotLimit = limit
	return f.rows, f.err
}

type fakeHot struct {
	config []string
	hot    []string
	hotErr error
}

func (f *fakeHot) ConfigHotWords(context.Context) ([]string, error) { return f.config, nil }
func (f *fakeHot) HotWords(context.Context, int, int) ([]string, error) {
	return f.hot, f.hotErr
}

type fakeRate struct {
	counts map[string]int64
	err    error
}

func (f *fakeRate) Incr(_ context.Context, key string, _ int64) (int64, error) {
	if f.err != nil {
		return 0, f.err
	}
	if f.counts == nil {
		f.counts = map[string]int64{}
	}
	f.counts[key]++
	return f.counts[key], nil
}

// --- helpers ---

func newService(cfg svcsuggest.Config, titles svcsuggest.TitleFinder, hot svcsuggest.HotWordProvider, rate svcsuggest.RateStore) *svcsuggest.Service {
	return svcsuggest.New(func() svcsuggest.Config { return cfg }, titles, hot, rate,
		svcsuggest.WithClock(func() time.Time { return time.Unix(1_700_000_000, 0) }))
}

func enabledConfig() svcsuggest.Config {
	return svcsuggest.Config{Enabled: true, ResponsesEnabled: true, SuggestRateIP: 0, SuggestRateWindowSec: 60}
}

// doGet runs one GET through a fresh router (the /api group prefix) and returns
// the recorder. remoteAddr defaults to a fixed client address when empty.
func doGet(api *Api, path string, headers map[string]string, remoteAddr string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitSuggestRouter(r.Group("/api"), api)
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if remoteAddr == "" {
		remoteAddr = "1.2.3.4:5678"
	}
	req.RemoteAddr = remoteAddr
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// envelope is the v11 front-end success/failure envelope.
type envelope struct {
	Status  string          `json:"status"`
	Data    json.RawMessage `json:"data"`
	TraceID string          `json:"trace_id"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
}

func decodeEnvelope(t *testing.T, w *httptest.ResponseRecorder) envelope {
	t.Helper()
	var e envelope
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatalf("decode envelope: %v (body %q)", err, w.Body.String())
	}
	return e
}

// itemsPayload is the success data shape this adapter emits (v11 ['items'=>…]).
type itemsPayload struct {
	Items []svcsuggest.Item `json:"items"`
}

func decodeItems(t *testing.T, e envelope) itemsPayload {
	t.Helper()
	var p itemsPayload
	if err := json.Unmarshal(e.Data, &p); err != nil {
		t.Fatalf("decode items: %v (data %q)", err, string(e.Data))
	}
	return p
}

func assertError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d (body %q)", w.Code, status, w.Body.String())
	}
	e := decodeEnvelope(t, w)
	if e.Status != "error" {
		t.Fatalf("status field = %q, want error", e.Status)
	}
	if e.Error != code {
		t.Fatalf("error = %q, want %q", e.Error, code)
	}
	if e.Message == "" {
		t.Fatalf("message empty, want localized text")
	}
	if e.TraceID == "" {
		t.Fatalf("trace_id empty")
	}
}

// --- TestD14Suggest: V23990 positive + negative cases at the HTTP adapter ---

func TestD14Suggest(t *testing.T) {
	t.Run("positive_q_returns_titles_then_hot_with_fast_plan", func(t *testing.T) {
		svc := newService(enabledConfig(),
			&fakeTitles{rows: []svcsuggest.Title{
				{ID: 2, Name: "星际穿越"},
				{ID: 1, Name: "星际迷航"},
			}},
			&fakeHot{config: []string{"星际穿越", "热门"}, hot: []string{"星际", "星际迷航"}},
			nil,
		)
		api := NewApi(svc)

		w := doGet(api, "/api/ai/suggest?q=星际", nil, "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		if got := w.Header().Get("X-Trace-Id"); got == "" {
			t.Fatalf("X-Trace-Id empty")
		}
		// v11 suggest does not set Content-Language (unlike POST /api/ai/chat).
		if got := w.Header().Get("Content-Language"); got != "" {
			t.Fatalf("Content-Language = %q, want empty (suggest sets none)", got)
		}

		e := decodeEnvelope(t, w)
		if e.Status != "ok" {
			t.Fatalf("status field = %q, want ok", e.Status)
		}
		if e.TraceID == "" {
			t.Fatalf("trace_id empty")
		}

		p := decodeItems(t, e)
		if len(p.Items) == 0 {
			t.Fatalf("items empty, want non-empty")
		}
		// De-dup by lower-cased text; every item carries an executable fast plan.
		seen := map[string]bool{}
		for _, it := range p.Items {
			if it.Text == "" {
				t.Fatalf("item has empty text: %+v", it)
			}
			if it.Plan.Input != it.Text {
				t.Fatalf("item plan.input = %q, want %q", it.Plan.Input, it.Text)
			}
			if it.Plan.Metadata.SearchMode != svcsuggest.ModeFast {
				t.Fatalf("item plan search_mode = %q, want %q", it.Plan.Metadata.SearchMode, svcsuggest.ModeFast)
			}
			k := strings.ToLower(it.Text)
			if seen[k] {
				t.Fatalf("duplicate item %q", it.Text)
			}
			seen[k] = true
		}
		// Titles first (with id), then hot words containing q.
		if p.Items[0].Kind != svcsuggest.KindTitle || p.Items[0].ID == nil {
			t.Fatalf("first item = %+v, want a title with id", p.Items[0])
		}
		// 2 titles + 1 non-duplicate hot word.
		if len(p.Items) != 3 {
			t.Fatalf("items = %d, want 3 (2 titles + 1 hot word after dedup)", len(p.Items))
		}
	})

	t.Run("positive_empty_q_returns_hot_words", func(t *testing.T) {
		svc := newService(enabledConfig(), nil,
			&fakeHot{config: []string{"热词一", "热词二"}, hot: []string{"热词三"}}, nil)
		api := NewApi(svc)

		w := doGet(api, "/api/ai/suggest", nil, "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		p := decodeItems(t, decodeEnvelope(t, w))
		want := []string{"热词一", "热词二", "热词三"}
		if len(p.Items) != len(want) {
			t.Fatalf("items = %v, want %v", p.Items, want)
		}
		for i, wd := range want {
			if p.Items[i].Text != wd || p.Items[i].Kind != svcsuggest.KindHot || p.Items[i].ID != nil {
				t.Fatalf("item %d = %+v, want hot %q without id", i, p.Items[i], wd)
			}
		}
	})

	t.Run("negative_disabled_404", func(t *testing.T) {
		cfg := enabledConfig()
		cfg.Enabled = false
		api := NewApi(newService(cfg, nil, nil, nil))
		w := doGet(api, "/api/ai/suggest?q=x", nil, "")
		assertError(t, w, http.StatusNotFound, "not_found")
	})

	t.Run("negative_responses_disabled_404", func(t *testing.T) {
		cfg := enabledConfig()
		cfg.ResponsesEnabled = false
		api := NewApi(newService(cfg, nil, nil, nil))
		w := doGet(api, "/api/ai/suggest?q=x", nil, "")
		assertError(t, w, http.StatusNotFound, "not_found")
	})

	t.Run("negative_extra_param_422", func(t *testing.T) {
		api := NewApi(newService(enabledConfig(), nil, nil, nil))
		w := doGet(api, "/api/ai/suggest?q=x&foo=1", nil, "")
		assertError(t, w, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("negative_non_string_q_422", func(t *testing.T) {
		// q passed twice is the Go-side shape of PHP's array-valued q[] (non-string).
		api := NewApi(newService(enabledConfig(), nil, nil, nil))
		w := doGet(api, "/api/ai/suggest?q=a&q=b", nil, "")
		assertError(t, w, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("negative_title_store_failure_500", func(t *testing.T) {
		svc := newService(enabledConfig(),
			&fakeTitles{err: errors.New("db down")}, nil, nil)
		api := NewApi(svc)
		w := doGet(api, "/api/ai/suggest?q=星际", nil, "")
		assertError(t, w, http.StatusInternalServerError, "internal_error")
	})

	t.Run("nil_service_fails_closed_500", func(t *testing.T) {
		api := NewApi(nil)
		w := doGet(api, "/api/ai/suggest?q=x", nil, "")
		assertError(t, w, http.StatusInternalServerError, "internal_error")
	})

	t.Run("rate_limit_exceeded_empty_list_200", func(t *testing.T) {
		cfg := enabledConfig()
		cfg.SuggestRateIP = 1
		cfg.SuggestRateWindowSec = 60
		rate := &fakeRate{}
		svc := newService(cfg,
			&fakeTitles{rows: []svcsuggest.Title{{ID: 1, Name: "星际"}}},
			&fakeHot{config: []string{"热词"}}, rate)
		api := NewApi(svc)

		if w := doGet(api, "/api/ai/suggest?q=星际", nil, "9.9.9.9:1234"); w.Code != http.StatusOK {
			t.Fatalf("first call status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		w := doGet(api, "/api/ai/suggest?q=星际", nil, "9.9.9.9:1234")
		if w.Code != http.StatusOK {
			t.Fatalf("second call status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		e := decodeEnvelope(t, w)
		if e.Status != "ok" {
			t.Fatalf("status field = %q, want ok", e.Status)
		}
		p := decodeItems(t, e)
		if p.Items == nil || len(p.Items) != 0 {
			t.Fatalf("items = %v, want empty list (rate limited)", p.Items)
		}
		if !strings.Contains(w.Body.String(), `"items":[]`) {
			t.Fatalf("body must emit items as an empty array, got %q", w.Body.String())
		}
	})

	t.Run("valkey_down_passes_through_200", func(t *testing.T) {
		cfg := enabledConfig()
		cfg.SuggestRateIP = 5
		svc := newService(cfg,
			&fakeTitles{rows: []svcsuggest.Title{{ID: 1, Name: "星际"}}},
			nil, &fakeRate{err: errors.New("valkey down")})
		api := NewApi(svc)

		w := doGet(api, "/api/ai/suggest?q=星际", nil, "")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %q)", w.Code, w.Body.String())
		}
		p := decodeItems(t, decodeEnvelope(t, w))
		if len(p.Items) == 0 {
			t.Fatalf("items empty, want non-empty (valkey down passes through)")
		}
	})

	t.Run("trace_id_header_reused_and_echoed", func(t *testing.T) {
		svc := newService(enabledConfig(),
			&fakeTitles{rows: []svcsuggest.Title{{ID: 1, Name: "星际"}}}, nil, nil)
		api := NewApi(svc)

		const tid = "0123456789abcdef0123456789abcdef"
		w := doGet(api, "/api/ai/suggest?q=星际", map[string]string{"X-Trace-Id": tid}, "")
		if got := w.Header().Get("X-Trace-Id"); got != tid {
			t.Fatalf("X-Trace-Id = %q, want reused %q", got, tid)
		}
		e := decodeEnvelope(t, w)
		if e.TraceID != tid {
			t.Fatalf("trace_id = %q, want %q", e.TraceID, tid)
		}
	})
}
