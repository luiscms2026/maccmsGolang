package options

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	optionssvc "github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/options"
	"github.com/gin-gonic/gin"
)

// newMemoryAPI builds an adapter over a MemoryStore-backed options service.
// The service is stateless, so the store models cross-request persistence.
func newMemoryAPI(actor Authorizer) *OptionsApi {
	return NewOptionsApi(optionssvc.New(optionssvc.NewMemoryStore()), actor)
}

func newRouter(api *OptionsApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body. Data is kept raw so both the
// []string success payload and the {"error": ...} failure payload decode.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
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
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

// errorCode decodes the machine code from an error envelope's data.error.
func errorCode(t *testing.T, env envelope) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(env.Data, &m); err != nil {
		t.Fatalf("decode error data %q: %v", string(env.Data), err)
	}
	code, _ := m["error"].(string)
	return code
}

// strArray decodes the []string success payload from an envelope's data.
func strArray(t *testing.T, env envelope) []string {
	t.Helper()
	var out []string
	if err := json.Unmarshal(env.Data, &out); err != nil {
		t.Fatalf("decode array data %q: %v", string(env.Data), err)
	}
	return out
}

// TestD01 is the D01 domain entry for the options dictionary HTTP slice. It
// runs the V09778 (GET) and V09821 (PUT) acceptance slices plus the G05
// counter-example (reference/raw/trace.tsv lines 102–103; issues.md D01 /
// inventory.json D01.gaps[7]): success structure, whole-value replace with
// read-back consistency, duplicate-element → 422 validation_failed, unknown key
// → 404 not_found, and the identity / permission / validation counter-examples.
func TestD01(t *testing.T) {
	t.Run("V09778", func(t *testing.T) {
		t.Run("success_returns_defaults", testV09778Defaults)
		t.Run("unknown_key_404", testV09778UnknownKey)
		t.Run("read_point_authorizes", testV09778ReadPoint)
		t.Run("coarse_point_authorizes", testV09778CoarsePoint)
		t.Run("forbidden_without_read", testV09778Forbidden)
		t.Run("default_deny_without_authorizer", testV09778DefaultDeny)
	})
	t.Run("V09821", func(t *testing.T) {
		t.Run("put_then_get_consistent", testV09821RoundTrip)
		t.Run("unknown_key_404", testV09821UnknownKey)
		t.Run("malformed_json_422", testV09821MalformedJSON)
		t.Run("nil_array_422", testV09821NilArray)
		t.Run("update_point_authorizes", testV09821UpdatePoint)
		t.Run("forbidden_without_update", testV09821Forbidden)
		t.Run("default_deny_without_authorizer", testV09821DefaultDeny)
	})
	t.Run("G05", func(t *testing.T) {
		t.Run("duplicate_element_422", testG05Duplicate)
	})
}

func testV09778Defaults(t *testing.T) {
	api := newMemoryAPI(NewPointAuthorizer("*"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/options/vod_year", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0 (%+v)", env.Code, env)
	}
	got := strArray(t, env)
	if len(got) == 0 || got[0] != "2021" {
		t.Fatalf("defaults array unexpected: %v", got)
	}
}

func testV09778UnknownKey(t *testing.T) {
	api := newMemoryAPI(NewPointAuthorizer("*"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/options/nope", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errorCode(t, env) != "not_found" {
		t.Fatalf("envelope = %+v, want code 7 / error not_found", env)
	}
}

func testV09778ReadPoint(t *testing.T) {
	api := newMemoryAPI(NewPointAuthorizer("options.read"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/options/vod_year", "")
	if w.Code != http.StatusOK {
		t.Fatalf("options.read actor: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0", env.Code)
	}
}

func testV09778CoarsePoint(t *testing.T) {
	// Every vod/art/manga/website coarse point must authorize the read
	// (v11 route.tsv line 44 associated-read list).
	for _, pt := range ReadPoints {
		if pt == "options.read" {
			continue
		}
		api := newMemoryAPI(NewPointAuthorizer(pt))
		r := newRouter(api)
		w, env := do(t, r, http.MethodGet, "/admin/options/vod_year", "")
		if w.Code != http.StatusOK {
			t.Fatalf("%s actor: status = %d, want 200 (body %s)", pt, w.Code, w.Body.String())
		}
		if env.Code != 0 {
			t.Fatalf("%s actor: code = %d, want 0", pt, env.Code)
		}
	}
}

func testV09778Forbidden(t *testing.T) {
	for name, pts := range map[string][]string{
		"config.read only":    {"config.read"},
		"options.update only": {"options.update"},
		"empty set":           {},
	} {
		t.Run(name, func(t *testing.T) {
			api := newMemoryAPI(NewPointAuthorizer(pts...))
			r := newRouter(api)
			w, env := do(t, r, http.MethodGet, "/admin/options/vod_year", "")
			if w.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
			}
			if env.Code != 7 || errorCode(t, env) != "forbidden" {
				t.Fatalf("envelope = %+v, want code 7 / error forbidden", env)
			}
		})
	}
}

func testV09778DefaultDeny(t *testing.T) {
	api := newMemoryAPI(nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/options/vod_year", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errorCode(t, env) != "forbidden" {
		t.Fatalf("envelope = %+v, want code 7 / error forbidden", env)
	}
}

func testV09821RoundTrip(t *testing.T) {
	api := newMemoryAPI(NewPointAuthorizer("*"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/options/vod_year", `[" 2025 ","2024"]`)
	if w.Code != http.StatusOK {
		t.Fatalf("PUT status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if got := strArray(t, env); !reflect.DeepEqual(got, []string{"2025", "2024"}) {
		t.Fatalf("PUT response = %v, want [2025 2024] (trimmed)", got)
	}

	// GET must read back the replaced value.
	w2, env2 := do(t, r, http.MethodGet, "/admin/options/vod_year", "")
	if w2.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200 (body %s)", w2.Code, w2.Body.String())
	}
	if got := strArray(t, env2); !reflect.DeepEqual(got, []string{"2025", "2024"}) {
		t.Fatalf("GET after PUT = %v, want [2025 2024]", got)
	}
}

func testV09821UnknownKey(t *testing.T) {
	api := newMemoryAPI(NewPointAuthorizer("*"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/options/nope", `["x"]`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errorCode(t, env) != "not_found" {
		t.Fatalf("envelope = %+v, want code 7 / error not_found", env)
	}
}

func testV09821MalformedJSON(t *testing.T) {
	api := newMemoryAPI(NewPointAuthorizer("*"))
	r := newRouter(api)

	for _, body := range []string{`[1,2,3]`, `{"a":1}`, `"not-an-array"`, `[`} {
		w, env := do(t, r, http.MethodPut, "/admin/options/vod_year", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status = %d for %q, want 422 (body %s)", w.Code, body, w.Body.String())
		}
		if env.Code != 7 || errorCode(t, env) != "validation_failed" {
			t.Fatalf("envelope = %+v for %q, want code 7 / error validation_failed", env, body)
		}
	}
}

func testV09821NilArray(t *testing.T) {
	api := newMemoryAPI(NewPointAuthorizer("*"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/options/vod_year", `null`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errorCode(t, env) != "validation_failed" {
		t.Fatalf("envelope = %+v, want code 7 / error validation_failed", env)
	}
}

func testV09821UpdatePoint(t *testing.T) {
	api := newMemoryAPI(NewPointAuthorizer("options.update"))
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/options/vod_year", `["2025"]`)
	if w.Code != http.StatusOK {
		t.Fatalf("options.update actor: status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if got := strArray(t, env); !reflect.DeepEqual(got, []string{"2025"}) {
		t.Fatalf("PUT response = %v, want [2025]", got)
	}
}

func testV09821Forbidden(t *testing.T) {
	for name, pts := range map[string][]string{
		"options.read only":  {"options.read"},
		"vod.read only":      {"vod.read"},
		"config.update only": {"config.update"},
		"empty set":          {},
	} {
		t.Run(name, func(t *testing.T) {
			api := newMemoryAPI(NewPointAuthorizer(pts...))
			r := newRouter(api)
			w, env := do(t, r, http.MethodPut, "/admin/options/vod_year", `["2025"]`)
			if w.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
			}
			if env.Code != 7 || errorCode(t, env) != "forbidden" {
				t.Fatalf("envelope = %+v, want code 7 / error forbidden", env)
			}
		})
	}
}

func testV09821DefaultDeny(t *testing.T) {
	api := newMemoryAPI(nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPut, "/admin/options/vod_year", `["2025"]`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errorCode(t, env) != "forbidden" {
		t.Fatalf("envelope = %+v, want code 7 / error forbidden", env)
	}
}

func testG05Duplicate(t *testing.T) {
	api := newMemoryAPI(NewPointAuthorizer("*"))
	r := newRouter(api)

	// Seed a known value so the "reject without write" side-effect is observable.
	if w, _ := do(t, r, http.MethodPut, "/admin/options/vod_year", `["2024"]`); w.Code != http.StatusOK {
		t.Fatalf("seed PUT status = %d (body %s)", w.Code, w.Body.String())
	}

	// Duplicate element (also exercised after trimming): 422 validation_failed.
	w, env := do(t, r, http.MethodPut, "/admin/options/vod_year", `["2025"," 2025 "]`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errorCode(t, env) != "validation_failed" {
		t.Fatalf("envelope = %+v, want code 7 / error validation_failed", env)
	}

	// The rejected write must leave the previous value unchanged.
	_, env2 := do(t, r, http.MethodGet, "/admin/options/vod_year", "")
	if got := strArray(t, env2); !reflect.DeepEqual(got, []string{"2024"}) {
		t.Fatalf("rejected duplicate must preserve stored value, got %v", got)
	}
}
