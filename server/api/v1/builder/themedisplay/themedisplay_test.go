package themedisplay

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	themedisplaysvc "github.com/flipped-aurora/gin-vue-admin/server/service/builder/themedisplay"
	"github.com/gin-gonic/gin"
)

// hexTraceID matches a valid trace id: exactly 32 lowercase hex chars.
var hexTraceID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// failingStore is a synthetic Repository whose every call returns err. It is
// used to prove the adapter maps any service failure to 500 internal_error
// without echoing the underlying error text.
type failingStore struct{ err error }

func (s failingStore) GetRow(context.Context) (themedisplaysvc.Row, error) {
	return nil, s.err
}

func (s failingStore) Upsert(context.Context, themedisplaysvc.Row) error {
	return s.err
}

// envelope is the v11 front-end body for decoding.
type envelope struct {
	Status  string          `json:"status"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
	TraceID string          `json:"trace_id"`
}

func newRouter(api *ThemeDisplayApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitThemeDisplayRouter(r.Group("/api"), api)
	return r
}

func newMemoryAPI() *ThemeDisplayApi {
	return NewThemeDisplayApi(themedisplaysvc.NewMemoryStore(), themedisplaysvc.NewMemoryCache())
}

// do drives the real handler through a gin engine and decodes the envelope.
func do(t *testing.T, r *gin.Engine, method, path string, header map[string]string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	for k, v := range header {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

// groupNum reads a nested numeric field from a decoded public config.
func groupNum(t *testing.T, data map[string]any, group, key string) float64 {
	t.Helper()
	m, ok := data[group].(map[string]any)
	if !ok {
		t.Fatalf("group %q = %T, want object", group, data[group])
	}
	v, ok := m[key]
	if !ok {
		t.Fatalf("group %q missing key %q", group, key)
	}
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	default:
		t.Fatalf("group %q key %q = %T, want number", group, key, v)
		return -1
	}
}

func groupStr(t *testing.T, data map[string]any, group, key string) string {
	t.Helper()
	m, ok := data[group].(map[string]any)
	if !ok {
		t.Fatalf("group %q = %T, want object", group, data[group])
	}
	v, ok := m[key]
	if !ok {
		t.Fatalf("group %q missing key %q", group, key)
	}
	s, ok := v.(string)
	if !ok {
		t.Fatalf("group %q key %q = %T, want string", group, key, v)
	}
	return s
}

// TestD06 is the D06 domain entry for the public theme-display HTTP slice. It
// runs the V10468 acceptance (reference/raw/trace.tsv line 115): success
// structure (34 groups with defaults merged), the no-auth boundary, and the
// service-error → 500 no-leak counter-example.
func TestD06(t *testing.T) {
	t.Run("V10468", func(t *testing.T) {
		t.Run("returns_34_groups_with_defaults", testV10468Defaults)
		t.Run("partial_seed_defaults_filled", testV10468PartialSeedDefaults)
		t.Run("no_auth_accessible", testV10468NoAuth)
		t.Run("service_error_500_no_leak", testV10468ServiceErrorNoLeak)
		t.Run("trace_id_reuse_and_generate", testV10468TraceID)
	})
}

func testV10468Defaults(t *testing.T) {
	api := newMemoryAPI()
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, ThemeDisplayPath, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}
	if !hexTraceID.MatchString(env.TraceID) {
		t.Fatalf("trace_id = %q, want 32 lowercase hex", env.TraceID)
	}
	if w.Header().Get("X-Trace-Id") != env.TraceID {
		t.Fatalf("X-Trace-Id header = %q, want %q", w.Header().Get("X-Trace-Id"), env.TraceID)
	}

	var data map[string]any
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if len(data) != 34 {
		t.Fatalf("data groups = %d, want exactly 34", len(data))
	}
	for _, g := range themedisplaysvc.Groups {
		if _, ok := data[g]; !ok {
			t.Errorf("missing group %q", g)
		}
	}
	// Defaults are merged in (empty store): scalar-wrapped and lazy shapes.
	if got := groupStr(t, data, "head", "text"); got != "" {
		t.Fatalf("head.text = %q, want default empty", got)
	}
	if groupNum(t, data, "vod", "hnum") != 6 {
		t.Fatalf("vod.hnum = %v, want default 6", groupNum(t, data, "vod", "hnum"))
	}
	if lazy, ok := data["lazy"].(string); !ok || lazy != "" {
		t.Fatalf("lazy = %#v, want default empty string", data["lazy"])
	}
}

func testV10468PartialSeedDefaults(t *testing.T) {
	store := themedisplaysvc.NewMemoryStore()
	// Seed only one group: vod.hnum = 8. Every other group must be filled
	// with its default (defaults ⊕ stored values).
	store.Seed(themedisplaysvc.Row{"vod_hnum": 8})
	api := NewThemeDisplayApi(store, themedisplaysvc.NewMemoryCache())
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, ThemeDisplayPath, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data map[string]any
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	if len(data) != 34 {
		t.Fatalf("data groups = %d, want exactly 34", len(data))
	}
	if groupNum(t, data, "vod", "hnum") != 8 {
		t.Fatalf("vod.hnum = %v, want stored 8", groupNum(t, data, "vod", "hnum"))
	}
	// A group that was never written still shows its default, proving the
	// default fill is not skipped when some stored values exist.
	if got := groupStr(t, data, "head", "text"); got != "" {
		t.Fatalf("head.text = %q, want default empty", got)
	}
}

func testV10468NoAuth(t *testing.T) {
	api := newMemoryAPI()
	r := newRouter(api)

	// No Authorization header at all: 200 (public endpoint).
	w, env := do(t, r, http.MethodGet, ThemeDisplayPath, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("no-credential status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "ok" {
		t.Fatalf("status = %q, want ok", env.Status)
	}

	// Even a garbage/invalid token must not be inspected: the endpoint has no
	// auth boundary, so it still returns 200 (v11 get_mctheme() is public).
	w2, env2 := do(t, r, http.MethodGet, ThemeDisplayPath, map[string]string{"Authorization": "Bearer definitely-not-valid"})
	if w2.Code != http.StatusOK {
		t.Fatalf("garbage-token status = %d, want 200 (body %s)", w2.Code, w2.Body.String())
	}
	if env2.Status != "ok" {
		t.Fatalf("status = %q, want ok", env2.Status)
	}
}

func testV10468ServiceErrorNoLeak(t *testing.T) {
	api := NewThemeDisplayApi(
		failingStore{err: errors.New("synthetic store failure: dial tcp 10.0.0.1:3306")},
		themedisplaysvc.NewMemoryCache(),
	)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, ThemeDisplayPath, nil)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if env.Status != "error" || env.Error != "internal_error" {
		t.Fatalf("envelope = %#v, want error/internal_error", env)
	}
	if !hexTraceID.MatchString(env.TraceID) {
		t.Fatalf("trace_id = %q, want 32 lowercase hex", env.TraceID)
	}
	// The underlying error text must never be echoed into the response.
	body := w.Body.String()
	for _, frag := range []string{"synthetic", "dial tcp", "10.0.0.1", "3306"} {
		if strings.Contains(body, frag) {
			t.Fatalf("internal detail leaked into response: %s", body)
		}
	}
}

func testV10468TraceID(t *testing.T) {
	api := newMemoryAPI()
	r := newRouter(api)

	// Valid request trace id is reused.
	valid := strings.Repeat("a", 32)
	w, env := do(t, r, http.MethodGet, ThemeDisplayPath, map[string]string{"X-Trace-Id": valid})
	if env.TraceID != valid {
		t.Fatalf("trace_id = %q, want reused %q", env.TraceID, valid)
	}
	if w.Header().Get("X-Trace-Id") != valid {
		t.Fatalf("X-Trace-Id = %q, want %q", w.Header().Get("X-Trace-Id"), valid)
	}

	// Invalid request trace id (uppercase) is replaced with a fresh lowercase one.
	w2, env2 := do(t, r, http.MethodGet, ThemeDisplayPath, map[string]string{"X-Trace-Id": strings.Repeat("A", 32)})
	if env2.TraceID == strings.Repeat("A", 32) {
		t.Fatalf("uppercase trace id must not be reused: %q", env2.TraceID)
	}
	if !hexTraceID.MatchString(env2.TraceID) {
		t.Fatalf("generated trace_id = %q, want 32 lowercase hex", env2.TraceID)
	}
	if w2.Header().Get("X-Trace-Id") != env2.TraceID {
		t.Fatalf("X-Trace-Id = %q, want %q", w2.Header().Get("X-Trace-Id"), env2.TraceID)
	}
}
