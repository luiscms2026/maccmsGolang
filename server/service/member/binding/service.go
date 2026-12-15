package binding

import (
	"context"
	"strconv"
	"strings"
)

// User is the minimal member identity the binding slice reads. Password is the
// stored hash (bcrypt or v10 legacy); the slice never compares it itself — it
// delegates to the injected PasswordVerifier, mirroring v11's use of
// LegacyPasswordVerifier::verify inside assertCurrentPassword.
type User struct {
	ID       uint64
	Password string
}

// PasswordVerifier verifies a submitted plaintext password against the stored
// hash (v11 LegacyPasswordVerifier::verify, which accepts both bcrypt and the
// v10 legacy md5 forms). It is called exactly once per bind/unbind, after the
// rate-limit check, in the order v11 imposes.
type PasswordVerifier interface {
	Verify(password, hash string) bool
}

// RateLimiter is the injected current-password re-authentication limiter
// (v11 SocialRateLimiter::assert). A non-nil error means the identity's window
// is exhausted, mapped by the slice to ErrTooManyRequests.
type RateLimiter interface {
	Assert(domain, identity string, max, windowSec int) error
}

// CodeVerifier verifies a one-time bind-scene code (v11 SmsService::verifyCode
// / MailService::verifyCode, SCENE_BIND). A non-nil error means the code is
// invalid or already consumed; the slice maps it to the channel's invalid-code
// error, matching v11's single unified code per channel.
type CodeVerifier interface {
	VerifyCode(channel, target, code string) error
}

// CodeSender enqueues a one-time bind-scene code (v11
// SmsService::enqueueVerificationCode / MailService::enqueueVerificationCode,
// SCENE_BIND). Its error (e.g. too_many_requests, driver unavailable) is
// propagated verbatim by SendCode.
type CodeSender interface {
	EnqueueCode(channel, target string) error
}

// EmailHosts resolves the configured email host white/black lists for one
// request (config.user.email_white_hosts / email_black_hosts), mirroring
// ConfigService::get('user') read fresh per call. A nil provider means two
// empty lists (allow any host), matching the v11 default.
type EmailHosts func() (whiteHosts, blackHosts []string)

// Service implements the D08 binding slice: Bind (password -> code -> transfer),
// Unbind (channel -> password) and SendCode (channel -> format -> send).
type Service struct {
	store   Store
	pwd     PasswordVerifier
	limiter RateLimiter
	codes   CodeVerifier
	sender  CodeSender
	hosts   EmailHosts
}

// New returns a Service backed by the given store. Any nil dependency falls
// back to a permissive/disabled no-op (a nil store fails every write, a nil
// password verifier accepts nothing, a nil limiter never blocks, a nil code
// verifier rejects everything, a nil sender enqueues nothing, a nil host
// provider allows any host), so the zero configuration is safe to construct
// but never grants a bind.
func New(store Store, pwd PasswordVerifier, limiter RateLimiter, codes CodeVerifier, sender CodeSender, hosts EmailHosts) *Service {
	if store == nil {
		store = nilStore{}
	}
	if pwd == nil {
		pwd = rejectVerifier{}
	}
	if limiter == nil {
		limiter = noopLimiter{}
	}
	if codes == nil {
		codes = rejectCodes{}
	}
	if sender == nil {
		sender = noopSender{}
	}
	if hosts == nil {
		hosts = func() ([]string, []string) { return nil, nil }
	}
	return &Service{
		store:   store,
		pwd:     pwd,
		limiter: limiter,
		codes:   codes,
		sender:  sender,
		hosts:   hosts,
	}
}

// Bind performs the v11 bind() flow in the v11 order: current password first,
// then channel validation, then the target format (and for email the host
// policy), then the code verification, then the in-transaction contact transfer.
// On success the target is moved to u from any current holder; on any failure
// nothing is written.
func (s *Service) Bind(ctx context.Context, u User, channel, target, code, currentPassword string) error {
	// 1. current password first (v11 bind() first statement).
	if err := s.assertCurrentPassword(u, currentPassword); err != nil {
		return err
	}

	// 2. channel, then trim (v11 assertChannel before trim).
	if err := ValidateChannel(channel); err != nil {
		return err
	}
	target = strings.Trim(target, phpTrimChars)

	switch channel {
	case ChannelPhone:
		if err := ValidatePhone(target); err != nil {
			return err
		}
		if err := s.codes.VerifyCode(ChannelPhone, target, code); err != nil {
			return ErrSmsVerifyCodeInvalid
		}
		return s.TransferContact(ctx, u.ID, ChannelPhone, target)

	default: // ChannelEmail
		if err := ValidateEmail(target); err != nil {
			return err
		}
		if err := s.assertEmailHostAllowed(target); err != nil {
			return err
		}
		if err := s.codes.VerifyCode(ChannelEmail, target, code); err != nil {
			return ErrMailVerifyCodeInvalid
		}
		return s.TransferContact(ctx, u.ID, ChannelEmail, target)
	}
}

// Unbind performs the v11 unbind() flow in the v11 order: channel first, then
// current password, then a single write clearing the column. It needs no code
// and is idempotent (an already-empty column still succeeds).
func (s *Service) Unbind(ctx context.Context, u User, channel, currentPassword string) error {
	// 1. channel first (v11 unbind() first statement).
	if err := ValidateChannel(channel); err != nil {
		return err
	}
	// 2. then current password.
	if err := s.assertCurrentPassword(u, currentPassword); err != nil {
		return err
	}
	return s.store.ClearOwnContact(ctx, u.ID, channel)
}

// SendCode performs the v11 sendCode() flow: channel validation, then target
// format (and for email the host policy), then enqueue. It does no occupancy
// check and requires no password — occupancy is resolved only inside Bind's
// transfer (v10 send_msg/bindmsg semantics).
func (s *Service) SendCode(channel, target string) error {
	if err := ValidateChannel(channel); err != nil {
		return err
	}
	target = strings.Trim(target, phpTrimChars)

	switch channel {
	case ChannelPhone:
		if err := ValidatePhone(target); err != nil {
			return err
		}
	default: // ChannelEmail
		if err := ValidateEmail(target); err != nil {
			return err
		}
		if err := s.assertEmailHostAllowed(target); err != nil {
			return err
		}
	}
	return s.sender.EnqueueCode(channel, target)
}

// TransferContact moves value from its current holder (if any) to userID in one
// transaction, mirroring v11 UserBindService::transferContact. It clears every
// row holding value (with no id <> userID filter — even when the acting member
// already holds it, v11 clears then writes back) and then writes value to
// userID. If the second write fails the whole transaction rolls back and both
// parties are left unchanged; the column is validated before the store is
// touched.
func (s *Service) TransferContact(ctx context.Context, userID uint64, column, value string) error {
	if err := ValidateChannel(column); err != nil {
		return err
	}
	return s.store.RunInTx(ctx, func(tx Tx) error {
		if err := tx.ClearContact(column, value); err != nil {
			return err
		}
		return tx.SetContact(userID, column, value)
	})
}

// assertCurrentPassword mirrors v11 UserBindService::assertCurrentPassword: a
// fixed-window rate limit keyed by user id, then a password check that fails on
// an empty submitted password or a verifier miss.
func (s *Service) assertCurrentPassword(u User, password string) error {
	if err := s.limiter.Assert(pwdCheckDomain, strconv.FormatUint(u.ID, 10), PwdCheckRateMax, PwdCheckRateWindow); err != nil {
		return ErrTooManyRequests
	}
	if password == "" || !s.pwd.Verify(password, u.Password) {
		return ErrOldPasswordIncorrect
	}
	return nil
}

func (s *Service) assertEmailHostAllowed(email string) error {
	white, black := s.hosts()
	if !EmailHostAllowed(email, white, black) {
		return ErrEmailHostNotAllowed
	}
	return nil
}

// rejectVerifier is the nil-password-verifier fallback: rejects everything.
type rejectVerifier struct{}

func (rejectVerifier) Verify(_, _ string) bool { return false }

// noopLimiter is the nil-limiter fallback: never blocks.
type noopLimiter struct{}

func (noopLimiter) Assert(_, _ string, _, _ int) error { return nil }

// rejectCodes is the nil-code-verifier fallback: rejects every code.
type rejectCodes struct{}

func (rejectCodes) VerifyCode(_, _, _ string) error { return ErrSmsVerifyCodeInvalid }

// noopSender is the nil-code-sender fallback: enqueues nothing.
type noopSender struct{}

func (noopSender) EnqueueCode(_, _ string) error { return nil }
