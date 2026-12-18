package captcha

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image/png"
	"strings"
	"sync"
	"testing"
	"time"
)

// zeroReader is a deterministic randomness source: it fills every read with
// zero bytes. With it, Generate yields captcha_id = 32 x '0' and a code of
// codeSet[0] repeated length times (randomIndex accepts byte 0 immediately).
type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

// fakeClock is a manually advanced wall clock for deterministic TTL expiry.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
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
	inner Store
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

// newZeroService builds a Service with a deterministic (zero) randomness source
// over the given store/config. With the default code set the generated code is
// "1111" (length 4).
func newZeroService(store Store, cfg Config) *Service {
	return New(store, func() Config { return cfg }, WithRand(zeroReader{}))
}

func defaultCfg() Config { return Config{TTLSeconds: 60, PassTokenTTLSeconds: 300} }

func mustGenerate(t *testing.T, svc *Service) Challenge {
	t.Helper()
	ch, err := svc.Generate(context.Background())
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	return ch
}

func TestGenerateReturnsIDAndImage(t *testing.T) {
	svc := newZeroService(NewMemoryStore(), defaultCfg())
	ch := mustGenerate(t, svc)

	if ch.CaptchaID == "" {
		t.Fatal("CaptchaID is empty")
	}
	if len(ch.CaptchaID) != 32 {
		t.Fatalf("CaptchaID length = %d, want 32 (%q)", len(ch.CaptchaID), ch.CaptchaID)
	}

	const prefix = "data:image/png;base64,"
	if !strings.HasPrefix(ch.Image, prefix) {
		t.Fatalf("Image does not start with %q: %q", prefix, ch.Image[:min(len(ch.Image), 32)])
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(ch.Image, prefix))
	if err != nil {
		t.Fatalf("image base64 decode: %v", err)
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("image is not a valid PNG: %v", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		t.Fatalf("image dimensions = %dx%d, want positive", cfg.Width, cfg.Height)
	}
}

func TestGenerateStoresAnswerHash(t *testing.T) {
	st := NewMemoryStore()
	svc := newZeroService(st, defaultCfg())
	ch := mustGenerate(t, svc)

	snap := st.Snapshot()
	got, ok := snap[captchaKey(ch.CaptchaID)]
	if !ok {
		t.Fatalf("store has no key %q; keys=%v", captchaKey(ch.CaptchaID), snap)
	}
	// code is "1111" (zero reader → codeSet[0]='1' x 4).
	if got != hashAnswer("1111") {
		t.Fatalf("stored answer hash = %q, want %q", got, hashAnswer("1111"))
	}
}

func TestVerifyCorrect(t *testing.T) {
	svc := newZeroService(NewMemoryStore(), defaultCfg())
	ch := mustGenerate(t, svc)

	ok, err := svc.Verify(context.Background(), ch.CaptchaID, "1111")
	if err != nil {
		t.Fatalf("Verify(correct) error = %v", err)
	}
	if !ok {
		t.Fatal("Verify(correct) = false, want true")
	}
}

func TestVerifyWrongCode(t *testing.T) {
	svc := newZeroService(NewMemoryStore(), defaultCfg())
	ch := mustGenerate(t, svc)

	ok, err := svc.Verify(context.Background(), ch.CaptchaID, "9999")
	if err != nil {
		t.Fatalf("Verify(wrong) error = %v", err)
	}
	if ok {
		t.Fatal("Verify(wrong) = true, want false")
	}
}

func TestVerifyOneTime(t *testing.T) {
	svc := newZeroService(NewMemoryStore(), defaultCfg())
	ch := mustGenerate(t, svc)

	if ok, _ := svc.Verify(context.Background(), ch.CaptchaID, "1111"); !ok {
		t.Fatal("first Verify = false, want true")
	}
	// The answer was atomically consumed; the same correct code must now fail.
	if ok, err := svc.Verify(context.Background(), ch.CaptchaID, "1111"); ok || err != nil {
		t.Fatalf("second Verify = (%v, %v), want (false, nil)", ok, err)
	}
}

func TestVerifyEmptyID(t *testing.T) {
	svc := newZeroService(NewMemoryStore(), defaultCfg())
	ok, err := svc.Verify(context.Background(), "", "1111")
	if ok || err != nil {
		t.Fatalf("Verify(empty id) = (%v, %v), want (false, nil)", ok, err)
	}
}

func TestVerifyCaseInsensitiveTrim(t *testing.T) {
	svc := newZeroService(NewMemoryStore(), Config{CodeSet: "aB", Length: 2, TTLSeconds: 60})
	ch := mustGenerate(t, svc) // code = "aa" (zero reader → codeSet[0]='a' x 2)

	ok, err := svc.Verify(context.Background(), ch.CaptchaID, "  AA  ")
	if err != nil {
		t.Fatalf("Verify error = %v", err)
	}
	if !ok {
		t.Fatal("Verify('  AA  ') = false, want true (trim + uppercase before hashing)")
	}
}

func TestVerifyExpired(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	st := newMemoryStoreWithClock(clock.Now)
	svc := newZeroService(st, Config{TTLSeconds: 60})
	ch := mustGenerate(t, svc)

	clock.Advance(61 * time.Second)

	ok, err := svc.Verify(context.Background(), ch.CaptchaID, "1111")
	if err != nil {
		t.Fatalf("Verify(expired) error = %v", err)
	}
	if ok {
		t.Fatal("Verify(expired) = true, want false")
	}
}

func TestIssueValidReusableToken(t *testing.T) {
	svc := newZeroService(NewMemoryStore(), defaultCfg())
	ch := mustGenerate(t, svc)

	tok, err := svc.Issue(context.Background(), TypeSearch, ch.CaptchaID, "1111")
	if err != nil {
		t.Fatalf("Issue() error = %v", err)
	}
	if tok.Token == "" || len(tok.Token) != 64 {
		t.Fatalf("token = %q (len %d), want 64 hex chars", tok.Token, len(tok.Token))
	}
	if tok.ExpiresIn != 300 {
		t.Fatalf("ExpiresIn = %d, want 300", tok.ExpiresIn)
	}

	// The token is reusable: Check must not consume it.
	if !svc.Check(context.Background(), TypeSearch, tok.Token) {
		t.Fatal("Check(token) = false, want true")
	}
	if !svc.Check(context.Background(), TypeSearch, tok.Token) {
		t.Fatal("second Check(token) = false, want true (reusable)")
	}
	// A token is domain-scoped: it must not be valid for another domain.
	if svc.Check(context.Background(), TypeAiChat, tok.Token) {
		t.Fatal("Check(other domain) = true, want false")
	}
}

func TestIssueWrongCode(t *testing.T) {
	svc := newZeroService(NewMemoryStore(), defaultCfg())
	ch := mustGenerate(t, svc)

	_, err := svc.Issue(context.Background(), TypeSearch, ch.CaptchaID, "9999")
	if !errors.Is(err, ErrCaptchaInvalid) {
		t.Fatalf("Issue(wrong) error = %v, want ErrCaptchaInvalid", err)
	}
}

func TestIssueExpired(t *testing.T) {
	clock := &fakeClock{t: time.Unix(1_700_000_000, 0)}
	st := newMemoryStoreWithClock(clock.Now)
	svc := newZeroService(st, Config{TTLSeconds: 60, PassTokenTTLSeconds: 300})
	ch := mustGenerate(t, svc)

	clock.Advance(61 * time.Second)

	_, err := svc.Issue(context.Background(), TypeSearch, ch.CaptchaID, "1111")
	if !errors.Is(err, ErrCaptchaInvalid) {
		t.Fatalf("Issue(expired) error = %v, want ErrCaptchaInvalid", err)
	}
}

func TestIssueUnknownType(t *testing.T) {
	svc := newZeroService(NewMemoryStore(), defaultCfg())
	ch := mustGenerate(t, svc)

	_, err := svc.Issue(context.Background(), "bogus", ch.CaptchaID, "1111")
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("Issue(unknown type) error = %v, want ErrValidationFailed", err)
	}
}

func TestCheckEmptyAndUnknown(t *testing.T) {
	svc := newZeroService(NewMemoryStore(), defaultCfg())
	if svc.Check(context.Background(), TypeSearch, "") {
		t.Fatal("Check(empty token) = true, want false")
	}
	if svc.Check(context.Background(), "bogus", "abc") {
		t.Fatal("Check(unknown domain) = true, want false")
	}
	if svc.Check(context.Background(), TypeSearch, "deadbeef") {
		t.Fatal("Check(never-issued token) = true, want false")
	}
}

func TestGenerateStoreFailureFailsClosed(t *testing.T) {
	boom := errors.New("valkey down")
	svc := newZeroService(failingStore{err: boom}, defaultCfg())

	_, err := svc.Generate(context.Background())
	if !errors.Is(err, ErrCaptchaServiceUnavailable) {
		t.Fatalf("Generate(store down) error = %v, want ErrCaptchaServiceUnavailable", err)
	}
}

func TestVerifyStoreFailureFailsClosed(t *testing.T) {
	boom := errors.New("valkey down")
	svc := newZeroService(failingStore{err: boom}, defaultCfg())

	_, err := svc.Verify(context.Background(), "someid", "1111")
	if !errors.Is(err, ErrCaptchaServiceUnavailable) {
		t.Fatalf("Verify(store down) error = %v, want ErrCaptchaServiceUnavailable", err)
	}
}

func TestIssueTokenWriteFailureFailsClosed(t *testing.T) {
	st := NewMemoryStore()
	// Generate against the healthy store to seed a valid challenge.
	svc := newZeroService(st, defaultCfg())
	ch := mustGenerate(t, svc)

	boom := errors.New("valkey down")
	// Issue against a store whose reads work but whose token Set fails.
	failing := newZeroService(setFailingStore{inner: st, err: boom}, defaultCfg())
	_, err := failing.Issue(context.Background(), TypeSearch, ch.CaptchaID, "1111")
	if !errors.Is(err, ErrCaptchaServiceUnavailable) {
		t.Fatalf("Issue(token write down) error = %v, want ErrCaptchaServiceUnavailable", err)
	}
}

func TestCheckStoreFailureIsNotVerified(t *testing.T) {
	boom := errors.New("valkey down")
	svc := newZeroService(failingStore{err: boom}, defaultCfg())
	if svc.Check(context.Background(), TypeSearch, "abc") {
		t.Fatal("Check(store down) = true, want false")
	}
}

func TestNilDependenciesFailClosed(t *testing.T) {
	// A nil store must yield ErrCaptchaServiceUnavailable (not a panic / 500).
	svc := New(nil, nil, WithRand(zeroReader{}))
	_, err := svc.Generate(context.Background())
	if !errors.Is(err, ErrCaptchaServiceUnavailable) {
		t.Fatalf("nil-store Generate error = %v, want ErrCaptchaServiceUnavailable", err)
	}
	if svc.Check(context.Background(), TypeSearch, "abc") {
		t.Fatal("nil-store Check = true, want false")
	}
}

func TestCodeCoversAllSentinels(t *testing.T) {
	for _, e := range []error{ErrCaptchaInvalid, ErrCaptchaServiceUnavailable, ErrValidationFailed} {
		if Code(e) == "" {
			t.Fatalf("Code(%v) = \"\", want a machine code", e)
		}
	}
	if Code(errors.New("random")) != "" {
		t.Fatal("Code(unknown) != \"\"")
	}
	if Code(ErrCaptchaInvalid) != CodeCaptchaInvalid {
		t.Fatalf("Code(ErrCaptchaInvalid) = %q, want %q", Code(ErrCaptchaInvalid), CodeCaptchaInvalid)
	}
	if Code(ErrCaptchaServiceUnavailable) != CodeCaptchaServiceUnavailable {
		t.Fatalf("Code(ErrCaptchaServiceUnavailable) = %q, want %q", Code(ErrCaptchaServiceUnavailable), CodeCaptchaServiceUnavailable)
	}
}

func TestIsValidType(t *testing.T) {
	for _, typ := range []string{TypeSearch, TypeAiChat, TypeShow} {
		if !IsValidType(typ) {
			t.Fatalf("IsValidType(%q) = false, want true", typ)
		}
	}
	if IsValidType("bogus") || IsValidType("") {
		t.Fatal("IsValidType accepted an unknown/empty type")
	}
}
