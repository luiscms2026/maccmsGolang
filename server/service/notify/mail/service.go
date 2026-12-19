package mail

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// TimeLayout is the msg.created_at / expires_at datetime format used by v11
// (date('Y-m-d H:i:s')).
const TimeLayout = "2006-01-02 15:04:05"

// DefaultPerPage is the admin-log list page size when the caller passes
// perPage < 1, mirroring v11 adminListLogs' per_page default of 20.
const DefaultPerPage = 20

// MaxLogRange is the admin-log from/to window cap (90 days), mirroring v11
// adminListLogs' `> 90 * 86400` check.
const MaxLogRange = 90 * 24 * time.Hour

// Mailer is the outbound mail boundary. It is the only place a message is
// actually sent, and is only reached by Deliver and TestConnection (v11
// MailService::deliver / testConnection). The production implementation is a
// test double (no real SMTP socket) — this package never performs real network
// I/O; the integrator wires the double. Send returns nil on success, or one of
// the network-kind sentinels below on failure.
type Mailer interface {
	Send(ctx context.Context, cfg MailerConfig, msg MailMessage) error
}

// MailerConfig is the SMTP connection config passed to Mailer.Send. ConnectIP
// is the SSRF-validated IP the mailer MUST connect to (not re-resolve), closing
// the DNS-rebinding TOCTOU (v11 MailerConfig).
type MailerConfig struct {
	Host        string
	ConnectIP   string
	Port        int
	Encryption  string
	Username    string
	Password    string
	FromAddress string
	FromName    string
}

// MailMessage is one outbound mail (recipient, subject, plain-text and HTML
// body).
type MailMessage struct {
	To      string
	Subject string
	Body    string
	HTML    string
}

// Network-kind sentinels returned by a Mailer. They map to the v11
// NetworkErrorKind classification so TestConnection can report a reason
// without leaking credentials.
var (
	ErrTimeout                = errors.New("notify/mail: timeout")
	ErrClientError            = errors.New("notify/mail: client_error")
	ErrServerError            = errors.New("notify/mail: server_error")
	ErrTestEnvironmentBlocked = errors.New("notify/mail: test_environment_blocked")
)

// Dispatcher is the queue boundary: EnqueueSend enqueues one mail.send job
// (v11 Queue::push on the 'mail.send' queue). The verification-code send path
// only enqueues here; it never calls Mailer directly. The actual send happens
// later when the 16-jobs domain consumes the job and calls Deliver.
type Dispatcher interface {
	EnqueueSend(ctx context.Context, job SendJob) error
}

// SendJob is one mail.send queue payload (v11 SendJob's msg_id/to/subject/
// body/html).
type SendJob struct {
	MsgID   int64
	To      string
	Subject string
	Body    string
	HTML    string
}

// Service implements the D12 邮件通道 slice (verification-code ledger,
// unsubscribe, SSRF guard, connection test, admin logs).
type Service struct {
	store      Store
	config     ConfigSource
	limit      RateLimiter
	guard      *MailHostGuard
	mailer     Mailer
	dispatcher Dispatcher
	now        func() time.Time
	genCode    func() string
}

// Option configures a Service.
type Option func(*Service)

// WithRateLimiter sets the fixed-window rate limiter (v11 SocialRateLimiter).
// A nil limiter disables rate limiting (tests/edge only; the integrator wires
// the shared limiter).
func WithRateLimiter(l RateLimiter) Option {
	return func(s *Service) { s.limit = l }
}

// WithMailer sets the outbound mail double. A nil mailer makes Deliver/
// TestConnection report connection_failed instead of sending.
func WithMailer(m Mailer) Option {
	return func(s *Service) { s.mailer = m }
}

// WithDispatcher sets the mail.send queue boundary. A nil dispatcher makes the
// enqueue a no-op (the msg row is still written).
func WithDispatcher(d Dispatcher) Option {
	return func(s *Service) { s.dispatcher = d }
}

// WithMailHostGuard sets the SSRF guard (default: NetResolver-backed guard).
func WithMailHostGuard(g *MailHostGuard) Option {
	return func(s *Service) {
		if g != nil {
			s.guard = g
		}
	}
}

// WithNow sets the clock (tests use a controllable clock).
func WithNow(f func() time.Time) Option {
	return func(s *Service) {
		if f != nil {
			s.now = f
		}
	}
}

// WithCodeGenerator sets the verification-code generator (tests inject a
// deterministic value). The default is a 6-digit crypto-random code.
func WithCodeGenerator(f func() string) Option {
	return func(s *Service) {
		if f != nil {
			s.genCode = f
		}
	}
}

// New returns a Service backed by store and config. The rate limiter, mailer,
// dispatcher and clock are optional (see With*); guard defaults to a
// NetResolver-backed MailHostGuard, now to time.Now and genCode to a 6-digit
// crypto-random value.
func New(store Store, config ConfigSource, opts ...Option) *Service {
	s := &Service{
		store:   store,
		config:  config,
		guard:   NewMailHostGuard(nil),
		now:     time.Now,
		genCode: defaultGenCode,
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

// mailConfig returns the mail scope with defaults applied.
func (s *Service) mailConfig(ctx context.Context) (Config, error) {
	cfg, err := s.config.MailConfig(ctx)
	if err != nil {
		return Config{}, err
	}
	return cfg.withDefaults(), nil
}

// EnqueueVerificationCode issues a verification code to target for scene
// (register/find_password/bind), mirroring v11 MailService::enqueueVerificationCode.
// It stores only hash('sha256', code) in msg.code (never the plaintext), first
// invalidating any still-unconsumed code for the same (target, scene, type=0),
// then enqueues one mail.send job. The send is asynchronous — this method never
// calls the Mailer. Errors: unregistered scene -> validation_failed (422);
// driver == "" -> mail_not_configured (403, before any rate-limit or write);
// rate limit exceeded -> too_many_requests (429).
func (s *Service) EnqueueVerificationCode(ctx context.Context, target, scene string) error {
	if !isVerifyScene(scene) {
		return ErrValidationFailed
	}
	cfg, err := s.mailConfig(ctx)
	if err != nil {
		return err
	}
	if cfg.Driver == "" {
		return ErrMailNotConfigured
	}
	if err := s.assertRate(ctx, DomainVerifyCode, target, cfg.VerifyCodeRateMax, cfg.VerifyCodeRateWindow); err != nil {
		return ErrTooManyRequests
	}
	if err := s.assertRate(ctx, DomainHourly, "global", cfg.HourlyLimit, HourlyWindowSeconds); err != nil {
		return ErrTooManyRequests
	}

	code := s.genCode()
	codeHash := sha256Hex(code)
	now := s.now()
	expires := now.Add(time.Duration(cfg.VerifyCodeTTLSeconds) * time.Second)

	// A new code invalidates the still-unconsumed old one(s) for this
	// (target, scene) — scene-scoped, not cross-scene (v11).
	if err := s.store.ConsumeUnconsumed(ctx, target, scene, TypeEmail, now); err != nil {
		return err
	}

	subject, body, html := s.renderVerify(scene, cfg, code)

	msgID, err := s.store.InsertMessage(ctx, Message{
		UserID:     0,
		Type:       TypeEmail,
		Scene:      scene,
		Status:     0,
		Target:     target,
		Code:       codeHash,
		Content:    truncateRunes(subject, 255),
		CreatedAt:  now,
		ExpiresAt:  &expires,
		Attempts:   0,
		ConsumedAt: nil,
	})
	if err != nil {
		return err
	}

	if s.dispatcher != nil {
		return s.dispatcher.EnqueueSend(ctx, SendJob{MsgID: msgID, To: target, Subject: subject, Body: body, HTML: html})
	}
	return nil
}

// VerifyCode checks a verification code, mirroring v11 MailService::verifyCode.
// Every failure returns the single ErrMailVerifyCodeInvalid (422): no
// still-unconsumed row, expired (which is then consumed), wrong code, or
// attempts exhausted. A successful verify consumes the row (one-time, so a
// repeat of the same plaintext afterwards fails). A wrong code increments
// attempts and, once attempts reaches verify_code_max_attempts, consumes the
// row (invalidated — even the correct plaintext can no longer pass).
func (s *Service) VerifyCode(ctx context.Context, target, scene, code string) error {
	cfg, err := s.mailConfig(ctx)
	if err != nil {
		return err
	}
	maxAttempts := cfg.VerifyCodeMaxAttempts

	row, found, err := s.store.FindLatestUnconsumed(ctx, target, scene, TypeEmail)
	if err != nil {
		return err
	}
	if !found {
		return ErrMailVerifyCodeInvalid
	}

	now := s.now()
	if row.ExpiresAt != nil && row.ExpiresAt.Before(now) {
		// Expired: consume it and fail (no reason distinguished). The consume
		// is a conditional update whose result is irrelevant (we fail either
		// way) but whose storage error must be surfaced, not swallowed.
		if _, err := s.store.TryConsume(ctx, row.ID, now); err != nil {
			return err
		}
		return ErrMailVerifyCodeInvalid
	}

	if constantTimeEqual(row.Code, sha256Hex(code)) {
		consumed, err := s.store.TryConsume(ctx, row.ID, now)
		if err != nil {
			// A storage failure must never be reported as a successful verify:
			// returning nil here would let a code be replayed when consumed_at
			// did not actually persist.
			return err
		}
		if !consumed {
			// A concurrent verifier won the conditional consume; this attempt
			// must fail (one-time semantics preserved under concurrency).
			return ErrMailVerifyCodeInvalid
		}
		return nil
	}

	// Wrong code: atomically increment the attempt count (from the store's
	// current value) and, once it reaches the cap, consume the row in the same
	// update. Any storage error is surfaced.
	if _, err := s.store.TryIncrementAttempts(ctx, row.ID, maxAttempts, now); err != nil {
		return err
	}
	return ErrMailVerifyCodeInvalid
}

// Unsubscribe applies an unsubscribe token to the member's mail preference,
// mirroring v11 MailService::unsubscribe. The token (HMAC-SHA256 + 30-day TTL)
// is verified first; any tamper/expiry/malformed token ->
// ErrMailUnsubscribeTokenInvalid (422). On success, pref[type] is set false
// (type is the notify type or "all"); a missing member is silently ignored
// (v11).
func (s *Service) Unsubscribe(ctx context.Context, token string) error {
	cfg, err := s.mailConfig(ctx)
	if err != nil {
		return err
	}
	// Empty unsubscribe_secret means no valid token can exist: fail-closed, never
	// verify against an empty HMAC key (which would let an attacker self-sign
	// arbitrary userID tokens). v11 MailUnsubscribeTokenService::secret auto-
	// generates on first issue; Go fail-closes until a secret is configured.
	if cfg.UnsubscribeSecret == "" {
		return ErrMailUnsubscribeTokenInvalid
	}
	userID, typ, err := VerifyUnsubscribeToken(token, cfg.UnsubscribeSecret, s.now())
	if err != nil {
		return ErrMailUnsubscribeTokenInvalid
	}
	pref, found, err := s.store.FindUserMailPref(ctx, userID)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}
	pref[typ] = false
	return s.store.UpdateUserMailPref(ctx, userID, pref)
}

// TestConnection runs the synchronous SMTP connection test, mirroring v11
// MailService::testConnection. It never enqueues a job and never writes msg.
// It returns {ok, reason} rather than an error for the expected failure modes
// (not_configured / host_blocked / timeout / client_error / server_error /
// connection_failed / test_environment_blocked); validation_failed and
// too_many_requests remain errors.
func (s *Service) TestConnection(ctx context.Context, adminID int64, to *string) (*TestResult, error) {
	cfg, err := s.mailConfig(ctx)
	if err != nil {
		return nil, err
	}

	recipient := cfg.TestTo
	if to != nil {
		// v11 `$to ??= trim(test_to)` only falls back when $to is null; an
		// explicitly empty string stays empty and fails FILTER_VALIDATE_EMAIL
		// (422), so we must not treat "" as "use the default".
		recipient = *to
	}
	if !validEmail(recipient) {
		return nil, ErrValidationFailed
	}

	if err := s.assertRate(ctx, DomainConfigTest, "admin:"+strconv.FormatInt(adminID, 10), cfg.TestRateMax, cfg.TestRateWindow); err != nil {
		return nil, ErrTooManyRequests
	}

	if cfg.Driver == "" {
		return &TestResult{OK: false, Reason: "not_configured"}, nil
	}

	connectIP, err := s.guard.AssertAllowedForSend(ctx, cfg.Host)
	if err != nil {
		switch {
		case errors.Is(err, ErrHostBlocked):
			return &TestResult{OK: false, Reason: "host_blocked"}, nil
		case errors.Is(err, ErrConnectionFailed):
			return &TestResult{OK: false, Reason: "connection_failed"}, nil
		default:
			return nil, err
		}
	}

	subject, body, html := s.renderTest(cfg)

	if s.mailer == nil {
		return &TestResult{OK: false, Reason: "connection_failed"}, nil
	}
	if err := s.mailer.Send(ctx, s.mailerConfig(cfg, connectIP), MailMessage{
		To:      recipient,
		Subject: subject,
		Body:    body,
		HTML:    html,
	}); err != nil {
		return &TestResult{OK: false, Reason: reasonFor(err)}, nil
	}
	return &TestResult{OK: true, Reason: "ok"}, nil
}

// AdminListLogs returns the read-only msg ledger (email channel), mirroring v11
// MailService::adminListLogs. from/to must both be present or both absent, be
// parseable, and span at most 90 days (validation_failed otherwise); target/
// scene/type/status are exact filters; rows are ordered id DESC.
func (s *Service) AdminListLogs(ctx context.Context, q AdminListQuery) (*PageResult, error) {
	page := q.Page
	if page < 1 {
		page = 1
	}
	perPage := q.PerPage
	if perPage < 1 {
		perPage = DefaultPerPage
	}

	hasFrom := q.From != ""
	hasTo := q.To != ""
	if hasFrom != hasTo {
		return nil, ErrValidationFailed
	}
	var fromTs, toTs *time.Time
	if hasFrom {
		from, ok := parseDateTime(q.From)
		if !ok {
			return nil, ErrValidationFailed
		}
		to, ok := parseDateTime(q.To)
		if !ok || to.Before(from) || to.Sub(from) > MaxLogRange {
			return nil, ErrValidationFailed
		}
		fromTs = &from
		toTs = &to
	}

	rows, total, err := s.store.ListLogs(ctx, LogQuery{
		Target: q.Target,
		Scene:  q.Scene,
		Type:   q.Type,
		Status: q.Status,
		From:   fromTs,
		To:     toTs,
		Offset: (page - 1) * perPage,
		Limit:  perPage,
	})
	if err != nil {
		return nil, err
	}
	return &PageResult{Items: rows, Total: total, Page: page, PerPage: perPage}, nil
}

// Deliver is the only place that calls the Mailer (v11 MailService::deliver,
// line 230). It re-runs the SSRF check before sending (defense in depth
// against DNS rebinding) by pinning the validated connect IP, then sends and
// marks the row sent (status=1). The 16-jobs domain's SendJob consumer calls
// this; the verification-code enqueue never does.
func (s *Service) Deliver(ctx context.Context, msgID int64, to, subject, body string, html *string) error {
	cfg, err := s.mailConfig(ctx)
	if err != nil {
		return err
	}

	connectIP, err := s.guard.AssertAllowedForSend(ctx, cfg.Host)
	if err != nil {
		return err
	}

	htmlStr := ""
	if html != nil {
		htmlStr = *html
	}

	if s.mailer == nil {
		return ErrConnectionFailed
	}
	if err := s.mailer.Send(ctx, s.mailerConfig(cfg, connectIP), MailMessage{
		To:      to,
		Subject: subject,
		Body:    body,
		HTML:    htmlStr,
	}); err != nil {
		return err
	}
	return s.store.MarkSent(ctx, msgID)
}

// MarkFailed records a deliver failure reason into the msg row (v11
// MailService::markFailed). It is called by the 16-jobs domain's SendJob
// consumer, not by Deliver itself.
func (s *Service) MarkFailed(ctx context.Context, msgID int64, reason string) error {
	return s.store.MarkFailed(ctx, msgID, reason)
}

// assertRate runs a fixed-window rate-limit assert and returns nil on success
// or ErrTooManyRequests over the limit. A nil limiter disables the check.
func (s *Service) assertRate(ctx context.Context, domain, identity string, max, windowSeconds int) error {
	if s.limit == nil {
		return nil
	}
	if err := s.limit.Assert(ctx, domain, identity, max, windowSeconds); err != nil {
		return ErrTooManyRequests
	}
	return nil
}

// mailerConfig assembles the SMTP config from the mail scope and the
// validated connect IP.
func (s *Service) mailerConfig(cfg Config, connectIP string) MailerConfig {
	return MailerConfig{
		Host:        cfg.Host,
		ConnectIP:   connectIP,
		Port:        cfg.Port,
		Encryption:  cfg.Encryption,
		Username:    cfg.Username,
		Password:    cfg.Password,
		FromAddress: cfg.FromAddress,
		FromName:    cfg.FromName,
	}
}

// reasonFor maps a Mailer error to the v11 reason string (NetworkErrorKind),
// never leaking credentials.
func reasonFor(err error) string {
	switch {
	case errors.Is(err, ErrTimeout):
		return "timeout"
	case errors.Is(err, ErrClientError):
		return "client_error"
	case errors.Is(err, ErrServerError):
		return "server_error"
	case errors.Is(err, ErrTestEnvironmentBlocked):
		return "test_environment_blocked"
	case errors.Is(err, ErrConnectionFailed):
		return "connection_failed"
	default:
		return "connection_failed"
	}
}

// --- verification-code helpers ---

// verifyScenes is the registered scene set (v11 VERIFY_SCENES).
var verifyScenes = map[string]bool{
	SceneRegister:     true,
	SceneFindPassword: true,
	SceneBind:         true,
}

func isVerifyScene(scene string) bool {
	return verifyScenes[scene]
}

// sha256Hex returns the lowercase hex string of SHA-256(s), matching PHP
// hash('sha256', s).
func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// constantTimeEqual reports whether a and b are equal in constant time
// (matching PHP hash_equals), for the stored-code comparison.
func constantTimeEqual(a, b string) bool {
	return len(a) == len(b) && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// defaultGenCode returns a 6-digit zero-padded code (0..999999), matching v11
// generateCode's random_int(0, 999999) padded to 6 digits. It reads from
// crypto/rand (a CSPRNG), not math/rand/v2.
func defaultGenCode() string {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		// crypto/rand does not fail on supported platforms; fail safe to a
		// deterministic code rather than panic or fall back to a weak source.
		return "000000"
	}
	return fmt.Sprintf("%06d", n.Int64())
}

// validEmail is a conservative approximation of PHP FILTER_VALIDATE_EMAIL.
var emailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

func validEmail(s string) bool {
	return emailRe.MatchString(s)
}

// parseDateTime parses a v11 datetime (date('Y-m-d H:i:s')) or date-only value.
func parseDateTime(s string) (time.Time, bool) {
	for _, layout := range []string{TimeLayout, "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

// --- template rendering (i18n owns the exact builtin strings; these are the
// placeholder-carrying fallbacks used when no override is set) ---

// builtin templates carry the {code}/{ttl_minutes}/{site_name} placeholders so
// the verification code reaches the recipient. The exact lang() strings are the
// i18n domain's concern; these fallbacks are stable placeholder-carrying text.
const (
	builtinRegisterSubject = "【{site_name}】注册验证码"
	builtinRegisterBody    = "您的验证码是 {code}，{ttl_minutes} 分钟内有效。"
	builtinFindPwdSubject  = "【{site_name}】找回密码验证码"
	builtinFindPwdBody     = "您的验证码是 {code}，{ttl_minutes} 分钟内有效。"
	builtinBindSubject     = "【{site_name}】绑定邮箱验证码"
	builtinBindBody        = "您的验证码是 {code}，{ttl_minutes} 分钟内有效。"
	builtinTestSubject     = "【{site_name}】测试邮件标题"
	builtinTestBody        = "【{site_name}】当您看到这封邮件说明邮件配置正确了！"
)

func (s *Service) renderVerify(scene string, cfg Config, code string) (subject, body, html string) {
	var subjectTpl, bodyTpl string
	overrideSubject, overrideBody := "", ""
	switch scene {
	case SceneRegister:
		subjectTpl, bodyTpl = builtinRegisterSubject, builtinRegisterBody
		overrideSubject, overrideBody = cfg.TemplateVerifyRegisterSubject, cfg.TemplateVerifyRegisterBody
	case SceneBind:
		subjectTpl, bodyTpl = builtinBindSubject, builtinBindBody
		overrideSubject, overrideBody = cfg.TemplateVerifyBindSubject, cfg.TemplateVerifyBindBody
	default: // SceneFindPassword
		subjectTpl, bodyTpl = builtinFindPwdSubject, builtinFindPwdBody
		overrideSubject, overrideBody = cfg.TemplateVerifyFindPwdSubject, cfg.TemplateVerifyFindPwdBody
	}
	if cfg.TemplateOverrideEnabled && overrideSubject != "" {
		subjectTpl = overrideSubject
	}
	if cfg.TemplateOverrideEnabled && overrideBody != "" {
		bodyTpl = overrideBody
	}

	placeholders := map[string]string{
		"{code}":        code,
		"{ttl_minutes}": strconv.Itoa((cfg.VerifyCodeTTLSeconds + 59) / 60),
		"{site_name}":   cfg.SiteName,
	}
	subject = renderTemplate(subjectTpl, placeholders)
	body, html = renderBody(bodyTpl, cfg.TemplateOverrideEnabled && overrideBody != "", placeholders)
	return subject, body, html
}

func (s *Service) renderTest(cfg Config) (subject, body, html string) {
	placeholders := map[string]string{
		"{code}":        s.genCode(),
		"{ttl_minutes}": strconv.Itoa(cfg.VerifyCodeTTLSeconds / 60),
		"{site_name}":   cfg.SiteName,
	}
	subjectTpl := cfg.TemplateTestSubject
	if subjectTpl == "" {
		subjectTpl = builtinTestSubject
	}
	bodyTpl := cfg.TemplateTestBody
	// v11 test template is HTML whenever the admin supplied a non-empty body
	// (including the default); only an empty body falls back to builtin plain
	// text (MailService::testConnection, issue #609/#718).
	htmlTemplate := bodyTpl != ""
	if bodyTpl == "" {
		bodyTpl = builtinTestBody
	}
	subject = renderTemplate(subjectTpl, placeholders)
	body, html = renderBody(bodyTpl, htmlTemplate, placeholders)
	return subject, body, html
}

// renderTemplate substitutes {key} placeholders.
func renderTemplate(tpl string, placeholders map[string]string) string {
	out := tpl
	for k, v := range placeholders {
		out = strings.ReplaceAll(out, k, v)
	}
	return out
}

// renderBody ports v11 renderBody: a non-HTML (builtin) template renders plain
// text and an HTML body via nl2br(htmlspecialchars(text)); an HTML (override)
// template renders HTML with escaped placeholder values and derives the
// plain-text body by stripping tags.
func renderBody(template string, htmlTemplate bool, placeholders map[string]string) (text, html string) {
	if !htmlTemplate {
		text = renderTemplate(template, placeholders)
		return text, nl2br(htmlEscape(text))
	}
	escaped := make(map[string]string, len(placeholders))
	for k, v := range placeholders {
		escaped[k] = htmlEscape(v)
	}
	html = renderTemplate(template, escaped)
	return stripTags(html), html
}

func htmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&#34;", "'", "&#39;")
	return r.Replace(s)
}

func nl2br(s string) string {
	return strings.ReplaceAll(s, "\n", "<br />")
}

var tagRe = regexp.MustCompile(`<[^>]*>`)

func stripTags(s string) string {
	return tagRe.ReplaceAllString(s, "")
}
