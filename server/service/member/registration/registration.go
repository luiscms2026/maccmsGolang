// Package registration implements the D08 「注册开关、审核状态和字段校验」
// slice of the member registration path (v11 UserAuthService::register,
// app/common/service/UserAuthService.php:300, plus the controller-level name
// shape rule at app/api/controller/Auth.php:77).
//
// It owns exactly the decisions that gate a station account-password
// registration and decide the new account's initial review state:
//
//   - 注册开关: config.user.status && config.user.reg_open must both be true,
//     else user_registration_disabled (v11 requires both keys, semantics
//     overlap but both are checked).
//   - 字段校验: name shape (regex ^[A-Za-z0-9_\x{4e00}-\x{9fa5}-]+$, rune
//     length 3-30), the word filter (case-insensitive substring over
//     config.user.filter_words), the password policy (8-72 bytes, at least one
//     letter and one digit), the optional graphic captcha (reg_verify), the
//     optional phone/email code (reg_phone_sms / reg_email_sms, mutually
//     exclusive, phone wins), the email host allow/deny lists and the per-IP
//     daily registration cap (reg_num).
//   - 审核状态: config.user.reg_status decides the stored status — true stores
//     status=1 (immediately usable), false stores status=0 (待激活) and the
//     result is reported pending without issuing a token.
//
// It is a self-contained slice: the only I/O goes through the injected Store
// (a GORM adapter in production, MemoryStore in tests) and the injected
// Captcha/SmsVerifier/MailVerifier/PasswordHasher. It performs no token
// issuing, invite resolution/rewarding, points granting, notification, hook
// dispatch or access-log writes — those are separate slices (auth, invite,
// points, notify) and are deliberately out of scope here. The strict_rate_limit
// Valkey fixed-window limiter (a v11-extra shared with login) is likewise out
// of scope: it belongs to the auth rate-limit slice, not the registration
// gate/validation slice.
package registration

import "errors"

// Account status values of a member (v11 user.status, tinyint unsigned).
// They match the values used by the sibling member slices.
const (
	StatusPending uint8 = 0 // 待激活
	StatusActive  uint8 = 1 // 正常
	StatusBanned  uint8 = 2 // 封禁
)

// Name shape bounds mirroring v11 Auth::register (app/api/controller/Auth.php:77):
// name must be 3-30 runes drawn from [A-Za-z0-9_-\x{4e00}-\x{9fa5}].
const (
	NameMinLen = 3
	NameMaxLen = 30
)

// Password policy bounds mirroring v11 PasswordPolicy (app/common/util/PasswordPolicy.php):
// 8-72 bytes (bcrypt truncates at 72), with at least one ASCII letter and one ASCII digit.
const (
	PasswordMinLen = 8
	PasswordMaxLen = 72
)

// Machine codes carried by this package's errors. They match the v11 ErrorCode
// strings (reference/raw/errors.tsv) so the HTTP adapter can map them 1:1.
const (
	CodeRegistrationDisabled         = "user_registration_disabled"
	CodeUserNameDuplicate            = "user_name_duplicate"
	CodeWordFilterRejected           = "word_filter_rejected"
	CodePasswordTooWeak              = "password_too_weak"
	CodeRegisterIpDailyLimitExceeded = "user_register_ip_daily_limit_exceeded"
	CodeCaptchaInvalid               = "captcha_invalid"
	CodeCaptchaServiceUnavailable    = "captcha_service_unavailable"
	CodeValidationFailed             = "validation_failed"
	CodePhoneDuplicate               = "user_phone_duplicate"
	CodeEmailDuplicate               = "user_email_duplicate"
	CodeSmsVerifyCodeInvalid         = "sms_verify_code_invalid"
	CodeMailVerifyCodeInvalid        = "mail_verify_code_invalid"
	CodeEmailHostNotAllowed          = "email_host_not_allowed"
)

// Sentinel errors. They are returned directly (unwrapped) so callers can use
// errors.Is; Code maps them back to their v11 machine codes.
var (
	ErrRegistrationDisabled         = errors.New("registration: user_registration_disabled")
	ErrUserNameDuplicate            = errors.New("registration: user_name_duplicate")
	ErrWordFilterRejected           = errors.New("registration: word_filter_rejected")
	ErrPasswordTooWeak              = errors.New("registration: password_too_weak")
	ErrRegisterIpDailyLimitExceeded = errors.New("registration: user_register_ip_daily_limit_exceeded")
	ErrCaptchaInvalid               = errors.New("registration: captcha_invalid")
	ErrCaptchaServiceUnavailable    = errors.New("registration: captcha_service_unavailable")
	ErrValidationFailed             = errors.New("registration: validation_failed")
	ErrPhoneDuplicate               = errors.New("registration: user_phone_duplicate")
	ErrEmailDuplicate               = errors.New("registration: user_email_duplicate")
	ErrSmsVerifyCodeInvalid         = errors.New("registration: sms_verify_code_invalid")
	ErrMailVerifyCodeInvalid        = errors.New("registration: mail_verify_code_invalid")
	ErrEmailHostNotAllowed          = errors.New("registration: email_host_not_allowed")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrRegistrationDisabled):
		return CodeRegistrationDisabled
	case errors.Is(err, ErrUserNameDuplicate):
		return CodeUserNameDuplicate
	case errors.Is(err, ErrWordFilterRejected):
		return CodeWordFilterRejected
	case errors.Is(err, ErrPasswordTooWeak):
		return CodePasswordTooWeak
	case errors.Is(err, ErrRegisterIpDailyLimitExceeded):
		return CodeRegisterIpDailyLimitExceeded
	case errors.Is(err, ErrCaptchaInvalid):
		return CodeCaptchaInvalid
	case errors.Is(err, ErrCaptchaServiceUnavailable):
		return CodeCaptchaServiceUnavailable
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrPhoneDuplicate):
		return CodePhoneDuplicate
	case errors.Is(err, ErrEmailDuplicate):
		return CodeEmailDuplicate
	case errors.Is(err, ErrSmsVerifyCodeInvalid):
		return CodeSmsVerifyCodeInvalid
	case errors.Is(err, ErrMailVerifyCodeInvalid):
		return CodeMailVerifyCodeInvalid
	case errors.Is(err, ErrEmailHostNotAllowed):
		return CodeEmailHostNotAllowed
	default:
		return ""
	}
}

// Config is the resolved `user` scope for one register request, read fresh per
// call (mirroring ConfigService::get('user')). The zero value has Status=false
// and RegOpen=false, so a nil provider never lets a registration through.
type Config struct {
	// Status is user.status: the member-module switch.
	Status bool
	// RegOpen is user.reg_open: the registration switch. Both Status and
	// RegOpen must be true (v11 checks both).
	RegOpen bool
	// RegStatus is user.reg_status: true stores status=1 (immediately usable),
	// false stores status=0 (待激活, reported pending).
	RegStatus bool
	// RegVerify is user.reg_verify: when true the captcha_id/captcha_code pair
	// must verify.
	RegVerify bool
	// RegPhoneSms is user.reg_phone_sms: when true phone+sms_code are required.
	// It wins over RegEmailSms (v11 elseif).
	RegPhoneSms bool
	// RegEmailSms is user.reg_email_sms: when true (and RegPhoneSms is false)
	// email+mail_code are required.
	RegEmailSms bool
	// RegNum is user.reg_num: the per-IP daily registration cap. 0 = unlimited.
	RegNum int
	// FilterWords is user.filter_words: any non-empty word that is a
	// case-insensitive substring of the name rejects it.
	FilterWords []string
	// EmailWhiteHosts / EmailBlackHosts are user.email_white_hosts /
	// user.email_black_hosts: exact, case-sensitive domain lists.
	EmailWhiteHosts []string
	EmailBlackHosts []string
}

// Request is the already-parsed register body. Invite code / uid are absent:
// invite resolution is a separate slice (server/service/member/invite).
type Request struct {
	Name        string
	Password    string
	IP          string
	CaptchaID   string
	CaptchaCode string
	Phone       string
	SmsCode     string
	Email       string
	MailCode    string
}

// User is the member row produced by a successful registration. Password is
// the already-hashed form (v11 password_hash(PASSWORD_DEFAULT), i.e. bcrypt);
// the pure package injects the hasher, the production adapter provides bcrypt.
type User struct {
	ID        uint32
	Name      string
	Password  string
	Status    uint8
	Phone     string
	Email     string
	RegIP     string
	CreatedAt string
	UpdatedAt string
}

// Result is the outcome of a successful registration. Pending reports the
// review-status branch: true means the account was created with status=0 and
// no token may be issued (v11 {pending:true}); false means status=1 and the
// caller (auth slice) may issue a token.
type Result struct {
	UserID  uint32
	Status  uint8
	Pending bool
}

// Captcha is the injected graphic-captcha verifier (v11 CaptchaService::verify).
// A non-nil error means the captcha backend is unavailable, mapped to
// ErrCaptchaServiceUnavailable; ok=false means a wrong/missing answer, mapped
// to ErrCaptchaInvalid.
type Captcha interface {
	Verify(id, code string) (bool, error)
}

// SmsVerifier verifies a registration SMS code (v11 SmsService::verifyCode,
// scene=register). false maps to ErrSmsVerifyCodeInvalid. v11 has no
// "service unavailable" path here (it reads the msg table), so the interface
// only reports success/failure.
type SmsVerifier interface {
	VerifyCode(phone, code string) bool
}

// MailVerifier verifies a registration mail code (v11 MailService::verifyCode,
// scene=register). false maps to ErrMailVerifyCodeInvalid.
type MailVerifier interface {
	VerifyCode(email, code string) bool
}

// PasswordHasher produces the stored password hash (v11
// password_hash($password, PASSWORD_DEFAULT), i.e. bcrypt). The pure package
// ships a deterministic test/dev hasher; the production GORM adapter MUST
// inject a bcrypt hasher.
type PasswordHasher interface {
	Hash(password string) string
}

// ConfigProvider returns the resolved `user` config for one request, mirroring
// ConfigService::get('user') read fresh per call. A nil provider yields the
// zero Config (disabled).
type ConfigProvider func() Config
