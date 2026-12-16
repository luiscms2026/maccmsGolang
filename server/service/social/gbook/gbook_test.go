package gbook

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// --- fakes ---

type fakeFilter struct {
	reject      bool
	rejectName  bool
	nameText    string
	replaceWith string
}

func (f fakeFilter) Filter(text string) FilterResult {
	if f.reject {
		return FilterResult{Allowed: false, Text: text}
	}
	if f.replaceWith != "" {
		return FilterResult{Allowed: true, Text: f.replaceWith}
	}
	return FilterResult{Allowed: true, Text: text}
}

func (f fakeFilter) FilterGuestName(name string, _ bool) FilterResult {
	if f.rejectName {
		return FilterResult{Allowed: false, Text: name}
	}
	if f.nameText != "" {
		return FilterResult{Allowed: true, Text: f.nameText}
	}
	return FilterResult{Allowed: true, Text: name}
}

// fakeLimiter records acquires/releases and can be told to block the next
// AcquireWindow (a single identity stays "cooling down").
type fakeLimiter struct {
	blocked   map[string]bool
	acquired  []string
	released  []string
	windowSec []int
}

func newFakeLimiter() *fakeLimiter {
	return &fakeLimiter{blocked: map[string]bool{}}
}

func (f *fakeLimiter) block(identity string) { f.blocked[identity] = true }

func (f *fakeLimiter) AcquireWindow(domain, identity string, windowSec int) error {
	f.acquired = append(f.acquired, domain+":"+identity)
	f.windowSec = append(f.windowSec, windowSec)
	if f.blocked[identity] {
		return errors.New("cooldown")
	}
	return nil
}

func (f *fakeLimiter) ReleaseWindow(domain, identity string) {
	f.released = append(f.released, domain+":"+identity)
}

type fakeCaptcha struct {
	ok  bool
	err error
}

func (f fakeCaptcha) Verify(_, _ string) (bool, error) { return f.ok, f.err }

// --- helpers ---

func enabledCfg() Config { return Config{Enabled: true} }

func ctx() context.Context { return context.Background() }

func newSvc(cfg Config, store Store, words WordFilter, limiter RateLimiter, captcha Captcha) *Service {
	return New(store, func() Config { return cfg }, words, limiter, captcha)
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	if Code(err) != code {
		t.Fatalf("Code(err) = %q, want %q (err=%v)", Code(err), code, err)
	}
}

func TestCodeUnknown(t *testing.T) {
	if Code(errors.New("boom")) != "" {
		t.Fatal("unknown error must map to empty code")
	}
	if Code(nil) != "" {
		t.Fatal("nil error must map to empty code")
	}
}

// --- audit switch ---

func TestStoreAuditOnStoresPending(t *testing.T) {
	store := NewMemoryStore()
	cfg := enabledCfg()
	cfg.Audit = true
	svc := newSvc(cfg, store, nil, nil, nil)

	dto, err := svc.Store(ctx(), &Viewer{ID: 7, Name: "alice"}, "1.2.3.4", Request{Content: "你好"}, nil)
	if err != nil {
		t.Fatalf("Store: %v", err)
	}
	if dto.Status != 0 {
		t.Fatalf("audit=true status = %d, want 0", dto.Status)
	}
	rows := store.Snapshot()
	if len(rows) != 1 || rows[0].Status != 0 {
		t.Fatalf("stored rows = %+v, want one pending row", rows)
	}
}

func TestStoreAuditOffStoresVisible(t *testing.T) {
	store := NewMemoryStore()
	cfg := enabledCfg() // Audit=false
	svc := newSvc(cfg, store, nil, nil, nil)

	dto, err := svc.Store(ctx(), &Viewer{ID: 7, Name: "alice"}, "1.2.3.4", Request{Content: "你好"}, nil)
	if err != nil {
		t.Fatalf("Store: %v", err)
	}
	if dto.Status != 1 {
		t.Fatalf("audit=false status = %d, want 1", dto.Status)
	}
	if got := store.Snapshot()[0].Status; got != 1 {
		t.Fatalf("stored status = %d, want 1", got)
	}
}

// --- config gate ---

func TestStoreDisabled(t *testing.T) {
	svc := newSvc(Config{}, NewMemoryStore(), nil, nil, nil)
	_, err := svc.Store(ctx(), nil, "1.2.3.4", Request{Content: "x"}, nil)
	wantCode(t, err, CodeGbookDisabled)
}

func TestStoreLoginRequiredGuestRejected(t *testing.T) {
	cfg := enabledCfg()
	cfg.Login = true
	svc := newSvc(cfg, NewMemoryStore(), nil, nil, nil)
	_, err := svc.Store(ctx(), nil, "1.2.3.4", Request{Content: "x"}, nil)
	wantCode(t, err, CodeUnauthenticated)
}

func TestStoreLoginRequiredMemberAllowed(t *testing.T) {
	cfg := enabledCfg()
	cfg.Login = true
	svc := newSvc(cfg, NewMemoryStore(), nil, nil, nil)
	if _, err := svc.Store(ctx(), &Viewer{ID: 1, Name: "alice"}, "1.2.3.4", Request{Content: "x"}, nil); err != nil {
		t.Fatalf("member submit under login=true: %v", err)
	}
}

// --- guest name validation ---

func TestStoreGuestNameDefaults(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(enabledCfg(), store, nil, nil, nil)
	dto, err := svc.Store(ctx(), nil, "1.2.3.4", Request{Name: "  ", Content: "hello"}, nil)
	if err != nil {
		t.Fatalf("Store: %v", err)
	}
	if dto.UserName != DefaultGuestName {
		t.Fatalf("user_name = %q, want %q", dto.UserName, DefaultGuestName)
	}
	if got := store.Snapshot()[0].Name; got != DefaultGuestName {
		t.Fatalf("stored name = %q, want %q", got, DefaultGuestName)
	}
}

func TestStoreGuestNameTooLong(t *testing.T) {
	svc := newSvc(enabledCfg(), NewMemoryStore(), nil, nil, nil)
	_, err := svc.Store(ctx(), nil, "1.2.3.4", Request{Name: strings.Repeat("名", 61), Content: "x"}, nil)
	wantCode(t, err, CodeValidationFailed)
}

func TestStoreGuestNameControlCharRejected(t *testing.T) {
	svc := newSvc(enabledCfg(), NewMemoryStore(), nil, nil, nil)
	_, err := svc.Store(ctx(), nil, "1.2.3.4", Request{Name: "bad\x00name", Content: "x"}, nil)
	wantCode(t, err, CodeValidationFailed)
}

func TestStoreGuestNameFormatCharRejected(t *testing.T) {
	svc := newSvc(enabledCfg(), NewMemoryStore(), nil, nil, nil)
	_, err := svc.Store(ctx(), nil, "1.2.3.4", Request{Name: "bidi\u202ename", Content: "x"}, nil)
	wantCode(t, err, CodeValidationFailed)
}

// --- content validation ---

func TestStoreContentEmpty(t *testing.T) {
	svc := newSvc(enabledCfg(), NewMemoryStore(), nil, nil, nil)
	_, err := svc.Store(ctx(), nil, "1.2.3.4", Request{Content: "   "}, nil)
	wantCode(t, err, CodeValidationFailed)
}

func TestStoreContentOverMaxLen(t *testing.T) {
	cfg := enabledCfg()
	cfg.ContentMaxLen = 5
	svc := newSvc(cfg, NewMemoryStore(), nil, nil, nil)
	_, err := svc.Store(ctx(), nil, "1.2.3.4", Request{Content: "123456"}, nil)
	wantCode(t, err, CodeValidationFailed)
}

func TestStoreContentMaxLenZeroUnlimitedByService(t *testing.T) {
	// content_max_len=0 (factory) means no service-level limit; a 5-rune body
	// under a 10-rune column still fits and succeeds.
	cfg := enabledCfg()
	svc := newSvc(cfg, NewMemoryStore(), nil, nil, nil)
	if _, err := svc.Store(ctx(), nil, "1.2.3.4", Request{Content: "hello"}, nil); err != nil {
		t.Fatalf("Store: %v", err)
	}
}

func TestStoreContentExceedsColumnWidthAfterEscape(t *testing.T) {
	// 1001 ASCII 'a' runes exceed ContentColLen (1000) after escaping.
	svc := newSvc(enabledCfg(), NewMemoryStore(), nil, nil, nil)
	_, err := svc.Store(ctx(), nil, "1.2.3.4", Request{Content: strings.Repeat("a", 1001)}, nil)
	wantCode(t, err, CodeValidationFailed)
}

// --- rid normalization ---

func TestStoreRidNormalized(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(enabledCfg(), store, nil, nil, nil)

	for _, tc := range []struct {
		in   int64
		want uint32
	}{
		{in: 0, want: 0},
		{in: 1001, want: 1001},
		{in: -1, want: 0},
		{in: 4294967296, want: 0}, // RidMax + 1
	} {
		dto, err := svc.Store(ctx(), nil, "1.2.3.4", Request{RID: tc.in, Content: "x"}, nil)
		if err != nil {
			t.Fatalf("Store(rid=%d): %v", tc.in, err)
		}
		if dto.RID != tc.want {
			t.Fatalf("Store(rid=%d).RID = %d, want %d", tc.in, dto.RID, tc.want)
		}
	}
	if len(store.Snapshot()) != 4 {
		t.Fatalf("expected 4 rows, got %d", len(store.Snapshot()))
	}
}

// --- word filter ---

func TestStoreWordFilterRejected(t *testing.T) {
	limiter := newFakeLimiter()
	svc := newSvc(enabledCfg(), NewMemoryStore(), fakeFilter{reject: true}, limiter, nil)

	_, err := svc.Store(ctx(), nil, "1.2.3.4", Request{Content: "广告"}, nil)
	wantCode(t, err, CodeWordFilterRejected)

	// The cooldown slot must be released after the filter rejects.
	if len(limiter.released) != 1 || limiter.released[0] != "gbook_post:ip:1.2.3.4" {
		t.Fatalf("window not released after filter reject: %+v", limiter.released)
	}
}

func TestStoreGuestNameFilterRejected(t *testing.T) {
	svc := newSvc(enabledCfg(), NewMemoryStore(), fakeFilter{rejectName: true}, nil, nil)
	_, err := svc.Store(ctx(), nil, "1.2.3.4", Request{Name: "坏", Content: "x"}, nil)
	wantCode(t, err, CodeWordFilterRejected)
}

func TestStoreGuestNameFilteredTextUsed(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(enabledCfg(), store, fakeFilter{nameText: "干净"}, nil, nil)
	dto, err := svc.Store(ctx(), nil, "1.2.3.4", Request{Name: "原始", Content: "x"}, nil)
	if err != nil {
		t.Fatalf("Store: %v", err)
	}
	if dto.UserName != "干净" {
		t.Fatalf("user_name = %q, want filtered %q", dto.UserName, "干净")
	}
}

// --- captcha ---

func TestStoreCaptchaMissingWhenVerifyOn(t *testing.T) {
	cfg := enabledCfg()
	cfg.Verify = true
	svc := newSvc(cfg, NewMemoryStore(), nil, nil, fakeCaptcha{ok: true})
	_, err := svc.Store(ctx(), nil, "1.2.3.4", Request{Content: "x"}, nil)
	wantCode(t, err, CodeCaptchaInvalid)
}

func TestStoreCaptchaWrong(t *testing.T) {
	cfg := enabledCfg()
	cfg.Verify = true
	svc := newSvc(cfg, NewMemoryStore(), nil, nil, fakeCaptcha{ok: false})
	_, err := svc.Store(ctx(), nil, "1.2.3.4", Request{CaptchaID: "c", CaptchaCode: "1", Content: "x"}, nil)
	wantCode(t, err, CodeCaptchaInvalid)
}

func TestStoreCaptchaUnavailable(t *testing.T) {
	cfg := enabledCfg()
	cfg.Verify = true
	svc := newSvc(cfg, NewMemoryStore(), nil, nil, fakeCaptcha{err: errors.New("down")})
	_, err := svc.Store(ctx(), nil, "1.2.3.4", Request{CaptchaID: "c", CaptchaCode: "1", Content: "x"}, nil)
	wantCode(t, err, CodeCaptchaServiceUnavailable)
}

func TestStoreCaptchaPass(t *testing.T) {
	cfg := enabledCfg()
	cfg.Verify = true
	svc := newSvc(cfg, NewMemoryStore(), nil, nil, fakeCaptcha{ok: true})
	if _, err := svc.Store(ctx(), nil, "1.2.3.4", Request{CaptchaID: "c", CaptchaCode: "1", Content: "x"}, nil); err != nil {
		t.Fatalf("Store: %v", err)
	}
}

// --- cooldown window ---

func TestStoreCooldownBlocksSecondSubmit(t *testing.T) {
	limiter := newFakeLimiter()
	cfg := enabledCfg()
	cfg.Timespan = 30
	svc := newSvc(cfg, NewMemoryStore(), nil, limiter, nil)

	ip := "9.9.9.9"
	if _, err := svc.Store(ctx(), nil, ip, Request{Content: "first"}, nil); err != nil {
		t.Fatalf("first submit: %v", err)
	}
	limiter.block("ip:" + ip)
	_, err := svc.Store(ctx(), nil, ip, Request{Content: "second"}, nil)
	wantCode(t, err, CodeTooManyRequests)
}

func TestStoreWindowSecondsOverride(t *testing.T) {
	limiter := newFakeLimiter()
	cfg := enabledCfg()
	cfg.Timespan = 30
	svc := newSvc(cfg, NewMemoryStore(), nil, limiter, nil)

	w := 12
	if _, err := svc.Store(ctx(), nil, "1.2.3.4", Request{Content: "x"}, &w); err != nil {
		t.Fatalf("Store: %v", err)
	}
	if len(limiter.windowSec) != 1 || limiter.windowSec[0] != 12 {
		t.Fatalf("window sec = %v, want [12]", limiter.windowSec)
	}
}

func TestStoreReleaseWindowOnStoreFailure(t *testing.T) {
	limiter := newFakeLimiter()
	svc := newSvc(enabledCfg(), failingStore{}, nil, limiter, nil)

	_, err := svc.Store(ctx(), nil, "1.2.3.4", Request{Content: "x"}, nil)
	if err == nil {
		t.Fatal("expected store failure")
	}
	if len(limiter.released) != 1 {
		t.Fatalf("window not released on store failure: %+v", limiter.released)
	}
}

// failingStore embeds MemoryStore so it satisfies the full Store interface and
// overrides only Create to simulate a persistence failure.
type failingStore struct {
	*MemoryStore
}

func (failingStore) Create(context.Context, *Row) (*Row, error) {
	return nil, errors.New("db down")
}

// --- escaping / restore ---

func TestStoreEscapesAndRestoresContent(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(enabledCfg(), store, nil, nil, nil)

	dto, err := svc.Store(ctx(), nil, "1.2.3.4", Request{Name: "路人", Content: `A&B<C'D"E`}, nil)
	if err != nil {
		t.Fatalf("Store: %v", err)
	}
	row := store.Snapshot()[0]

	// Stored form is double-escaped (v10 shape).
	if row.Content != `A&amp;amp;B&amp;lt;C&amp;#039;D&amp;quot;E` {
		t.Fatalf("stored content = %q", row.Content)
	}
	// DTO content is restored one level, safe to render raw.
	if dto.Content != `A&amp;B&lt;C&#039;D&quot;E` {
		t.Fatalf("dto content = %q", dto.Content)
	}
}

func TestForStorageRestoreRoundTrip(t *testing.T) {
	cases := []string{
		"plain",
		"带<标签>内容",
		"A&B'C\"D<E>F",
	}
	for _, in := range cases {
		if got := Restore(ForStorage(in)); got != ForStorageSingle(in) {
			t.Fatalf("round-trip(%q) = %q, want %q", in, got, ForStorageSingle(in))
		}
	}
}

func TestForStorageURLShapeRestoresToOriginal(t *testing.T) {
	// URL-shaped text is only single-escaped on submit (mac_filter_xss's URL
	// branch strip_tags, no second htmlspecialchars), so Restore decodes it back
	// to the original.
	in := "https://example.com/a?b=1&c=2"
	if got := Restore(ForStorage(in)); got != in {
		t.Fatalf("Restore(ForStorage(%q)) = %q, want original", in, got)
	}
	if got := ForStorage(in); got != "https://example.com/a?b=1&amp;c=2" {
		t.Fatalf("ForStorage(%q) = %q", in, got)
	}
}

// ForStorageSingle is the expected single-escape (restored) form of a submit:
// escapeHTML applied once.
func ForStorageSingle(s string) string { return escapeHTML(s) }

func TestRestoreHardensRawTag(t *testing.T) {
	// A raw '<' in stored data is re-escaped, never returned executable.
	if got := Restore("<img onerror=1>"); got != "&lt;img onerror=1&gt;" {
		t.Fatalf("Restore(raw tag) = %q", got)
	}
}

func TestFilterXssURLShapeStripsOnly(t *testing.T) {
	if got := FilterXss("https://x.com/<b>hi</b>"); got != "https://x.com/hi" {
		t.Fatalf("FilterXss(url) = %q", got)
	}
}

// --- pure helpers ---

func TestHasDisallowedChar(t *testing.T) {
	allowed := []string{"普通", "emoji👨‍👩‍👧", "zwj\u200D", "shy\u00AD"}
	for _, s := range allowed {
		if hasDisallowedChar(s) {
			t.Fatalf("hasDisallowedChar(%q) = true, want false", s)
		}
	}
	disallowed := []string{"tab\t", "lf\n", "\x00", "\x7F", "sep\u2028", "bidi\u202A", "zwsp\u200B"}
	for _, s := range disallowed {
		if !hasDisallowedChar(s) {
			t.Fatalf("hasDisallowedChar(%q) = false, want true", s)
		}
	}
}

func TestRateLimitBucket(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{in: "1.2.3.4", want: "1.2.3.4"},
		{in: "not-an-ip", want: "not-an-ip"},
		{in: "::ffff:1.2.3.4", want: "1.2.3.4"},
		{in: "2001:db8:abcd:1234::1", want: "20010db8abcd1234::/64"},
	}
	for _, tc := range cases {
		if got := rateLimitBucket(tc.in); got != tc.want {
			t.Fatalf("rateLimitBucket(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestWindowIdentity(t *testing.T) {
	if got := windowIdentity(&Viewer{ID: 42}, "1.2.3.4"); got != "u:42" {
		t.Fatalf("member identity = %q, want u:42", got)
	}
	if got := windowIdentity(nil, "1.2.3.4"); got != "ip:1.2.3.4" {
		t.Fatalf("guest identity = %q, want ip:1.2.3.4", got)
	}
	if got := windowIdentity(nil, "2001:db8::1"); got != "ip:20010db800000000::/64" {
		t.Fatalf("guest ipv6 identity = %q", got)
	}
}

func TestNormalizeRID(t *testing.T) {
	cases := []struct {
		in   int64
		want uint32
	}{
		{in: 0, want: 0},
		{in: 1001, want: 1001},
		{in: -1, want: 0},
		{in: -999, want: 0},
		{in: 4294967295, want: 4294967295},
		{in: 4294967296, want: 0},
	}
	for _, tc := range cases {
		if got := normalizeRID(tc.in); got != tc.want {
			t.Fatalf("normalizeRID(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestStatusForAudit(t *testing.T) {
	if statusForAudit(true) != 0 || statusForAudit(false) != 1 {
		t.Fatal("statusForAudit must map true->0, false->1")
	}
}

func TestMemberName(t *testing.T) {
	if got := memberName(&Viewer{Name: "alice", NickName: "爱丽丝"}); got != "爱丽丝" {
		t.Fatalf("memberName(nick) = %q", got)
	}
	if got := memberName(&Viewer{Name: "alice"}); got != "alice" {
		t.Fatalf("memberName(no nick) = %q", got)
	}
	if got := memberName(nil); got != "" {
		t.Fatalf("memberName(nil) = %q, want empty", got)
	}
}

func TestAssertFits(t *testing.T) {
	if _, err := assertFits("abc", 3); err != nil {
		t.Fatalf("assertFits within width: %v", err)
	}
	if _, err := assertFits("abcd", 3); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("assertFits over width = %v, want ErrValidationFailed", err)
	}
}

func TestStoreMemberNameStoredAsSignature(t *testing.T) {
	store := NewMemoryStore()
	svc := newSvc(enabledCfg(), store, nil, nil, nil)
	dto, err := svc.Store(ctx(), &Viewer{ID: 5, Name: "alice", NickName: "爱丽丝"}, "1.2.3.4", Request{Content: "x"}, nil)
	if err != nil {
		t.Fatalf("Store: %v", err)
	}
	if dto.UserID != 5 || dto.UserName != "爱丽丝" {
		t.Fatalf("dto = %+v", dto)
	}
	if got := store.Snapshot()[0].Name; got != "爱丽丝" {
		t.Fatalf("stored name = %q, want 爱丽丝", got)
	}
}
