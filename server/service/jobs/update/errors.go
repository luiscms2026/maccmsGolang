// Package update implements the D16 "隔离更新制品" slice: the official security
// update protocol's check and task services (v11 issue #1731/#1732/#1733,
// domains/16-jobs.md §A「官方安全更新」).
//
// It mirrors v11 app/common/service/update/* (UpdateCheckService, the
// UpdateAdminService.check/status core, UpdateTaskService, UpdateStateService,
// UpdateAuditService, UpdateManifestVerifier, TrustRootLoader, ProtocolCodec).
// The package is self-contained and never reaches the network in tests: the
// manifest fetcher is an interface (a production adapter plus a synthetic
// double), the trust root is loaded from a pinned synthetic envelope, and every
// signature is an RSA-SHA256 verification over bytes supplied by the caller.
// Production wiring (real trust-root resource, real config check_url, real
// Valkey cache) is the integrator's concern and is deliberately not performed
// here — this package only exposes the services and a Migrations() slice.
package update

import (
	"errors"
	"fmt"
)

// Machine codes carried by this package (v11 UpdateErrorCode, frozen in
// docs/contracts/update-protocol.md §14.1). They are the only strings exposed
// to clients; human text is rendered by the UI layer per locale.
const (
	CodeUnreachable          = "update_unreachable"
	CodeInvalidResponse      = "update_invalid_response"
	CodeBlocked              = "update_blocked"
	CodeSchemaUnsupported    = "update_schema_unsupported"
	CodeEnvelopeInvalid      = "update_envelope_invalid"
	CodeSignatureInvalid     = "update_signature_invalid"
	CodeSignatureUnknownKey  = "update_signature_unknown_key"
	CodeSignatureRevoked     = "update_signature_revoked"
	CodeSignatureExpired     = "update_signature_expired"
	CodeManifestInvalid      = "update_manifest_invalid"
	CodeManifestTooLarge     = "update_manifest_too_large"
	CodeManifestExpired      = "update_manifest_expired"
	CodeManifestNotYetValid  = "update_manifest_not_yet_valid"
	CodeManifestReplayed     = "update_manifest_replayed"
	CodeChannelMismatch      = "update_channel_mismatch"
	CodeClockSkew            = "update_clock_skew"
	CodeTrustUnavailable     = "update_trust_unavailable"
	CodeTrustInvalid         = "update_trust_invalid"
	CodeTrustReplayed        = "update_trust_replayed"
	CodeSourceNotOfficial    = "update_source_not_official"
	CodeArtifactHashMismatch = "update_artifact_hash_mismatch"
	CodeArtifactSizeMismatch = "update_artifact_size_mismatch"
	CodeArtifactTooLarge     = "update_artifact_too_large"
	CodeRuntimeIncompatible  = "update_runtime_incompatible"
	CodeCompatConflict       = "update_compat_conflict"
	CodeVersionNotSupported  = "update_version_not_supported"
	CodeRateLimited          = "update_rate_limited"
	CodeBusy                 = "update_busy"
	CodeInvalidTransition    = "update_invalid_transition"
	CodeNotAuthorized        = "update_not_authorized"
	CodeCancelled            = "update_cancelled"
	CodeInstallFailed        = "update_install_failed"
	CodeRollbackRequired     = "update_rollback_required"
	CodeExecutorTimeout      = "update_executor_timeout"
)

// VerificationError is the package's rejection type (v11
// UpdateVerificationException). It carries only a machine code and a public
// locating detail — never a signature, key, manifest body or upstream response
// body (协议 §14.2: those must not reach logs or responses).
type VerificationError struct {
	Code   string
	Detail string
}

func (e *VerificationError) Error() string {
	if e == nil {
		return ""
	}
	if e.Detail == "" {
		return e.Code
	}
	return e.Code + ": " + e.Detail
}

// Is lets errors.Is match on the machine code alone (so a caller can test
// errors.Is(err, &VerificationError{Code: CodeSignatureInvalid}) regardless of
// the detail string).
func (e *VerificationError) Is(target error) bool {
	t, ok := target.(*VerificationError)
	if !ok || t == nil {
		return false
	}
	return e.Code == t.Code
}

// verr builds a VerificationError with the given detail.
func verr(code, detail string) *VerificationError {
	return &VerificationError{Code: code, Detail: detail}
}

// verrf builds a VerificationError with a formatted detail.
func verrf(code, format string, args ...any) *VerificationError {
	return &VerificationError{Code: code, Detail: fmt.Sprintf(format, args...)}
}

// Code returns the machine code of err, or "" when err is not one of this
// package's errors. It is the cheap assertion hook for tests and adapters.
func Code(err error) string {
	if err == nil {
		return ""
	}
	var v *VerificationError
	if errors.As(err, &v) {
		return v.Code
	}
	return ""
}

// AsVerification returns the underlying VerificationError if err carries one.
func AsVerification(err error) (*VerificationError, bool) {
	var v *VerificationError
	if errors.As(err, &v) {
		return v, true
	}
	return nil, false
}
