package mail

import (
	"context"
	"errors"
	"regexp"
	"sync"
	"testing"
	"time"
)

// --- test doubles ---

type fakeConfig struct {
	cfg Config
}

func (f fakeConfig) MailConfig(_ context.Context) (Config, error) {
	return f.cfg, nil
}

type fakeMailer struct {
	sent []MailMessage
	err  error
}

func (f *fakeMailer) Send(_ context.Context, _ MailerConfig, msg MailMessage) error {
	f.sent = append(f.sent, msg)
	return f.err
}

type fakeDispatcher struct {
	jobs []SendJob
	err  error
}

func (f *fakeDispatcher) EnqueueSend(_ context.Context, job SendJob) error {
	f.jobs = append(f.jobs, job)
	return f.err
}

type fakeResolver struct {
	m map[string][]string
}

func (f fakeResolver) LookupHost(_ context.Context, host string) ([]string, error) {
	if ips, ok := f.m[host]; ok {
		return ips, nil
	}
	return nil, errors.New("mail: no such host")
}

var hex64Re = regexp.MustCompile(`^[0-9a-f]{64}$`)

// newTestService builds a service over a memory store with a controllable clock
// and a deterministic code generator, plus recorded mailer/dispatcher doubles.
func newTestService(t *testing.T, cfg Config, now func() time.Time, code string) (*Service, *MemoryStore, *fakeMailer, *fakeDispatcher) {
	t.Helper()
	store := NewMemoryStore(now)
	mailer := &fakeMailer{}
	disp := &fakeDispatcher{}
	svc := New(store, fakeConfig{cfg: cfg},
		WithRateLimiter(NewFixedWindowLimiter(now)),
		WithMailer(mailer),
		WithDispatcher(disp),
		WithNow(now),
		WithCodeGenerator(func() string { return code }),
	)
	return svc, store, mailer, disp
}

func smtpConfig() Config {
	return Config{Driver: "smtp", Host: "203.0.113.5", Port: 587, SiteName: "合成站"}
}

// --- TestD12 entry: G07 assertions ---

func TestD12(t *testing.T) {
	t.Run("G07_code_is_sha256_hex_not_plaintext", testG07CodeHash)
	t.Run("G07_verify_once_then_replay_fails", testG07VerifyOnceThenReplay)
	t.Run("G07_attempts_exhausted_then_correct_fails", testG07AttemptsExhausted)
	t.Run("G07_wrong_plaintext_does_not_consume", testG07WrongPlaintextDoesNotConsume)
}

// testG07CodeHash verifies the stored msg.code is a 64-char hex string equal to
// sha256(plaintext) and not the plaintext.
func testG07CodeHash(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	svc, store, _, disp := newTestService(t, smtpConfig(), func() time.Time { return now }, "123456")
	ctx := context.Background()

	if err := svc.EnqueueVerificationCode(ctx, "a@example.test", SceneRegister); err != nil {
		t.Fatalf("EnqueueVerificationCode: %v", err)
	}

	rows := store.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	code := rows[0].Code
	if len(code) != 64 || !hex64Re.MatchString(code) {
		t.Fatalf("stored code %q is not 64-char hex", code)
	}
	if code == "123456" {
		t.Fatalf("stored code equals plaintext: %q", code)
	}
	if code != sha256Hex("123456") {
		t.Fatalf("stored code %q != sha256(plaintext) %q", code, sha256Hex("123456"))
	}
	if rows[0].Attempts != 0 {
		t.Fatalf("attempts = %d, want 0", rows[0].Attempts)
	}
	if rows[0].ConsumedAt != nil {
		t.Fatalf("consumed_at = %v, want nil", rows[0].ConsumedAt)
	}
	if rows[0].ExpiresAt == nil {
		t.Fatal("expires_at = nil, want non-nil")
	}
	// The send is enqueued, not delivered inline: mailer sent nothing, one job.
	if len(disp.jobs) != 1 {
		t.Fatalf("dispatched jobs = %d, want 1", len(disp.jobs))
	}
}

// testG07VerifyOnceThenReplay verifies one-time semantics: a correct plaintext
// verifies once (consuming the row), and the same plaintext again -> 422.
func testG07VerifyOnceThenReplay(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	svc, store, _, _ := newTestService(t, smtpConfig(), func() time.Time { return now }, "123456")
	ctx := context.Background()

	if err := svc.EnqueueVerificationCode(ctx, "b@example.test", SceneFindPassword); err != nil {
		t.Fatalf("EnqueueVerificationCode: %v", err)
	}

	if err := svc.VerifyCode(ctx, "b@example.test", SceneFindPassword, "123456"); err != nil {
		t.Fatalf("first VerifyCode: %v", err)
	}
	if rows := store.Snapshot(); rows[0].ConsumedAt == nil {
		t.Fatal("consumed_at = nil after successful verify, want non-nil")
	}

	if err := svc.VerifyCode(ctx, "b@example.test", SceneFindPassword, "123456"); !errors.Is(err, ErrMailVerifyCodeInvalid) {
		t.Fatalf("replay VerifyCode err = %v, want mail_verify_code_invalid", err)
	}
}

// testG07AttemptsExhausted drives wrong plaintexts to the attempt cap and then
// asserts the correct plaintext also fails (row invalidated).
func testG07AttemptsExhausted(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	svc, store, _, _ := newTestService(t, smtpConfig(), func() time.Time { return now }, "123456")
	ctx := context.Background()

	if err := svc.EnqueueVerificationCode(ctx, "c@example.test", SceneRegister); err != nil {
		t.Fatalf("EnqueueVerificationCode: %v", err)
	}

	const maxAttempts = 5 // v11 default verify_code_max_attempts
	for i := 0; i < maxAttempts; i++ {
		if err := svc.VerifyCode(ctx, "c@example.test", SceneRegister, "000000"); !errors.Is(err, ErrMailVerifyCodeInvalid) {
			t.Fatalf("wrong attempt %d err = %v, want mail_verify_code_invalid", i, err)
		}
	}

	row := store.Snapshot()[0]
	if row.Attempts != maxAttempts {
		t.Fatalf("attempts = %d, want %d", row.Attempts, maxAttempts)
	}
	if row.ConsumedAt == nil {
		t.Fatal("consumed_at = nil at attempt cap, want non-nil")
	}

	// Even the correct plaintext now fails: the row is consumed.
	if err := svc.VerifyCode(ctx, "c@example.test", SceneRegister, "123456"); !errors.Is(err, ErrMailVerifyCodeInvalid) {
		t.Fatalf("correct plaintext after exhaustion err = %v, want mail_verify_code_invalid", err)
	}
}

// testG07WrongPlaintextDoesNotConsume verifies a single wrong attempt returns
// 422 without consuming the row, so the correct plaintext still works.
func testG07WrongPlaintextDoesNotConsume(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	svc, store, _, _ := newTestService(t, smtpConfig(), func() time.Time { return now }, "123456")
	ctx := context.Background()

	if err := svc.EnqueueVerificationCode(ctx, "d@example.test", SceneRegister); err != nil {
		t.Fatalf("EnqueueVerificationCode: %v", err)
	}

	if err := svc.VerifyCode(ctx, "d@example.test", SceneRegister, "654321"); !errors.Is(err, ErrMailVerifyCodeInvalid) {
		t.Fatalf("wrong plaintext err = %v, want mail_verify_code_invalid", err)
	}
	row := store.Snapshot()[0]
	if row.ConsumedAt != nil {
		t.Fatal("consumed_at non-nil after single wrong attempt, want nil")
	}
	if row.Attempts != 1 {
		t.Fatalf("attempts = %d, want 1", row.Attempts)
	}
	// Still valid.
	if err := svc.VerifyCode(ctx, "d@example.test", SceneRegister, "123456"); err != nil {
		t.Fatalf("correct plaintext after one wrong attempt: %v", err)
	}
}

// --- driver='' -> 403 mail_not_configured (before rate-limit / write) ---

func TestEnqueueNotConfigured(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	svc, store, _, disp := newTestService(t, Config{Driver: "", SiteName: "合成站"}, func() time.Time { return now }, "123456")
	ctx := context.Background()

	err := svc.EnqueueVerificationCode(ctx, "x@example.test", SceneRegister)
	if !errors.Is(err, ErrMailNotConfigured) {
		t.Fatalf("err = %v, want mail_not_configured", err)
	}
	if HTTPStatus(err) != 403 {
		t.Fatalf("HTTPStatus = %d, want 403", HTTPStatus(err))
	}
	if len(store.Snapshot()) != 0 {
		t.Fatalf("msg rows written = %d, want 0", len(store.Snapshot()))
	}
	if len(disp.jobs) != 0 {
		t.Fatalf("jobs dispatched = %d, want 0", len(disp.jobs))
	}
}

func TestEnqueueUnregisteredScene(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	svc, store, _, _ := newTestService(t, smtpConfig(), func() time.Time { return now }, "123456")
	if err := svc.EnqueueVerificationCode(context.Background(), "x@example.test", "not_a_scene"); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("err = %v, want validation_failed", err)
	}
	if len(store.Snapshot()) != 0 {
		t.Fatalf("msg rows written = %d, want 0", len(store.Snapshot()))
	}
}

// --- unsubscribe ---

func TestUnsubscribeSetsPrefFalse(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	cfg := smtpConfig()
	cfg.UnsubscribeSecret = "topsecret"
	svc, store, _, _ := newTestService(t, cfg, func() time.Time { return now }, "123456")
	ctx := context.Background()

	store.SetUserMailPref(7, map[string]bool{"comment.reply": true, "system.activity": true})
	token := IssueUnsubscribeToken(7, "comment.reply", "topsecret", now)

	if err := svc.Unsubscribe(ctx, token); err != nil {
		t.Fatalf("Unsubscribe: %v", err)
	}
	pref, found, err := store.FindUserMailPref(ctx, 7)
	if err != nil || !found {
		t.Fatalf("FindUserMailPref found=%v err=%v", found, err)
	}
	if pref["comment.reply"] != false {
		t.Fatalf("pref[comment.reply] = %v, want false", pref["comment.reply"])
	}
	if pref["system.activity"] != true {
		t.Fatalf("pref[system.activity] = %v, want true (untouched)", pref["system.activity"])
	}
}

func TestUnsubscribeTamperedToken(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	cfg := smtpConfig()
	cfg.UnsubscribeSecret = "topsecret"
	svc, _, _, _ := newTestService(t, cfg, func() time.Time { return now }, "123456")

	// A token signed with the wrong secret must fail.
	bad := IssueUnsubscribeToken(7, "comment.reply", "other-secret", now)
	if err := svc.Unsubscribe(context.Background(), bad); !errors.Is(err, ErrMailUnsubscribeTokenInvalid) {
		t.Fatalf("tampered token err = %v, want mail_unsubscribe_token_invalid", err)
	}
	// A malformed token must fail too.
	if err := svc.Unsubscribe(context.Background(), "not-a-token"); !errors.Is(err, ErrMailUnsubscribeTokenInvalid) {
		t.Fatalf("malformed token err = %v, want mail_unsubscribe_token_invalid", err)
	}
}

func TestUnsubscribeExpiredToken(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	cfg := smtpConfig()
	cfg.UnsubscribeSecret = "topsecret"
	svc, _, _, _ := newTestService(t, cfg, func() time.Time { return now }, "123456")

	// Token issued 31 days ago is past the 30-day TTL.
	past := now.Add(-31 * 24 * time.Hour)
	token := IssueUnsubscribeToken(7, "comment.reply", "topsecret", past)
	if err := svc.Unsubscribe(context.Background(), token); !errors.Is(err, ErrMailUnsubscribeTokenInvalid) {
		t.Fatalf("expired token err = %v, want mail_unsubscribe_token_invalid", err)
	}
}

func TestUnsubscribeEmptySecretFailClosed(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	cfg := smtpConfig()
	cfg.UnsubscribeSecret = "" // default: not configured
	svc, _, _, _ := newTestService(t, cfg, func() time.Time { return now }, "123456")

	// Even a well-formed token signed with the empty secret must be rejected —
	// an empty HMAC key would let an attacker self-sign any userID.
	token := IssueUnsubscribeToken(7, "comment.reply", "", now)
	if err := svc.Unsubscribe(context.Background(), token); !errors.Is(err, ErrMailUnsubscribeTokenInvalid) {
		t.Fatalf("empty-secret token err = %v, want mail_unsubscribe_token_invalid", err)
	}
}

// --- TestConnection ---

func TestTestConnectionNotConfigured(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	svc, store, mailer, disp := newTestService(t, Config{Driver: "", SiteName: "合成站", TestTo: "admin@example.test"}, func() time.Time { return now }, "123456")

	res, err := svc.TestConnection(context.Background(), 1, nil)
	if err != nil {
		t.Fatalf("TestConnection err = %v, want nil", err)
	}
	if res.OK || res.Reason != "not_configured" {
		t.Fatalf("res = %+v, want {ok:false reason:not_configured}", res)
	}
	if len(mailer.sent) != 0 {
		t.Fatalf("mailer sent %d, want 0 (never sends when not configured)", len(mailer.sent))
	}
	if len(disp.jobs) != 0 {
		t.Fatalf("jobs dispatched %d, want 0", len(disp.jobs))
	}
	if len(store.Snapshot()) != 0 {
		t.Fatalf("msg rows written %d, want 0", len(store.Snapshot()))
	}
}

func TestTestConnectionHostBlocked(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	cfg := smtpConfig()
	cfg.Host = "169.254.169.254"
	cfg.TestTo = "admin@example.test"
	svc, _, mailer, _ := newTestService(t, cfg, func() time.Time { return now }, "123456")

	res, err := svc.TestConnection(context.Background(), 1, nil)
	if err != nil {
		t.Fatalf("TestConnection err = %v, want nil", err)
	}
	if res.OK || res.Reason != "host_blocked" {
		t.Fatalf("res = %+v, want host_blocked", res)
	}
	if len(mailer.sent) != 0 {
		t.Fatalf("mailer sent %d, want 0 (SSRF blocked)", len(mailer.sent))
	}
}

func TestTestConnectionOK(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	cfg := smtpConfig()
	cfg.Host = "203.0.113.5"
	cfg.TestTo = "admin@example.test"
	svc, _, mailer, _ := newTestService(t, cfg, func() time.Time { return now }, "123456")

	res, err := svc.TestConnection(context.Background(), 1, nil)
	if err != nil {
		t.Fatalf("TestConnection err = %v, want nil", err)
	}
	if !res.OK || res.Reason != "ok" {
		t.Fatalf("res = %+v, want ok", res)
	}
	if len(mailer.sent) != 1 {
		t.Fatalf("mailer sent %d, want 1", len(mailer.sent))
	}
}

func TestTestConnectionInvalidRecipient(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	svc, _, _, _ := newTestService(t, smtpConfig(), func() time.Time { return now }, "123456")
	bad := "not-an-email"
	if _, err := svc.TestConnection(context.Background(), 1, &bad); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("err = %v, want validation_failed", err)
	}
}

// --- AdminListLogs ---

func TestAdminListLogsFiltersAndPagination(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	cfg := smtpConfig()
	cfg.VerifyCodeRateMax = 100 // allow repeat sends to the same target
	svc, _, _, _ := newTestService(t, cfg, func() time.Time { return now }, "123456")
	ctx := context.Background()

	for i, target := range []string{"a@x.test", "b@x.test", "a@x.test"} {
		if err := svc.EnqueueVerificationCode(ctx, target, SceneRegister); err != nil {
			t.Fatalf("enqueue %d: %v", i, err)
		}
	}

	page, err := svc.AdminListLogs(ctx, AdminListQuery{Target: "a@x.test"})
	if err != nil {
		t.Fatalf("AdminListLogs: %v", err)
	}
	if page.Total != 2 || len(page.Items) != 2 {
		t.Fatalf("total=%d items=%d, want 2/2", page.Total, len(page.Items))
	}
	for _, it := range page.Items {
		if it.Target != "a@x.test" {
			t.Fatalf("unexpected target %q", it.Target)
		}
	}
	// id DESC: the newest (third row) comes first.
	if page.Items[0].ID < page.Items[1].ID {
		t.Fatalf("not ordered id DESC: %d then %d", page.Items[0].ID, page.Items[1].ID)
	}
}

func TestAdminListLogsFromToPairing(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	svc, _, _, _ := newTestService(t, smtpConfig(), func() time.Time { return now }, "123456")
	ctx := context.Background()

	// Only from (xor to) -> validation_failed.
	if _, err := svc.AdminListLogs(ctx, AdminListQuery{From: "2026-12-01 00:00:00"}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("from-only err = %v, want validation_failed", err)
	}
	// Range over 90 days -> validation_failed.
	if _, err := svc.AdminListLogs(ctx, AdminListQuery{From: "2026-01-01 00:00:00", To: "2026-12-31 00:00:00"}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("over-90-day err = %v, want validation_failed", err)
	}
	// Valid pair within 90 days -> ok.
	if _, err := svc.AdminListLogs(ctx, AdminListQuery{From: "2026-11-01 00:00:00", To: "2026-12-01 00:00:00"}); err != nil {
		t.Fatalf("valid pair err = %v, want nil", err)
	}
}

// --- Deliver ---

func TestDeliverCallsMailerAndMarksSent(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	cfg := smtpConfig()
	svc, store, mailer, _ := newTestService(t, cfg, func() time.Time { return now }, "123456")
	ctx := context.Background()

	if err := svc.EnqueueVerificationCode(ctx, "e@example.test", SceneRegister); err != nil {
		t.Fatalf("EnqueueVerificationCode: %v", err)
	}
	id := store.Snapshot()[0].ID

	// Deliver (the only Mailer caller) sends once and marks status=1.
	if err := svc.Deliver(ctx, id, "e@example.test", "subject", "body", strPtr("<p>body</p>")); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
	if len(mailer.sent) != 1 {
		t.Fatalf("mailer sent = %d, want 1", len(mailer.sent))
	}
	if store.Snapshot()[0].Status != 1 {
		t.Fatalf("status = %d, want 1", store.Snapshot()[0].Status)
	}
}

func TestDeliverBlockedHost(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	cfg := smtpConfig()
	cfg.Host = "10.0.0.5"
	svc, _, mailer, _ := newTestService(t, cfg, func() time.Time { return now }, "123456")

	if err := svc.Deliver(context.Background(), 1, "x@example.test", "s", "b", nil); !errors.Is(err, ErrHostBlocked) {
		t.Fatalf("Deliver blocked host err = %v, want ErrHostBlocked", err)
	}
	if len(mailer.sent) != 0 {
		t.Fatalf("mailer sent %d, want 0 (SSRF blocked)", len(mailer.sent))
	}
}

func strPtr(s string) *string { return &s }

// --- P1 regression: atomic one-time consume + surfaced storage errors ---

// failingConsumeStore overrides TryConsume to fail, modelling a persistence
// outage on the one-time consume path.
type failingConsumeStore struct {
	Store
	err error
}

func (f *failingConsumeStore) TryConsume(_ context.Context, _ int64, _ time.Time) (bool, error) {
	return false, f.err
}

// TestVerifyCodeSurfacesConsumeError locks the P1 root cause: a storage error
// on the consume must be returned, never swallowed into a successful verify
// (which would otherwise let the same plaintext be replayed).
func TestVerifyCodeSurfacesConsumeError(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	base := NewMemoryStore(func() time.Time { return now })
	opts := func() []Option {
		return []Option{
			WithNow(func() time.Time { return now }),
			WithCodeGenerator(func() string { return "123456" }),
		}
	}
	enqueue := New(base, fakeConfig{cfg: smtpConfig()}, opts()...)
	if err := enqueue.EnqueueVerificationCode(context.Background(), "err@example.test", SceneRegister); err != nil {
		t.Fatalf("EnqueueVerificationCode: %v", err)
	}

	boom := errors.New("storage down")
	svc := New(&failingConsumeStore{Store: base, err: boom}, fakeConfig{cfg: smtpConfig()}, opts()...)

	err := svc.VerifyCode(context.Background(), "err@example.test", SceneRegister, "123456")
	if err == nil {
		t.Fatal("VerifyCode returned nil on consume failure, want the storage error surfaced")
	}
	if !errors.Is(err, boom) {
		t.Fatalf("VerifyCode err = %v, want the injected storage error", err)
	}
}

// rendezvousStore forces every caller of FindLatestUnconsumed to complete its
// read before any of them may proceed, reproducing the original non-atomic
// read-modify-write interleaving deterministically.
type rendezvousStore struct {
	Store
	mu   sync.Mutex
	n    int
	seen int
	gate chan struct{}
	once sync.Once
}

func newRendezvousStore(base Store, n int) *rendezvousStore {
	return &rendezvousStore{Store: base, n: n, gate: make(chan struct{})}
}

func (r *rendezvousStore) FindLatestUnconsumed(ctx context.Context, target, scene string, typ int) (*Message, bool, error) {
	m, found, err := r.Store.FindLatestUnconsumed(ctx, target, scene, typ)
	if err != nil || !found {
		return m, found, err
	}
	r.mu.Lock()
	r.seen++
	if r.seen == r.n {
		r.once.Do(func() { close(r.gate) })
	}
	r.mu.Unlock()
	<-r.gate
	return m, found, err
}

// TestVerifyCodeConcurrentReplay locks the P1 concurrency root cause: two
// concurrent verifies of the same correct plaintext must yield exactly one
// success (the conditional consume wins exactly once), never two.
func TestVerifyCodeConcurrentReplay(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	base := NewMemoryStore(func() time.Time { return now })
	svc := New(newRendezvousStore(base, 2), fakeConfig{cfg: smtpConfig()},
		WithNow(func() time.Time { return now }),
		WithCodeGenerator(func() string { return "123456" }),
	)
	if err := svc.EnqueueVerificationCode(context.Background(), "race@example.test", SceneRegister); err != nil {
		t.Fatalf("EnqueueVerificationCode: %v", err)
	}

	const workers = 2
	results := make([]error, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i] = svc.VerifyCode(context.Background(), "race@example.test", SceneRegister, "123456")
		}(i)
	}
	wg.Wait()

	successes := 0
	for _, err := range results {
		switch {
		case err == nil:
			successes++
		case errors.Is(err, ErrMailVerifyCodeInvalid):
		default:
			t.Fatalf("unexpected VerifyCode err = %v", err)
		}
	}
	if successes != 1 {
		t.Fatalf("successful verifies = %d, want exactly 1 (one-time under concurrency)", successes)
	}
}

// TestTestConnectionEmptyToIsValidationError locks the v11 `$to ??=` nuance: an
// explicitly empty recipient is not "use the default", it is an invalid email
// (422), unlike nil which falls back to config.mail.test_to.
func TestTestConnectionEmptyToIsValidationError(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	svc, _, _, _ := newTestService(t, smtpConfig(), func() time.Time { return now }, "123456")
	empty := ""
	if _, err := svc.TestConnection(context.Background(), 1, &empty); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("empty-to err = %v, want validation_failed", err)
	}
}

// --- code/helper smoke ---

func TestCodeAndHTTPStatus(t *testing.T) {
	cases := []struct {
		err  error
		code string
		http int
	}{
		{ErrValidationFailed, CodeValidationFailed, 422},
		{ErrMailNotConfigured, CodeMailNotConfigured, 403},
		{ErrMailHostBlocked, CodeMailHostBlocked, 422},
		{ErrMailVerifyCodeInvalid, CodeMailVerifyCodeInvalid, 422},
		{ErrMailUnsubscribeTokenInvalid, CodeMailUnsubscribeTokenInvalid, 422},
		{ErrTooManyRequests, CodeTooManyRequests, 429},
		{errors.New("other"), "", 0},
	}
	for _, c := range cases {
		if got := Code(c.err); got != c.code {
			t.Errorf("Code(%v) = %q, want %q", c.err, got, c.code)
		}
		if got := HTTPStatus(c.err); got != c.http {
			t.Errorf("HTTPStatus(%v) = %d, want %d", c.err, got, c.http)
		}
	}
}

// TestEnqueueRateLimited verifies the per-target fixed-window limit (v11
// verify_code_rate_max default 1 per 60s) returns too_many_requests.
func TestEnqueueRateLimited(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	svc, _, _, _ := newTestService(t, smtpConfig(), func() time.Time { return now }, "123456")
	ctx := context.Background()

	if err := svc.EnqueueVerificationCode(ctx, "f@example.test", SceneRegister); err != nil {
		t.Fatalf("first enqueue: %v", err)
	}
	if err := svc.EnqueueVerificationCode(ctx, "f@example.test", SceneRegister); !errors.Is(err, ErrTooManyRequests) {
		t.Fatalf("second enqueue err = %v, want too_many_requests", err)
	}
}

// TestNewCodeSupersedesOld verifies a fresh code invalidates the old one (v11
// scene-scoped consumed_at invalidation).
func TestNewCodeSupersedesOld(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	cfg := smtpConfig()
	cfg.VerifyCodeRateMax = 100 // allow a second enqueue in the same window
	svc, store, _, _ := newTestService(t, cfg, func() time.Time { return now }, "123456")
	ctx := context.Background()

	if err := svc.EnqueueVerificationCode(ctx, "g@example.test", SceneRegister); err != nil {
		t.Fatalf("first enqueue: %v", err)
	}
	old := store.Snapshot()[0]
	if old.ConsumedAt != nil {
		t.Fatal("old consumed_at = non-nil before supersede")
	}

	if err := svc.EnqueueVerificationCode(ctx, "g@example.test", SceneRegister); err != nil {
		t.Fatalf("second enqueue: %v", err)
	}
	rows := store.Snapshot()
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	// The old row is consumed; the new row is fresh.
	if rows[0].ConsumedAt == nil {
		t.Fatal("old consumed_at = nil after supersede, want non-nil")
	}
	if rows[1].ConsumedAt != nil {
		t.Fatal("new consumed_at = non-nil, want nil")
	}
	if rows[1].ID == rows[0].ID {
		t.Fatal("new and old share the same id")
	}
}
