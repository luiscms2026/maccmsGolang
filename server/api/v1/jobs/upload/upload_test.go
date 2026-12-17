package upload

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/source"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
	jobsupload "github.com/flipped-aurora/gin-vue-admin/server/service/jobs/upload"
	"github.com/gin-gonic/gin"
)

// ---- synthetic fixtures ----

var fixedNow = time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)

// fakeActor is a synthetic ActorResolver. A nil set denies everything; err
// simulates an unresolved/invalid identity (mapped to 401).
type fakeActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (f fakeActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return f.id, f.set, f.err
}

// fakeSigner implements jobsupload.Presigner (the presigned-URL signer).
type fakeSigner struct {
	calls int
	err   error
}

func (s *fakeSigner) Presign(_ context.Context, key, contentType string, expires time.Duration) (*jobsupload.PresignResult, error) {
	s.calls++
	if s.err != nil {
		return nil, s.err
	}
	return &jobsupload.PresignResult{
		URL:       "https://s3.example/" + key,
		Method:    "PUT",
		Key:       key,
		Headers:   map[string]string{"Content-Type": contentType},
		ExpiresIn: int(expires.Seconds()),
	}, nil
}

// fakeTransport implements source.Transport with a scripted response.
type fakeTransport struct {
	calls int
	fn    func(ctx context.Context, url string, maxBytes int) (*source.Response, error)
}

func (t *fakeTransport) Get(ctx context.Context, url string, maxBytes int) (*source.Response, error) {
	t.calls++
	if t.fn != nil {
		return t.fn(ctx, url, maxBytes)
	}
	return &source.Response{Status: 200, Header: map[string]string{}, Body: ""}, nil
}

// fixedResolver resolves any host to a public IP.
type fixedResolver struct {
	ips []string
	err error
}

func (r *fixedResolver) LookupHost(_ context.Context, _ string) ([]string, error) {
	if r.err != nil {
		return nil, r.err
	}
	return r.ips, nil
}

func publicResolver() *fixedResolver { return &fixedResolver{ips: []string{"93.184.216.34"}} }

// makeJPEG returns a small synthetic JPEG.
func makeJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x*40 + y*10), G: 0, B: 0, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("jpeg encode: %v", err)
	}
	return buf.Bytes()
}

// newAnnexFixture builds a real annex.Service over in-memory stores.
func newAnnexFixture() (*annex.MemoryStore, *annex.MemoryObjectStore, *annex.Service) {
	store := annex.NewMemoryStore()
	objects := annex.NewMemoryObjectStore()
	svc := annex.New(store, objects, annex.WithNow(func() time.Time { return fixedNow }))
	return store, objects, svc
}

// newTestApi builds a real upload adapter over the three real services with the
// given actor and upload config (DefaultConfig unless cfgFn is set). The same
// config provider is injected into the three services AND the adapter's limits
// view — production wiring reads one config.upload scope for both.
func newTestApi(t *testing.T, actor ActorResolver, cfgFn func() jobsupload.Config) (*UploadApi, *annex.MemoryStore, *annex.MemoryObjectStore) {
	t.Helper()
	store, objects, annexSvc := newAnnexFixture()
	var svcOpts []jobsupload.Option
	if cfgFn != nil {
		svcOpts = append(svcOpts, jobsupload.WithConfig(cfgFn))
	}
	uploader := jobsupload.NewUploadService(annexSvc, svcOpts...)
	presigner := jobsupload.NewPresignService(&fakeSigner{}, svcOpts...)
	fetcher := jobsupload.NewRemoteUploadService(
		jobsupload.NewRemoteGetter(source.NewSafeHTTPClient(&fakeTransport{}, publicResolver())),
		uploader,
		svcOpts...,
	)
	var apiOpts []Option
	if cfgFn != nil {
		apiOpts = append(apiOpts, WithConfig(cfgFn))
	}
	return NewUploadApi(uploader, presigner, fetcher, actor, apiOpts...), store, objects
}

func newRouter(api *UploadApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitUploadRouter(r.Group("/admin"), api)
	return r
}

// ---- request helpers ----

type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

func serve(t *testing.T, r *gin.Engine, req *http.Request) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

func doJSON(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	return serve(t, r, req)
}

func doMultipart(t *testing.T, r *gin.Engine, path string, fields map[string]string, filename string, fileData []byte) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if fileData != nil {
		fw, err := w.CreateFormFile("file", filename)
		if err != nil {
			t.Fatalf("create form file: %v", err)
		}
		if _, err := fw.Write(fileData); err != nil {
			t.Fatalf("write form file: %v", err)
		}
	}
	for k, v := range fields {
		if err := w.WriteField(k, v); err != nil {
			t.Fatalf("write field %q: %v", k, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	return serve(t, r, req)
}

func errData(env envelope) string {
	var m map[string]string
	if err := json.Unmarshal(env.Data, &m); err != nil {
		return ""
	}
	return m["error"]
}

func dataMap(t *testing.T, env envelope) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(env.Data, &m); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	return m
}

func dataURI(ext string, data []byte) string {
	return "data:image/" + ext + ";base64," + base64.StdEncoding.EncodeToString(data)
}

// ---- acceptance: permission & default deny ----

func TestAllEndpointsDefaultDenyWithoutActor(t *testing.T) {
	api := NewUploadApi(nil, nil, nil, nil)
	r := newRouter(api)

	cases := []struct{ method, path, body string }{
		{http.MethodPost, "/admin/uploads", ""},
		{http.MethodGet, "/admin/uploads/limits", ""},
		{http.MethodPost, "/admin/uploads/presign", `{"type":"subtitle","filename":"x.srt","content_type":"text/plain","size":10}`},
		{http.MethodPost, "/admin/uploads/fetch-remote", `{"url":"https://img.example.com/x.jpg"}`},
	}
	for _, tc := range cases {
		w, env := doJSON(t, r, tc.method, tc.path, tc.body)
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s %s: expected 403 without actor, got %d", tc.method, tc.path, w.Code)
		}
		if env.Code != 7 || errData(env) != "forbidden" {
			t.Fatalf("%s %s: expected forbidden envelope, got %#v", tc.method, tc.path, env)
		}
	}
}

func TestStoreForbiddenWithoutUploadCreate(t *testing.T) {
	// A role holding only vod.read (a limits point) must not reach the upload
	// store endpoint, and must write nothing.
	api, store, objects := newTestApi(t, fakeActor{id: 1, set: permissions.NewSet(
		permissions.Action{Path: "/admin/vods", Method: http.MethodGet},
	)}, nil)
	r := newRouter(api)

	w, env := doMultipart(t, r, "/admin/uploads", map[string]string{"type": "image"}, "photo.jpg", makeJPEG(t))
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without upload.create, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
	if store.RowCount() != 0 || objects.Count() != 0 {
		t.Fatalf("denied store wrote rows/objects = %d/%d, want 0/0", store.RowCount(), objects.Count())
	}
}

func TestUnauthorizedWhenIdentityUnresolved(t *testing.T) {
	api := NewUploadApi(nil, nil, nil, fakeActor{err: errors.New("no identity")})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/uploads/limits", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on resolve error, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "unauthorized" {
		t.Fatalf("expected unauthorized envelope, got %#v", env)
	}
}

// ---- limits ----

func TestLimitsAllowsAnyContentPoint(t *testing.T) {
	// vod.read alone (one of the 14 points) authorizes the read-only limits.
	for _, act := range []permissions.Action{
		uploadActionStore,
		{Path: "/admin/vods", Method: http.MethodGet},
		{Path: "/admin/config/:scope", Method: http.MethodGet},
		{Path: "/admin/config/upload", Method: http.MethodGet},
		{Path: "/admin/websites", Method: http.MethodPost},
	} {
		api, _, _ := newTestApi(t, fakeActor{id: 1, set: permissions.NewSet(act)}, nil)
		r := newRouter(api)

		w, env := doJSON(t, r, http.MethodGet, "/admin/uploads/limits", "")
		if w.Code != http.StatusOK {
			t.Fatalf("limits with action %v: expected 200, got %d", act, w.Code)
		}
		d := dataMap(t, env)
		if _, ok := d["image_exts"]; !ok {
			t.Fatalf("limits missing image_exts: %#v", d)
		}
	}
}

func TestLimitsReturnsDefaultShape(t *testing.T) {
	api, _, _ := newTestApi(t, fakeActor{id: 1, set: permissions.NewSet(uploadActionStore)}, nil)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/uploads/limits", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	d := dataMap(t, env)
	if d["presign_enabled"] != false {
		t.Fatalf("presign_enabled = %#v, want false (default off)", d["presign_enabled"])
	}
	if d["retain_days"] != float64(30) {
		t.Fatalf("retain_days = %#v, want 30", d["retain_days"])
	}
	if d["public_url_prefix"] != "/storage" {
		t.Fatalf("public_url_prefix = %#v, want /storage", d["public_url_prefix"])
	}
	if d["image_max_size"] != float64(5*1024*1024) {
		t.Fatalf("image_max_size = %#v, want 5MB", d["image_max_size"])
	}
}

func TestLimitsForbiddenWithoutAnyPoint(t *testing.T) {
	api, _, _ := newTestApi(t, fakeActor{id: 1, set: permissions.NewSet(
		permissions.Action{Path: "/admin/vods/:id", Method: http.MethodDelete}, // vod.delete, not in the limits set
	)}, nil)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodGet, "/admin/uploads/limits", "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without any limits point, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "forbidden" {
		t.Fatalf("expected forbidden envelope, got %#v", env)
	}
}

// ---- store ----

func TestStoreMultipartImageSuccess(t *testing.T) {
	api, store, objects := newTestApi(t, fakeActor{id: 1, set: permissions.NewSet(uploadActionStore)}, nil)
	r := newRouter(api)

	w, env := doMultipart(t, r, "/admin/uploads", map[string]string{"type": "image", "mid": "1", "rid": "42"}, "photo.jpg", makeJPEG(t))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	d := dataMap(t, env)
	if d["ext"] != "jpg" || d["mime"] != "image/jpeg" {
		t.Fatalf("annex ext/mime = %#v/%#v, want jpg/image/jpeg", d["ext"], d["mime"])
	}
	if d["file"] != d["path"] {
		t.Fatalf("file = %#v, want path %#v", d["file"], d["path"])
	}
	if d["mid"] != float64(1) || d["rid"] != float64(42) {
		t.Fatalf("mid/rid = %#v/%#v, want 1/42", d["mid"], d["rid"])
	}
	if store.RowCount() != 1 || objects.Count() != 1 {
		t.Fatalf("rows/objects = %d/%d, want 1/1", store.RowCount(), objects.Count())
	}
}

func TestStoreOverLimitRejected(t *testing.T) {
	cfg := jobsupload.DefaultConfig()
	cfg.ImageMaxSize = 4 // tiny cap
	api, store, objects := newTestApi(t, fakeActor{id: 1, set: permissions.NewSet(uploadActionStore)}, func() jobsupload.Config { return cfg })
	r := newRouter(api)

	w, env := doMultipart(t, r, "/admin/uploads", map[string]string{"type": "image"}, "photo.jpg", makeJPEG(t))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errData(env) != jobsupload.CodeTooLarge {
		t.Fatalf("expected upload_too_large, got %#v", env)
	}
	if store.RowCount() != 0 || objects.Count() != 0 {
		t.Fatalf("over-limit wrote rows/objects = %d/%d, want 0/0", store.RowCount(), objects.Count())
	}
}

func TestStoreForbiddenExtRejected(t *testing.T) {
	api, store, objects := newTestApi(t, fakeActor{id: 1, set: permissions.NewSet(uploadActionStore)}, nil)
	r := newRouter(api)

	w, env := doMultipart(t, r, "/admin/uploads", map[string]string{"type": "image"}, "shell.php", makeJPEG(t))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != jobsupload.CodeExtForbidden {
		t.Fatalf("expected upload_ext_forbidden, got %#v", env)
	}
	if store.RowCount() != 0 || objects.Count() != 0 {
		t.Fatalf("forbidden-ext wrote rows/objects = %d/%d, want 0/0", store.RowCount(), objects.Count())
	}
}

func TestStoreImgdataSuccess(t *testing.T) {
	api, store, objects := newTestApi(t, fakeActor{id: 1, set: permissions.NewSet(uploadActionStore)}, nil)
	r := newRouter(api)

	body := `{"type":"image","imgdata":"` + dataURI("jpg", makeJPEG(t)) + `"}`
	w, env := doJSON(t, r, http.MethodPost, "/admin/uploads", body)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	d := dataMap(t, env)
	if d["ext"] != "jpg" {
		t.Fatalf("ext = %#v, want jpg", d["ext"])
	}
	if store.RowCount() != 1 || objects.Count() != 1 {
		t.Fatalf("rows/objects = %d/%d, want 1/1", store.RowCount(), objects.Count())
	}
}

func TestStoreImgdataBadBase64Rejected(t *testing.T) {
	api, store, objects := newTestApi(t, fakeActor{id: 1, set: permissions.NewSet(uploadActionStore)}, nil)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/uploads", `{"type":"image","imgdata":"data:image/png;base64,!!!not-base64!!!"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "validation_failed" {
		t.Fatalf("expected validation_failed, got %#v", env)
	}
	if store.RowCount() != 0 || objects.Count() != 0 {
		t.Fatalf("bad imgdata wrote rows/objects = %d/%d, want 0/0", store.RowCount(), objects.Count())
	}
}

func TestStoreImgdataNonImageTypeRejected(t *testing.T) {
	api, _, _ := newTestApi(t, fakeActor{id: 1, set: permissions.NewSet(uploadActionStore)}, nil)
	r := newRouter(api)

	// v11 storeBase64Image rejects non-image types with upload_type_invalid.
	w, env := doJSON(t, r, http.MethodPost, "/admin/uploads", `{"type":"subtitle","imgdata":"`+dataURI("srt", []byte("x"))+`"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != jobsupload.CodeTypeInvalid {
		t.Fatalf("expected upload_type_invalid, got %#v", env)
	}
}

func TestStoreShapeValidation(t *testing.T) {
	api, _, _ := newTestApi(t, fakeActor{id: 1, set: permissions.NewSet(uploadActionStore)}, nil)
	r := newRouter(api)

	cases := []struct {
		name   string
		fields map[string]string
		fn     string
		data   []byte
	}{
		{"unknown_key", map[string]string{"type": "image", "nope": "1"}, "photo.jpg", makeJPEG(t)},
		{"missing_type", map[string]string{"mid": "1", "rid": "2"}, "photo.jpg", makeJPEG(t)},
		{"empty_type", map[string]string{"type": ""}, "photo.jpg", makeJPEG(t)},
		{"mid_without_rid", map[string]string{"type": "image", "mid": "1"}, "photo.jpg", makeJPEG(t)},
		{"rid_without_mid", map[string]string{"type": "image", "rid": "2"}, "photo.jpg", makeJPEG(t)},
		{"mid_out_of_whitelist", map[string]string{"type": "image", "mid": "99", "rid": "1"}, "photo.jpg", makeJPEG(t)},
		{"rid_not_positive", map[string]string{"type": "image", "mid": "1", "rid": "0"}, "photo.jpg", makeJPEG(t)},
		{"bad_thumb", map[string]string{"type": "image", "thumb": "maybe"}, "photo.jpg", makeJPEG(t)},
		{"neither_file_nor_imgdata", map[string]string{"type": "image"}, "", nil},
	}
	for _, tc := range cases {
		var w *httptest.ResponseRecorder
		var env envelope
		if tc.data == nil && tc.fn == "" {
			w, env = doJSON(t, r, http.MethodPost, "/admin/uploads", `{"type":"image"}`)
		} else {
			w, env = doMultipart(t, r, "/admin/uploads", tc.fields, tc.fn, tc.data)
		}
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s: expected 422, got %d (body %s)", tc.name, w.Code, w.Body.String())
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("%s: expected validation_failed, got %#v", tc.name, env)
		}
	}
}

// ---- presign ----

func TestPresignDisabledByDefault403(t *testing.T) {
	// Even with upload.create, the default config has presign disabled → 403.
	api, _, _ := newTestApi(t, fakeActor{id: 1, set: permissions.NewSet(uploadActionPresign)}, nil)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/uploads/presign", `{"type":"subtitle","filename":"x.srt","content_type":"text/plain","size":10}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403 upload_presign_disabled, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errData(env) != jobsupload.CodePresignDisabled {
		t.Fatalf("expected upload_presign_disabled, got %#v", env)
	}
}

func TestPresignSuccessWhenEnabled(t *testing.T) {
	cfg := jobsupload.DefaultConfig()
	cfg.PresignEnabled = true
	api, _, _ := newTestApi(t, fakeActor{id: 1, set: permissions.NewSet(uploadActionPresign)}, func() jobsupload.Config { return cfg })
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/uploads/presign", `{"type":"subtitle","filename":"x.srt","content_type":"text/plain","size":10}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	d := dataMap(t, env)
	if d["method"] != "PUT" {
		t.Fatalf("method = %#v, want PUT", d["method"])
	}
	if d["expires_in"] != float64(300) {
		t.Fatalf("expires_in = %#v, want 300", d["expires_in"])
	}
	key, _ := d["key"].(string)
	if !strings.HasPrefix(key, "uploads/presign/") {
		t.Fatalf("key = %q, want uploads/presign/ prefix", key)
	}
}

func TestPresignForbiddenWithoutUploadCreate(t *testing.T) {
	api, _, _ := newTestApi(t, fakeActor{id: 1, set: permissions.NewSet(
		permissions.Action{Path: "/admin/vods", Method: http.MethodGet},
	)}, nil)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/uploads/presign", `{"type":"subtitle","filename":"x.srt","content_type":"text/plain","size":10}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "forbidden" {
		t.Fatalf("expected forbidden, got %#v", env)
	}
}

func TestPresignShapeValidation(t *testing.T) {
	cfg := jobsupload.DefaultConfig()
	cfg.PresignEnabled = true
	api, _, _ := newTestApi(t, fakeActor{id: 1, set: permissions.NewSet(uploadActionPresign)}, func() jobsupload.Config { return cfg })
	r := newRouter(api)

	for _, body := range []string{
		`{"type":"subtitle","filename":"x.srt","content_type":"text/plain","size":10,"extra":1}`,
		`{"filename":"x.srt","content_type":"text/plain","size":10}`,
		`{"type":"subtitle","content_type":"text/plain","size":10}`,
		`{"type":"subtitle","filename":"x.srt","size":10}`,
		`{"type":"subtitle","filename":"x.srt","content_type":"text/plain"}`,
		`{"type":"subtitle","filename":"x.srt","content_type":"text/plain","size":0}`,
		`{"type":"subtitle","filename":"x.srt","content_type":"text/plain","size":"big"}`,
	} {
		w, env := doJSON(t, r, http.MethodPost, "/admin/uploads/presign", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: expected 422, got %d (body %s)", body, w.Code, w.Body.String())
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("body %q: expected validation_failed, got %#v", body, env)
		}
	}
}

// ---- fetch-remote ----

func TestFetchRemoteBlockedPrivateURLWritesNothing(t *testing.T) {
	// G08 / V41751: loopback and link-local targets are rejected 422
	// upload_remote_blocked with no transport call and no annex/object write.
	store, objects, annexSvc := newAnnexFixture()
	uploader := jobsupload.NewUploadService(annexSvc)
	tr := &fakeTransport{}
	fetcher := jobsupload.NewRemoteUploadService(
		jobsupload.NewRemoteGetter(source.NewSafeHTTPClient(tr, publicResolver())),
		uploader,
	)
	api := NewUploadApi(uploader, nil, fetcher, fakeActor{id: 1, set: permissions.NewSet(uploadActionFetchRemote)})
	r := newRouter(api)

	for _, u := range []string{"http://127.0.0.1/a.jpg", "http://169.254.1.1/a.jpg"} {
		w, env := doJSON(t, r, http.MethodPost, "/admin/uploads/fetch-remote", `{"url":"`+u+`"}`)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("url %q: expected 422, got %d (body %s)", u, w.Code, w.Body.String())
		}
		if env.Code != 7 || errData(env) != jobsupload.CodeRemoteBlocked {
			t.Fatalf("url %q: expected upload_remote_blocked, got %#v", u, env)
		}
	}
	if tr.calls != 0 {
		t.Fatalf("transport called %d times, want 0 (blocked before any request)", tr.calls)
	}
	if store.RowCount() != 0 || objects.Count() != 0 {
		t.Fatalf("blocked fetch wrote rows/objects = %d/%d, want 0/0", store.RowCount(), objects.Count())
	}
}

func TestFetchRemoteSuccess(t *testing.T) {
	store, objects, annexSvc := newAnnexFixture()
	uploader := jobsupload.NewUploadService(annexSvc)
	tr := &fakeTransport{fn: func(_ context.Context, _ string, _ int) (*source.Response, error) {
		return &source.Response{Status: 200, Header: map[string]string{"content-type": "image/jpeg"}, Body: string(makeJPEG(t))}, nil
	}}
	fetcher := jobsupload.NewRemoteUploadService(
		jobsupload.NewRemoteGetter(source.NewSafeHTTPClient(tr, publicResolver())),
		uploader,
	)
	api := NewUploadApi(uploader, nil, fetcher, fakeActor{id: 1, set: permissions.NewSet(uploadActionFetchRemote)})
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/uploads/fetch-remote", `{"url":"https://img.example.com/pic.jpg"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	d := dataMap(t, env)
	if d["ext"] != "jpg" {
		t.Fatalf("ext = %#v, want jpg", d["ext"])
	}
	if store.RowCount() != 1 || objects.Count() != 1 {
		t.Fatalf("rows/objects = %d/%d, want 1/1", store.RowCount(), objects.Count())
	}
	if tr.calls != 1 {
		t.Fatalf("transport calls = %d, want 1", tr.calls)
	}
}

func TestFetchRemoteInvalidURL422(t *testing.T) {
	api, _, _ := newTestApi(t, fakeActor{id: 1, set: permissions.NewSet(uploadActionFetchRemote)}, nil)
	r := newRouter(api)

	for _, body := range []string{
		`{"url":""}`,
		`{"url":"not-a-url"}`,
		`{"url":"https://img.example.com/x.jpg","extra":1}`,
		`{"url":"https://img.example.com/x.jpg","mid":"1"}`,
		`{"url":"https://img.example.com/x.jpg","rid":"2"}`,
		`{"url":"https://img.example.com/x.jpg","mid":"99","rid":"1"}`,
	} {
		w, env := doJSON(t, r, http.MethodPost, "/admin/uploads/fetch-remote", body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("body %q: expected 422, got %d (body %s)", body, w.Code, w.Body.String())
		}
		if env.Code != 7 || errData(env) != "validation_failed" {
			t.Fatalf("body %q: expected validation_failed, got %#v", body, env)
		}
	}
}

func TestFetchRemoteForbiddenWithoutUploadCreate(t *testing.T) {
	api, _, _ := newTestApi(t, fakeActor{id: 1, set: permissions.NewSet(
		permissions.Action{Path: "/admin/vods", Method: http.MethodGet},
	)}, nil)
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/uploads/fetch-remote", `{"url":"https://img.example.com/x.jpg"}`)
	if w.Code != http.StatusForbidden {
		t.Fatalf("expected 403, got %d", w.Code)
	}
	if env.Code != 7 || errData(env) != "forbidden" {
		t.Fatalf("expected forbidden, got %#v", env)
	}
}

// ---- service-error mapping sanity (presign disabled is 403, others 422) ----

func TestPresignRejectsForbiddenExt422(t *testing.T) {
	cfg := jobsupload.DefaultConfig()
	cfg.PresignEnabled = true
	api, _, _ := newTestApi(t, fakeActor{id: 1, set: permissions.NewSet(uploadActionPresign)}, func() jobsupload.Config { return cfg })
	r := newRouter(api)

	w, env := doJSON(t, r, http.MethodPost, "/admin/uploads/presign", `{"type":"subtitle","filename":"x.php","content_type":"text/plain","size":10}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 upload_ext_forbidden, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 7 || errData(env) != jobsupload.CodeExtForbidden {
		t.Fatalf("expected upload_ext_forbidden, got %#v", env)
	}
}
