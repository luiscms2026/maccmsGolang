package upload

import (
	"bytes"
	"context"
	"image/jpeg"
	"testing"
)

func TestStoreImageRecodesAndWritesLedger(t *testing.T) {
	store, objects, annexSvc := newAnnexFixture()
	svc := NewUploadService(annexSvc)

	data := makeJPEG(t)
	rec, err := svc.Store(context.Background(), StoreInput{Type: TypeImage, Filename: "photo.jpg", MID: 1, RID: 42}, data)
	if err != nil {
		t.Fatalf("Store err = %v, want nil", err)
	}
	if rec.Ext != "jpg" || rec.MIME != "image/jpeg" {
		t.Fatalf("record ext/mime = %q/%q, want jpg/image/jpeg", rec.Ext, rec.MIME)
	}
	if rec.Disk != "s3" {
		t.Fatalf("disk = %q, want s3", rec.Disk)
	}
	if rec.MID != 1 || rec.RID != 42 {
		t.Fatalf("reference = %d/%d, want 1/42", rec.MID, rec.RID)
	}
	// The content-addressed key uses the recoded bytes' sha256 + date + ext.
	if got := "uploads/20261009/" + rec.Hash + ".jpg"; rec.Path != got {
		t.Fatalf("path = %q, want %q", rec.Path, got)
	}
	if store.RowCount() != 1 {
		t.Fatalf("ledger rows = %d, want 1", store.RowCount())
	}
	stored, ok := objects.Bytes(rec.Path)
	if !ok {
		t.Fatalf("object %q missing", rec.Path)
	}
	// The stored bytes are the recoded output: a valid JPEG, not the raw input.
	if _, err := jpeg.DecodeConfig(bytes.NewReader(stored)); err != nil {
		t.Fatalf("stored object is not a valid JPEG: %v", err)
	}
}

func TestStoreRejectsUnknownType(t *testing.T) {
	_, _, annexSvc := newAnnexFixture()
	svc := NewUploadService(annexSvc)

	_, err := svc.Store(context.Background(), StoreInput{Type: "nope", Filename: "x.jpg"}, []byte("x"))
	if Code(err) != CodeTypeInvalid {
		t.Fatalf("err = %v, want upload_type_invalid", err)
	}
}

func TestStoreRejectsForbiddenExt(t *testing.T) {
	_, objects, annexSvc := newAnnexFixture()
	svc := NewUploadService(annexSvc)

	// php is not in the image whitelist.
	_, err := svc.Store(context.Background(), StoreInput{Type: TypeImage, Filename: "shell.php"}, []byte("x"))
	if Code(err) != CodeExtForbidden {
		t.Fatalf("err = %v, want upload_ext_forbidden", err)
	}
	if objects.Count() != 0 {
		t.Fatalf("object store count = %d, want 0 (rejected before write)", objects.Count())
	}
}

func TestStoreRejectsTooLarge(t *testing.T) {
	_, objects, annexSvc := newAnnexFixture()
	cfg := DefaultConfig()
	cfg.ImageMaxSize = 4 // tiny cap
	svc := NewUploadService(annexSvc, WithConfig(func() Config { return cfg }))

	_, err := svc.Store(context.Background(), StoreInput{Type: TypeImage, Filename: "x.jpg"}, makeJPEG(t))
	if Code(err) != CodeTooLarge {
		t.Fatalf("err = %v, want upload_too_large", err)
	}
	if objects.Count() != 0 {
		t.Fatalf("object store count = %d, want 0", objects.Count())
	}
}

func TestStoreRejectsMimeMismatch(t *testing.T) {
	_, objects, annexSvc := newAnnexFixture()
	svc := NewUploadService(annexSvc)

	// Claims .jpg but the content is plain text: finfo reports text/plain, which
	// is not a recodable image format.
	_, err := svc.Store(context.Background(), StoreInput{Type: TypeImage, Filename: "x.jpg"}, []byte("just text"))
	if Code(err) != CodeMimeMismatch {
		t.Fatalf("err = %v, want upload_mime_mismatch", err)
	}
	if objects.Count() != 0 {
		t.Fatalf("object store count = %d, want 0", objects.Count())
	}
}

func TestStoreOpaqueRejectsScriptSignature(t *testing.T) {
	_, objects, annexSvc := newAnnexFixture()
	svc := NewUploadService(annexSvc)

	// A subtitle whose content carries a PHP-style script payload (head/tail
	// signature scan).
	payload := []byte(`<?php system("id"); ?>`)
	_, err := svc.Store(context.Background(), StoreInput{Type: TypeSubtitle, Filename: "evil.srt"}, payload)
	if Code(err) != CodeMimeMismatch {
		t.Fatalf("err = %v, want upload_mime_mismatch", err)
	}
	if objects.Count() != 0 {
		t.Fatalf("object store count = %d, want 0", objects.Count())
	}
}

func TestStoreOpaqueRejectsActiveContent(t *testing.T) {
	_, objects, annexSvc := newAnnexFixture()
	svc := NewUploadService(annexSvc)

	// An .txt attachment whose content is actually an HTML document (active
	// content / dangerous-MIME, issue #1092).
	payload := []byte(`<html><body><script>alert(1)</script></body></html>`)
	_, err := svc.Store(context.Background(), StoreInput{Type: TypeAttachment, Filename: "page.txt"}, payload)
	if Code(err) != CodeMimeMismatch {
		t.Fatalf("err = %v, want upload_mime_mismatch", err)
	}
	if objects.Count() != 0 {
		t.Fatalf("object store count = %d, want 0", objects.Count())
	}
}

func TestStoreOpaqueWritesLedger(t *testing.T) {
	store, objects, annexSvc := newAnnexFixture()
	svc := NewUploadService(annexSvc)

	rec, err := svc.Store(context.Background(), StoreInput{Type: TypeSubtitle, Filename: "sub.srt"}, []byte("1\n00:00:01,000 --> 00:00:02,000\nhello\n"))
	if err != nil {
		t.Fatalf("Store err = %v, want nil", err)
	}
	if rec.Ext != "srt" {
		t.Fatalf("ext = %q, want srt", rec.Ext)
	}
	if store.RowCount() != 1 || objects.Count() != 1 {
		t.Fatalf("rows/objects = %d/%d, want 1/1", store.RowCount(), objects.Count())
	}
}

func TestStoreRemoteImageSkipsClaimedExt(t *testing.T) {
	store, objects, annexSvc := newAnnexFixture()
	svc := NewUploadService(annexSvc)

	// A dynamic URL with no image extension must still land by content sniff.
	rec, err := svc.StoreRemoteImage(context.Background(), makePNG(t), "https://img.example.com/i/abc123", 0, 0)
	if err != nil {
		t.Fatalf("StoreRemoteImage err = %v, want nil", err)
	}
	if rec.Ext != "png" {
		t.Fatalf("ext = %q, want png (detected from content, not URL)", rec.Ext)
	}
	if store.RowCount() != 1 || objects.Count() != 1 {
		t.Fatalf("rows/objects = %d/%d, want 1/1", store.RowCount(), objects.Count())
	}
}

func TestStoreRemoteImageRejectsNonImage(t *testing.T) {
	_, objects, annexSvc := newAnnexFixture()
	svc := NewUploadService(annexSvc)

	_, err := svc.StoreRemoteImage(context.Background(), []byte("<html>not an image</html>"), "https://img.example.com/i/abc", 0, 0)
	if Code(err) != CodeMimeMismatch {
		t.Fatalf("err = %v, want upload_mime_mismatch", err)
	}
	if objects.Count() != 0 {
		t.Fatalf("object store count = %d, want 0", objects.Count())
	}
}
