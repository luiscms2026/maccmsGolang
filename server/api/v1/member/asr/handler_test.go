package asr

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/budget"
	memberasr "github.com/flipped-aurora/gin-vue-admin/server/service/ai/memberasr"
	"github.com/gin-gonic/gin"
)

// --- synthetic test doubles (no DB / cache / network / model call) ---

// fakeService records the Transcribe call and returns a configured result.
type fakeService struct {
	out memberasr.AsrResult
	err error

	gotUserID int64
	gotAudio  []byte
	gotLang   *string
	gotDur    *float64
}

func (f *fakeService) Transcribe(_ context.Context, userID int64, audio []byte, language *string, duration *float64) (memberasr.AsrResult, error) {
	f.gotUserID = userID
	f.gotAudio = audio
	f.gotLang = language
	f.gotDur = duration
	return f.out, f.err
}

// fakeResolver is the injectable bearer-auth resolver for the adapter.
type fakeResolver struct {
	uid uint32
	ok  bool
}

func (f *fakeResolver) ResolveUser(*gin.Context) (uint32, bool) { return f.uid, f.ok }

// --- real-service test doubles ---

// fakeQuota emulates the member-quota adapter with a naive refund (refund-once
// is the real adapter's job; here we only assert the charge/refund calls).
type fakeQuota struct {
	charged []int64
	refunds []int64
}

func (f *fakeQuota) Charge(_ context.Context, userID int64, _ string) (int64, error) {
	f.charged = append(f.charged, userID)
	return int64(len(f.charged)), nil
}
func (f *fakeQuota) Refund(_ context.Context, ledgerID int64) (bool, error) {
	f.refunds = append(f.refunds, ledgerID)
	return true, nil
}

// fakeClient records the outbound call and returns a configured result.
type fakeClient struct {
	text  string
	err   error
	calls []memberasr.TranscribeInput
}

func (c *fakeClient) Transcribe(_ context.Context, in memberasr.TranscribeInput) (string, error) {
	c.calls = append(c.calls, in)
	return c.text, c.err
}

// spyBudget wraps a BudgetGuard and counts RecordSpend calls so the test can
// assert the spend side-effect (issue #2009: only a successful transcription
// records spend; an upstream failure refunds the quota without recording any).
type spyBudget struct {
	inner      memberasr.BudgetGuard
	spendCalls int
}

func (s *spyBudget) HasSpendBudgetRemaining(ctx context.Context, scope string) (bool, error) {
	return s.inner.HasSpendBudgetRemaining(ctx, scope)
}
func (s *spyBudget) AssertDailyCallBudget(ctx context.Context, scope string) error {
	return s.inner.AssertDailyCallBudget(ctx, scope)
}
func (s *spyBudget) RecordSpend(ctx context.Context, scope string, costCents int) error {
	s.spendCalls++
	return s.inner.RecordSpend(ctx, scope, costCents)
}

// --- helpers ---

func wavBytes() []byte {
	b := make([]byte, 44)
	copy(b[0:4], "RIFF")
	binary.LittleEndian.PutUint32(b[4:8], 36)
	copy(b[8:12], "WAVE")
	copy(b[12:16], "fmt ")
	return b
}

func testCfg() memberasr.Config {
	return memberasr.Config{
		ASREndpoint:   "https://asr.internal.example",
		ASRSecret:     "secret",
		ASRModel:      "whisper-1",
		ASRMaxBytes:   1024 * 1024,
		ASRMaxSeconds: 60,
		ASRCostCents:  0,
	}
}

// newTestRouter builds a gin engine with the adapter mounted on /api and the
// given service + resolver.
func newTestRouter(svc Service, users UserResolver) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), NewApi(svc, users))
	return r
}

// asrRequest is a multipart request shape: an optional `file` part plus any
// number of form value fields (each key may repeat).
type asrRequest struct {
	files    []asrFile // multiple `file` parts (for the repeated-file 422 case)
	file     []byte    // single `file` part (nil means no `file` part)
	filename string
	fields   map[string][]string
}

type asrFile struct {
	data []byte
	name string
}

// doASR issues a multipart/form-data POST to path with the given parts.
func doASR(t *testing.T, r http.Handler, path string, req asrRequest) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for key, vals := range req.fields {
		for _, v := range vals {
			fw, err := mw.CreateFormField(key)
			if err != nil {
				t.Fatalf("CreateFormField(%q): %v", key, err)
			}
			if _, err := fw.Write([]byte(v)); err != nil {
				t.Fatalf("write field %q: %v", key, err)
			}
		}
	}
	if req.file != nil {
		fw, err := mw.CreateFormFile("file", req.filename)
		if err != nil {
			t.Fatalf("CreateFormFile: %v", err)
		}
		if _, err := fw.Write(req.file); err != nil {
			t.Fatalf("write file part: %v", err)
		}
	}
	for _, f := range req.files {
		fw, err := mw.CreateFormFile("file", f.name)
		if err != nil {
			t.Fatalf("CreateFormFile: %v", err)
		}
		if _, err := fw.Write(f.data); err != nil {
			t.Fatalf("write file part: %v", err)
		}
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("close multipart: %v", err)
	}
	httpReq := httptest.NewRequest(http.MethodPost, path, &buf)
	httpReq.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httpReq)
	return rec
}

// doRaw issues a request with an explicit content type (or none) and body.
func doRaw(t *testing.T, r http.Handler, method, path, contentType, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func decodeEnvelope(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v\nbody=%q", err, w.Body.String())
	}
	return out
}

// --- D14 domain acceptance entry (V30501) ---

// TestD14 is the D14 domain acceptance entry for the member voice-transcription
// HTTP slice (docs/AGENTS.md requires a TestDxx entry; run with -run
// '^TestD14$'). It aggregates the trace.tsv V30501 contract (POST
// /api/ai/voice/transcriptions, 200/401/422/429/502/503): the auth gate, the
// controller-level multipart shape validation, the service error mapping, and
// the real-service end-to-end success / unconfigured / upstream-failure
// refund paths.
func TestD14(t *testing.T) {
	t.Run("V30501/unauthenticated_401", testV30501Unauthenticated)
	t.Run("V30501/success_passthrough", testV30501SuccessPassthrough)
	t.Run("V30501/unknown_form_field_422", testV30501UnknownFormField)
	t.Run("V30501/bad_duration_422", testV30501BadDuration)
	t.Run("V30501/duplicate_file_422", testV30501DuplicateFile)
	t.Run("V30501/service_error_mapping", testV30501ServiceErrorMapping)
	t.Run("V30501/end_to_end_success", testV30501EndToEndSuccess)
	t.Run("V30501/end_to_end_unconfigured_503", testV30501EndToEndUnconfigured)
	t.Run("V30501/end_to_end_upstream_failure_502_refund", testV30501EndToEndUpstreamFailure)
	t.Run("V30501/end_to_end_busy_429", testV30501EndToEndBusy)
}

func testV30501Unauthenticated(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, &fakeResolver{ok: false})

	w := doASR(t, r, AsrPath, asrRequest{file: wavBytes(), filename: "a.wav"})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401, body=%s", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w)
	if env["error"] != codeUnauthenticated {
		t.Fatalf("error = %v, want unauthenticated", env["error"])
	}
	if svc.gotUserID != 0 {
		t.Fatalf("service called despite missing auth (userID=%d)", svc.gotUserID)
	}
}

func testV30501SuccessPassthrough(t *testing.T) {
	svc := &fakeService{out: memberasr.AsrResult{Text: "你好世界"}}
	r := newTestRouter(svc, &fakeResolver{uid: 42, ok: true})

	w := doASR(t, r, AsrPath, asrRequest{
		file:     wavBytes(),
		filename: "a.wav",
		fields:   map[string][]string{"language": {"zh-Hans"}, "duration": {"12.5"}},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w)
	if env["status"] != "ok" {
		t.Fatalf("status field = %v, want ok", env["status"])
	}
	if env["data"].(map[string]any)["text"] != "你好世界" {
		t.Fatalf("data = %v, want text=你好世界", env["data"])
	}
	// The resolved member id, raw audio and parsed language/duration must be
	// passed through to the service (not a guest 0, not empty).
	if svc.gotUserID != 42 {
		t.Fatalf("userID = %d, want 42", svc.gotUserID)
	}
	if !bytes.Equal(svc.gotAudio, wavBytes()) {
		t.Fatalf("audio mismatch: got %d bytes, want %d", len(svc.gotAudio), len(wavBytes()))
	}
	if svc.gotLang == nil || *svc.gotLang != "zh-Hans" {
		t.Fatalf("language = %v, want zh-Hans", svc.gotLang)
	}
	if svc.gotDur == nil || *svc.gotDur != 12.5 {
		t.Fatalf("duration = %v, want 12.5", svc.gotDur)
	}
	if tid := w.Header().Get("X-Trace-Id"); !traceIDRe.MatchString(tid) {
		t.Fatalf("X-Trace-Id = %q, want a 32-hex id", tid)
	}
}

func testV30501UnknownFormField(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, &fakeResolver{uid: 42, ok: true})

	for _, field := range []string{"prompt", "mid", "x"} {
		w := doASR(t, r, AsrPath, asrRequest{
			file:     wavBytes(),
			filename: "a.wav",
			fields:   map[string][]string{field: {"1"}},
		})
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("field %q status = %d, want 422", field, w.Code)
		}
		if decodeEnvelope(t, w)["error"] != codeValidationFailed {
			t.Fatalf("field %q error = %v, want validation_failed", field, decodeEnvelope(t, w)["error"])
		}
	}
	if svc.gotUserID != 0 {
		t.Fatalf("service called despite unknown form field (userID=%d)", svc.gotUserID)
	}
}

func testV30501BadDuration(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, &fakeResolver{uid: 42, ok: true})

	// NaN/Inf/hex-float must be rejected at the controller: Go's
	// strconv.ParseFloat would otherwise accept them, and a NaN slips through
	// the service's `duration <= 0 || duration > max` range check.
	bad := []string{"abc", "", "12.5.5", "NaN", "Inf", "+Inf", "-Inf", "Infinity", "0x1p2", "0x1A", "0b101", " 12.5"}
	for _, v := range bad {
		w := doASR(t, r, AsrPath, asrRequest{
			file:     wavBytes(),
			filename: "a.wav",
			fields:   map[string][]string{"duration": {v}},
		})
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("duration %q status = %d, want 422", v, w.Code)
		}
		if decodeEnvelope(t, w)["error"] != codeValidationFailed {
			t.Fatalf("duration %q error = %v, want validation_failed", v, decodeEnvelope(t, w)["error"])
		}
	}
	if svc.gotUserID != 0 {
		t.Fatalf("service called despite bad duration (userID=%d)", svc.gotUserID)
	}
}

func testV30501DuplicateFile(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, &fakeResolver{uid: 42, ok: true})

	w := doASR(t, r, AsrPath, asrRequest{
		files: []asrFile{{data: wavBytes(), name: "a.wav"}, {data: wavBytes(), name: "b.wav"}},
	})
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (repeated `file` part not a single UploadedFile)", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeValidationFailed {
		t.Fatalf("error = %v, want validation_failed", decodeEnvelope(t, w)["error"])
	}
	if svc.gotUserID != 0 {
		t.Fatalf("service called despite repeated file part (userID=%d)", svc.gotUserID)
	}
}

func testV30501ServiceErrorMapping(t *testing.T) {
	cases := []struct {
		err    error
		status int
		code   string
		msg    string
	}{
		{memberasr.ErrValidation, http.StatusUnprocessableEntity, memberasr.CodeValidationFailed, "参数校验失败"},
		{memberasr.ErrUnavailable, http.StatusServiceUnavailable, memberasr.CodeUnavailable, "语音转写暂不可用"},
		{memberasr.ErrBusy, http.StatusTooManyRequests, memberasr.CodeBusy, "语音转写并发已达上限，请稍后再试"},
		{memberasr.ErrFailed, http.StatusBadGateway, memberasr.CodeFailed, "语音转写失败，请稍后再试"},
		{memberasr.ErrDailyQuotaExceeded, http.StatusTooManyRequests, memberasr.CodeDailyQuotaExceeded, "该 AI 功能今日调用次数已达配额上限，请明天再试或联系管理员提高配额"},
		{memberasr.ErrMemberQuotaExceeded, http.StatusTooManyRequests, memberasr.CodeMemberQuotaExceeded, "今日 AI 用量已用完，请明天再试"},
		{memberasr.ErrDependencyUnavailable, http.StatusServiceUnavailable, memberasr.CodeDependencyUnavailable, "依赖服务暂时不可用，请稍后重试"},
	}
	for _, tc := range cases {
		svc := &fakeService{err: tc.err}
		r := newTestRouter(svc, &fakeResolver{uid: 42, ok: true})
		w := doASR(t, r, AsrPath, asrRequest{file: wavBytes(), filename: "a.wav"})
		if w.Code != tc.status {
			t.Fatalf("%s status = %d, want %d, body=%s", tc.code, w.Code, tc.status, w.Body.String())
		}
		env := decodeEnvelope(t, w)
		if env["error"] != tc.code {
			t.Fatalf("error = %v, want %s", env["error"], tc.code)
		}
		if env["message"] != tc.msg {
			t.Fatalf("message = %v, want %q", env["message"], tc.msg)
		}
	}
}

// --- end-to-end through the real service ---

func newRealService(cfg memberasr.Config, bg memberasr.BudgetGuard, quota memberasr.QuotaService, client memberasr.Client, gate memberasr.Gate) *memberasr.Service {
	return memberasr.New(
		func() memberasr.Config { return cfg },
		bg,
		quota,
		client,
		gate,
		nil, // default MIME detector
	)
}

func newRealBudget() *budget.Service {
	return budget.New(budget.NewMemoryStore(), func(string) budget.Config {
		return budget.Config{
			MaxOutputTokens:      1024,
			DailyCallLimit:       100,
			DailySpendLimitCents: 1000000,
		}
	}, nil)
}

func testV30501EndToEndSuccess(t *testing.T) {
	quota := &fakeQuota{}
	client := &fakeClient{text: "你好世界"}
	cfg := testCfg()
	cfg.ASRCostCents = 123 // metered: assert RecordSpend is called exactly once
	spy := &spyBudget{inner: newRealBudget()}
	svc := newRealService(cfg, spy, quota, client, memberasr.NewMemoryGate(2))
	r := newTestRouter(svc, &fakeResolver{uid: 42, ok: true})

	w := doASR(t, r, AsrPath, asrRequest{
		file:     wavBytes(),
		filename: "a.wav",
		fields:   map[string][]string{"language": {"zh-Hans"}, "duration": {"12.5"}},
	})
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200, body=%s", w.Code, w.Body.String())
	}
	env := decodeEnvelope(t, w)
	if env["data"].(map[string]any)["text"] != "你好世界" {
		t.Fatalf("data = %v, want text=你好世界", env["data"])
	}
	// The real service charged the member quota exactly once and never refunded
	// (success path), and the outbound client received the sniffed MIME + lang.
	if len(quota.charged) != 1 || quota.charged[0] != 42 {
		t.Fatalf("charged = %v, want [42]", quota.charged)
	}
	if len(quota.refunds) != 0 {
		t.Fatalf("refunds on success = %v, want none", quota.refunds)
	}
	if spy.spendCalls != 1 {
		t.Fatalf("RecordSpend calls on success = %d, want 1", spy.spendCalls)
	}
	if len(client.calls) != 1 {
		t.Fatalf("client calls = %d, want 1", len(client.calls))
	}
	in := client.calls[0]
	if in.MIME != "audio/wav" {
		t.Fatalf("client input MIME = %q, want audio/wav", in.MIME)
	}
	if in.Language == nil || *in.Language != "zh-Hans" {
		t.Fatalf("client input language = %v, want zh-Hans", in.Language)
	}
}

func testV30501EndToEndUnconfigured(t *testing.T) {
	quota := &fakeQuota{}
	client := &fakeClient{text: "should not be called"}
	svc := newRealService(memberasr.Config{}, newRealBudget(), quota, client, memberasr.NewMemoryGate(2))
	r := newTestRouter(svc, &fakeResolver{uid: 42, ok: true})

	w := doASR(t, r, AsrPath, asrRequest{file: wavBytes(), filename: "a.wav"})
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503, body=%s", w.Code, w.Body.String())
	}
	if decodeEnvelope(t, w)["error"] != memberasr.CodeUnavailable {
		t.Fatalf("error = %v, want ai_asr_unavailable", decodeEnvelope(t, w)["error"])
	}
	if len(client.calls) != 0 || len(quota.charged) != 0 {
		t.Fatal("unconfigured must not call client or charge quota")
	}
}

func testV30501EndToEndUpstreamFailure(t *testing.T) {
	quota := &fakeQuota{}
	client := &fakeClient{err: errors.New("upstream boom")}
	spy := &spyBudget{inner: newRealBudget()}
	svc := newRealService(testCfg(), spy, quota, client, memberasr.NewMemoryGate(2))
	r := newTestRouter(svc, &fakeResolver{uid: 42, ok: true})

	w := doASR(t, r, AsrPath, asrRequest{file: wavBytes(), filename: "a.wav"})
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502, body=%s", w.Code, w.Body.String())
	}
	if decodeEnvelope(t, w)["error"] != memberasr.CodeFailed {
		t.Fatalf("error = %v, want ai_asr_failed", decodeEnvelope(t, w)["error"])
	}
	// Charged once then refunded once (退额度), and no spend is recorded
	// (issue #2009: only success records spend).
	if len(quota.charged) != 1 || len(quota.refunds) != 1 {
		t.Fatalf("charged/refunds = %v/%v, want [42]/[1]", quota.charged, quota.refunds)
	}
	if spy.spendCalls != 0 {
		t.Fatalf("RecordSpend calls on failure = %d, want 0 (退额度不记花费)", spy.spendCalls)
	}
	if strings.Contains(w.Body.String(), "upstream boom") {
		t.Fatalf("upstream error text leaked: %s", w.Body.String())
	}
}

func testV30501EndToEndBusy(t *testing.T) {
	quota := &fakeQuota{}
	client := &fakeClient{text: "should not be called"}
	gate := memberasr.NewMemoryGate(1)
	// Pre-hold the single in-flight slot for member 42 so the request is busy.
	if err := gate.Acquire(context.Background(), 42); err != nil {
		t.Fatalf("pre-acquire: %v", err)
	}
	svc := newRealService(testCfg(), newRealBudget(), quota, client, gate)
	r := newTestRouter(svc, &fakeResolver{uid: 42, ok: true})

	w := doASR(t, r, AsrPath, asrRequest{file: wavBytes(), filename: "a.wav"})
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want 429, body=%s", w.Code, w.Body.String())
	}
	if decodeEnvelope(t, w)["error"] != memberasr.CodeBusy {
		t.Fatalf("error = %v, want ai_asr_busy", decodeEnvelope(t, w)["error"])
	}
	if len(client.calls) != 0 || len(quota.charged) != 0 {
		t.Fatal("busy must not call client or charge quota")
	}
}

// --- focused adapter tests ---

func TestNilResolverDenies401(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, nil)

	w := doASR(t, r, AsrPath, asrRequest{file: wavBytes(), filename: "a.wav"})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (nil resolver default deny)", w.Code)
	}
	if svc.gotUserID != 0 {
		t.Fatalf("service called despite nil resolver (userID=%d)", svc.gotUserID)
	}
}

func TestResolverUidZeroIsGuest401(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, &fakeResolver{uid: 0, ok: true})

	w := doASR(t, r, AsrPath, asrRequest{file: wavBytes(), filename: "a.wav"})
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401 (uid 0 → guest)", w.Code)
	}
	if svc.gotUserID != 0 {
		t.Fatalf("service called for uid 0 (userID=%d)", svc.gotUserID)
	}
}

func TestNonMultipart422(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, &fakeResolver{uid: 42, ok: true})

	for _, tc := range []struct {
		ct   string
		body string
	}{
		{"application/json", `{"file":"x"}`},
		{"application/x-www-form-urlencoded", "language=en"},
		{"", ""},
	} {
		w := doRaw(t, r, http.MethodPost, AsrPath, tc.ct, tc.body)
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("ct %q status = %d, want 422", tc.ct, w.Code)
		}
		if decodeEnvelope(t, w)["error"] != codeValidationFailed {
			t.Fatalf("ct %q error = %v, want validation_failed", tc.ct, decodeEnvelope(t, w)["error"])
		}
	}
	if svc.gotUserID != 0 {
		t.Fatalf("service called on non-multipart (userID=%d)", svc.gotUserID)
	}
}

func TestMissingFile422(t *testing.T) {
	// The adapter passes a missing `file` part through as nil audio; the REAL
	// service then rejects it as empty audio → 422 (v11 `$file === null` → 422).
	svc := newRealService(testCfg(), newRealBudget(), &fakeQuota{}, &fakeClient{text: "x"}, memberasr.NewMemoryGate(2))
	r := newTestRouter(svc, &fakeResolver{uid: 42, ok: true})

	w := doASR(t, r, AsrPath, asrRequest{fields: map[string][]string{"language": {"en"}}})
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422, body=%s", w.Code, w.Body.String())
	}
	if decodeEnvelope(t, w)["error"] != codeValidationFailed {
		t.Fatalf("error = %v, want validation_failed", decodeEnvelope(t, w)["error"])
	}
}

func TestRepeatedField422(t *testing.T) {
	svc := &fakeService{}
	r := newTestRouter(svc, &fakeResolver{uid: 42, ok: true})

	w := doASR(t, r, AsrPath, asrRequest{
		file:     wavBytes(),
		filename: "a.wav",
		fields:   map[string][]string{"language": {"en", "zh"}},
	})
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (repeated field not a single string)", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeValidationFailed {
		t.Fatalf("error = %v, want validation_failed", decodeEnvelope(t, w)["error"])
	}
	if svc.gotUserID != 0 {
		t.Fatalf("service called despite repeated field (userID=%d)", svc.gotUserID)
	}
}

func TestDurationValidFormsParsed(t *testing.T) {
	// Legitimate decimal numeric forms v11 is_numeric accepts must parse and be
	// passed through to the service (range validation stays with the service).
	valid := map[string]float64{
		"12.5":  12.5,
		".5":    0.5,
		"5.":    5,
		"1e2":   100,
		"+12.5": 12.5,
		"-0.5":  -0.5,
	}
	for raw, want := range valid {
		svc := &fakeService{}
		r := newTestRouter(svc, &fakeResolver{uid: 42, ok: true})
		w := doASR(t, r, AsrPath, asrRequest{
			file:     wavBytes(),
			filename: "a.wav",
			fields:   map[string][]string{"duration": {raw}},
		})
		if w.Code != http.StatusOK {
			t.Fatalf("duration %q status = %d, want 200, body=%s", raw, w.Code, w.Body.String())
		}
		if svc.gotDur == nil {
			t.Fatalf("duration %q not parsed", raw)
		}
		if math.Abs(*svc.gotDur-want) > 1e-9 {
			t.Fatalf("duration %q = %v, want %v", raw, *svc.gotDur, want)
		}
	}
}

func TestUnrecognisedServiceError500(t *testing.T) {
	svc := &fakeService{err: errors.New("store down")}
	r := newTestRouter(svc, &fakeResolver{uid: 42, ok: true})

	w := doASR(t, r, AsrPath, asrRequest{file: wavBytes(), filename: "a.wav"})
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != codeInternalError {
		t.Fatalf("error = %v, want internal_error", decodeEnvelope(t, w)["error"])
	}
	if strings.Contains(w.Body.String(), "store down") {
		t.Fatalf("internal error text leaked: %s", w.Body.String())
	}
}

func TestNewApiNilServicePanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("NewApi(nil, …) did not panic")
		}
	}()
	NewApi(nil, nil)
}
