// Package configschema defines the seven remaining D01 core config scopes
// (site/lang/template/mail/sms/ai/security) as *settings.Scope whitelists and
// provides the pure cross-field consistency validator Validate. It reuses
// settings.NewScope/Field/Type/MaxLen/Secret/Default for the whitelist, field
// shapes, secret masking and defaults, and adds the checks v11 runs inside
// ConfigService::updateValues() (app/common/service/ConfigService.php:3835-3961)
// that are beyond a single field's schema:
//
//   - lang consistency (assertLangConsistent): enabled non-empty, a
//     duplicate-free subset of the 9-language ceiling, default in ceiling and
//     enabled;
//   - site publish consistency (assertPublishConsistent + the structure half of
//     assertPublishGroupsValid): a submitted non-empty publish_groups value must
//     parse to at least one valid group, and publish_status on requires at least
//     one valid publish_groups entry;
//   - mail/sms/ai driver registration (assertMail/Sms/AiDriverRegistered);
//   - host-class SSRF guard (assertMailHostAllowed / assertAiEndpointAllowed's
//     static half): a literal loopback/private/link-local/reserved IP, a
//     non-canonical IP spelling, a zoned IPv6 literal, or a non-http(s) scheme
//     is rejected at save time; hostnames pass through (the send path
//     re-resolves and re-checks).
//
// This package is a standalone component: it does NOT hook into
// settings.Service.Update, does NOT assemble a settings.Definition, and does NOT
// touch shared registration, migrations or lock files — wiring the scopes and
// Validate into the config HTTP path is the integrator's job. Validate is a
// pure function (no network, no DNS, no store) and treats the patch as the
// complete intended scope state: keys absent from the patch fall back to their
// declared field defaults, so an incremental caller must merge the stored values
// into the patch before calling Validate.
package configschema

import (
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/settings"
)

// Sentinel errors returned by Validate. They carry the v11 machine-code names
// so the HTTP adapter can map them 1:1 (422):
//
//	ErrValidationFailed  -> validation_failed
//	ErrMailDriverInvalid -> mail_driver_invalid
//	ErrSmsDriverInvalid  -> sms_driver_invalid
//	ErrAiDriverInvalid   -> ai_driver_invalid
//	ErrMailHostBlocked   -> mail_host_blocked
//	ErrAiEndpointBlocked -> ai_endpoint_blocked
var (
	ErrValidationFailed  = errors.New("configschema: validation_failed")
	ErrMailDriverInvalid = errors.New("configschema: mail_driver_invalid")
	ErrSmsDriverInvalid  = errors.New("configschema: sms_driver_invalid")
	ErrAiDriverInvalid   = errors.New("configschema: ai_driver_invalid")
	ErrMailHostBlocked   = errors.New("configschema: mail_host_blocked")
	ErrAiEndpointBlocked = errors.New("configschema: ai_endpoint_blocked")
)

// Validate runs the cross-field consistency checks for one scope patch. It
// returns nil when the scope has no cross-field rules (including any scope this
// package does not define — unknown-scope rejection is settings.Service's job,
// not Validate's) or when every applicable rule passes. Field-level validation
// (types, lengths, enums, secrets) remains the settings.Service's concern; the
// two are composed by the integrator, in the same order v11 uses
// (assertFieldValid first, then the updateValues cross-field checks).
func Validate(scope string, patch map[string]any) error {
	var sc *settings.Scope
	switch scope {
	case "site":
		sc = SiteScope()
	case "lang":
		sc = LangScope()
	case "template":
		sc = TemplateScope()
	case "mail":
		sc = MailScope()
	case "sms":
		sc = SmsScope()
	case "ai":
		sc = AiScope()
	case "security":
		sc = SecurityScope()
	default:
		return nil
	}

	eff := effective(sc, patch)
	switch scope {
	case "lang":
		return validateLang(eff)
	case "site":
		return validatePublish(eff)
	case "mail":
		if err := validateMailDriver(eff); err != nil {
			return err
		}
		return validateMailHost(eff)
	case "sms":
		return validateSmsDriver(eff)
	case "ai":
		if err := validateAiDriver(eff); err != nil {
			return err
		}
		return validateAiEndpoints(eff)
	default:
		// template and security have no cross-field rules in this slice.
		return nil
	}
}

// effective merges patch over the scope's declared field defaults, producing
// the complete-scope view the cross-field checks judge. It returns the
// unmodified value (no type coercion beyond what the validators do themselves),
// so a caller that already holds the merged stored+submitted state can pass it
// straight through with the same result.
func effective(sc *settings.Scope, patch map[string]any) map[string]any {
	out := make(map[string]any, len(sc.Fields))
	for _, f := range sc.Fields {
		if v, ok := patch[f.Name]; ok {
			out[f.Name] = v
		} else {
			out[f.Name] = f.Default
		}
	}
	return out
}
