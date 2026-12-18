package portrait

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	svcportrait "github.com/flipped-aurora/gin-vue-admin/server/service/member/portrait"
	"github.com/gin-gonic/gin"
)

// --- synthetic test doubles (no DB / cache / network / bucket) ---

// fakeService records Upload/Delete calls and returns a configured result.
type fakeService struct {
	out   svcportrait.Out
	err   error
	calls []fakeCall
}

type fakeCall struct {
	user svcportrait.User
	file *svcportrait.File
}

func (f *fakeService) Upload(_ context.Context, u svcportrait.User, file *svcportrait.File) (svcportrait.Out, error) {
	f.calls = append(f.calls, fakeCall{user: u, file: file})
	return f.out, f.err
}

func (f *fakeService) Delete(_ context.Context, u svcportrait.User) (svcportrait.Out, error) {
	f.calls = append(f.calls, fakeCall{user: u})
	return f.out, f.err
}

// fakeResolver is the injectable bearer-auth resolver for the adapter.
type fakeResolver struct {
	user svcportrait.User
	ok   bool
}

func (f *fakeResolver) ResolveUser(*gin.Context) (svcportrait.User, bool) {
	return f.user, f.ok
}

// --- real-service test wiring ---

var fixedNow = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

const testCDN = "https://cdn.example.test"

// mimeToExt mirrors the service's supported-format mapping (kept local: the
// service's own extForMime is unexported).
var mimeToExt = map[string]string{
	"image/jpeg": "jpg",
	"image/png":  "png",
	"image/gif":  "gif",
	"image/webp": "webp",
}

// echoRecoder is a synthetic recoder standing in for the real GD re-encode: it
// returns the input bytes unchanged with the canonical mime/ext.
type echoRecoder struct{}

func (echoRecoder) RecodeToSize(b []byte, mime string, _, _, _ int) (svcportrait.Encoded, bool) {
	ext, ok := mimeToExt[mime]
	if !ok {
		return svcportrait.Encoded{}, false
	}
	return svcportrait.Encoded{Bytes: append([]byte(nil), b...), Mime: mime, Ext: ext}, true
}

// jpegBytes is a minimal JPEG payload (SOI + APP0): enough for the default MIME
// sniff (http.DetectContentType) to report image/jpeg.
func jpegBytes() []byte {
	return []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00}
}

func onConfig() svcportrait.Config {
	return svcportrait.Config{
		PortraitStatus: true,
		PortraitSize:   "100x100",
		ImageExts:      []string{"jpg", "jpeg", "png", "gif", "webp"},
		ImageMaxSize:   5 * 1024 * 1024,
		ImageQuality:   80,
	}
}

// newRealService builds a real portrait service over an in-memory store with
// an echo recoder and a fixed clock + CDN prefix.
func newRealService() (*svcportrait.MemoryStore, *svcportrait.Service) {
	store := svcportrait.NewMemoryStore()
	svc := svcportrait.New(store, func() svcportrait.Config { return onConfig() },
		svcportrait.Deps{Recoder: echoRecoder{}},
		svcportrait.WithNow(func() time.Time { return fixedNow }),
		svcportrait.WithDiskURL(func(string) string { return testCDN }),
	)
	return store, svc
}

// --- router + request helpers ---

func newTestRouter(svc Service, users UserResolver) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), NewApi(svc, users))
	return r
}

// doMultipart issues a multipart/form-data POST with a single `file` part.
func doMultipart(t *testing.T, r http.Handler, path, filename string, data []byte) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	fw, err := w.CreateFormFile("file", filename)
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	if _, err := fw.Write(data); err != nil {
		t.Fatalf("write file part: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

// doRaw issues a request with an explicit content type (or none) and body.
func doRaw(t *testing.T, r http.Handler, method, path, contentType, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func decodeEnvelope(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v\nbody=%q", err, w.Body.String())
	}
	return out
}

// --- authentication ---

func TestUploadUnauthenticated401(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, &fakeResolver{ok: false})

	w := doMultipart(t, r, PortraitPath, "a.jpg", jpegBytes())
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != codeUnauthenticated {
		t.Fatalf("error = %v, want unauthenticated", env["error"])
	}
	if len(svc.calls) != 0 {
		t.Fatalf("service called despite missing auth: %v", svc.calls)
	}
}

func TestUploadNilResolverDenies401(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, nil)

	w := doMultipart(t, r, PortraitPath, "a.jpg", jpegBytes())
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (nil resolver default deny)", w.Code)
	}
	if len(svc.calls) != 0 {
		t.Fatalf("service called despite nil resolver: %v", svc.calls)
	}
}

func TestDeleteUnauthenticated401(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, &fakeResolver{ok: false})

	w := doRaw(t, r, http.MethodDelete, PortraitPath, "", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != codeUnauthenticated {
		t.Fatalf("error = %v, want unauthenticated", env["error"])
	}
	if len(svc.calls) != 0 {
		t.Fatalf("service called despite missing auth: %v", svc.calls)
	}
}

func TestDeleteNilResolverDenies401(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, nil)

	w := doRaw(t, r, http.MethodDelete, PortraitPath, "", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (nil resolver default deny)", w.Code)
	}
}

// --- request shape validation ---

func TestUploadMissingFile422(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, &fakeResolver{user: svcportrait.User{ID: 7}, ok: true})

	// A multipart body with no `file` part.
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, err := mw.CreateFormField("extra")
	if err != nil {
		t.Fatalf("CreateFormField: %v", err)
	}
	if _, err := fw.Write([]byte("x")); err != nil {
		t.Fatalf("write: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, PortraitPath, &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", rec.Code)
	}
	env := decodeEnvelope(t, rec)
	if env["error"] != codeValidationFailed {
		t.Fatalf("error = %v, want validation_failed", env["error"])
	}
	if len(svc.calls) != 0 {
		t.Fatalf("service called on missing file: %v", svc.calls)
	}
}

func TestUploadNonMultipart422(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, &fakeResolver{user: svcportrait.User{ID: 7}, ok: true})

	for _, tc := range []struct {
		ct   string
		body string
	}{
		{"application/json", `{"file":"x"}`},
		{"application/x-www-form-urlencoded", "file=x"},
		{"", ""},
	} {
		w := doRaw(t, r, http.MethodPost, PortraitPath, tc.ct, tc.body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("ct %q status = %d, want 422", tc.ct, w.Code)
		}
		if decodeEnvelope(t, w)["error"] != codeValidationFailed {
			t.Fatalf("ct %q error = %v, want validation_failed", tc.ct, decodeEnvelope(t, w)["error"])
		}
	}
	if len(svc.calls) != 0 {
		t.Fatalf("service called on non-multipart: %v", svc.calls)
	}
}

// --- service error mapping ---

func TestUploadPortraitDisabled403(t *testing.T) {
	svc := &fakeService{err: svcportrait.ErrPortraitDisabled}
	r := newTestRouter(svc, &fakeResolver{user: svcportrait.User{ID: 7}, ok: true})

	w := doMultipart(t, r, PortraitPath, "a.jpg", jpegBytes())
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != svcportrait.CodePortraitDisabled {
		t.Fatalf("error = %v, want portrait_disabled", env["error"])
	}
	if env["message"] != "头像上传功能当前已关闭" {
		t.Fatalf("message = %v, want 头像上传功能当前已关闭", env["message"])
	}
}

func TestUploadValidationErrors422(t *testing.T) {
	cases := []struct {
		err  error
		code string
		msg  string
	}{
		{svcportrait.ErrUploadExtForbidden, svcportrait.CodeUploadExtForbidden, "该文件扩展名不在允许范围内"},
		{svcportrait.ErrUploadTooLarge, svcportrait.CodeUploadTooLarge, "文件大小超过允许上限"},
		{svcportrait.ErrUploadMimeMismatch, svcportrait.CodeUploadMimeMismatch, "文件内容与扩展名不符"},
		{svcportrait.ErrValidationFailed, svcportrait.CodeValidationFailed, "参数校验失败"},
	}
	for _, tc := range cases {
		svc := &fakeService{err: tc.err}
		r := newTestRouter(svc, &fakeResolver{user: svcportrait.User{ID: 7}, ok: true})

		w := doMultipart(t, r, PortraitPath, "a.jpg", jpegBytes())
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s status = %d, want 422", tc.code, w.Code)
		}
		env := decodeEnvelope(t, w)
		if env["error"] != tc.code {
			t.Fatalf("error = %v, want %s", env["error"], tc.code)
		}
		if env["message"] != tc.msg {
			t.Fatalf("message = %v, want %s", env["message"], tc.msg)
		}
	}
}

func TestUploadInternalError500(t *testing.T) {
	svc := &fakeService{err: errors.New("bucket down")}
	r := newTestRouter(svc, &fakeResolver{user: svcportrait.User{ID: 7}, ok: true})

	w := doMultipart(t, r, PortraitPath, "a.jpg", jpegBytes())
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	env := decodeEnvelope(t, w)
	if env["error"] != codeInternalError {
		t.Fatalf("error = %v, want internal_error", env["error"])
	}
	if strings.Contains(w.Body.String(), "bucket down") {
		t.Fatalf("internal error text leaked: %s", w.Body.String())
	}
}

func TestDeleteInternalError500(t *testing.T) {
	svc := &fakeService{err: errors.New("db down")}
	r := newTestRouter(svc, &fakeResolver{user: svcportrait.User{ID: 7}, ok: true})

	w := doRaw(t, r, http.MethodDelete, PortraitPath, "", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeInternalError {
		t.Fatalf("error = %v, want internal_error", decodeEnvelope(t, w)["error"])
	}
}

// --- success (fake service) ---

func TestUploadSuccessEnvelope(t *testing.T) {
	svc := &fakeService{out: svcportrait.Out{Portrait: testCDN + "/p.jpg", PortraitThumb: testCDN + "/p.jpg"}}
	u := svcportrait.User{ID: 7}
	r := newTestRouter(svc, &fakeResolver{user: u, ok: true})

	w := doMultipart(t, r, PortraitPath, "avatar.jpg", jpegBytes())
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w)
	if env["status"] != "ok" {
		t.Fatalf("status field = %v, want ok", env["status"])
	}
	data := env["data"].(map[string]any)
	if data["portrait"] != testCDN+"/p.jpg" || data["portrait_thumb"] != testCDN+"/p.jpg" {
		t.Fatalf("data = %v, want portrait/portrait_thumb URLs", data)
	}
	if len(svc.calls) != 1 {
		t.Fatalf("service calls = %d, want 1", len(svc.calls))
	}
	call := svc.calls[0]
	if call.user != u || call.file == nil || call.file.Name != "avatar.jpg" || call.file.Size != int64(len(jpegBytes())) {
		t.Fatalf("service call = %+v, want user %+v file avatar.jpg size %d", call, u, len(jpegBytes()))
	}
	if !bytes.Equal(call.file.Data, jpegBytes()) {
		t.Fatalf("service file data mismatch: % x", call.file.Data)
	}
	if tid := w.Header().Get("X-Trace-Id"); !traceIDRe.MatchString(tid) {
		t.Fatalf("X-Trace-Id = %q, want a 32-hex id", tid)
	}
}

func TestDeleteSuccessEnvelope(t *testing.T) {
	svc := &fakeService{}
	u := svcportrait.User{ID: 7}
	r := newTestRouter(svc, &fakeResolver{user: u, ok: true})

	w := doRaw(t, r, http.MethodDelete, PortraitPath, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w)
	data := env["data"].(map[string]any)
	// v11 ApiResponse::ok of the emptied pair: both keys present and empty.
	if data["portrait"] != "" || data["portrait_thumb"] != "" {
		t.Fatalf("data = %v, want empty portrait/portrait_thumb", data)
	}
	if len(svc.calls) != 1 || svc.calls[0].user != u {
		t.Fatalf("service calls = %+v, want one Delete for user %+v", svc.calls, u)
	}
}

// --- end-to-end through the real service ---

func TestUploadEndToEndWritesAndSwitches(t *testing.T) {
	store, svc := newRealService()
	r := newTestRouter(svc, &fakeResolver{user: svcportrait.User{ID: 7}, ok: true})

	jpeg := jpegBytes()
	w := doMultipart(t, r, PortraitPath, "avatar.jpg", jpeg)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w)
	data := env["data"].(map[string]any)
	if data["portrait"] == "" || data["portrait"] != data["portrait_thumb"] {
		t.Fatalf("data = %v, want non-empty equal portrait/portrait_thumb", data)
	}

	// The object was written and the user columns switched (proving the adapter
	// wired the real service, not a stub).
	if store.ObjectCount() != 1 || store.AnnexCount() != 1 {
		t.Fatalf("objects=%d annex=%d, want 1/1", store.ObjectCount(), store.AnnexCount())
	}
	p, th := store.Portrait(7)
	if p != data["portrait"] || th != data["portrait_thumb"] {
		t.Fatalf("store portrait = (%q,%q), want (%v,%v)", p, th, data["portrait"], data["portrait_thumb"])
	}
}

func TestUploadEndToEndSwitchOff403NoWrite(t *testing.T) {
	store := svcportrait.NewMemoryStore()
	cfg := onConfig()
	cfg.PortraitStatus = false
	svc := svcportrait.New(store, func() svcportrait.Config { return cfg },
		svcportrait.Deps{Recoder: echoRecoder{}},
		svcportrait.WithNow(func() time.Time { return fixedNow }),
		svcportrait.WithDiskURL(func(string) string { return testCDN }),
	)
	r := newTestRouter(svc, &fakeResolver{user: svcportrait.User{ID: 7}, ok: true})

	w := doMultipart(t, r, PortraitPath, "a.jpg", jpegBytes())
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	if store.ObjectCount() != 0 || store.AnnexCount() != 0 {
		t.Fatalf("switch off must not write (objects=%d annex=%d)", store.ObjectCount(), store.AnnexCount())
	}
}

func TestUploadEndToEndWriteFailureKeepsOldReference(t *testing.T) {
	store, svc := newRealService()
	r := newTestRouter(svc, &fakeResolver{user: svcportrait.User{ID: 7}, ok: true})

	jpeg := jpegBytes()
	first := doMultipart(t, r, PortraitPath, "a.jpg", jpeg)
	if first.Code != http.StatusOK {
		t.Fatalf("first upload status = %d, want 200", first.Code)
	}
	firstURL := decodeEnvelope(t, first)["data"].(map[string]any)["portrait"]
	firstRec := store.CurrentAnnexFor(7)
	if firstRec == nil {
		t.Fatalf("first current annex = nil")
	}

	// Fault injection: the object write now fails (bucket down).
	store.FailPut(errors.New("bucket down"))

	png := []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}
	second := doMultipart(t, r, PortraitPath, "b.png", png)
	if second.Code != http.StatusInternalServerError {
		t.Fatalf("second upload status = %d, want 500", second.Code)
	}
	if decodeEnvelope(t, second)["error"] != codeInternalError {
		t.Fatalf("second upload error = %v, want internal_error", decodeEnvelope(t, second)["error"])
	}
	if strings.Contains(second.Body.String(), "bucket down") {
		t.Fatalf("fault text leaked: %s", second.Body.String())
	}

	// The old version stays fully intact: same annex reference, same user columns.
	cur := store.CurrentAnnexFor(7)
	if cur == nil || cur.ID != firstRec.ID {
		t.Fatalf("current annex = %+v, want the old row %d", cur, firstRec.ID)
	}
	if p, _ := store.Portrait(7); p != firstURL {
		t.Fatalf("user portrait = %q, want old %v", p, firstURL)
	}
}

func TestDeleteEndToEndIdempotent(t *testing.T) {
	store, svc := newRealService()
	r := newTestRouter(svc, &fakeResolver{user: svcportrait.User{ID: 7}, ok: true})

	// First delete with no portrait: idempotent success.
	w := doRaw(t, r, http.MethodDelete, PortraitPath, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("first delete status = %d, want 200", w.Code)
	}
	if data := decodeEnvelope(t, w)["data"].(map[string]any); data["portrait"] != "" || data["portrait_thumb"] != "" {
		t.Fatalf("first delete data = %v, want empty", data)
	}

	// Upload, then delete: clears the reference and columns, keeps object bytes.
	if w := doMultipart(t, r, PortraitPath, "a.jpg", jpegBytes()); w.Code != http.StatusOK {
		t.Fatalf("upload status = %d, want 200", w.Code)
	}
	w = doRaw(t, r, http.MethodDelete, PortraitPath, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("second delete status = %d, want 200", w.Code)
	}
	if p, th := store.Portrait(7); p != "" || th != "" {
		t.Fatalf("portrait = (%q,%q), want empty after delete", p, th)
	}
	if cur := store.CurrentAnnexFor(7); cur != nil {
		t.Fatalf("current annex = %+v, want nil after delete", cur)
	}
	if store.ObjectCount() != 1 {
		t.Fatalf("objects = %d, want 1 (delete must not remove object bytes)", store.ObjectCount())
	}
}
