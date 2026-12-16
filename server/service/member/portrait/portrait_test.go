package portrait

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// The expectations below are transcribed from v11's
// tests/Feature/UserPortraitHttpTest.php, tests/Unit/UserPortraitServiceTest.php
// and app/common/service/UserPortraitService.php (read-only reference; not
// run), with synthetic data only. No database, network, bucket or real data is
// involved.

var fixedNow = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

const testCDN = "https://cdn.example.test"

// onConfig is the enabled config used by most tests (v11 defaults: switch on,
// image whitelist, 5 MiB cap, 100x100).
func onConfig() Config {
	return Config{
		PortraitStatus: true,
		PortraitSize:   "100x100",
		ImageExts:      []string{"jpg", "jpeg", "png", "gif", "webp"},
		ImageMaxSize:   5 * 1024 * 1024,
		ImageQuality:   80,
	}
}

// echoRecoder is the synthetic recoder stub for contract tests: it returns the
// input bytes unchanged with the canonical mime/ext, standing in for the real
// GD re-encode the production adapter wires in.
type echoRecoder struct{}

func (echoRecoder) RecodeToSize(bytes []byte, mime string, _, _, _ int) (Encoded, bool) {
	ext, ok := extForMime(mime)
	if !ok {
		return Encoded{}, false
	}
	return Encoded{Bytes: append([]byte(nil), bytes...), Mime: mime, Ext: ext}, true
}

// failingRecoder is the synthetic recoder that always fails to decode.
type failingRecoder struct{}

func (failingRecoder) RecodeToSize([]byte, string, int, int, int) (Encoded, bool) {
	return Encoded{}, false
}

// jpegBytes is a minimal JPEG payload (SOI + APP0): enough for the default
// MIME sniff (http.DetectContentType) to report image/jpeg.
func jpegBytes() []byte {
	return []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00}
}

// pngBytes is a minimal PNG signature: image/png by magic bytes.
func pngBytes() []byte {
	return []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}
}

func sha256hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func newTestService(cfg Config) (*MemoryStore, *Service) {
	store := NewMemoryStore()
	svc := New(store, func() Config { return cfg }, Deps{Recoder: echoRecoder{}},
		WithNow(func() time.Time { return fixedNow }),
		WithDiskURL(func(string) string { return testCDN }),
	)
	return store, svc
}

func TestParsePortraitSize(t *testing.T) {
	cases := []struct {
		raw   string
		wantW int
		wantH int
	}{
		{"100x100", 100, 100},
		{"64x32", 64, 32},
		{"200X150", 200, 150},
		{"48", 48, 48},
		{"", 100, 100},
		{"abc", 100, 100},
		{"100x100x100", 100, 100},
		{"0x0", 100, 100},
		{"99999x99999", 2000, 2000},
		{"-1x-1", 100, 100},
		{"1x1", 1, 1},
		{"2000x2000", 2000, 2000},
	}
	for _, c := range cases {
		w, h := ParsePortraitSize(c.raw)
		if w != c.wantW || h != c.wantH {
			t.Fatalf("ParsePortraitSize(%q) = (%d, %d), want (%d, %d)", c.raw, w, h, c.wantW, c.wantH)
		}
	}
}

func TestUploadSwitchOffRejects(t *testing.T) {
	cfg := onConfig()
	cfg.PortraitStatus = false
	store, svc := newTestService(cfg)

	_, err := svc.Upload(context.Background(), User{ID: 7}, &File{Name: "a.jpg", Size: 4, Data: jpegBytes()})
	if !errors.Is(err, ErrPortraitDisabled) || Code(err) != CodePortraitDisabled {
		t.Fatalf("Upload err = %v (code %q), want ErrPortraitDisabled", err, Code(err))
	}
	// The switch gate runs first: nothing may be written.
	if store.ObjectCount() != 0 || store.AnnexCount() != 0 {
		t.Fatalf("switch off must not write (objects=%d annex=%d)", store.ObjectCount(), store.AnnexCount())
	}
	if p, th := store.Portrait(7); p != "" || th != "" {
		t.Fatalf("portrait = (%q, %q), want empty", p, th)
	}
}

func TestUploadMissingFileValidationFailed(t *testing.T) {
	store, svc := newTestService(onConfig())

	_, err := svc.Upload(context.Background(), User{ID: 7}, nil)
	if Code(err) != CodeValidationFailed {
		t.Fatalf("Code(nil file) = %q, want %q", Code(err), CodeValidationFailed)
	}
	if store.ObjectCount() != 0 || store.AnnexCount() != 0 {
		t.Fatalf("missing file must not write (objects=%d annex=%d)", store.ObjectCount(), store.AnnexCount())
	}
}

func TestUploadExtForbidden(t *testing.T) {
	store, svc := newTestService(onConfig())

	_, err := svc.Upload(context.Background(), User{ID: 7}, &File{Name: "virus.exe", Size: 4, Data: []byte("MZ..")})
	if Code(err) != CodeUploadExtForbidden {
		t.Fatalf("Code(.exe) = %q, want %q", Code(err), CodeUploadExtForbidden)
	}

	// A dotless name has no claimed extension -> upload_ext_forbidden.
	_, err = svc.Upload(context.Background(), User{ID: 7}, &File{Name: "noext", Size: 4, Data: jpegBytes()})
	if Code(err) != CodeUploadExtForbidden {
		t.Fatalf("Code(dotless) = %q, want %q", Code(err), CodeUploadExtForbidden)
	}

	if store.ObjectCount() != 0 || store.AnnexCount() != 0 {
		t.Fatalf("forbidden ext must not write (objects=%d annex=%d)", store.ObjectCount(), store.AnnexCount())
	}
}

func TestUploadTooLarge(t *testing.T) {
	cfg := onConfig()
	cfg.ImageMaxSize = 10
	store, svc := newTestService(cfg)

	_, err := svc.Upload(context.Background(), User{ID: 7}, &File{Name: "x.jpg", Size: 100, Data: jpegBytes()})
	if Code(err) != CodeUploadTooLarge {
		t.Fatalf("Code(over max) = %q, want %q", Code(err), CodeUploadTooLarge)
	}

	// Empty declared size is also rejected as too large (v11 size <= 0).
	_, err = svc.Upload(context.Background(), User{ID: 7}, &File{Name: "x.jpg", Size: 0, Data: jpegBytes()})
	if Code(err) != CodeUploadTooLarge {
		t.Fatalf("Code(empty size) = %q, want %q", Code(err), CodeUploadTooLarge)
	}

	if store.ObjectCount() != 0 || store.AnnexCount() != 0 {
		t.Fatalf("oversized must not write (objects=%d annex=%d)", store.ObjectCount(), store.AnnexCount())
	}
}

func TestUploadMimeMismatch(t *testing.T) {
	store, svc := newTestService(onConfig())

	// Claimed .jpg but the bytes are PHP source: real MIME is not an image.
	fake := []byte("<?php echo 'not a jpeg'; ?>")
	_, err := svc.Upload(context.Background(), User{ID: 7}, &File{Name: "fake.jpg", Size: int64(len(fake)), Data: fake})
	if Code(err) != CodeUploadMimeMismatch {
		t.Fatalf("Code(fake jpg) = %q, want %q", Code(err), CodeUploadMimeMismatch)
	}
	if store.ObjectCount() != 0 || store.AnnexCount() != 0 {
		t.Fatalf("mime mismatch must not write (objects=%d annex=%d)", store.ObjectCount(), store.AnnexCount())
	}
}

func TestUploadMimeTargetNotInWhitelist(t *testing.T) {
	// The claimed name passes the whitelist (png), but the real bytes are a
	// JPEG whose canonical extension (jpg) is not allowed: the canonical-
	// extension gate reports upload_mime_mismatch (v11 targetExt not in
	// allowedExts).
	cfg := onConfig()
	cfg.ImageExts = []string{"png"}
	store, svc := newTestService(cfg)

	jpeg := jpegBytes()
	_, err := svc.Upload(context.Background(), User{ID: 7}, &File{Name: "a.png", Size: int64(len(jpeg)), Data: jpeg})
	if Code(err) != CodeUploadMimeMismatch {
		t.Fatalf("Code(jpeg bytes, png-only whitelist) = %q, want %q", Code(err), CodeUploadMimeMismatch)
	}
	if store.ObjectCount() != 0 || store.AnnexCount() != 0 {
		t.Fatalf("disallowed canonical ext must not write (objects=%d annex=%d)", store.ObjectCount(), store.AnnexCount())
	}
}

func TestUploadRecoderFailRejects(t *testing.T) {
	// A recoder that cannot decode the content is fail-closed: the upload is
	// refused with upload_mime_mismatch and nothing is written.
	store := NewMemoryStore()
	svc := New(store, func() Config { return onConfig() }, Deps{Recoder: failingRecoder{}},
		WithNow(func() time.Time { return fixedNow }),
		WithDiskURL(func(string) string { return testCDN }),
	)

	jpeg := jpegBytes()
	_, err := svc.Upload(context.Background(), User{ID: 7}, &File{Name: "a.jpg", Size: int64(len(jpeg)), Data: jpeg})
	if Code(err) != CodeUploadMimeMismatch {
		t.Fatalf("Code(failing recoder) = %q, want %q", Code(err), CodeUploadMimeMismatch)
	}
	if store.ObjectCount() != 0 || store.AnnexCount() != 0 {
		t.Fatalf("recode failure must not write (objects=%d annex=%d)", store.ObjectCount(), store.AnnexCount())
	}
}

func TestUploadSuccessWritesObjectThenSwitchesReference(t *testing.T) {
	store, svc := newTestService(onConfig())

	jpeg := jpegBytes()
	out, err := svc.Upload(context.Background(), User{ID: 7}, &File{Name: "avatar.jpg", Size: int64(len(jpeg)), Data: jpeg})
	if err != nil {
		t.Fatalf("Upload err = %v, want nil", err)
	}

	// Object written at the content-addressed key uploads/portrait/<Ymd>/<sha256>.jpg.
	wantHash := sha256hex(jpeg)
	wantKey := "uploads/portrait/20260102/" + wantHash + ".jpg"
	if got, ok := store.Object(wantKey); !ok || !bytes.Equal(got, jpeg) {
		t.Fatalf("object at %q = (present=%v), want the raw bytes", wantKey, ok)
	}

	// New annex row references the portrait (mid=31, rid=7) with the right fields.
	rec := store.CurrentAnnexFor(7)
	if rec == nil {
		t.Fatalf("current annex = nil, want a UserPortrait row")
	}
	if rec.MID != annex.MidUserPortrait || rec.RID != 7 {
		t.Fatalf("annex ref = (mid=%d, rid=%d), want (31, 7)", rec.MID, rec.RID)
	}
	if rec.Path != wantKey || rec.Hash != wantHash || rec.Disk != annex.DefaultDisk || rec.Ext != "jpg" {
		t.Fatalf("annex = %+v, want path %q hash %q disk %q ext jpg", rec, wantKey, wantHash, annex.DefaultDisk)
	}

	// User columns point to the absolute URL; out matches.
	wantURL := testCDN + "/" + wantKey
	if p, th := store.Portrait(7); p != wantURL || th != wantURL {
		t.Fatalf("portrait = (%q, %q), want (%q, %q)", p, th, wantURL, wantURL)
	}
	if out.Portrait != wantURL || out.PortraitThumb != wantURL {
		t.Fatalf("out = %+v, want portrait=thumb=%q", out, wantURL)
	}
}

func TestUploadReplaceReleasesOldReference(t *testing.T) {
	store, svc := newTestService(onConfig())

	jpeg := jpegBytes()
	first, err := svc.Upload(context.Background(), User{ID: 7}, &File{Name: "a.jpg", Size: int64(len(jpeg)), Data: jpeg})
	if err != nil {
		t.Fatalf("first upload err = %v", err)
	}
	firstRec := store.CurrentAnnexFor(7)
	if firstRec == nil {
		t.Fatalf("first current annex = nil")
	}

	// A different image (PNG) must produce a new object/row and release the old.
	png := pngBytes()
	second, err := svc.Upload(context.Background(), User{ID: 7}, &File{Name: "b.png", Size: int64(len(png)), Data: png})
	if err != nil {
		t.Fatalf("second upload err = %v", err)
	}
	if second.Portrait == first.Portrait {
		t.Fatalf("second portrait = first portrait %q, want different", first.Portrait)
	}

	// New row is current.
	newRec := store.CurrentAnnexFor(7)
	if newRec == nil || newRec.ID == firstRec.ID {
		t.Fatalf("new current annex = %+v, want a row different from %d", newRec, firstRec.ID)
	}

	// Old row's reference is released (mid/rid -> 0), not deleted.
	oldRow, ok := store.Annex(firstRec.ID)
	if !ok {
		t.Fatalf("old annex row %d missing (release must not delete)", firstRec.ID)
	}
	if oldRow.MID != 0 || oldRow.RID != 0 {
		t.Fatalf("old annex ref = (mid=%d, rid=%d), want (0, 0)", oldRow.MID, oldRow.RID)
	}

	// User columns point to the new URL.
	if p, _ := store.Portrait(7); p != second.Portrait {
		t.Fatalf("user portrait = %q, want %q", p, second.Portrait)
	}
}

func TestUploadSameContentReusesRowNoRelease(t *testing.T) {
	store, svc := newTestService(onConfig())

	jpeg := jpegBytes()
	first, err := svc.Upload(context.Background(), User{ID: 7}, &File{Name: "a.jpg", Size: int64(len(jpeg)), Data: jpeg})
	if err != nil {
		t.Fatalf("first upload err = %v", err)
	}
	firstRec := store.CurrentAnnexFor(7)
	if firstRec == nil {
		t.Fatalf("first current annex = nil")
	}

	// Identical bytes -> the same hash -> StoreOrReuse dedups to the same row,
	// so no new row/object is created and the reference is not released.
	second, err := svc.Upload(context.Background(), User{ID: 7}, &File{Name: "a.jpg", Size: int64(len(jpeg)), Data: jpeg})
	if err != nil {
		t.Fatalf("second upload err = %v", err)
	}
	if second.Portrait != first.Portrait {
		t.Fatalf("second portrait = %q, want %q (dedup)", second.Portrait, first.Portrait)
	}
	if store.AnnexCount() != 1 {
		t.Fatalf("annex rows = %d, want 1 (dedup)", store.AnnexCount())
	}
	if store.ObjectCount() != 1 {
		t.Fatalf("objects = %d, want 1 (dedup)", store.ObjectCount())
	}
	cur := store.CurrentAnnexFor(7)
	if cur == nil || cur.ID != firstRec.ID || cur.MID != annex.MidUserPortrait {
		t.Fatalf("current annex = %+v, want the same referenced row %d", cur, firstRec.ID)
	}
}

func TestUploadWriteFailureKeepsOldReference(t *testing.T) {
	store, svc := newTestService(onConfig())

	jpeg := jpegBytes()
	first, err := svc.Upload(context.Background(), User{ID: 7}, &File{Name: "a.jpg", Size: int64(len(jpeg)), Data: jpeg})
	if err != nil {
		t.Fatalf("first upload err = %v", err)
	}
	firstRec := store.CurrentAnnexFor(7)
	if firstRec == nil {
		t.Fatalf("first current annex = nil")
	}

	// Fault injection: the object write now fails (dependency down).
	store.FailPut(errors.New("bucket down"))

	png := pngBytes()
	_, err = svc.Upload(context.Background(), User{ID: 7}, &File{Name: "b.png", Size: int64(len(png)), Data: png})
	if err == nil {
		t.Fatalf("second upload err = nil, want a write failure")
	}

	// Old version stays fully intact: same annex reference, same user columns.
	cur := store.CurrentAnnexFor(7)
	if cur == nil || cur.ID != firstRec.ID {
		t.Fatalf("current annex = %+v, want the old row %d", cur, firstRec.ID)
	}
	if p, _ := store.Portrait(7); p != first.Portrait {
		t.Fatalf("user portrait = %q, want old %q", p, first.Portrait)
	}
}

func TestUploadPortraitUpdateFailurePropagates(t *testing.T) {
	store, svc := newTestService(onConfig())

	// The user-column write fails after the object was stored: the error must
	// surface (never a silent success).
	store.FailUpdatePortrait(errors.New("user table down"))

	jpeg := jpegBytes()
	_, err := svc.Upload(context.Background(), User{ID: 7}, &File{Name: "a.jpg", Size: int64(len(jpeg)), Data: jpeg})
	if err == nil {
		t.Fatalf("Upload err = nil, want the user-column write failure")
	}
	if p, _ := store.Portrait(7); p != "" {
		t.Fatalf("portrait = %q, want empty (update failed)", p)
	}
}

func TestDeleteReleasesAndClears(t *testing.T) {
	store, svc := newTestService(onConfig())

	jpeg := jpegBytes()
	if _, err := svc.Upload(context.Background(), User{ID: 7}, &File{Name: "a.jpg", Size: int64(len(jpeg)), Data: jpeg}); err != nil {
		t.Fatalf("upload err = %v", err)
	}
	rec := store.CurrentAnnexFor(7)
	if rec == nil {
		t.Fatalf("current annex = nil")
	}

	out, err := svc.Delete(context.Background(), User{ID: 7})
	if err != nil {
		t.Fatalf("Delete err = %v", err)
	}
	if out.Portrait != "" || out.PortraitThumb != "" {
		t.Fatalf("Delete out = %+v, want empty", out)
	}
	if p, th := store.Portrait(7); p != "" || th != "" {
		t.Fatalf("portrait = (%q, %q), want empty", p, th)
	}

	// Reference released, row not deleted, object bytes untouched.
	oldRow, ok := store.Annex(rec.ID)
	if !ok {
		t.Fatalf("annex row %d missing after delete (release must not delete)", rec.ID)
	}
	if oldRow.MID != 0 || oldRow.RID != 0 {
		t.Fatalf("annex ref = (mid=%d, rid=%d), want (0, 0)", oldRow.MID, oldRow.RID)
	}
	if store.ObjectCount() != 1 {
		t.Fatalf("objects = %d, want 1 (delete must not remove object bytes)", store.ObjectCount())
	}
}

func TestDeleteIdempotentNoPortrait(t *testing.T) {
	store, svc := newTestService(onConfig())

	out, err := svc.Delete(context.Background(), User{ID: 99})
	if err != nil {
		t.Fatalf("Delete(no portrait) err = %v, want nil (idempotent)", err)
	}
	if out.Portrait != "" || out.PortraitThumb != "" {
		t.Fatalf("Delete out = %+v, want empty", out)
	}
	if p, th := store.Portrait(99); p != "" || th != "" {
		t.Fatalf("portrait = (%q, %q), want empty", p, th)
	}
	if store.AnnexCount() != 0 {
		t.Fatalf("annex rows = %d, want 0", store.AnnexCount())
	}
}

func TestDeleteIgnoresSwitch(t *testing.T) {
	// v11 remove() never reads portrait_status: deleting is allowed even when
	// upload is disabled.
	cfg := onConfig()
	cfg.PortraitStatus = false
	store, svc := newTestService(cfg)

	if _, err := svc.Delete(context.Background(), User{ID: 7}); err != nil {
		t.Fatalf("Delete(switch off) err = %v, want nil", err)
	}
	if store.AnnexCount() != 0 {
		t.Fatalf("annex rows = %d, want 0", store.AnnexCount())
	}

	// An existing portrait still gets cleared regardless of the switch.
	storeOn, svcOn := newTestService(onConfig())
	jpeg := jpegBytes()
	if _, err := svcOn.Upload(context.Background(), User{ID: 7}, &File{Name: "a.jpg", Size: int64(len(jpeg)), Data: jpeg}); err != nil {
		t.Fatalf("upload err = %v", err)
	}
	svcOff := New(storeOn, func() Config { return Config{PortraitStatus: false} }, Deps{Recoder: echoRecoder{}})
	if _, err := svcOff.Delete(context.Background(), User{ID: 7}); err != nil {
		t.Fatalf("Delete(switch off, has portrait) err = %v, want nil", err)
	}
	if p, _ := storeOn.Portrait(7); p != "" {
		t.Fatalf("portrait = %q, want empty after delete", p)
	}
	if cur := storeOn.CurrentAnnexFor(7); cur != nil {
		t.Fatalf("current annex = %+v, want nil after delete", cur)
	}
}

func TestDefaultMimeDetectorRecognizesImages(t *testing.T) {
	// The default MimeDetector (http.DetectContentType) must map the four
	// supported image formats from their magic bytes.
	cases := []struct {
		mime string
		data []byte
	}{
		{"image/jpeg", jpegBytes()},
		{"image/png", pngBytes()},
		{"image/gif", []byte("GIF89a")},
		{"image/webp", []byte("RIFF\x00\x00\x00\x00WEBPVP8 ")},
	}
	for _, c := range cases {
		if got := http.DetectContentType(c.data); got != c.mime {
			t.Fatalf("DetectContentType(% x) = %q, want %q", c.data[:min(len(c.data), 8)], got, c.mime)
		}
	}
}

// TestD08 is the domain acceptance entry for the portrait slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD08$'). It
// aggregates the D08 §A.4 acceptance assertions so an empty or skipped run
// cannot masquerade as a pass.
func TestD08(t *testing.T) {
	t.Run("A4/V07601/switch_off_rejects_without_write", func(t *testing.T) {
		TestUploadSwitchOffRejects(t)
		TestDeleteIgnoresSwitch(t)
	})
	t.Run("A4/V07601/file_type_and_size_validation", func(t *testing.T) {
		TestUploadMissingFileValidationFailed(t)
		TestUploadExtForbidden(t)
		TestUploadTooLarge(t)
		TestUploadMimeMismatch(t)
		TestUploadMimeTargetNotInWhitelist(t)
		TestUploadRecoderFailRejects(t)
	})
	t.Run("A4/V07601/write_then_switch_reference", func(t *testing.T) {
		TestUploadSuccessWritesObjectThenSwitchesReference(t)
		TestUploadReplaceReleasesOldReference(t)
		TestUploadSameContentReusesRowNoRelease(t)
		TestUploadWriteFailureKeepsOldReference(t)
		TestUploadPortraitUpdateFailurePropagates(t)
	})
	t.Run("A4/V07684/delete_idempotent", func(t *testing.T) {
		TestDeleteReleasesAndClears(t)
		TestDeleteIdempotentNoPortrait(t)
	})
	t.Run("A4/parse_portrait_size", func(t *testing.T) {
		TestParsePortraitSize(t)
	})
}
