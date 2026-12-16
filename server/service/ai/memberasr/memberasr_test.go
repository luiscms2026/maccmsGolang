package memberasr

import (
	"context"
	"encoding/binary"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/budget"
)

// ---- synthetic audio bytes (magic bytes only; never real content) ----

func oggBytes() []byte { return append([]byte("OggS"), "synthetic-opus-payload"...) }
func wavBytes() []byte {
	b := make([]byte, 44)
	copy(b[0:4], "RIFF")
	binary.LittleEndian.PutUint32(b[4:8], 36)
	copy(b[8:12], "WAVE")
	copy(b[12:16], "fmt ")
	return b
}
func flacBytes() []byte     { return append([]byte("fLaC"), "synthetic-flac-payload"...) }
func mp3ID3Bytes() []byte   { return []byte{'I', 'D', '3', 0x03, 0x00, 0x00, 0x00, 0x00} }
func mp3FrameBytes() []byte { return []byte{0xFF, 0xFB, 0x90, 0x00} }
func m4aBytes() []byte {
	return append([]byte{0x00, 0x00, 0x00, 0x20, 'f', 't', 'y', 'p', 'M', '4', 'A', ' '}, "synthetic"...)
}
func mp4Bytes() []byte {
	return append([]byte{0x00, 0x00, 0x00, 0x18, 'f', 't', 'y', 'p', 'i', 's', 'o', 'm'}, "synthetic"...)
}
func webmBytes() []byte { return append([]byte{0x1A, 0x45, 0xDF, 0xA3}, "synthetic-ebml-payload"...) }

// ---- fakes ----

type fakeBudget struct {
	remaining    bool
	remainingErr error
	assertErr    error
	recordErr    error

	remainingChecks int
	asserted        int
	recorded        []int
}

func (f *fakeBudget) HasSpendBudgetRemaining(context.Context, string) (bool, error) {
	f.remainingChecks++
	return f.remaining, f.remainingErr
}
func (f *fakeBudget) AssertDailyCallBudget(context.Context, string) error {
	f.asserted++
	return f.assertErr
}
func (f *fakeBudget) RecordSpend(_ context.Context, _ string, costCents int) error {
	f.recorded = append(f.recorded, costCents)
	return f.recordErr
}

// fakeQuota emulates the member-quota adapter with the refund-once invariant:
// a second Refund on the same ledger returns false and re-credits nothing.
type fakeQuota struct {
	chargeErr    error
	next         int64
	charged      []int64
	refunds      []int64
	recredited   map[int64]int
	refundCtxErr []error
}

func newFakeQuota() *fakeQuota {
	return &fakeQuota{recredited: make(map[int64]int)}
}

func (f *fakeQuota) Charge(context.Context, int64, string) (int64, error) {
	if f.chargeErr != nil {
		return 0, f.chargeErr
	}
	f.next++
	f.charged = append(f.charged, f.next)
	return f.next, nil
}

func (f *fakeQuota) Refund(ctx context.Context, ledgerID int64) (bool, error) {
	f.refunds = append(f.refunds, ledgerID)
	f.refundCtxErr = append(f.refundCtxErr, ctx.Err())
	if f.recredited[ledgerID] > 0 {
		return false, nil // refund-once: already re-credited
	}
	f.recredited[ledgerID]++
	return true, nil
}

type fakeClient struct {
	text  string
	err   error
	calls []TranscribeInput
}

func (c *fakeClient) Transcribe(_ context.Context, in TranscribeInput) (string, error) {
	c.calls = append(c.calls, in)
	return c.text, c.err
}

type recordingGate struct {
	acquireErr error
	acquired   int
	released   int
}

func (g *recordingGate) Acquire(context.Context, int64) error {
	if g.acquireErr != nil {
		return g.acquireErr
	}
	g.acquired++
	return nil
}
func (g *recordingGate) Release(context.Context, int64) { g.released++ }

// ---- helpers ----

func testConfig() Config {
	return Config{
		ASREndpoint:   "https://asr.internal.example",
		ASRSecret:     "secret",
		ASRModel:      "whisper-1",
		ASRMaxBytes:   1024 * 1024,
		ASRMaxSeconds: 60,
		ASRCostCents:  7,
	}
}

func assertCode(t *testing.T, err error, want string) {
	t.Helper()
	if got := Code(err); got != want {
		t.Fatalf("Code(err) = %q, want %q (err=%v)", got, want, err)
	}
}

// ---- MIME allowlist + default detector (P1: Ogg/WAV/FLAC must sniff to
// whitelist members via the DEFAULT detector, and it must be injectable) ----

func TestMIMEAllowlist(t *testing.T) {
	want := []string{
		"audio/webm", "video/webm", "audio/ogg", "audio/mpeg", "audio/mp4", "audio/x-m4a", "video/mp4",
		"audio/wav", "audio/x-wav", "audio/flac", "audio/x-flac",
	}
	if len(MIMEAllowlist) != len(want) {
		t.Fatalf("allowlist has %d entries, want %d", len(MIMEAllowlist), len(want))
	}
	for i, m := range want {
		if MIMEAllowlist[i] != m {
			t.Fatalf("allowlist[%d] = %q, want %q", i, MIMEAllowlist[i], m)
		}
		if !mimeAllowed(m) {
			t.Fatalf("mimeAllowed(%q) = false, want true", m)
		}
	}
	for _, m := range []string{"", "text/plain", "application/ogg", "audio/wave", "application/octet-stream", "audio/aac", "audio/x-flac2"} {
		if mimeAllowed(m) {
			t.Fatalf("mimeAllowed(%q) = true, want false", m)
		}
	}
}

func TestDetectMIME(t *testing.T) {
	cases := []struct {
		name  string
		audio []byte
		want  string
	}{
		{"ogg", oggBytes(), "audio/ogg"},
		{"wav_riff", wavBytes(), "audio/wav"},
		{"wav_rf64", append([]byte("RF64\x00\x00\x00\x00WAVE"), 0x00), "audio/wav"},
		{"wav_rifx", append([]byte("RIFX\x00\x00\x00\x00WAVE"), 0x00), "audio/wav"},
		{"flac", flacBytes(), "audio/flac"},
		{"mp3_id3", mp3ID3Bytes(), "audio/mpeg"},
		{"mp3_frame", mp3FrameBytes(), "audio/mpeg"},
		{"m4a", m4aBytes(), "audio/mp4"},
		{"mp4", mp4Bytes(), "video/mp4"},
		{"webm", webmBytes(), "video/webm"},
		{"unknown", []byte("hello world this is not audio"), ""},
		{"empty", nil, ""},
		{"short", []byte{0x00, 0x01}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DetectMIME(tc.audio); got != tc.want {
				t.Fatalf("DetectMIME() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDetectorInjectable(t *testing.T) {
	called := false
	custom := MIMEDetector(func([]byte) string { called = true; return "audio/ogg" })
	svc := New(
		func() Config { return testConfig() },
		&fakeBudget{remaining: true},
		newFakeQuota(),
		&fakeClient{text: "hi"},
		&recordingGate{},
		custom,
	)
	if _, err := svc.Transcribe(context.Background(), 1, []byte("anything"), nil, nil); err != nil {
		t.Fatalf("Transcribe() err = %v, want nil", err)
	}
	if !called {
		t.Fatal("custom detector was not used")
	}
}

// ---- positive path ----

func TestTranscribeSuccessChargesCallsRecords(t *testing.T) {
	budget := &fakeBudget{remaining: true}
	quota := newFakeQuota()
	client := &fakeClient{text: "transcribed text"}
	gate := &recordingGate{}
	lang := "zh-Hans"
	dur := 12.5

	svc := New(
		func() Config { return testConfig() },
		budget,
		quota,
		client,
		gate,
		nil, // default detector
	)
	res, err := svc.Transcribe(context.Background(), 42, wavBytes(), &lang, &dur)
	if err != nil {
		t.Fatalf("Transcribe() err = %v, want nil", err)
	}
	if res.Text != "transcribed text" {
		t.Fatalf("res.Text = %q, want %q", res.Text, "transcribed text")
	}
	if len(quota.charged) != 1 || quota.charged[0] != 1 {
		t.Fatalf("charged = %v, want [1]", quota.charged)
	}
	if budget.asserted != 1 {
		t.Fatalf("AssertDailyCallBudget called %d times, want 1", budget.asserted)
	}
	if len(budget.recorded) != 1 || budget.recorded[0] != 7 {
		t.Fatalf("recorded spend = %v, want [7]", budget.recorded)
	}
	if len(quota.refunds) != 0 {
		t.Fatalf("refunds on success = %v, want none", quota.refunds)
	}
	if len(client.calls) != 1 {
		t.Fatalf("client calls = %d, want 1", len(client.calls))
	}
	in := client.calls[0]
	if in.Endpoint != "https://asr.internal.example" || in.Secret != "secret" || in.Model != "whisper-1" {
		t.Fatalf("client input endpoint/secret/model = %q/%q/%q", in.Endpoint, in.Secret, in.Model)
	}
	if in.MIME != "audio/wav" {
		t.Fatalf("client input MIME = %q, want audio/wav", in.MIME)
	}
	if in.Language == nil || *in.Language != "zh-Hans" {
		t.Fatalf("client input language = %v, want zh-Hans", in.Language)
	}
	if len(in.Audio) == 0 {
		t.Fatal("client input audio is empty")
	}
	if gate.acquired != 1 || gate.released != 1 {
		t.Fatalf("gate acquired/released = %d/%d, want 1/1", gate.acquired, gate.released)
	}
}

// ---- unconfigured ----

func TestTranscribeUnconfiguredReturnsUnavailable(t *testing.T) {
	budget := &fakeBudget{}
	client := &fakeClient{}
	gate := &recordingGate{}
	svc := New(
		func() Config { return Config{} }, // empty endpoint/secret
		budget, newFakeQuota(), client, gate, nil,
	)
	_, err := svc.Transcribe(context.Background(), 1, wavBytes(), nil, nil)
	assertCode(t, err, CodeUnavailable)
	if gate.acquired != 0 || gate.released != 0 {
		t.Fatalf("gate must not be touched when unconfigured: acquired/released = %d/%d", gate.acquired, gate.released)
	}
	if budget.remainingChecks != 0 || len(client.calls) != 0 {
		t.Fatal("budget/client must not be touched when unconfigured")
	}
}

func TestTranscribeUnconfiguredBlankValues(t *testing.T) {
	svc := New(
		func() Config { return Config{ASREndpoint: "  ", ASRSecret: "x", ASRMaxBytes: 100, ASRMaxSeconds: 60} },
		&fakeBudget{}, newFakeQuota(), &fakeClient{}, &recordingGate{}, nil,
	)
	_, err := svc.Transcribe(context.Background(), 1, wavBytes(), nil, nil)
	assertCode(t, err, CodeUnavailable)
}

// ---- reject-style 422 validation ----

func TestTranscribeValidationRejectsAll422(t *testing.T) {
	lang := "zh-Hans"
	badLang := "zh-Hans-!x"
	dur := 10.0
	overDur := 61.0
	zeroDur := 0.0
	negDur := -1.0
	// Exceeds ASRMaxBytes (1024*1024 in testConfig) so the size check alone rejects.
	big := make([]byte, 1024*1024+1)

	cases := []struct {
		name     string
		audio    []byte
		language *string
		duration *float64
	}{
		{"empty_audio", nil, nil, nil},
		{"oversized_audio", big, nil, nil},
		{"disallowed_mime", []byte("plain text not audio"), nil, nil},
		{"unknown_mime_octet_stream", []byte{0x00, 0x01, 0x02, 0x03, 0x04}, nil, nil},
		{"bad_language", wavBytes(), &badLang, nil},
		{"zero_duration", wavBytes(), nil, &zeroDur},
		{"negative_duration", wavBytes(), nil, &negDur},
		{"over_max_duration", wavBytes(), nil, &overDur},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			budget := &fakeBudget{}
			quota := newFakeQuota()
			client := &fakeClient{}
			gate := &recordingGate{}
			svc := New(func() Config { return testConfig() }, budget, quota, client, gate, nil)
			_, err := svc.Transcribe(context.Background(), 1, tc.audio, tc.language, tc.duration)
			assertCode(t, err, CodeValidationFailed)
			if budget.remainingChecks != 0 || budget.asserted != 0 || len(client.calls) != 0 || len(quota.charged) != 0 {
				t.Fatal("validation must reject before budget/quota/client")
			}
			if gate.acquired != 1 || gate.released != 1 {
				t.Fatalf("gate must be acquired+released on validation: %d/%d", gate.acquired, gate.released)
			}
		})
	}

	// boundary-valid inputs must pass the language/duration checks.
	passCases := []struct {
		name     string
		language *string
		duration *float64
	}{
		{"lang_en", strPtr("en"), nil},
		{"lang_zh-Hans", strPtr("zh-Hans"), nil},
		{"lang_pt-BR", strPtr("pt-BR"), nil},
		{"dur_60", nil, floatPtr(60.0)},
		{"dur_tiny", nil, floatPtr(0.001)},
		{"both_valid", &lang, &dur},
	}
	for _, tc := range passCases {
		t.Run(tc.name, func(t *testing.T) {
			svc := New(func() Config { return testConfig() }, &fakeBudget{remaining: true}, newFakeQuota(), &fakeClient{text: "ok"}, &recordingGate{}, nil)
			if _, err := svc.Transcribe(context.Background(), 1, wavBytes(), tc.language, tc.duration); err != nil {
				t.Fatalf("Transcribe() err = %v, want nil", err)
			}
		})
	}
}

// ---- gate ----

func TestTranscribeGateBusyReturnsBusy(t *testing.T) {
	budget := &fakeBudget{}
	quota := newFakeQuota()
	client := &fakeClient{}
	gate := &recordingGate{acquireErr: ErrBusy}
	svc := New(func() Config { return testConfig() }, budget, quota, client, gate, nil)
	_, err := svc.Transcribe(context.Background(), 1, wavBytes(), nil, nil)
	assertCode(t, err, CodeBusy)
	if gate.released != 0 {
		t.Fatal("busy acquire must not release")
	}
	if budget.remainingChecks != 0 || len(client.calls) != 0 || len(quota.charged) != 0 {
		t.Fatal("busy must reject before budget/quota/client")
	}
}

func TestTranscribeGateDependencyUnavailable(t *testing.T) {
	gate := &recordingGate{acquireErr: ErrDependencyUnavailable}
	svc := New(func() Config { return testConfig() }, &fakeBudget{}, newFakeQuota(), &fakeClient{}, gate, nil)
	_, err := svc.Transcribe(context.Background(), 1, wavBytes(), nil, nil)
	assertCode(t, err, CodeDependencyUnavailable)
}

// ---- budget / quota ordering ----

func TestTranscribeSpendBudgetExhausted429(t *testing.T) {
	budget := &fakeBudget{remaining: false}
	quota := newFakeQuota()
	client := &fakeClient{}
	gate := &recordingGate{}
	svc := New(func() Config { return testConfig() }, budget, quota, client, gate, nil)
	_, err := svc.Transcribe(context.Background(), 1, wavBytes(), nil, nil)
	assertCode(t, err, CodeDailyQuotaExceeded)
	if budget.asserted != 0 {
		t.Fatal("spend stop must run before daily call count")
	}
	if len(quota.charged) != 0 || len(client.calls) != 0 {
		t.Fatal("exhausted spend must not charge quota or call client")
	}
	if gate.acquired != 1 || gate.released != 1 {
		t.Fatal("gate must be released on spend stop")
	}
}

func TestTranscribeDailyCallBudgetExceeded429(t *testing.T) {
	budget := &fakeBudget{remaining: true, assertErr: ErrDailyQuotaExceeded}
	quota := newFakeQuota()
	client := &fakeClient{}
	svc := New(func() Config { return testConfig() }, budget, quota, client, &recordingGate{}, nil)
	_, err := svc.Transcribe(context.Background(), 1, wavBytes(), nil, nil)
	assertCode(t, err, CodeDailyQuotaExceeded)
	if len(quota.charged) != 0 || len(client.calls) != 0 {
		t.Fatal("daily call limit must not charge quota or call client")
	}
}

func TestTranscribeBudgetDependencyUnavailable503(t *testing.T) {
	budget := &fakeBudget{remaining: true, remainingErr: ErrDependencyUnavailable}
	svc := New(func() Config { return testConfig() }, budget, newFakeQuota(), &fakeClient{}, &recordingGate{}, nil)
	_, err := svc.Transcribe(context.Background(), 1, wavBytes(), nil, nil)
	assertCode(t, err, CodeDependencyUnavailable)
}

func TestTranscribeMemberQuotaExceeded429(t *testing.T) {
	quota := newFakeQuota()
	quota.chargeErr = ErrMemberQuotaExceeded
	client := &fakeClient{}
	svc := New(func() Config { return testConfig() }, &fakeBudget{remaining: true}, quota, client, &recordingGate{}, nil)
	_, err := svc.Transcribe(context.Background(), 1, wavBytes(), nil, nil)
	assertCode(t, err, CodeMemberQuotaExceeded)
	if len(client.calls) != 0 {
		t.Fatal("quota exceed must not call client")
	}
}

// ---- upstream failure → 502 + refund, no spend ----

func TestTranscribeUpstreamFailure502RefundNoSpend(t *testing.T) {
	budget := &fakeBudget{remaining: true}
	quota := newFakeQuota()
	client := &fakeClient{err: errors.New("upstream boom")}
	gate := &recordingGate{}
	svc := New(func() Config { return testConfig() }, budget, quota, client, gate, nil)
	_, err := svc.Transcribe(context.Background(), 42, wavBytes(), nil, nil)
	assertCode(t, err, CodeFailed)
	if len(quota.charged) != 1 || quota.charged[0] != 1 {
		t.Fatalf("charged = %v, want [1]", quota.charged)
	}
	if len(quota.refunds) != 1 || quota.refunds[0] != 1 {
		t.Fatalf("refunds = %v, want [1]", quota.refunds)
	}
	if quota.recredited[1] != 1 {
		t.Fatalf("recredited[1] = %d, want 1", quota.recredited[1])
	}
	if len(budget.recorded) != 0 {
		t.Fatalf("recorded spend on failure = %v, want none", budget.recorded)
	}
	if gate.acquired != 1 || gate.released != 1 {
		t.Fatal("gate must be released on upstream failure")
	}
}

func TestTranscribeUpstreamFailureNoRefundWhenLedgerZero(t *testing.T) {
	// quota disabled / guest: Charge returns 0 and writes no ledger row.
	disabled := &zeroQuota{}
	client := &fakeClient{err: errors.New("upstream boom")}
	svc := New(func() Config { return testConfig() }, &fakeBudget{remaining: true}, disabled, client, &recordingGate{}, nil)
	_, err := svc.Transcribe(context.Background(), 1, wavBytes(), nil, nil)
	assertCode(t, err, CodeFailed)
	if len(disabled.refunds) != 0 {
		t.Fatalf("refunds with ledger 0 = %v, want none", disabled.refunds)
	}
}

// zeroQuota emulates member_quota_enabled=false / guest: Charge returns 0 and
// writes nothing; Refund on id 0 is a no-op.
type zeroQuota struct{ refunds []int64 }

func (z *zeroQuota) Charge(context.Context, int64, string) (int64, error) { return 0, nil }
func (z *zeroQuota) Refund(_ context.Context, ledgerID int64) (bool, error) {
	z.refunds = append(z.refunds, ledgerID)
	return false, nil
}

func TestTranscribeRefundSurvivesCanceledContext(t *testing.T) {
	quota := newFakeQuota()
	client := &fakeClient{err: errors.New("upstream boom")}
	svc := New(func() Config { return testConfig() }, &fakeBudget{remaining: true}, quota, client, &recordingGate{}, nil)

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // caller already gone

	_, err := svc.Transcribe(ctx, 1, wavBytes(), nil, nil)
	assertCode(t, err, CodeFailed)
	if len(quota.refundCtxErr) != 1 || quota.refundCtxErr[0] != nil {
		t.Fatalf("refund ctx err = %v, want [nil] (detached from cancelled request)", quota.refundCtxErr)
	}
}

func TestTranscribeRecordSpendFailureDependencyUnavailable(t *testing.T) {
	budget := &fakeBudget{remaining: true, recordErr: ErrDependencyUnavailable}
	quota := newFakeQuota()
	svc := New(func() Config { return testConfig() }, budget, quota, &fakeClient{text: "ok"}, &recordingGate{}, nil)
	_, err := svc.Transcribe(context.Background(), 1, wavBytes(), nil, nil)
	assertCode(t, err, CodeDependencyUnavailable)
	if len(quota.refunds) != 0 {
		t.Fatal("record-spend failure must not refund (v11 recordSpend throws after success)")
	}
}

// ---- nil-dependency fail-closed ----

func TestTranscribeNilDependenciesFailClosed(t *testing.T) {
	cfg := func() Config { return testConfig() }
	t.Run("nil_budget", func(t *testing.T) {
		svc := New(cfg, nil, newFakeQuota(), &fakeClient{}, &recordingGate{}, nil)
		_, err := svc.Transcribe(context.Background(), 1, wavBytes(), nil, nil)
		assertCode(t, err, CodeDependencyUnavailable)
	})
	t.Run("nil_quota", func(t *testing.T) {
		svc := New(cfg, &fakeBudget{remaining: true}, nil, &fakeClient{}, &recordingGate{}, nil)
		_, err := svc.Transcribe(context.Background(), 1, wavBytes(), nil, nil)
		assertCode(t, err, CodeDependencyUnavailable)
	})
	t.Run("nil_gate", func(t *testing.T) {
		svc := New(cfg, &fakeBudget{remaining: true}, newFakeQuota(), &fakeClient{}, nil, nil)
		_, err := svc.Transcribe(context.Background(), 1, wavBytes(), nil, nil)
		assertCode(t, err, CodeDependencyUnavailable)
	})
	t.Run("nil_client", func(t *testing.T) {
		quota := newFakeQuota()
		svc := New(cfg, &fakeBudget{remaining: true}, quota, nil, &recordingGate{}, nil)
		_, err := svc.Transcribe(context.Background(), 1, wavBytes(), nil, nil)
		assertCode(t, err, CodeFailed)
		if len(quota.refunds) != 1 {
			t.Fatalf("nil client must refund charged quota: refunds=%v", quota.refunds)
		}
	})
	t.Run("nil_config", func(t *testing.T) {
		svc := New(nil, &fakeBudget{}, newFakeQuota(), &fakeClient{}, &recordingGate{}, nil)
		_, err := svc.Transcribe(context.Background(), 1, wavBytes(), nil, nil)
		assertCode(t, err, CodeUnavailable)
	})
}

// ---- gate unit tests ----

func TestClampConcurrency(t *testing.T) {
	cases := []struct{ in, want int }{
		{-5, 1}, {0, 1}, {1, 1}, {2, 2}, {19, 19}, {20, 20}, {21, 20}, {1000, 20},
	}
	for _, tc := range cases {
		if got := clampConcurrency(tc.in); got != tc.want {
			t.Fatalf("clampConcurrency(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestMemoryGateAcquireRelease(t *testing.T) {
	g := NewMemoryGate(2)
	if err := g.Acquire(context.Background(), 1); err != nil {
		t.Fatalf("first acquire err = %v", err)
	}
	if err := g.Acquire(context.Background(), 1); err != nil {
		t.Fatalf("second acquire err = %v", err)
	}
	if err := g.Acquire(context.Background(), 1); !errors.Is(err, ErrBusy) {
		t.Fatalf("third acquire err = %v, want ErrBusy", err)
	}
	g.Release(context.Background(), 1)
	if err := g.Acquire(context.Background(), 1); err != nil {
		t.Fatalf("acquire after release err = %v, want nil", err)
	}
	// release an un-held slot must be a no-op (no negative count).
	g.Release(context.Background(), 99)
	if got := g.current(99); got != 0 {
		t.Fatalf("current(99) = %d, want 0", got)
	}
}

func TestValkeyGateNilClientFailsClosed(t *testing.T) {
	g := NewValkeyGate(nil, nil)
	if err := g.Acquire(context.Background(), 1); !errors.Is(err, ErrDependencyUnavailable) {
		t.Fatalf("nil-client Acquire err = %v, want ErrDependencyUnavailable", err)
	}
	// Release must not panic.
	g.Release(context.Background(), 1)
}

// ---- integration with the real budget.Service (真实调用点) ----

func TestTranscribeConsumesRealBudgetGuard(t *testing.T) {
	newSvc := func(limit, spend int, cost int) (*Service, *budget.Service, *fakeQuota) {
		bg := budget.New(budget.NewMemoryStore(), func(string) budget.Config {
			return budget.Config{
				MaxOutputTokens:      100,
				DailyCallLimit:       limit,
				DailySpendLimitCents: spend,
			}
		}, nil)
		quota := newFakeQuota()
		cfg := testConfig()
		cfg.ASRCostCents = cost
		svc := New(func() Config { return cfg }, bg, quota, &fakeClient{text: "ok"}, &recordingGate{}, nil)
		return svc, bg, quota
	}

	t.Run("daily_call_limit", func(t *testing.T) {
		svc, _, quota := newSvc(2, 100000, 0)
		for i := 0; i < 2; i++ {
			if _, err := svc.Transcribe(context.Background(), 1, wavBytes(), nil, nil); err != nil {
				t.Fatalf("call %d err = %v, want nil", i+1, err)
			}
		}
		_, err := svc.Transcribe(context.Background(), 1, wavBytes(), nil, nil)
		assertCode(t, err, CodeDailyQuotaExceeded)
		if len(quota.charged) != 2 {
			t.Fatalf("charged = %d, want 2 (third attempt must not charge)", len(quota.charged))
		}
	})

	t.Run("spend_stop", func(t *testing.T) {
		svc, _, quota := newSvc(100000, 5, 7)
		if _, err := svc.Transcribe(context.Background(), 1, wavBytes(), nil, nil); err != nil {
			t.Fatalf("first call err = %v, want nil", err)
		}
		_, err := svc.Transcribe(context.Background(), 1, wavBytes(), nil, nil)
		assertCode(t, err, CodeDailyQuotaExceeded)
		if len(quota.charged) != 1 {
			t.Fatalf("charged = %d, want 1 (spend stop must not charge quota)", len(quota.charged))
		}
	})
}

func strPtr(s string) *string     { return &s }
func floatPtr(f float64) *float64 { return &f }
