package captcha

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	svccaptcha "github.com/flipped-aurora/gin-vue-admin/server/service/member/captcha"
)

// TestD08 is the D08 domain acceptance entry for the front-end graphic captcha
// HTTP slice (docs/AGENTS.md requires a TestDxx entry; run with -run
// '^TestD08$'). It aggregates the two trace.tsv items owned by this slice:
//
//   - V07263 (GET /api/captcha): a generate returns a captcha_id + PNG data URI
//     and the answer hash lands in the store; a store outage is fail-closed 503
//     captcha_service_unavailable (never a 500).
//   - V07317 (POST /api/verify/check): the immediately-following verify of the
//     generated code issues a reusable pass token (200), a wrong code is 422
//     captcha_invalid and issues no token, an unknown type is 422
//     validation_failed, and a store outage during token write is 503 (never a
//     500 or a bogus 200).
//
// Every subtest performs a real HTTP request through the gin router and asserts
// the v11 status/envelope contract, so an empty or skipped run cannot
// masquerade as a pass.
func TestD08(t *testing.T) {
	t.Run("V07263/generate_id_image_and_stored_hash", testD08Generate)
	t.Run("V07263/generate_store_down_503_not_500", testD08GenerateStoreDown)
	t.Run("V07317/verify_correct_issues_reusable_token", testD08VerifyCorrect)
	t.Run("V07317/verify_wrong_code_422_no_token", testD08VerifyWrongCode)
	t.Run("V07317/verify_unknown_type_422", testD08VerifyUnknownType)
	t.Run("V07317/verify_token_write_down_503_not_500", testD08VerifyTokenWriteDown)
}

// testD08Generate covers V07263: 200 with a 32-char captcha_id + a valid PNG
// data URI, and the answer hash stored under captcha:<id>.
func testD08Generate(t *testing.T) {
	mem := svccaptcha.NewMemoryStore()
	r := newTestRouter(newService(mem))

	w := doJSON(t, r, http.MethodGet, CaptchaPath, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w)
	if env["status"] != "ok" {
		t.Fatalf("status field = %v, want ok", env["status"])
	}
	data := env["data"].(map[string]any)
	id := data["captcha_id"].(string)
	if len(id) != 32 {
		t.Fatalf("captcha_id length = %d, want 32", len(id))
	}
	img := data["image"].(string)
	if !strings.HasPrefix(img, "data:image/png;base64,") {
		t.Fatalf("image missing data URI prefix: %q", img[:min(len(img), 32)])
	}
	if _, ok := mem.Snapshot()["captcha:"+id]; !ok {
		t.Fatalf("store missing answer key captcha:%s; keys=%v", id, mem.Snapshot())
	}
}

// testD08GenerateStoreDown covers the V07263 fail-closed counter-example: a
// Valkey outage maps to 503 captcha_service_unavailable, never a 500.
func testD08GenerateStoreDown(t *testing.T) {
	r := newTestRouter(newService(failingStore{err: errors.New("down")}))

	w := doJSON(t, r, http.MethodGet, CaptchaPath, "")
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body=%s)", w.Code, w.Body.String())
	}
	if decodeEnvelope(t, w)["error"] != "captcha_service_unavailable" {
		t.Fatalf("error = %v, want captcha_service_unavailable", decodeEnvelope(t, w)["error"])
	}
}

// testD08VerifyCorrect covers the V07317 positive case: generate then
// immediately verify hits and issues a 64-hex reusable pass token.
func testD08VerifyCorrect(t *testing.T) {
	mem := svccaptcha.NewMemoryStore()
	r := newTestRouter(newService(mem))

	id := generateCaptcha(t, r)
	w := verifyRequest(t, r, `{"type":"search","captcha_id":"`+id+`","captcha_code":"1111"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body=%s)", w.Code, w.Body.String())
	}
	data := decodeEnvelope(t, w)["data"].(map[string]any)
	tok, _ := data["token"].(string)
	if len(tok) != 64 {
		t.Fatalf("token length = %d, want 64", len(tok))
	}
	if data["expires_in"] != float64(300) {
		t.Fatalf("expires_in = %v, want 300", data["expires_in"])
	}
}

// testD08VerifyWrongCode covers the V07317 counter-example: a wrong code is 422
// captcha_invalid and issues no pass token.
func testD08VerifyWrongCode(t *testing.T) {
	mem := svccaptcha.NewMemoryStore()
	r := newTestRouter(newService(mem))

	id := generateCaptcha(t, r)
	w := verifyRequest(t, r, `{"type":"search","captcha_id":"`+id+`","captcha_code":"9999"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body=%s)", w.Code, w.Body.String())
	}
	if decodeEnvelope(t, w)["error"] != "captcha_invalid" {
		t.Fatalf("error = %v, want captcha_invalid", decodeEnvelope(t, w)["error"])
	}
	for k := range mem.Snapshot() {
		if strings.HasPrefix(k, "verify:pass:") {
			t.Fatalf("wrong code issued a pass token: %s", k)
		}
	}
}

// testD08VerifyUnknownType covers the V07317 shape rule: an unknown type is 422
// validation_failed (VerifyCheckValidate in:search,ai_chat,show).
func testD08VerifyUnknownType(t *testing.T) {
	r := newTestRouter(newService(svccaptcha.NewMemoryStore()))

	w := verifyRequest(t, r, `{"type":"bogus","captcha_id":"`+strings.Repeat("0", 32)+`","captcha_code":"1111"}`)
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body=%s)", w.Code, w.Body.String())
	}
	if decodeEnvelope(t, w)["error"] != "validation_failed" {
		t.Fatalf("error = %v, want validation_failed", decodeEnvelope(t, w)["error"])
	}
}

// testD08VerifyTokenWriteDown covers the V07317 fail-closed counter-example:
// the challenge verifies but the token write fails, so the whole issue fails
// with 503 (never a bogus 200 or a 500).
func testD08VerifyTokenWriteDown(t *testing.T) {
	mem := svccaptcha.NewMemoryStore()
	gen := newTestRouter(newService(mem))
	id := generateCaptcha(t, gen)

	boom := errors.New("down")
	failing := newTestRouter(newService(setFailingStore{inner: mem, err: boom}))
	w := verifyRequest(t, failing, `{"type":"search","captcha_id":"`+id+`","captcha_code":"1111"}`)
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503 (body=%s)", w.Code, w.Body.String())
	}
	if decodeEnvelope(t, w)["error"] != "captcha_service_unavailable" {
		t.Fatalf("error = %v, want captcha_service_unavailable", decodeEnvelope(t, w)["error"])
	}
}
