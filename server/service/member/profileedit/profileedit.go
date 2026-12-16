// Package profileedit implements the D08 「前台资料修改」 slice: the v11
// UserProfileService::updateProfile / ::summary halves
// (app/common/service/UserProfileService.php) that power
// PUT /api/user/profile and the GET /api/auth/me extension fields.
//
// updateProfile owns exactly the rules v11 enforces on the profile-write
// endpoint:
//
//   - the only accepted top-level keys are nick_name / qq / email / phone /
//     question / answer (密保问答); any unknown key is validation_failed (422);
//   - every submitted value is format-validated (nickname ≤ 30 runes and no
//     invisible/control chars, qq = 5-15 digits, phone = 5-20 digits, email =
//     a structurally valid address ≤ 120 runes, security question/answer =
//     non-empty ≤ 255 runes with no invisible/control chars); an empty string
//     clears the field;
//   - only the submitted fields are written (partial update); the login `name`
//     is never touched.
//
// Unlike registration, updateProfile performs NO email/phone uniqueness check:
// v11 deliberately allows duplicates here — the user table only carries
// non-unique idx_email / idx_phone, and UserProfileService's class doc records
// "nick_name/qq/email/phone 均不做唯一性校验，允许多个账号重复". The
// user_email_duplicate / user_phone_duplicate codes belong to the registration
// slice (server/service/member/registration) only; this package never raises
// them.
//
// summary aggregates the member's current info for GET /api/auth/me: primary
// group + effective groups (id/name), vip_end_at, points, invite_code and the
// read-only portrait/portrait_thumb columns. Group membership is resolved
// through the injected Access source (v11 UserAccessService::effectiveGroupIds
// / ::primaryGroupId) and group names through the injected GroupNames source;
// no database, cache or network is touched by this package.
//
// The slice is self-contained: persistence goes through the injected Store
// (a GORM adapter in production, MemoryStore in tests). The HTTP 422 mapping,
// the updated_at stamping and the Auth/UserAccess/GORM wiring are the
// integrator's concern (待联调).
package profileedit

import "errors"

// Accepted top-level keys of PUT /api/user/profile (v11 UserProfileService::
// PROFILE_ALLOWED_KEYS). 密保问答 is the question + answer pair.
const (
	KeyNickName = "nick_name"
	KeyQQ       = "qq"
	KeyEmail    = "email"
	KeyPhone    = "phone"
	KeyQuestion = "question"
	KeyAnswer   = "answer"
)

// Column/format bounds mirroring v11 UserProfileService and the user-table
// column limits (database/migrations/20260910000008_create_user_tables.php).
const (
	NickNameMaxLength   = 30
	EmailMaxLength      = 120
	SecurityQAMaxLength = 255

	QQMinDigits    = 5
	QQMaxDigits    = 15
	PhoneMinDigits = 5
	PhoneMaxDigits = 20
)

// CodeValidationFailed is the 422 machine code for this package's errors
// (v11 ErrorCode::ValidationFailed).
const CodeValidationFailed = "validation_failed"

// ErrValidationFailed is returned for unknown keys and format violations.
var ErrValidationFailed = errors.New("profileedit: validation_failed")

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and HTTP
// adapters.
func Code(err error) string {
	if errors.Is(err, ErrValidationFailed) {
		return CodeValidationFailed
	}
	return ""
}
