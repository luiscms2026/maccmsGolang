package aicontentseo

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/contentseo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/driver"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

// ——— fakes ———

// fixedActor resolves a fixed identity + permission set (or a fixed error).
type fixedActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (a fixedActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	if a.err != nil {
		return 0, nil, a.err
	}
	return a.id, a.set, nil
}

var errResolve = errors.New("aicontentseo: resolve failed")

// failingService scripts the contentseo surface to surface a non-contentseo
// persistence error (→ 500 internal_error).
type failingService struct{}

func (failingService) Prepare(context.Context, int64, int64, string) (contentseo.Payload, error) {
	return contentseo.Payload{}, errors.New("store not configured")
}
func (failingService) Find(context.Context, int64, int64, string) (*contentseo.SEO, error) {
	return nil, errors.New("store not configured")
}
func (failingService) Generate(context.Context, contentseo.Payload) (contentseo.SEO, error) {
	return contentseo.SEO{}, errors.New("store not configured")
}

func wildcard() *permissions.Set { return permissions.NewSet(permissions.Wildcard) }

func setOf(actions ...permissions.Action) *permissions.Set {
	return permissions.NewSet(actions...)
}

// seoConfig builds a ConfigProvider with the given enabled flag; provider is
// openai and api_key is non-empty, so canGenerate() == enabled.
func seoConfig(enabled bool) contentseo.ConfigProvider {
	return func() contentseo.Config {
		return contentseo.Config{
			Enabled:  enabled,
			APIKey:   "synthetic-key",
			Provider: "openai",
			APIBase:  "https://example.invalid/v1",
			Model:    "gpt-4o-mini",
			Timeout:  20,
			SiteName: "Test Site",
		}
	}
}

func modelJSON() string {
	return `{"title":"Interstellar (2014)","keywords":["sci-fi","space"],"description":"A journey through a wormhole."}`
}

func seedVod(store *contentseo.MemoryStore) {
	store.SeedContent(contentseo.MidVod, 7, contentseo.Content{
		Name:    "Interstellar",
		Sub:     "A journey",
		Content: "$$$<p>Space <b>exploration</b>.</p>",
		Blurb:   "A crew travels through a wormhole.",
		Year:    "2014",
		Area:    "USA",
		Lang:    "en",
	})
	store.SeedClassNames(contentseo.MidVod, 7, []string{"Sci-Fi"})
	store.SeedTagNames(contentseo.MidVod, 7, []string{"space"})
}

// newTestApi builds the adapter over the real contentseo.Service backed by a
// MemoryStore + the given driver, with the given actor. It returns the api,
// the store (for seeding/assertion) and a ready router.
func newTestApi(actor ActorResolver, cfg contentseo.ConfigProvider, d driver.Driver) (*Api, *contentseo.MemoryStore, *contentseo.Service, *gin.Engine) {
	store := contentseo.NewMemoryStore()
	seedVod(store)
	svc := contentseo.New(store, cfg, d, nil)
	api := NewApi(svc, actor)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/admin"), api)
	return api, store, svc, r
}

type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

type seoPayload struct {
	Title            string `json:"title"`
	Keywords         string `json:"keywords"`
	Description      string `json:"description"`
	GenerationStatus string `json:"generation_status"`
	SourceHash       string `json:"source_hash"`
}

type readPayload struct {
	SEO *seoPayload `json:"seo"`
}

type writePayload struct {
	State  string      `json:"state"`
	TaskID *string     `json:"task_id"`
	SEO    *seoPayload `json:"seo"`
}

func do(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}
	return w, env
}

func errorCode(t *testing.T, env envelope) string {
	t.Helper()
	var d struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(env.Data, &d); err != nil {
		t.Fatalf("decode error envelope %q: %v", env.Data, err)
	}
	return d.Error
}

func assertStatus(t *testing.T, w *httptest.ResponseRecorder, env envelope, status int, code string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d (body %s)", w.Code, status, w.Body.String())
	}
	if env.Code != 7 || errorCode(t, env) != code {
		t.Fatalf("envelope = %+v, want code 7 / error %s", env, code)
	}
}

func assertForbidden(t *testing.T, w *httptest.ResponseRecorder, env envelope) {
	t.Helper()
	assertStatus(t, w, env, http.StatusForbidden, "forbidden")
}

func assertUnauthorized(t *testing.T, w *httptest.ResponseRecorder, env envelope) {
	t.Helper()
	assertStatus(t, w, env, http.StatusUnauthorized, "unauthorized")
}

func assertValidationFailed(t *testing.T, w *httptest.ResponseRecorder, env envelope) {
	t.Helper()
	assertStatus(t, w, env, http.StatusUnprocessableEntity, "validation_failed")
}

func assertNotFound(t *testing.T, w *httptest.ResponseRecorder, env envelope) {
	t.Helper()
	assertStatus(t, w, env, http.StatusNotFound, "not_found")
}

// ——— tests ———

// TestD14AicontentseoHandler is the handler-level acceptance for V03332/V03373:
// the full read/generate round-trip through the HTTP adapter with the real
// contentseo service (MemoryStore + FakeDriver). It covers the required
// outcomes: generate → read-back status=1 with a correct source_hash; AI
// failure → fallback status=2; invalid mid/rid → 422; no permission → 403.
func TestD14AicontentseoHandler(t *testing.T) {
	t.Run("V03373_generate_persists_status_1_and_readback_matches_source_hash", func(t *testing.T) {
		fake := &driver.FakeDriver{Result: driver.Result{Text: modelJSON(), OutputTokens: 42}}
		_, _, svc, r := newTestApi(fixedActor{id: 1, set: wildcard()}, seoConfig(true), fake)

		w, env := do(t, r, http.MethodPost, "/admin/ai/content/1/7/seo", `{"lang":"zh-Hans"}`)
		if w.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("POST status=%d envelope=%+v, want 200/code 0", w.Code, env)
		}
		var wp writePayload
		if err := json.Unmarshal(env.Data, &wp); err != nil {
			t.Fatalf("decode write payload: %v", err)
		}
		if wp.State != "done" || wp.TaskID != nil || wp.SEO == nil {
			t.Fatalf("write payload = %+v, want state=done task_id=null seo!=nil", wp)
		}
		if wp.SEO.GenerationStatus != "generated" {
			t.Fatalf("generation_status = %q, want generated", wp.SEO.GenerationStatus)
		}
		// source_hash must equal sha1 of the prepared source payload (v11 persist()).
		p, err := svc.Prepare(context.Background(), contentseo.MidVod, 7, "zh-Hans")
		if err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		if wp.SEO.SourceHash != p.SourceHash() {
			t.Fatalf("source_hash = %q, want %q", wp.SEO.SourceHash, p.SourceHash())
		}
		if len(wp.SEO.SourceHash) != 40 {
			t.Fatalf("source_hash length = %d, want 40 (sha1 hex)", len(wp.SEO.SourceHash))
		}

		// Read-back via GET returns the same row: status=1, same source_hash.
		w2, env2 := do(t, r, http.MethodGet, "/admin/ai/content/1/7/seo?lang=zh-Hans", "")
		if w2.Code != http.StatusOK || env2.Code != 0 {
			t.Fatalf("GET status=%d envelope=%+v, want 200/code 0", w2.Code, env2)
		}
		var rp readPayload
		if err := json.Unmarshal(env2.Data, &rp); err != nil {
			t.Fatalf("decode read payload: %v", err)
		}
		if rp.SEO == nil {
			t.Fatalf("read seo = nil, want a stored row")
		}
		if rp.SEO.GenerationStatus != "generated" || rp.SEO.SourceHash != wp.SEO.SourceHash {
			t.Fatalf("read-back = %+v, want generated + source_hash %q", rp.SEO, wp.SEO.SourceHash)
		}
	})

	t.Run("V03373_failure_falls_back_status_2", func(t *testing.T) {
		// Disabled ai_seo config: canGenerate() false → fallback (status 2), no
		// driver call ever made.
		_, store, _, r := newTestApi(fixedActor{id: 1, set: wildcard()}, seoConfig(false), &driver.FakeDriver{})

		w, env := do(t, r, http.MethodPost, "/admin/ai/content/1/7/seo", `{"lang":"en"}`)
		if w.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("POST status=%d envelope=%+v, want 200/code 0", w.Code, env)
		}
		var wp writePayload
		if err := json.Unmarshal(env.Data, &wp); err != nil {
			t.Fatalf("decode write payload: %v", err)
		}
		if wp.SEO == nil || wp.SEO.GenerationStatus != "fallback" {
			t.Fatalf("write payload = %+v, want fallback", wp)
		}
		// The stored row must be status 2 (fallback).
		row, err := store.FindResult(context.Background(), contentseo.MidVod, 7, "en")
		if err != nil || row == nil {
			t.Fatalf("FindResult err=%v row=%v, want a stored row", err, row)
		}
		if row.Status != contentseo.StatusFallback {
			t.Fatalf("stored status = %d, want 2 (fallback)", row.Status)
		}
	})

	t.Run("V03373_driver_error_falls_back_status_2", func(t *testing.T) {
		// Enabled config but a failing driver → generate falls back (status 2).
		fake := &driver.FakeDriver{Err: errors.New("upstream down")}
		_, store, _, r := newTestApi(fixedActor{id: 1, set: wildcard()}, seoConfig(true), fake)

		w, env := do(t, r, http.MethodPost, "/admin/ai/content/1/7/seo", `{}`)
		if w.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("POST status=%d envelope=%+v, want 200/code 0", w.Code, env)
		}
		row, err := store.FindResult(context.Background(), contentseo.MidVod, 7, "zh-Hans")
		if err != nil || row == nil {
			t.Fatalf("FindResult err=%v row=%v, want a stored row", err, row)
		}
		if row.Status != contentseo.StatusFallback {
			t.Fatalf("stored status = %d, want 2 (fallback)", row.Status)
		}
	})

	t.Run("invalid_mid_422", func(t *testing.T) {
		_, _, _, r := newTestApi(fixedActor{id: 1, set: wildcard()}, seoConfig(true), &driver.FakeDriver{})
		w, env := do(t, r, http.MethodGet, "/admin/ai/content/12/7/seo", "")
		assertValidationFailed(t, w, env)
	})

	t.Run("invalid_rid_zero_422", func(t *testing.T) {
		_, _, _, r := newTestApi(fixedActor{id: 1, set: wildcard()}, seoConfig(true), &driver.FakeDriver{})
		w, env := do(t, r, http.MethodGet, "/admin/ai/content/1/0/seo", "")
		assertValidationFailed(t, w, env)
	})

	t.Run("invalid_lang_422", func(t *testing.T) {
		_, _, _, r := newTestApi(fixedActor{id: 1, set: wildcard()}, seoConfig(true), &driver.FakeDriver{})
		w, env := do(t, r, http.MethodGet, "/admin/ai/content/1/7/seo?lang=xx", "")
		assertValidationFailed(t, w, env)
	})

	t.Run("missing_content_404", func(t *testing.T) {
		_, _, _, r := newTestApi(fixedActor{id: 1, set: wildcard()}, seoConfig(true), &driver.FakeDriver{})
		w, env := do(t, r, http.MethodGet, "/admin/ai/content/1/999/seo", "")
		assertNotFound(t, w, env)
	})

	t.Run("non_digit_mid_or_id_404", func(t *testing.T) {
		_, _, _, r := newTestApi(fixedActor{id: 1, set: wildcard()}, seoConfig(true), &driver.FakeDriver{})
		w, env := do(t, r, http.MethodGet, "/admin/ai/content/abc/7/seo", "")
		assertNotFound(t, w, env)
		w2, env2 := do(t, r, http.MethodGet, "/admin/ai/content/1/xyz/seo", "")
		assertNotFound(t, w2, env2)
	})

	t.Run("post_extra_key_422", func(t *testing.T) {
		_, _, _, r := newTestApi(fixedActor{id: 1, set: wildcard()}, seoConfig(true), &driver.FakeDriver{})
		w, env := do(t, r, http.MethodPost, "/admin/ai/content/1/7/seo", `{"lang":"en","foo":1}`)
		assertValidationFailed(t, w, env)
	})

	t.Run("get_no_result_returns_null_seo", func(t *testing.T) {
		_, _, _, r := newTestApi(fixedActor{id: 1, set: wildcard()}, seoConfig(true), &driver.FakeDriver{})
		w, env := do(t, r, http.MethodGet, "/admin/ai/content/1/7/seo", "")
		if w.Code != http.StatusOK || env.Code != 0 {
			t.Fatalf("GET status=%d envelope=%+v, want 200/code 0", w.Code, env)
		}
		var rp readPayload
		if err := json.Unmarshal(env.Data, &rp); err != nil {
			t.Fatalf("decode read payload: %v", err)
		}
		if rp.SEO != nil {
			t.Fatalf("read seo = %+v, want null", rp.SEO)
		}
	})
}

// TestD14AicontentseoAuthorization covers the permission gate (V03332/V03373
// 403/401 negative cases): no point → 403; resolve failure → 401; a set holding
// only the wrong action → 403; nil actor → 403. Each runs before any service
// call (no side effect on the store).
func TestD14AicontentseoAuthorization(t *testing.T) {
	t.Run("read_without_permission_403", func(t *testing.T) {
		_, _, _, r := newTestApi(fixedActor{id: 1, set: setOf()}, seoConfig(true), &driver.FakeDriver{})
		w, env := do(t, r, http.MethodGet, "/admin/ai/content/1/7/seo", "")
		assertForbidden(t, w, env)
	})

	t.Run("write_without_permission_403", func(t *testing.T) {
		_, _, _, r := newTestApi(fixedActor{id: 1, set: setOf()}, seoConfig(true), &driver.FakeDriver{})
		w, env := do(t, r, http.MethodPost, "/admin/ai/content/1/7/seo", `{}`)
		assertForbidden(t, w, env)
	})

	t.Run("read_point_does_not_authorize_write_403", func(t *testing.T) {
		readOnly := setOf(actionRead)
		_, _, _, r := newTestApi(fixedActor{id: 1, set: readOnly}, seoConfig(true), &driver.FakeDriver{})
		w, env := do(t, r, http.MethodPost, "/admin/ai/content/1/7/seo", `{}`)
		assertForbidden(t, w, env)
		// read is allowed for the same actor.
		w2, env2 := do(t, r, http.MethodGet, "/admin/ai/content/1/7/seo", "")
		if w2.Code != http.StatusOK || env2.Code != 0 {
			t.Fatalf("GET with read point status=%d envelope=%+v, want 200", w2.Code, env2)
		}
	})

	t.Run("write_point_does_not_authorize_read_403", func(t *testing.T) {
		writeOnly := setOf(actionWrite)
		_, _, _, r := newTestApi(fixedActor{id: 1, set: writeOnly}, seoConfig(true), &driver.FakeDriver{})
		w, env := do(t, r, http.MethodGet, "/admin/ai/content/1/7/seo", "")
		assertForbidden(t, w, env)
	})

	t.Run("resolve_failure_401", func(t *testing.T) {
		_, _, _, r := newTestApi(fixedActor{err: errResolve}, seoConfig(true), &driver.FakeDriver{})
		w, env := do(t, r, http.MethodGet, "/admin/ai/content/1/7/seo", "")
		assertUnauthorized(t, w, env)
	})

	t.Run("nil_actor_403", func(t *testing.T) {
		_, _, _, r := newTestApi(nil, seoConfig(true), &driver.FakeDriver{})
		w, env := do(t, r, http.MethodGet, "/admin/ai/content/1/7/seo", "")
		assertForbidden(t, w, env)
	})
}

// TestD14AicontentseoInternalError covers the unrecognized-service-error mapping
// (→ 500 internal_error) without leaking detail.
func TestD14AicontentseoInternalError(t *testing.T) {
	api := NewApi(failingService{}, fixedActor{id: 1, set: wildcard()})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/admin"), api)

	w, env := do(t, r, http.MethodGet, "/admin/ai/content/1/7/seo", "")
	if w.Code != http.StatusInternalServerError || env.Code != 7 || errorCode(t, env) != "internal_error" {
		t.Fatalf("status=%d envelope=%+v, want 500/internal_error", w.Code, env)
	}
}
