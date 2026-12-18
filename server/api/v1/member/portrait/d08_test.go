package portrait

import (
	"errors"
	"net/http"
	"testing"
	"time"

	svcportrait "github.com/flipped-aurora/gin-vue-admin/server/service/member/portrait"
)

// TestD08 is the D08 domain acceptance entry for the portrait HTTP slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD08$'). It
// aggregates trace.tsv V07601 (POST /api/user/portrait, bearerAuth) and V07684
// (DELETE /api/user/portrait, bearerAuth) — the 200/401/403/422 contract and
// the three acceptance assertions from 08-member.md §A.4 (switch off refuses
// with portrait_disabled 403 before any write; file type/size validation
// refuses without writing; a successful upload writes the object then switches
// the reference) — each as a subtest that performs a real HTTP request through
// the gin router against the real service + in-memory store, so an empty or
// skipped run cannot masquerade as a pass.
func TestD08(t *testing.T) {
	t.Run("V07601/unauthenticated_401", testD08UploadUnauthenticated)
	t.Run("V07601/switch_off_403_no_write", testD08UploadSwitchOff)
	t.Run("V07601/file_validation_422_no_write", testD08UploadFileValidation)
	t.Run("V07601/write_object_then_switch_reference", testD08UploadWritesThenSwitches)
	t.Run("V07601/store_failure_500_keeps_old_reference", testD08StoreFailureKeepsOld)
	t.Run("V07684/unauthenticated_401", testD08DeleteUnauthenticated)
	t.Run("V07684/delete_idempotent", testD08DeleteIdempotent)
}

func testD08UploadUnauthenticated(t *testing.T) {
	_, svc := newRealService()
	r := newTestRouter(svc, &fakeResolver{ok: false})

	w := doMultipart(t, r, PortraitPath, "a.jpg", jpegBytes())
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeUnauthenticated {
		t.Fatalf("error = %v, want unauthenticated", decodeEnvelope(t, w)["error"])
	}
}

func testD08UploadSwitchOff(t *testing.T) {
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
	if decodeEnvelope(t, w)["error"] != svcportrait.CodePortraitDisabled {
		t.Fatalf("error = %v, want portrait_disabled", decodeEnvelope(t, w)["error"])
	}
	// The switch gate runs before any validation or write: nothing may land.
	if store.ObjectCount() != 0 || store.AnnexCount() != 0 {
		t.Fatalf("switch off must not write (objects=%d annex=%d)", store.ObjectCount(), store.AnnexCount())
	}
	if p, th := store.Portrait(7); p != "" || th != "" {
		t.Fatalf("portrait = (%q,%q), want empty", p, th)
	}
}

func testD08UploadFileValidation(t *testing.T) {
	_, svc := newRealService()
	r := newTestRouter(svc, &fakeResolver{user: svcportrait.User{ID: 7}, ok: true})

	// Missing `file` part → 422 validation_failed.
	w := doRaw(t, r, http.MethodPost, PortraitPath, "", "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("missing file status = %d, want 422", w.Code)
	}

	// Forbidden extension → 422 upload_ext_forbidden, no write.
	store, svc := newRealService()
	r = newTestRouter(svc, &fakeResolver{user: svcportrait.User{ID: 7}, ok: true})
	w = doMultipart(t, r, PortraitPath, "virus.exe", []byte("MZ.."))
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf(".exe status = %d, want 422", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != svcportrait.CodeUploadExtForbidden {
		t.Fatalf(".exe error = %v, want upload_ext_forbidden", decodeEnvelope(t, w)["error"])
	}
	if store.ObjectCount() != 0 || store.AnnexCount() != 0 {
		t.Fatalf("forbidden ext must not write (objects=%d annex=%d)", store.ObjectCount(), store.AnnexCount())
	}
}

func testD08UploadWritesThenSwitches(t *testing.T) {
	store, svc := newRealService()
	r := newTestRouter(svc, &fakeResolver{user: svcportrait.User{ID: 7}, ok: true})

	jpeg := jpegBytes()
	w := doMultipart(t, r, PortraitPath, "avatar.jpg", jpeg)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	data := decodeEnvelope(t, w)["data"].(map[string]any)
	if data["portrait"] == "" || data["portrait"] != data["portrait_thumb"] {
		t.Fatalf("data = %v, want non-empty equal portrait/portrait_thumb", data)
	}
	// Object written (content-addressed) and the reference switched on the user.
	if store.ObjectCount() != 1 || store.AnnexCount() != 1 {
		t.Fatalf("objects=%d annex=%d, want 1/1", store.ObjectCount(), store.AnnexCount())
	}
	cur := store.CurrentAnnexFor(7)
	if cur == nil || cur.MID != 31 || cur.RID != 7 {
		t.Fatalf("current annex = %+v, want mid=31 rid=7", cur)
	}
	if p, _ := store.Portrait(7); p != data["portrait"] {
		t.Fatalf("store portrait = %q, want %v", p, data["portrait"])
	}
}

func testD08StoreFailureKeepsOld(t *testing.T) {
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

	// Fault injection: the object write now fails; the write-then-switch
	// ordering must keep the old version fully intact and surface 500.
	store.FailPut(errors.New("bucket down"))

	png := []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}
	second := doMultipart(t, r, PortraitPath, "b.png", png)
	if second.Code != http.StatusInternalServerError {
		t.Fatalf("second upload status = %d, want 500", second.Code)
	}
	if decodeEnvelope(t, second)["error"] != codeInternalError {
		t.Fatalf("second upload error = %v, want internal_error", decodeEnvelope(t, second)["error"])
	}
	cur := store.CurrentAnnexFor(7)
	if cur == nil || cur.ID != firstRec.ID {
		t.Fatalf("current annex = %+v, want the old row %d", cur, firstRec.ID)
	}
	if p, _ := store.Portrait(7); p != firstURL {
		t.Fatalf("user portrait = %q, want old %v", p, firstURL)
	}
}

func testD08DeleteUnauthenticated(t *testing.T) {
	_, svc := newRealService()
	r := newTestRouter(svc, &fakeResolver{ok: false})

	w := doRaw(t, r, http.MethodDelete, PortraitPath, "", "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeUnauthenticated {
		t.Fatalf("error = %v, want unauthenticated", decodeEnvelope(t, w)["error"])
	}
}

func testD08DeleteIdempotent(t *testing.T) {
	store, svc := newRealService()
	r := newTestRouter(svc, &fakeResolver{user: svcportrait.User{ID: 7}, ok: true})

	// No portrait yet: still 200 with an emptied pair (idempotent).
	w := doRaw(t, r, http.MethodDelete, PortraitPath, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete(no portrait) status = %d, want 200", w.Code)
	}
	if data := decodeEnvelope(t, w)["data"].(map[string]any); data["portrait"] != "" || data["portrait_thumb"] != "" {
		t.Fatalf("delete(no portrait) data = %v, want empty", data)
	}

	// Upload then delete: the reference is released, columns cleared, and the
	// object bytes are kept (v11 orphan cleanup is annex:prune, not the request).
	if w := doMultipart(t, r, PortraitPath, "a.jpg", jpegBytes()); w.Code != http.StatusOK {
		t.Fatalf("upload status = %d, want 200", w.Code)
	}
	w = doRaw(t, r, http.MethodDelete, PortraitPath, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("delete status = %d, want 200", w.Code)
	}
	if p, th := store.Portrait(7); p != "" || th != "" {
		t.Fatalf("portrait = (%q,%q), want empty after delete", p, th)
	}
	if cur := store.CurrentAnnexFor(7); cur != nil {
		t.Fatalf("current annex = %+v, want nil after delete", cur)
	}
	if store.ObjectCount() != 1 {
		t.Fatalf("objects = %d, want 1 (object bytes retained)", store.ObjectCount())
	}
}
