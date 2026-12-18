package themepreview

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	themepreviewsvc "github.com/flipped-aurora/gin-vue-admin/server/service/builder/themepreview"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/gin-gonic/gin"
)

const (
	testSecret = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	fixedNow   = int64(1750000000)
)

func fixedClock() time.Time { return time.Unix(fixedNow, 0) }

// --- in-memory doubles (synthetic data only) --------------------------------

type memSecretStore struct {
	value string
	putFn func(secret string) error
	puts  int
}

func (m *memSecretStore) Get(context.Context) (string, error) { return m.value, nil }

func (m *memSecretStore) Put(_ context.Context, secret string) error {
	m.puts++
	if m.putFn != nil {
		return m.putFn(secret)
	}
	m.value = secret
	return nil
}

type memDirs struct {
	dirs map[string]bool
	err  error
}

func (m *memDirs) Exists(_ context.Context, dir string) (bool, error) {
	if m.err != nil {
		return false, m.err
	}
	return m.dirs[dir], nil
}

type memAssets struct {
	assets map[string][]byte
	err    error
	reads  int
}

func newMemAssets() *memAssets { return &memAssets{assets: map[string][]byte{}} }

func (m *memAssets) key(dir, relpath string) string { return dir + "\x00" + relpath }

func (m *memAssets) set(dir, relpath string, content []byte) {
	m.assets[m.key(dir, relpath)] = content
}

func (m *memAssets) ReadAsset(_ context.Context, dir, relpath string) ([]byte, error) {
	m.reads++
	if m.err != nil {
		return nil, m.err
	}
	if b, ok := m.assets[m.key(dir, relpath)]; ok {
		return b, nil
	}
	return nil, themepreviewsvc.ErrNotFound
}

// newSvc wires a themepreview.Service over the doubles with a deterministic
// clock. overlay and objects may be nil (ServeAsset then reports "not found" at
// that level).
func newSvc(secret *memSecretStore, dirs *memDirs, overlay, objects *memAssets, clock func() time.Time) *themepreviewsvc.Service {
	opts := []themepreviewsvc.Option{
		themepreviewsvc.WithDirLister(dirs),
		themepreviewsvc.WithClock(clock),
	}
	if overlay != nil {
		opts = append(opts, themepreviewsvc.WithOverlay(overlay))
	}
	if objects != nil {
		opts = append(opts, themepreviewsvc.WithObjectSource(objects))
	}
	return themepreviewsvc.New(secret, opts...)
}

// sampleService builds a service whose secret is pre-seeded and whose dir
// "sample" exists, with the given overlay/objects sources.
func sampleService(overlay, objects *memAssets) (*memSecretStore, *memDirs, *themepreviewsvc.Service) {
	secret := &memSecretStore{value: testSecret}
	dirs := &memDirs{dirs: map[string]bool{"sample": true}}
	return secret, dirs, newSvc(secret, dirs, overlay, objects, fixedClock)
}

// --- actor / permission doubles --------------------------------------------

type staticActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (s staticActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return s.id, s.set, s.err
}

var errResolve = errors.New("themepreview: resolve failed")

func wildcardSet() *permissions.Set { return permissions.NewSet(permissions.Wildcard) }
func readSet() *permissions.Set     { return permissions.NewSet(themeDesignReadPreview) }

// --- router helpers ---------------------------------------------------------

func newAdminRouter(api *ThemePreviewApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitThemePreviewAdminRouter(r.Group("/admin"), api)
	return r
}

func newPublicRouter(api *ThemePreviewApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitThemePreviewPublicRouter(r.Group(""), api)
	return r
}

// do drives the real handler through a gin engine. It always builds a raw
// request so a path carrying `..` is not normalized by http.Server.
func do(t *testing.T, r *gin.Engine, method, target string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

const responseERROR = 7

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

// decodeErr decodes an error envelope and returns the v11 machine code.
func decodeErr(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode error body %q: %v", w.Body.String(), err)
	}
	if env.Code != responseERROR {
		t.Fatalf("code = %d, want %d (%s)", env.Code, responseERROR, w.Body.String())
	}
	var m map[string]any
	if err := json.Unmarshal(env.Data, &m); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	code, _ := m["error"].(string)
	return code
}

// previewView is the decoded admin preview-link payload.
type previewView struct {
	Theme     string `json:"theme"`
	Token     string `json:"token"`
	ExpiresAt int64  `json:"expires_at"`
	URL       string `json:"url"`
}

// decodePreview decodes a GET preview success response body.
func decodePreview(t *testing.T, w *httptest.ResponseRecorder) previewView {
	t.Helper()
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode body %q: %v", w.Body.String(), err)
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0 (%s)", env.Code, w.Body.String())
	}
	var p previewView
	if err := json.Unmarshal(env.Data, &p); err != nil {
		t.Fatalf("decode preview data %q: %v", env.Data, err)
	}
	return p
}

// issueToken mints a preview token for dir via the admin PreviewLink handler and
// returns it, proving the admin and asset endpoints interoperate through the
// same signing secret.
func issueToken(t *testing.T, r *gin.Engine, dir, path string) string {
	t.Helper()
	w := do(t, r, http.MethodGet, "/admin/theme-design/"+dir+"/preview?path="+path)
	if w.Code != http.StatusOK {
		t.Fatalf("issue status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	p := decodePreview(t, w)
	if p.Token == "" {
		t.Fatal("issued token is empty")
	}
	return p.Token
}

// TestD06 is the domain-06 builder entry for the theme-preview HTTP layer
// (trace.tsv V41367 + 06-builder.md §G06). The service-level token/asset logic
// is covered in service/builder/themepreview; these subtests assert the HTTP
// mapping only: the GVA code/data/msg envelope, the theme_design.read
// permission gate (before any service access), the issuance error→status map
// (validation_failed / template_invalid → 422), and the public asset endpoint's
// uniform empty 404 for every rejection vs 200 + Cache-Control: no-store on a
// valid token with an asset/ prefix.
func TestD06(t *testing.T) {
	t.Run("V41367", func(t *testing.T) {
		t.Run("preview_success_structure", testV41367Success)
		t.Run("preview_missing_dir_template_invalid_422", testV41367MissingDir)
		t.Run("preview_invalid_dir_validation_422", testV41367InvalidDir)
		t.Run("preview_invalid_path_validation_422", testV41367InvalidPath)
		t.Run("preview_permission_read_required", testV41367Permission)
	})
	t.Run("G06", func(t *testing.T) {
		t.Run("asset_valid_token_asset_prefix_200_no_store", testG06ValidToken)
		t.Run("asset_no_token_404", testG06NoToken)
		t.Run("asset_expired_token_404", testG06ExpiredToken)
		t.Run("asset_dir_mismatch_404", testG06DirMismatch)
		t.Run("asset_unsafe_relpath_404", testG06UnsafeRelpath)
		t.Run("asset_disallowed_prefix_404", testG06DisallowedPrefix)
		t.Run("asset_overlay_miss_falls_back_to_object_storage", testG06OverlayMissFallback)
	})
	t.Run("deny_nil_actor_and_resolve_error", testDenyNilActorAndResolveError)
}

// --- V41367: admin preview-link issuance ------------------------------------

func testV41367Success(t *testing.T) {
	_, _, svc := sampleService(newMemAssets(), newMemAssets())
	api := NewThemePreviewApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newAdminRouter(api)

	w := do(t, r, http.MethodGet, "/admin/theme-design/sample/preview?path=/")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	p := decodePreview(t, w)
	if p.Theme != "sample" {
		t.Fatalf("theme = %q, want sample", p.Theme)
	}
	if p.ExpiresAt != fixedNow+themepreviewsvc.DefaultTTL {
		t.Fatalf("expires_at = %d, want %d", p.ExpiresAt, fixedNow+themepreviewsvc.DefaultTTL)
	}
	if !strings.HasPrefix(p.URL, "/?td_preview=1&td_theme=sample&td_pt=") {
		t.Fatalf("url = %q, want preview URL", p.URL)
	}
	if !strings.Contains(p.URL, p.Token) {
		t.Fatalf("url %q does not carry token %q", p.URL, p.Token)
	}
}

func testV41367MissingDir(t *testing.T) {
	_, _, svc := sampleService(newMemAssets(), newMemAssets())
	api := NewThemePreviewApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newAdminRouter(api)

	w := do(t, r, http.MethodGet, "/admin/theme-design/no-such-pack/preview?path=/")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "template_invalid" {
		t.Fatalf("error code = %q, want template_invalid", code)
	}
}

func testV41367InvalidDir(t *testing.T) {
	_, _, svc := sampleService(newMemAssets(), newMemAssets())
	api := NewThemePreviewApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newAdminRouter(api)

	// A dir that is not a valid theme name is validation_failed (service gate),
	// never reaching the dir lister or secret store.
	w := do(t, r, http.MethodGet, "/admin/theme-design/a%20b/preview?path=/")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "validation_failed" {
		t.Fatalf("error code = %q, want validation_failed", code)
	}
}

func testV41367InvalidPath(t *testing.T) {
	_, _, svc := sampleService(newMemAssets(), newMemAssets())
	api := NewThemePreviewApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newAdminRouter(api)

	// The path whitelist lives in the service; an out-of-whitelist path is
	// validation_failed → 422.
	w := do(t, r, http.MethodGet, "/admin/theme-design/sample/preview?path=//evil.example/x")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "validation_failed" {
		t.Fatalf("error code = %q, want validation_failed", code)
	}
}

func testV41367Permission(t *testing.T) {
	_, _, svc := sampleService(newMemAssets(), newMemAssets())
	// A write-only / empty actor is denied the read (default deny), and the
	// service is never reached.
	r := newAdminRouter(NewThemePreviewApi(svc, staticActor{id: 1, set: permissions.NewSet()}))

	w := do(t, r, http.MethodGet, "/admin/theme-design/sample/preview?path=/")
	if w.Code != http.StatusForbidden {
		t.Fatalf("empty-actor status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}
}

// --- G06: public preview-asset serving --------------------------------------

func testG06ValidToken(t *testing.T) {
	overlay := newMemAssets()
	overlay.set("sample", "asset/css/pb-shell.css", []byte(".pbs-main{}"))
	_, _, svc := sampleService(overlay, newMemAssets())
	api := NewThemePreviewApi(svc, staticActor{id: 1, set: wildcardSet()})
	admin := newAdminRouter(api)
	pub := newPublicRouter(api)

	tok := issueToken(t, admin, "sample", "/")
	w := do(t, pub, http.MethodGet, "/td-pkg-asset/sample/asset/css/pb-shell.css?td_pt="+tok)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if got := w.Body.String(); got != ".pbs-main{}" {
		t.Fatalf("body = %q, want .pbs-main{}", got)
	}
	if got := w.Header().Get("Content-Type"); got != "text/css; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want text/css; charset=utf-8", got)
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
}

func testG06NoToken(t *testing.T) {
	overlay := newMemAssets()
	overlay.set("sample", "asset/css/pb-shell.css", []byte(".pbs-main{}"))
	_, _, svc := sampleService(overlay, newMemAssets())
	api := NewThemePreviewApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newPublicRouter(api)

	w := do(t, r, http.MethodGet, "/td-pkg-asset/sample/asset/css/pb-shell.css")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if w.Body.Len() != 0 {
		t.Fatalf("body len = %d, want empty (no existence leak)", w.Body.Len())
	}
	// Verify must precede storage access: a no-token request never reads.
	if overlay.reads != 0 {
		t.Fatalf("overlay reads = %d, want 0 (verify precedes storage)", overlay.reads)
	}
}

func testG06ExpiredToken(t *testing.T) {
	secret := &memSecretStore{value: testSecret}
	dirs := &memDirs{dirs: map[string]bool{"sample": true}}
	overlay := newMemAssets()
	overlay.set("sample", "asset/css/pb-shell.css", []byte(".pbs-main{}"))

	// Mint a token 10000s in the past; its expiry (now-10000+7200) is before
	// fixedNow, so it is expired at serve time.
	past := newSvc(secret, dirs, nil, nil, func() time.Time { return time.Unix(fixedNow-10000, 0) })
	link, err := past.PreviewLink(context.Background(), "sample", "/")
	if err != nil {
		t.Fatalf("mint expired token: %v", err)
	}

	svc := newSvc(secret, dirs, overlay, newMemAssets(), fixedClock)
	api := NewThemePreviewApi(svc, staticActor{id: 1, set: wildcardSet()})
	r := newPublicRouter(api)

	w := do(t, r, http.MethodGet, "/td-pkg-asset/sample/asset/css/pb-shell.css?td_pt="+link.Token)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if w.Body.Len() != 0 {
		t.Fatalf("body len = %d, want empty", w.Body.Len())
	}
	if overlay.reads != 0 {
		t.Fatalf("overlay reads = %d, want 0 (verify precedes storage)", overlay.reads)
	}
}

func testG06DirMismatch(t *testing.T) {
	overlay := newMemAssets()
	overlay.set("sample", "asset/css/pb-shell.css", []byte(".pbs-main{}"))
	_, _, svc := sampleService(overlay, newMemAssets())
	api := NewThemePreviewApi(svc, staticActor{id: 1, set: wildcardSet()})
	admin := newAdminRouter(api)
	pub := newPublicRouter(api)

	tok := issueToken(t, admin, "sample", "/")
	// A token bound to "sample" must not serve "other".
	w := do(t, pub, http.MethodGet, "/td-pkg-asset/other/asset/css/pb-shell.css?td_pt="+tok)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if w.Body.Len() != 0 {
		t.Fatalf("body len = %d, want empty", w.Body.Len())
	}
}

func testG06UnsafeRelpath(t *testing.T) {
	overlay := newMemAssets()
	overlay.set("sample", "asset/css/pb-shell.css", []byte(".pbs-main{}"))
	_, _, svc := sampleService(overlay, newMemAssets())
	api := NewThemePreviewApi(svc, staticActor{id: 1, set: wildcardSet()})
	admin := newAdminRouter(api)
	pub := newPublicRouter(api)

	tok := issueToken(t, admin, "sample", "/")
	for _, target := range []string{
		"/td-pkg-asset/sample/asset/../secret?td_pt=" + tok,
		"/td-pkg-asset/sample/asset/css/?td_pt=" + tok,
	} {
		w := do(t, pub, http.MethodGet, target)
		if w.Code != http.StatusNotFound {
			t.Fatalf("target %q status = %d, want 404 (body %s)", target, w.Code, w.Body.String())
		}
		if w.Body.Len() != 0 {
			t.Fatalf("target %q body len = %d, want empty", target, w.Body.Len())
		}
	}
	// The path gate precedes storage: no asset was read for the rejected paths.
	if overlay.reads != 0 {
		t.Fatalf("overlay reads = %d, want 0 (path gate precedes storage)", overlay.reads)
	}
}

func testG06DisallowedPrefix(t *testing.T) {
	overlay := newMemAssets()
	overlay.set("sample", "html/index.twig", []byte("<html>"))
	_, _, svc := sampleService(overlay, newMemAssets())
	api := NewThemePreviewApi(svc, staticActor{id: 1, set: wildcardSet()})
	admin := newAdminRouter(api)
	pub := newPublicRouter(api)

	tok := issueToken(t, admin, "sample", "/")
	// A non asset//page-builder-components/ relpath is rejected even though the
	// overlay holds it (existence not leaked through a prefix violation).
	w := do(t, pub, http.MethodGet, "/td-pkg-asset/sample/html/index.twig?td_pt="+tok)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if w.Body.Len() != 0 {
		t.Fatalf("body len = %d, want empty", w.Body.Len())
	}
	if overlay.reads != 0 {
		t.Fatalf("overlay reads = %d, want 0 (prefix gate precedes storage)", overlay.reads)
	}
}

func testG06OverlayMissFallback(t *testing.T) {
	overlay := newMemAssets()
	objects := newMemAssets()
	objects.set("sample", "asset/js/app.js", []byte("console.log(1)"))
	_, _, svc := sampleService(overlay, objects)
	api := NewThemePreviewApi(svc, staticActor{id: 1, set: wildcardSet()})
	admin := newAdminRouter(api)
	pub := newPublicRouter(api)

	tok := issueToken(t, admin, "sample", "/")
	w := do(t, pub, http.MethodGet, "/td-pkg-asset/sample/asset/js/app.js?td_pt="+tok)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if got := w.Body.String(); got != "console.log(1)" {
		t.Fatalf("body = %q, want console.log(1)", got)
	}
	if got := w.Header().Get("Content-Type"); got != "application/javascript; charset=utf-8" {
		t.Fatalf("Content-Type = %q, want application/javascript; charset=utf-8", got)
	}
	if got := w.Header().Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
}

// --- identity / default-deny counter-examples -------------------------------

// testDenyNilActorAndResolveError covers the two remaining authorization
// boundaries of the admin endpoint: a nil actor (default deny) and an
// unresolvable identity (401). The service is never reached in either case.
func testDenyNilActorAndResolveError(t *testing.T) {
	_, _, svc := sampleService(newMemAssets(), newMemAssets())

	r := newAdminRouter(NewThemePreviewApi(svc, nil))
	w := do(t, r, http.MethodGet, "/admin/theme-design/sample/preview?path=/")
	if w.Code != http.StatusForbidden {
		t.Fatalf("nil-actor status = %d, want 403 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}

	r2 := newAdminRouter(NewThemePreviewApi(svc, staticActor{id: 1, err: errResolve}))
	w2 := do(t, r2, http.MethodGet, "/admin/theme-design/sample/preview?path=/")
	if w2.Code != http.StatusUnauthorized {
		t.Fatalf("resolve-error status = %d, want 401 (body %s)", w2.Code, w2.Body.String())
	}
	if code := decodeErr(t, w2); code != "unauthorized" {
		t.Fatalf("error code = %q, want unauthorized", code)
	}
}

// TestD06SecretNotWiredNoLeak is the fault-injection counter-example: a service
// with no secret store must surface PreviewLink's not-wired error as 500
// internal_error (never a fake success), and the underlying error text must
// never leak into the response.
func TestD06SecretNotWiredNoLeak(t *testing.T) {
	dirs := &memDirs{dirs: map[string]bool{"sample": true}}
	svc := themepreviewsvc.New(nil,
		themepreviewsvc.WithDirLister(dirs),
		themepreviewsvc.WithClock(fixedClock),
	)
	r := newAdminRouter(NewThemePreviewApi(svc, staticActor{id: 1, set: wildcardSet()}))

	w := do(t, r, http.MethodGet, "/admin/theme-design/sample/preview?path=/")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, w.Body.String())
	}
	if code := decodeErr(t, w); code != "internal_error" {
		t.Fatalf("error code = %q, want internal_error", code)
	}
	if strings.Contains(w.Body.String(), "secret store not wired") {
		t.Fatalf("internal detail leaked into response: %s", w.Body.String())
	}
}
