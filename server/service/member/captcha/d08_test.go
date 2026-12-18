package captcha

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// TestD08 is the D08 domain acceptance entry for the front-end graphic captcha
// and captcha-wall pass token slice (docs/AGENTS.md requires a TestDxx entry;
// run with -run '^TestD08$'). It aggregates the two trace.tsv items owned by
// this slice:
//
//   - V07263 (GET /api/captcha): generate returns a captcha_id + PNG data URI,
//     the answer hash lands in the store, and a store outage is fail-closed
//     503 captcha_service_unavailable (never a 500).
//   - V07317 (POST /api/verify/check): verify issues a reusable pass token for
//     a correct answer (200), a wrong/expired code is 422 captcha_invalid, an
//     unknown type is 422 validation_failed, and a store outage during token
//     write is 503 (never a 500).
//
// Every subtest runs a real assertion so an empty or skipped run cannot
// masquerade as a pass.
func TestD08(t *testing.T) {
	t.Run("V07263/generate_id_image_and_stored_hash", TestGenerateReturnsIDAndImageAndStoresHash)
	t.Run("V07263/generate_store_down_503_not_500", TestGenerateStoreFailureIs503)
	t.Run("V07317/verify_correct_issues_reusable_token", TestIssueValidReusableToken)
	t.Run("V07317/verify_wrong_code_422", TestIssueWrongCode)
	t.Run("V07317/verify_expired_422", TestIssueExpired)
	t.Run("V07317/verify_unknown_type_422", TestIssueUnknownType)
	t.Run("V07317/verify_token_write_down_503_not_500", TestIssueTokenWriteFailureIs503)
	t.Run("V07263/verify_consumes_answer_once", TestVerifyOneTime)
}

// TestGenerateReturnsIDAndImageAndStoresHash is the V07263 positive case.
func TestGenerateReturnsIDAndImageAndStoresHash(t *testing.T) {
	st := NewMemoryStore()
	svc := newZeroService(st, defaultCfg())
	ch := mustGenerate(t, svc)

	if len(ch.CaptchaID) != 32 {
		t.Fatalf("captcha_id length = %d, want 32", len(ch.CaptchaID))
	}
	if !strings.HasPrefix(ch.Image, "data:image/png;base64,") {
		t.Fatalf("image missing data URI prefix: %q", ch.Image[:min(len(ch.Image), 24)])
	}
	if _, ok := st.Snapshot()[captchaKey(ch.CaptchaID)]; !ok {
		t.Fatalf("store missing %q", captchaKey(ch.CaptchaID))
	}
}

// TestGenerateStoreFailureIs503 is the V07263 fail-closed counter-example.
func TestGenerateStoreFailureIs503(t *testing.T) {
	svc := newZeroService(failingStore{err: errors.New("down")}, defaultCfg())
	if _, err := svc.Generate(context.Background()); !errors.Is(err, ErrCaptchaServiceUnavailable) {
		t.Fatalf("Generate(store down) = %v, want ErrCaptchaServiceUnavailable", err)
	}
}

// TestIssueTokenWriteFailureIs503 is the V07317 fail-closed counter-example:
// the challenge verifies but the token write fails, so the whole issue fails
// with 503 (not a bogus 200 or a 500).
func TestIssueTokenWriteFailureIs503(t *testing.T) {
	st := NewMemoryStore()
	svc := newZeroService(st, defaultCfg())
	ch := mustGenerate(t, svc)

	failing := newZeroService(setFailingStore{inner: st, err: errors.New("down")}, defaultCfg())
	if _, err := failing.Issue(context.Background(), TypeSearch, ch.CaptchaID, "1111"); !errors.Is(err, ErrCaptchaServiceUnavailable) {
		t.Fatalf("Issue(token write down) = %v, want ErrCaptchaServiceUnavailable", err)
	}
}
