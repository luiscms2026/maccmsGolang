package captcha

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	svccaptcha "github.com/flipped-aurora/gin-vue-admin/server/service/member/captcha"
	"github.com/gin-gonic/gin"
)

// zeroReader is a deterministic randomness source: it fills every read with
// zero bytes. With it, Generate yields captcha_id = 32 x '0' and a code of
// codeSet[0] repeated length times ("1111" for the default code set), and
// Issue yields a token of 64 x '0'.
type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

// failingStore fails every operation with err (a Valkey-outage stand-in).
type failingStore struct{ err error }

func (f failingStore) Set(context.Context, string, string, time.Duration) error {
	return f.err
}
func (f failingStore) GetDel(context.Context, string) (string, bool, error) {
	return "", false, f.err
}
func (f failingStore) Get(context.Context, string) (string, bool, error) {
	return "", false, f.err
}

// setFailingStore delegates reads to inner but fails Set (to exercise the
// token-write failure branch after a successful challenge verification).
type setFailingStore struct {
	inner svccaptcha.Store
	err   error
}

func (s setFailingStore) Set(context.Context, string, string, time.Duration) error {
	return s.err
}
func (s setFailingStore) GetDel(ctx context.Context, key string) (string, bool, error) {
	return s.inner.GetDel(ctx, key)
}
func (s setFailingStore) Get(ctx context.Context, key string) (string, bool, error) {
	return s.inner.Get(ctx, key)
}

// testCfg is a small deterministic captcha config for the adapter tests.
func testCfg() svccaptcha.Config {
	return svccaptcha.Config{TTLSeconds: 60, PassTokenTTLSeconds: 300}
}

// newService builds a real *svccaptcha.Service over the given store with a
// deterministic (zero) randomness source.
func newService(store svccaptcha.Store) *svccaptcha.Service {
	return svccaptcha.New(store, func() svccaptcha.Config { return testCfg() }, svccaptcha.WithRand(zeroReader{}))
}

// newTestRouter builds a gin engine with the adapter mounted on /api.
func newTestRouter(svc Service) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), NewApi(svc))
	return r
}

// doJSON performs a JSON request through the router and returns the recorder.
func doJSON(t *testing.T, r http.Handler, method, path string, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rd *strings.Reader
	if body == "" {
		rd = strings.NewReader("")
	} else {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// decodeEnvelope decodes a v11 envelope response body.
func decodeEnvelope(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v\nbody=%q", err, w.Body.String())
	}
	return out
}

// generateCaptcha performs GET /api/captcha and returns the captcha_id.
func generateCaptcha(t *testing.T, r http.Handler) string {
	t.Helper()
	w := doJSON(t, r, http.MethodGet, CaptchaPath, "")
	if w.Code != http.StatusOK {
		t.Fatalf("generate status = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	data := decodeEnvelope(t, w)["data"].(map[string]any)
	id, _ := data["captcha_id"].(string)
	if id == "" {
		t.Fatalf("generate captcha_id empty: %v", data)
	}
	return id
}

// verifyRequest performs POST /api/verify/check with the given body.
func verifyRequest(t *testing.T, r http.Handler, body string) *httptest.ResponseRecorder {
	t.Helper()
	return doJSON(t, r, http.MethodPost, VerifyCheckPath, body)
}

// --- Show (GET /api/captcha) ---

func TestShowReturnsCaptchaIDAndPNG(t *testing.T) {
	mem := svccaptcha.NewMemoryStore()
	r := newTestRouter(newService(mem))

	w := doJSON(t, r, http.MethodGet, CaptchaPath, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	if w.Header().Get("X-Trace-Id") == "" {
		t.Fatal("missing X-Trace-Id response header")
	}
	env := decodeEnvelope(t, w)
	if env["status"] != "ok" {
		t.Fatalf("status field = %v, want ok", env["status"])
	}
	data := env["data"].(map[string]any)
	id := data["captcha_id"].(string)
	if len(id) != 32 {
		t.Fatalf("captcha_id length = %d (%q), want 32", len(id), id)
	}
	img := data["image"].(string)
	const prefix = "data:image/png;base64,"
	if !strings.HasPrefix(img, prefix) {
		t.Fatalf("image missing data URI prefix: %q", img[:min(len(img), 32)])
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(img, prefix))
	if err != nil {
		t.Fatalf("image base64 decode: %v", err)
	}
	if cfg, err := png.DecodeConfig(bytes.NewReader(raw)); err != nil {
		t.Fatalf("image is not a valid PNG: %v", err)
	} else if cfg.Width <= 0 || cfg.Height <= 0 {
		t.Fatalf("image dimensions = %dx%d, want positive", cfg.Width, cfg.Height)
	}

	// The answer hash must land in the store under captcha:<id>.
	if _, ok := mem.Snapshot()["captcha:"+id]; !ok {
		t.Fatalf("store missing answer key captcha:%s; keys=%v", id, mem.Snapshot())
	}
}

func TestShowStoreDown503(t *testing.T) {
	r := newTestRouter(newService(failingStore{err: errors.New("valkey down")}))

	w := doJSON(t, r, http.MethodGet, CaptchaPath, "")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body=%s)", w.Code, w.Body.String())
	}
	if decodeEnvelope(t, w)["error"] != "captcha_service_unavailable" {
		t.Fatalf("error = %v, want captcha_service_unavailable", decodeEnvelope(t, w)["error"])
	}
}

// --- Check (POST /api/verify/check) ---

func TestCheckIssuesTokenForCorrectCode(t *testing.T) {
	mem := svccaptcha.NewMemoryStore()
	r := newTestRouter(newService(mem))

	// Generate, then immediately verify with the deterministic code "1111".
	id := generateCaptcha(t, r)
	body := `{"type":"search","captcha_id":"` + id + `","captcha_code":"1111"}`
	w := verifyRequest(t, r, body)
	if w.Code != http.StatusOK {
		t.Fatalf("verify status = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w)
	if env["status"] != "ok" {
		t.Fatalf("status field = %v, want ok", env["status"])
	}
	data := env["data"].(map[string]any)
	tok, _ := data["token"].(string)
	if len(tok) != 64 {
		t.Fatalf("token length = %d (%q), want 64 hex chars", len(tok), tok)
	}
	if data["expires_in"] != float64(300) {
		t.Fatalf("expires_in = %v, want 300", data["expires_in"])
	}

	// The pass token is stored (reusable, not consumed) and the answer was
	// atomically consumed. The exact key is verify:pass:<type>:<sha256(token)>;
	// assert that exactly one pass-token key for the search domain exists and
	// holds the sentinel value "1".
	snap := mem.Snapshot()
	found := 0
	for k, v := range snap {
		if strings.HasPrefix(k, "verify:pass:search:") {
			found++
			if v != "1" {
				t.Fatalf("pass-token value = %q, want \"1\"", v)
			}
		}
	}
	if found != 1 {
		t.Fatalf("store has %d verify:pass:search: keys, want 1; keys=%v", found, snap)
	}
	if _, ok := snap["captcha:"+id]; ok {
		t.Fatalf("answer key captcha:%s still present after verify, want consumed", id)
	}
}

func TestCheckWrongCode422AndNoToken(t *testing.T) {
	mem := svccaptcha.NewMemoryStore()
	r := newTestRouter(newService(mem))

	id := generateCaptcha(t, r)
	body := `{"type":"search","captcha_id":"` + id + `","captcha_code":"9999"}`
	w := verifyRequest(t, r, body)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body=%s)", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w)
	if env["error"] != "captcha_invalid" {
		t.Fatalf("error = %v, want captcha_invalid", env["error"])
	}

	// No pass token may be issued on a wrong code.
	for k := range mem.Snapshot() {
		if strings.HasPrefix(k, "verify:pass:") {
			t.Fatalf("wrong code issued a pass token: %s", k)
		}
	}
}

func TestCheckStoreDown503(t *testing.T) {
	r := newTestRouter(newService(failingStore{err: errors.New("valkey down")}))

	body := `{"type":"search","captcha_id":"` + strings.Repeat("0", 32) + `","captcha_code":"1111"}`
	w := verifyRequest(t, r, body)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body=%s)", w.Code, w.Body.String())
	}
	if decodeEnvelope(t, w)["error"] != "captcha_service_unavailable" {
		t.Fatalf("error = %v, want captcha_service_unavailable", decodeEnvelope(t, w)["error"])
	}
}

func TestCheckTokenWriteFailure503(t *testing.T) {
	// The challenge verifies against the healthy store, but the token write
	// fails — the whole issue must fail closed with 503 (never a bogus 200).
	mem := svccaptcha.NewMemoryStore()
	gen := newTestRouter(newService(mem))
	id := generateCaptcha(t, gen)

	boom := errors.New("valkey down")
	failing := newTestRouter(newService(setFailingStore{inner: mem, err: boom}))
	body := `{"type":"search","captcha_id":"` + id + `","captcha_code":"1111"}`
	w := verifyRequest(t, failing, body)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body=%s)", w.Code, w.Body.String())
	}
	if decodeEnvelope(t, w)["error"] != "captcha_service_unavailable" {
		t.Fatalf("error = %v, want captcha_service_unavailable", decodeEnvelope(t, w)["error"])
	}
}

func TestCheckValidationFailed422(t *testing.T) {
	r := newTestRouter(newService(svccaptcha.NewMemoryStore()))

	longID := strings.Repeat("a", maxCaptchaID+1)
	longCode := strings.Repeat("b", maxCaptchaCode+1)
	cases := []string{
		``,                                     // empty body
		`{}`,                                   // all fields missing
		`{"type":"search"}`,                    // captcha_id/captcha_code missing
		`{"type":"search","captcha_id":"abc"}`, // captcha_code missing
		`{"type":"search","captcha_id":"","captcha_code":"1"}`,                   // empty id
		`{"type":"search","captcha_id":"abc","captcha_code":""}`,                 // empty code
		`{"type":"bogus","captcha_id":"abc","captcha_code":"1"}`,                 // unknown type
		`{"type":123,"captcha_id":"abc","captcha_code":"1"}`,                     // non-string type
		`{"type":"search","captcha_id":null,"captcha_code":"1"}`,                 // null id
		`{"type":"search","captcha_id":"` + longID + `","captcha_code":"1"}`,     // over-long id
		`{"type":"search","captcha_id":"abc","captcha_code":"` + longCode + `"}`, // over-long code
	}
	for i, body := range cases {
		w := verifyRequest(t, r, body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("case %d (%q) status = %d, want 422 (body=%s)", i, body, w.Code, w.Body.String())
		}
		if decodeEnvelope(t, w)["error"] != "validation_failed" {
			t.Fatalf("case %d (%q) error = %v, want validation_failed", i, body, decodeEnvelope(t, w)["error"])
		}
	}
}

func TestNewApiNilServicePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewApi(nil) did not panic")
		}
	}()
	NewApi(nil)
}
