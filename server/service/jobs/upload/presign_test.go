package upload

import (
	"context"
	"errors"
	"testing"
	"time"
)

// fakePresigner records the presign call and returns a scripted result.
type fakePresigner struct {
	calls       int
	lastKey     string
	lastContent string
	lastExpires time.Duration
	fn          func(ctx context.Context, key, contentType string, expires time.Duration) (*PresignResult, error)
}

func (f *fakePresigner) Presign(ctx context.Context, key, contentType string, expires time.Duration) (*PresignResult, error) {
	f.calls++
	f.lastKey = key
	f.lastContent = contentType
	f.lastExpires = expires
	if f.fn != nil {
		return f.fn(ctx, key, contentType, expires)
	}
	return &PresignResult{URL: "https://s3.example/" + key, Method: "PUT", Key: key, Headers: map[string]string{"Content-Type": contentType}, ExpiresIn: expiresSeconds}, nil
}

func TestPresignDisabledByDefault(t *testing.T) {
	signer := &fakePresigner{}
	svc := NewPresignService(signer) // DefaultConfig has presign_enabled=false

	_, err := svc.Presign(context.Background(), PresignInput{Type: TypeSubtitle, Filename: "sub.srt", ContentType: "text/plain", Size: 10})
	if Code(err) != CodePresignDisabled {
		t.Fatalf("err = %v, want upload_presign_disabled", err)
	}
	if signer.calls != 0 {
		t.Fatalf("signer called %d times, want 0 (disabled before sign)", signer.calls)
	}
}

func TestPresignRejectsImageType(t *testing.T) {
	signer := &fakePresigner{}
	cfg := DefaultConfig()
	cfg.PresignEnabled = true
	svc := NewPresignService(signer, WithConfig(func() Config { return cfg }))

	_, err := svc.Presign(context.Background(), PresignInput{Type: TypeImage, Filename: "x.jpg", ContentType: "image/jpeg", Size: 10})
	if Code(err) != CodeTypeInvalid {
		t.Fatalf("err = %v, want upload_type_invalid (image not allowed for presign)", err)
	}
}

func TestPresignRejectsForbiddenExt(t *testing.T) {
	signer := &fakePresigner{}
	cfg := DefaultConfig()
	cfg.PresignEnabled = true
	svc := NewPresignService(signer, WithConfig(func() Config { return cfg }))

	_, err := svc.Presign(context.Background(), PresignInput{Type: TypeSubtitle, Filename: "x.php", ContentType: "text/plain", Size: 10})
	if Code(err) != CodeExtForbidden {
		t.Fatalf("err = %v, want upload_ext_forbidden", err)
	}
}

func TestPresignRejectsTooLarge(t *testing.T) {
	signer := &fakePresigner{}
	cfg := DefaultConfig()
	cfg.PresignEnabled = true
	cfg.PresignMaxSize = 100
	svc := NewPresignService(signer, WithConfig(func() Config { return cfg }))

	_, err := svc.Presign(context.Background(), PresignInput{Type: TypeSubtitle, Filename: "sub.srt", ContentType: "text/plain", Size: 101})
	if Code(err) != CodeTooLarge {
		t.Fatalf("err = %v, want upload_too_large", err)
	}
}

func TestPresignRejectsDangerousContentType(t *testing.T) {
	signer := &fakePresigner{}
	cfg := DefaultConfig()
	cfg.PresignEnabled = true
	svc := NewPresignService(signer, WithConfig(func() Config { return cfg }))

	_, err := svc.Presign(context.Background(), PresignInput{Type: TypeAttachment, Filename: "x.txt", ContentType: "text/html", Size: 10})
	if Code(err) != CodeMimeMismatch {
		t.Fatalf("err = %v, want upload_mime_mismatch (declared content_type is active)", err)
	}
}

func TestPresignSuccess(t *testing.T) {
	signer := &fakePresigner{}
	cfg := DefaultConfig()
	cfg.PresignEnabled = true
	svc := NewPresignService(signer,
		WithConfig(func() Config { return cfg }),
	)
	// Deterministic key for the assertion.
	svc.now = func() time.Time { return fixedNow }
	svc.rand = func(n int) ([]byte, error) {
		b := make([]byte, n)
		for i := range b {
			b[i] = 0xAB
		}
		return b, nil
	}

	res, err := svc.Presign(context.Background(), PresignInput{Type: TypeSubtitle, Filename: "sub.srt", ContentType: "text/plain; charset=utf-8", Size: 10})
	if err != nil {
		t.Fatalf("Presign err = %v, want nil", err)
	}
	if signer.calls != 1 {
		t.Fatalf("signer calls = %d, want 1", signer.calls)
	}
	// The key is date + 32-hex + ext; the signed content type is the fixed
	// extension mapping (text/plain for srt), never the client declaration.
	if res.Key != "uploads/presign/20261009/abababababababababababababababab.srt" {
		t.Fatalf("key = %q, want deterministic presign key", res.Key)
	}
	if signer.lastContent != "text/plain; charset=utf-8" {
		t.Fatalf("signed content type = %q, want text/plain (fixed by extension)", signer.lastContent)
	}
	if signer.lastExpires != expiresSeconds*time.Second {
		t.Fatalf("expires = %v, want %v", signer.lastExpires, expiresSeconds*time.Second)
	}
	if res.Method != "PUT" || res.ExpiresIn != expiresSeconds {
		t.Fatalf("result method/expires = %q/%d, want PUT/%d", res.Method, res.ExpiresIn, expiresSeconds)
	}
}

func TestPresignUnavailableSignerFailsClosed(t *testing.T) {
	cfg := DefaultConfig()
	cfg.PresignEnabled = true
	svc := NewPresignService(nil, WithConfig(func() Config { return cfg }))
	svc.now = func() time.Time { return fixedNow }
	svc.rand = func(n int) ([]byte, error) {
		b := make([]byte, n)
		return b, nil
	}

	_, err := svc.Presign(context.Background(), PresignInput{Type: TypeSubtitle, Filename: "sub.srt", ContentType: "text/plain", Size: 10})
	if !errors.Is(err, ErrPresignerUnavailable) {
		t.Fatalf("err = %v, want ErrPresignerUnavailable (never a false success)", err)
	}
}
