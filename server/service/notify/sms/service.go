package sms

import (
	"context"
	"crypto/subtle"
	"errors"
	"strconv"
	"time"
)

// Config is the config.sms scope the service reads per call (v11
// ConfigService::get('sms')). The integrator's config source applies the
// documented field defaults; the service additionally normalizes any
// non-positive tuning value back to its v11 default so a partially-populated
// config never silently disables the TTL or attempt cap.
type Config struct {
	Driver          string
	AccessKeyID     string
	AccessKeySecret string
	AppID           string
	TencentV5AppKey string
	SignName        string

	TemplateCodeRegister     string
	TemplateCodeBind         string
	TemplateCodeFindPassword string

	VerifyCodeRateMax     int
	VerifyCodeRateWindow  int
	VerifyCodeTTLSeconds  int
	VerifyCodeMaxAttempts int
	HourlyLimit           int
	TestRateMax           int
	TestRateWindow        int
}

// ConfigSource reads the config.sms scope. The service consults it on every
// call (v11 reads the scope fresh, never caching credentials on a singleton).
type ConfigSource interface {
	SMS(ctx context.Context) (Config, error)
}

// RateLimiter is the fixed-window rate limit the verification and connection
// test paths depend on (v11 SocialRateLimiter::assert, a D11 concern). Assert
// increments the (domain, identity) counter and returns a non-nil error over
// the limit; the service normalizes any such error to ErrTooManyRequests
// (v11 fail-closed: a backing-store failure is also too_many_requests).
// max <= 0 or windowSeconds <= 0 disables the limit.
type RateLimiter interface {
	Assert(ctx context.Context, domain, identity string, max, windowSeconds int) error
}

// Store is the persistence boundary for the verification-code ledger: the msg
// table (type=1 for SMS). The integrator implements it against the real
// `msg` table (see database/migrations/20260910000010_create_notify_tables.php
// and 20260917000004_alter_msg_table_for_mail_codes.php); tests use
// MemoryStore. code always holds hash('sha256', plaintext), never the plaintext.
type Store interface {
	// InvalidateOldCodes sets consumed_at on every unconsumed (target, scene,
	// type=1) row — v11's UPDATE ... SET consumed_at=now WHERE consumed_at IS
	// NULL, which makes any prior code for the same target+scene unusable the
	// moment a new one is issued.
	InvalidateOldCodes(ctx context.Context, target, scene string, at time.Time) error

	// Insert writes one msg row and returns its id.
	Insert(ctx context.Context, row MsgRow) (int64, error)

	// FindLatestUnconsumed returns the newest (highest id) unconsumed
	// (target, scene, type=1) row, or found=false. This is the single row the
	// verification flow acts on.
	FindLatestUnconsumed(ctx context.Context, target, scene string) (*MsgRow, bool, error)

	// MarkConsumed sets consumed_at on the row (used on success, expiry and the
	// attempt cap).
	MarkConsumed(ctx context.Context, id int64, at time.Time) error

	// SetAttempts overwrites the row's attempts counter and, when consume is
	// true, also sets consumed_at in the same update — v11's single UPDATE on
	// a failed verify, which writes attempts and (on reaching the cap)
	// consumed_at together.
	SetAttempts(ctx context.Context, id int64, attempts int, consume bool, at time.Time) error

	// MarkSent sets status=1 after a successful Deliver (v11 deliver()).
	MarkSent(ctx context.Context, id int64) error

	// MarkFailed prefixes content with "[failed] <reason>" (v11 markFailed()).
	MarkFailed(ctx context.Context, id int64, content string) error
}

// Queue is the async boundary for the verification-code send: enqueue one
// sms.send job. EnqueueVerificationCode only ever writes the msg row and calls
// this — the real provider send happens later in the job consumer (Deliver).
// TestConnection never touches this boundary.
type Queue interface {
	PushSMS(ctx context.Context, job SendJob) error
}

// SendJob is the sms.send payload (v11 SendJob): which msg row to deliver, to
// whom, with which template and variables. Params carries the generated code as
// "code".
type SendJob struct {
	MsgID        int64
	To           string
	TemplateCode string
	Params       map[string]string
}

// msg.type / msg.status values (v11 SmsService::TYPE_SMS = 1; msg.status 0/1).
const (
	TypeSMS       int8 = 1
	StatusPending int8 = 0
	StatusSent    int8 = 1
)

// MsgRow is the minimal `msg` row view the verification-code flow reads and
// writes. ConsumedAt is nil while the code is still usable; a non-nil value
// means it was consumed (verified), attempt-capped, expired, or superseded by a
// newer code.
type MsgRow struct {
	ID         int64
	UserID     int64
	Type       int8
	Scene      string
	Status     int8
	Target     string
	Code       string
	Content    string
	CreatedAt  time.Time
	ExpiresAt  time.Time
	Attempts   int
	ConsumedAt *time.Time
}

// ConsumedAtIsNil reports whether the code is still usable (consumed_at is
// NULL) — i.e. not yet verified, attempt-capped, expired or superseded.
func (m MsgRow) ConsumedAtIsNil() bool { return m.ConsumedAt == nil }

// v11 config.sms defaults (app/common/service/ConfigService.php 'sms' scope).
// The service normalizes any non-positive tuning value back to these so the
// explicit acceptance "TTL 默认 300s" and the attempt cap hold even when the
// config source under-populates a field.
const (
	DefaultVerifyCodeTTLSeconds  = 300
	DefaultVerifyCodeMaxAttempts = 5
	DefaultVerifyCodeRateMax     = 1
	DefaultVerifyCodeRateWindow  = 60
	DefaultHourlyLimit           = 500
	DefaultTestRateMax           = 3
	DefaultTestRateWindow        = 60
)

// Rate-limit domains used by this slice (v11 SmsService).
const (
	rateDomainVerifyCode = "sms_verify_code"
	rateDomainHourly     = "sms_hourly"
	rateDomainConfigTest = "sms_config_test"
	rateIdentityGlobal   = "global"
)

// Service implements the D12 SMS verification-code and connection-test slice,
// mirroring v11 SmsService (app/common/service/sms/SmsService.php:65-261).
type Service struct {
	cfg       ConfigSource
	rate      RateLimiter
	store     Store
	queue     Queue
	aliyun    Driver
	tencent   Driver
	tencentV5 Driver

	now     func() time.Time
	genCode func() string
}

// New returns a Service over the given boundaries. All three drivers must be
// non-nil (v11 injects all three; resolveDriver returns the configured one).
// now defaults to time.Now and genCode to a crypto-random 6-digit generator;
// tests replace either for determinism.
func New(cfg ConfigSource, rate RateLimiter, store Store, queue Queue, aliyun, tencent, tencentV5 Driver) *Service {
	return &Service{
		cfg:       cfg,
		rate:      rate,
		store:     store,
		queue:     queue,
		aliyun:    aliyun,
		tencent:   tencent,
		tencentV5: tencentV5,
		now:       time.Now,
		genCode:   generateCode,
	}
}

// EnqueueVerificationCode issues a verification code to target for scene,
// mirroring v11 enqueueVerificationCode(). It validates the scene, requires a
// configured driver (sms_not_configured), rate-limits per target and globally,
// stores only the sha256 hash, invalidates prior unconsumed codes for the same
// (target, scene), writes one msg row, and enqueues one sms.send job. The
// generated plaintext leaves only in the queued job payload.
func (s *Service) EnqueueVerificationCode(ctx context.Context, target, scene string) error {
	if !isVerifyScene(scene) {
		return ErrValidationFailed
	}
	cfg, err := s.cfg.SMS(ctx)
	if err != nil {
		return err
	}
	cfg = normalize(cfg)
	if cfg.Driver == "" {
		return ErrSmsNotConfigured
	}

	if err := s.rate.Assert(ctx, rateDomainVerifyCode, target, cfg.VerifyCodeRateMax, cfg.VerifyCodeRateWindow); err != nil {
		return ErrTooManyRequests
	}
	if err := s.rate.Assert(ctx, rateDomainHourly, rateIdentityGlobal, cfg.HourlyLimit, 3600); err != nil {
		return ErrTooManyRequests
	}

	code := s.genCode()
	codeHash := sha256hex(code)
	now := s.now()
	expires := now.Add(time.Duration(cfg.VerifyCodeTTLSeconds) * time.Second)

	if err := s.store.InvalidateOldCodes(ctx, target, scene, now); err != nil {
		return err
	}

	templateCode := templateCodeForScene(cfg, scene)
	msgID, err := s.store.Insert(ctx, MsgRow{
		UserID:    0,
		Type:      TypeSMS,
		Scene:     scene,
		Status:    StatusPending,
		Target:    target,
		Code:      codeHash,
		Content:   truncateRunes("scene="+scene+" template="+templateCode, 255),
		CreatedAt: now,
		ExpiresAt: expires,
		Attempts:  0,
	})
	if err != nil {
		return err
	}

	return s.queue.PushSMS(ctx, SendJob{
		MsgID:        msgID,
		To:           target,
		TemplateCode: templateCode,
		Params:       map[string]string{"code": code},
	})
}

// VerifyCode checks code against the latest unconsumed code for (target, scene),
// mirroring v11 verifyCode(). A missing row, an expired row, a mismatched hash,
// or an attempt-capped row all return ErrSmsVerifyCodeInvalid (unified, no
// detail leaked). A correct hash marks the row consumed (one-time); a wrong
// hash increments attempts and marks consumed once attempts reaches
// VerifyCodeMaxAttempts.
func (s *Service) VerifyCode(ctx context.Context, target, scene, code string) error {
	cfg, err := s.cfg.SMS(ctx)
	if err != nil {
		return err
	}
	cfg = normalize(cfg)

	row, found, err := s.store.FindLatestUnconsumed(ctx, target, scene)
	if err != nil {
		return err
	}
	if !found {
		return ErrSmsVerifyCodeInvalid
	}

	now := s.now()
	if row.ExpiresAt.Before(now) {
		if err := s.store.MarkConsumed(ctx, row.ID, now); err != nil {
			return err
		}
		return ErrSmsVerifyCodeInvalid
	}

	if subtle.ConstantTimeCompare([]byte(row.Code), []byte(sha256hex(code))) == 1 {
		if err := s.store.MarkConsumed(ctx, row.ID, now); err != nil {
			return err
		}
		return nil
	}

	attempts := row.Attempts + 1
	if err := s.store.SetAttempts(ctx, row.ID, attempts, attempts >= cfg.VerifyCodeMaxAttempts, now); err != nil {
		return err
	}
	return ErrSmsVerifyCodeInvalid
}

// Deliver performs the real provider send for a queued sms.send job and marks
// the msg row status=1 on success, mirroring v11 deliver(). It is the only
// caller of a driver's Send besides TestConnection. The driver is resolved from
// config.sms.driver via resolveDriver (explicit match); an unregistered driver
// returns ErrSmsDriverInvalid.
func (s *Service) Deliver(ctx context.Context, msgID int64, to, templateCode string, params map[string]string) error {
	cfg, err := s.cfg.SMS(ctx)
	if err != nil {
		return err
	}
	driver, err := s.resolveDriver(cfg.Driver)
	if err != nil {
		return err
	}
	driverCfg := SmsConfig{
		AccessKeyID:     cfg.AccessKeyID,
		AccessKeySecret: cfg.AccessKeySecret,
		SignName:        cfg.SignName,
		AppID:           cfg.AppID,
		AppKey:          cfg.TencentV5AppKey,
	}
	if err := driver.Send(ctx, driverCfg, Message{To: to, TemplateCode: templateCode, Params: params}); err != nil {
		return err
	}
	return s.store.MarkSent(ctx, msgID)
}

// MarkFailed records a delivery failure reason on the msg row, mirroring v11
// markFailed() (content prefixed with "[failed] ", truncated to 255 runes).
func (s *Service) MarkFailed(ctx context.Context, msgID int64, reason string) error {
	return s.store.MarkFailed(ctx, msgID, truncateRunes("[failed] "+reason, 255))
}

// TestResult is the connection-test outcome: OK plus a machine reason.
type TestResult struct {
	OK     bool
	Reason string
}

// Connection-test reason values (v11 SmsService::testConnection).
const (
	ReasonOK               = "ok"
	ReasonNotConfigured    = "not_configured"
	ReasonDriverInvalid    = "driver_invalid"
	ReasonHostBlocked      = "host_blocked"
	ReasonTimeout          = "timeout"
	ReasonClientError      = "client_error"
	ReasonServerError      = "server_error"
	ReasonConnectionFailed = "connection_failed"
)

// TestConnection performs the synchronous admin connection test, mirroring v11
// testConnection(). It rate-limits per admin (sms_config_test), then sends one
// provider request synchronously: it never enqueues a job and never writes a
// msg row (it is not a real business send). Send failures are mapped to
// {ok:false, reason}; no credentials are echoed. The only error returned (for
// the adapter) is ErrTooManyRequests on rate-limit overflow.
func (s *Service) TestConnection(ctx context.Context, adminID int64, to, templateCode string, params map[string]string) (TestResult, error) {
	cfg, err := s.cfg.SMS(ctx)
	if err != nil {
		return TestResult{}, err
	}
	cfg = normalize(cfg)

	if err := s.rate.Assert(ctx, rateDomainConfigTest, adminIdentity(adminID), cfg.TestRateMax, cfg.TestRateWindow); err != nil {
		return TestResult{}, ErrTooManyRequests
	}
	if cfg.Driver == "" {
		return TestResult{OK: false, Reason: ReasonNotConfigured}, nil
	}

	driver, err := s.resolveDriver(cfg.Driver)
	if err != nil {
		return TestResult{OK: false, Reason: ReasonDriverInvalid}, nil
	}

	driverCfg := SmsConfig{
		AccessKeyID:     cfg.AccessKeyID,
		AccessKeySecret: cfg.AccessKeySecret,
		SignName:        cfg.SignName,
		AppID:           cfg.AppID,
		AppKey:          cfg.TencentV5AppKey,
	}
	err = driver.Send(ctx, driverCfg, Message{To: to, TemplateCode: templateCode, Params: params})
	var blocked *BlockedURLError
	if errors.As(err, &blocked) {
		return TestResult{OK: false, Reason: ReasonHostBlocked}, nil
	}
	var ne *NetworkError
	if errors.As(err, &ne) {
		return TestResult{OK: false, Reason: ne.Kind.String()}, nil
	}
	if err == nil {
		return TestResult{OK: true, Reason: ReasonOK}, nil
	}
	return TestResult{}, err
}

// resolveDriver ports SmsService::resolveDriver: an explicit match over the
// registered driver codes. An unregistered code returns ErrSmsDriverInvalid —
// never a type name assembled from the config value.
func (s *Service) resolveDriver(driver string) (Driver, error) {
	switch driver {
	case DriverAliyun:
		return s.aliyun, nil
	case DriverTencent:
		return s.tencent, nil
	case DriverTencentV5:
		return s.tencentV5, nil
	default:
		return nil, ErrSmsDriverInvalid
	}
}

// templateCodeForScene maps a scene to its config.sms template-code field
// (SmsService::templateCodeForScene). The caller has already validated the
// scene; the default branch is unreachable but kept defensive.
func templateCodeForScene(cfg Config, scene string) string {
	switch scene {
	case SceneRegister:
		return cfg.TemplateCodeRegister
	case SceneBind:
		return cfg.TemplateCodeBind
	case SceneFindPassword:
		return cfg.TemplateCodeFindPassword
	default:
		return ""
	}
}

// normalize applies the v11 config.sms defaults to any non-positive tuning
// value, so the documented defaults (notably the 300s TTL) hold even when the
// config source returns a partially-populated scope.
func normalize(cfg Config) Config {
	if cfg.VerifyCodeTTLSeconds <= 0 {
		cfg.VerifyCodeTTLSeconds = DefaultVerifyCodeTTLSeconds
	}
	if cfg.VerifyCodeMaxAttempts <= 0 {
		cfg.VerifyCodeMaxAttempts = DefaultVerifyCodeMaxAttempts
	}
	if cfg.VerifyCodeRateMax <= 0 {
		cfg.VerifyCodeRateMax = DefaultVerifyCodeRateMax
	}
	if cfg.VerifyCodeRateWindow <= 0 {
		cfg.VerifyCodeRateWindow = DefaultVerifyCodeRateWindow
	}
	if cfg.HourlyLimit <= 0 {
		cfg.HourlyLimit = DefaultHourlyLimit
	}
	if cfg.TestRateMax <= 0 {
		cfg.TestRateMax = DefaultTestRateMax
	}
	if cfg.TestRateWindow <= 0 {
		cfg.TestRateWindow = DefaultTestRateWindow
	}
	return cfg
}

func adminIdentity(adminID int64) string {
	return "admin:" + strconv.FormatInt(adminID, 10)
}

func truncateRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}
