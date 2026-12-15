package registration

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"time"
)

// Service implements the D08 registration gate/validation/review-status slice.
type Service struct {
	store   Store
	config  ConfigProvider
	captcha Captcha
	sms     SmsVerifier
	mail    MailVerifier
	hasher  PasswordHasher
	now     func() time.Time
}

// Deps bundles the injectable dependencies. Any nil dependency falls back to a
// fail-closed/no-op default: a nil captcha reports unavailable, a nil sms/mail
// verifier rejects every code, a nil hasher uses the deterministic test/dev
// hasher (the production adapter MUST inject bcrypt). now defaults to time.Now.
type Deps struct {
	Captcha Captcha
	Sms     SmsVerifier
	Mail    MailVerifier
	Hasher  PasswordHasher
}

// New returns a Service backed by the given store. A nil config disables
// registration (zero Config has Status=false/RegOpen=false).
func New(store Store, config ConfigProvider, deps Deps) *Service {
	if config == nil {
		config = func() Config { return Config{} }
	}
	if deps.Captcha == nil {
		deps.Captcha = unavailableCaptcha{}
	}
	if deps.Sms == nil {
		deps.Sms = rejectVerifier{}
	}
	if deps.Mail == nil {
		deps.Mail = rejectVerifier{}
	}
	if deps.Hasher == nil {
		deps.Hasher = testHasher{}
	}
	return &Service{
		store:   store,
		config:  config,
		captcha: deps.Captcha,
		sms:     deps.Sms,
		mail:    deps.Mail,
		hasher:  deps.Hasher,
		now:     time.Now,
	}
}

// Register runs the station account-password registration flow, in v11 order
// (Auth::register's controller-level validation, then
// UserAuthService::register): name shape and controller field limits,
// registration switch, graphic captcha, word filter, password policy, per-IP
// daily cap, phone/email code, insert, review-status decision.
// On success it returns the created member and its pending flag; on failure it
// returns one of the package errors and performs no write.
func (s *Service) Register(ctx context.Context, req Request) (*Result, error) {
	name, err := normalizeName(req.Name)
	if err != nil {
		return nil, err
	}
	if err := validateControllerFields(req); err != nil {
		return nil, err
	}

	cfg := s.config()

	if !cfg.Status || !cfg.RegOpen {
		return nil, ErrRegistrationDisabled
	}

	if cfg.RegVerify {
		if req.CaptchaID == "" || req.CaptchaCode == "" {
			return nil, ErrCaptchaInvalid
		}
		ok, err := s.captcha.Verify(req.CaptchaID, req.CaptchaCode)
		if err != nil {
			return nil, ErrCaptchaServiceUnavailable
		}
		if !ok {
			return nil, ErrCaptchaInvalid
		}
	}

	if isUsernameFiltered(name, cfg.FilterWords) {
		return nil, ErrWordFilterRejected
	}

	if !passwordPolicyValid(req.Password) {
		return nil, ErrPasswordTooWeak
	}

	if cfg.RegNum > 0 {
		start := todayStart(s.now())
		n, err := s.store.CountRegistrationsSince(ctx, req.IP, start)
		if err != nil {
			return nil, err
		}
		if n >= int64(cfg.RegNum) {
			return nil, ErrRegisterIpDailyLimitExceeded
		}
	}

	phone, email := "", ""
	switch {
	case cfg.RegPhoneSms:
		pv := trimPHP(req.Phone)
		cv := trimPHP(req.SmsCode)
		if pv == "" || cv == "" {
			return nil, ErrValidationFailed
		}
		dup, err := s.store.PhoneExists(ctx, pv)
		if err != nil {
			return nil, err
		}
		if dup {
			return nil, ErrPhoneDuplicate
		}
		if !s.sms.VerifyCode(pv, cv) {
			return nil, ErrSmsVerifyCodeInvalid
		}
		phone = pv
	case cfg.RegEmailSms:
		ev := trimPHP(req.Email)
		cv := trimPHP(req.MailCode)
		if ev == "" || cv == "" {
			return nil, ErrValidationFailed
		}
		if !emailHostAllowed(ev, cfg.EmailWhiteHosts, cfg.EmailBlackHosts) {
			return nil, ErrEmailHostNotAllowed
		}
		dup, err := s.store.EmailExists(ctx, ev)
		if err != nil {
			return nil, err
		}
		if dup {
			return nil, ErrEmailDuplicate
		}
		if !s.mail.VerifyCode(ev, cv) {
			return nil, ErrMailVerifyCodeInvalid
		}
		email = ev
	}

	status := StatusActive
	if !cfg.RegStatus {
		status = StatusPending
	}

	ts := s.now().Format("2006-01-02 15:04:05")
	row := &User{
		Name:      name,
		Password:  s.hasher.Hash(req.Password),
		Status:    status,
		Phone:     phone,
		Email:     email,
		RegIP:     req.IP,
		CreatedAt: ts,
		UpdatedAt: ts,
	}

	created, err := s.store.Create(ctx, row)
	if err != nil {
		return nil, err
	}

	return &Result{
		UserID:  created.ID,
		Status:  created.Status,
		Pending: created.Status != StatusActive,
	}, nil
}

// todayStart returns the start of the current local day, mirroring v11
// date('Y-m-d 00:00:00') used for the reg_num daily window.
func todayStart(now time.Time) time.Time {
	y, m, d := now.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, now.Location())
}

// unavailableCaptcha is the nil-captcha fallback: always unavailable (v11
// Valkey captcha backend is fail-closed).
type unavailableCaptcha struct{}

func (unavailableCaptcha) Verify(_, _ string) (bool, error) {
	return false, errors.New("registration: captcha unavailable")
}

// rejectVerifier is the nil sms/mail fallback: every code is rejected
// (fail-closed — a configured phone/email check must never pass without a
// wired verifier).
type rejectVerifier struct{}

func (rejectVerifier) VerifyCode(_, _ string) bool { return false }

// testHasher is the default password hasher for the pure package: a
// deterministic sha256 marker so the slice stays dependency-free and tests stay
// fast. It is NOT for production — the GORM adapter must inject a bcrypt
// hasher (v11 password_hash(..., PASSWORD_DEFAULT), e.g. utils.BcryptHash).
type testHasher struct{}

func (testHasher) Hash(password string) string {
	sum := sha256.Sum256([]byte(password))
	return "$test$sha256$" + hex.EncodeToString(sum[:])
}
