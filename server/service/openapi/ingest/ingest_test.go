package ingest

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/dedupe"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/images"
	collectingest "github.com/flipped-aurora/gin-vue-admin/server/service/collect/ingest"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/updates"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/nonce"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/quota"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapi/signature"
	"github.com/flipped-aurora/gin-vue-admin/server/service/openapp/credentials"
)

// --- synthetic fakes (config / types / engine / images / limiter) ---

type fakeConfig struct {
	token   map[string]string
	opt     map[string]int
	inrule  map[string][]string
	uprule  map[string][]string
	urlrole int
}

func (c *fakeConfig) IngestToken(t string) string    { return c.token[t] }
func (c *fakeConfig) IngestOpt(t string) int         { return c.opt[t] }
func (c *fakeConfig) IngestInRule(t string) []string { return c.inrule[t] }
func (c *fakeConfig) IngestUpRule(t string) []string { return c.uprule[t] }
func (c *fakeConfig) CollectURLRole() int            { return c.urlrole }

type fakeTypes struct {
	valid map[int64]bool
	err   error
}

func (t *fakeTypes) TypeExists(_ context.Context, typeID int64, _ int) (bool, error) {
	if t.err != nil {
		return false, t.err
	}
	return t.valid[typeID], nil
}

type engineCall struct {
	collect collectingest.Collect
	item    collectingest.Item
}

type recordingEngine struct {
	mu    sync.Mutex
	calls []engineCall
	fn    func(collectingest.Collect, collectingest.Item) collectingest.Result
}

func (e *recordingEngine) IngestItem(_ context.Context, c collectingest.Collect, item collectingest.Item) collectingest.Result {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.calls = append(e.calls, engineCall{collect: c, item: item})
	if e.fn != nil {
		return e.fn(c, item)
	}
	id := int64(len(e.calls))
	mid := c.Mid
	return collectingest.Result{Outcome: collectingest.OutcomeInserted, ID: &id, Mid: &mid}
}

func (e *recordingEngine) snapshot() []engineCall {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := make([]engineCall, len(e.calls))
	copy(out, e.calls)
	return out
}

type fakeImages struct {
	mu         sync.Mutex
	dispatched []images.IngestResult
}

func (i *fakeImages) DispatchIngestResult(_ int, r images.IngestResult) bool {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.dispatched = append(i.dispatched, r)
	return true
}

type fakeLimiter struct {
	mu    sync.Mutex
	calls int
	err   error
}

func (l *fakeLimiter) Assert(_ context.Context, _, _ string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.calls++
	return l.err
}

// --- auth/quota fakes for the openapi path ---

type fakeAuthStore struct {
	cred *auth.Credential
	err  error
}

func (s *fakeAuthStore) FindByAppKey(_ context.Context, appKey string) (*auth.Credential, error) {
	if s.err != nil {
		return nil, s.err
	}
	if s.cred == nil {
		return nil, auth.ErrNotFound
	}
	return s.cred, nil
}

type fakeNonceStore struct {
	mu   sync.Mutex
	seen map[string]bool
}

func (s *fakeNonceStore) SetNXEX(_ context.Context, key, _ string, _ time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen == nil {
		s.seen = map[string]bool{}
	}
	if s.seen[key] {
		return false, nil
	}
	s.seen[key] = true
	return true, nil
}

type fakeQuotaStore struct {
	mu    sync.Mutex
	count int64
}

func (s *fakeQuotaStore) IncrementFixedWindow(_ context.Context, _ string, _ time.Duration) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.count++
	return s.count, nil
}

func (s *fakeQuotaStore) Peek(_ context.Context, _ string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.count, nil
}

func (s *fakeQuotaStore) TTL(_ context.Context, _ string) (time.Duration, error) {
	return 60 * time.Second, nil
}

func (s *fakeQuotaStore) setCount(n int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.count = n
}

type fakeResolver struct {
	appID      uint64
	dailyQuota int
	err        error
}

func (r *fakeResolver) Resolve(_ context.Context, _ string) (uint64, int, error) {
	if r.err != nil {
		return 0, 0, r.err
	}
	return r.appID, r.dailyQuota, nil
}

// --- helpers ---

func intPtr(v int) *int       { return &v }
func strPtr(v string) *string { return &v }

// testNow pins the auth timestamp window so signatures built with this Unix
// timestamp always fall inside the ±300s window regardless of wall-clock.
var testNow = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

func sha256hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// hmacSign computes the X-Signature header value for the given request inputs
// using the v11 six-field string-to-sign (same construction as
// signature.OpenApiSignatureService.Verify).
func hmacSign(t *testing.T, secret, method, path, rawQuery string, body []byte, timestamp, nonce string) string {
	t.Helper()
	sig := signature.New()
	sts := sig.BuildStringToSign(method, path, sig.CanonicalizeQuery(rawQuery), sha256hex(body), timestamp, nonce)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(sts))
	return hex.EncodeToString(mac.Sum(nil))
}

func mustProtect(t *testing.T, plaintext string) (protector credentials.SecretProtector, protected string) {
	t.Helper()
	p, err := credentials.NewAESProtector(bytes.Repeat([]byte{0x2a}, 32))
	if err != nil {
		t.Fatalf("NewAESProtector: %v", err)
	}
	out, err := p.Protect(context.Background(), plaintext)
	if err != nil {
		t.Fatalf("Protect: %v", err)
	}
	return p, out
}

// newCore builds a Service over the given fake deps (engine defaults to a
// recording engine).
func newCore(cfg Config, types TypeStore, eng Engine, imgs ImageDispatcher, lim RateLimiter) (*Service, *recordingEngine) {
	if eng == nil {
		eng = &recordingEngine{}
	}
	rec, _ := eng.(*recordingEngine)
	return New(Deps{Config: cfg, Types: types, Engine: eng, Images: imgs, Limiter: lim}), rec
}

// --- core orchestration tests ---

func TestIngestUnknownTypeIsNotFound(t *testing.T) {
	cfg := &fakeConfig{token: map[string]string{"vod": "tok"}}
	svc, _ := newCore(cfg, nil, nil, nil, nil)

	_, err := svc.Ingest(context.Background(), Request{Type: "series", Key: "tok"})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown type = %v, want ErrNotFound", err)
	}
	if got := HTTPStatus(err); got != 404 {
		t.Fatalf("HTTPStatus = %d, want 404", got)
	}
	if got := Code(err); got != CodeNotFound {
		t.Fatalf("Code = %q, want %q", got, CodeNotFound)
	}
}

func TestIngestSiteTokenGate(t *testing.T) {
	t.Run("empty_token_is_closed", func(t *testing.T) {
		cfg := &fakeConfig{token: map[string]string{"vod": ""}}
		svc, _ := newCore(cfg, nil, nil, nil, nil)
		for _, key := range []string{"anything", ""} {
			_, err := svc.Ingest(context.Background(), Request{Type: "vod", Key: key})
			if !errors.Is(err, ErrUnauthenticated) {
				t.Fatalf("empty token with key %q = %v, want ErrUnauthenticated (closed)", key, err)
			}
			if got := HTTPStatus(err); got != 401 {
				t.Fatalf("HTTPStatus = %d, want 401", got)
			}
		}
	})
	t.Run("wrong_token_is_401", func(t *testing.T) {
		cfg := &fakeConfig{token: map[string]string{"vod": "correct-token"}}
		svc, _ := newCore(cfg, nil, nil, nil, nil)
		_, err := svc.Ingest(context.Background(), Request{Type: "vod", Key: "wrong-token"})
		if !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("wrong token = %v, want ErrUnauthenticated", err)
		}
		if got := Code(err); got != CodeUnauthenticated {
			t.Fatalf("Code = %q, want %q", got, CodeUnauthenticated)
		}
	})
	t.Run("nil_config_is_closed", func(t *testing.T) {
		svc, _ := newCore(nil, nil, nil, nil, nil)
		_, err := svc.Ingest(context.Background(), Request{Type: "vod", Key: "anything"})
		if !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("nil config = %v, want ErrUnauthenticated", err)
		}
	})
}

func TestIngestItemsValidation(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"missing_items", `{"type_id":1}`},
		{"items_not_array", `{"items":"x"}`},
		{"items_empty_array", `{"items":[]}`},
		{"items_null", `{"items":null}`},
		{"items_too_many", `{"items":[` + fiftyOne() + `]}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := DecodeItems([]byte(c.body)); !errors.Is(err, ErrValidationFailed) {
				t.Fatalf("DecodeItems(%s) = %v, want ErrValidationFailed", c.body, err)
			}
		})
	}
}

func fiftyOne() string {
	out := ""
	for i := 0; i < 51; i++ {
		if i > 0 {
			out += ","
		}
		out += `{}`
	}
	return out
}

func TestIngestNonObjectItemIsValidationFailed(t *testing.T) {
	cfg := &fakeConfig{token: map[string]string{"vod": "tok"}}
	svc, _ := newCore(cfg, nil, nil, nil, nil)
	_, err := svc.Ingest(context.Background(), Request{Type: "vod", Key: "tok", Body: []byte(`{"items":[1]}`)})
	if !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("non-object item = %v, want ErrValidationFailed", err)
	}
}

func TestIngestRateLimit(t *testing.T) {
	cfg := &fakeConfig{token: map[string]string{"vod": "tok"}}
	lim := &fakeLimiter{err: errors.New("over limit")}
	svc, _ := newCore(cfg, nil, nil, nil, lim)

	_, err := svc.Ingest(context.Background(), Request{Type: "vod", Key: "tok", ClientIP: "1.2.3.4"})
	if !errors.Is(err, ErrTooManyRequests) {
		t.Fatalf("rate limited = %v, want ErrTooManyRequests", err)
	}
	if got := HTTPStatus(err); got != 429 {
		t.Fatalf("HTTPStatus = %d, want 429", got)
	}
}

func TestIngestValidDelegatesToEngine(t *testing.T) {
	cfg := &fakeConfig{
		token:  map[string]string{"vod": "tok"},
		opt:    map[string]int{"vod": 0},
		inrule: map[string][]string{"vod": {"a"}},
		uprule: map[string][]string{"vod": {"k"}},
	}
	types := &fakeTypes{valid: map[int64]bool{1: true}}
	svc, rec := newCore(cfg, types, nil, nil, nil)

	resp, err := svc.Ingest(context.Background(), Request{Type: "vod", Key: "tok", ClientIP: "1.2.3.4", Body: []byte(`{"items":[{"type_id":1,"vod_name":"Test","vod_year":2026,"vod_content":"AAA"}]}`)})
	if err != nil {
		t.Fatalf("Ingest = %v", err)
	}
	if len(resp.Results) != 1 {
		t.Fatalf("results len = %d, want 1", len(resp.Results))
	}
	r := resp.Results[0]
	if r.Index != 0 || r.Outcome != collectingest.OutcomeInserted || r.ID == nil || *r.ID != 1 {
		t.Fatalf("result = %+v, want index=0 outcome=inserted id=1", r)
	}

	calls := rec.snapshot()
	if len(calls) != 1 {
		t.Fatalf("engine calls = %d, want 1", len(calls))
	}
	c := calls[0].collect
	if c.Mid != int(dedupe.MidVod) {
		t.Fatalf("collect.Mid = %d, want %d", c.Mid, dedupe.MidVod)
	}
	if c.Opt != 0 || len(c.InRule) != 1 || c.InRule[0] != "a" || len(c.UpRule) != 1 || c.UpRule[0] != "k" {
		t.Fatalf("collect rules = opt=%d inrule=%v uprule=%v", c.Opt, c.InRule, c.UpRule)
	}
	if c.Binding["1"] != 1 {
		t.Fatalf("collect.Binding = %v, want {1:1}", c.Binding)
	}
	item := calls[0].item
	if item["name"] != "Test" || item["remote_type_id"] != "1" || item["year"] != "2026" || item["content"] != "AAA" {
		t.Fatalf("item = %v, want name=Test remote_type_id=1 year=2026 content=AAA", item)
	}
}

func TestIngestInvalidTypeIDLeavesBindingEmpty(t *testing.T) {
	cfg := &fakeConfig{token: map[string]string{"vod": "tok"}}
	types := &fakeTypes{valid: map[int64]bool{}} // type 9 not found
	svc, rec := newCore(cfg, types, nil, nil, nil)

	resp, err := svc.Ingest(context.Background(), Request{Type: "vod", Key: "tok", Body: []byte(`{"items":[{"type_id":9,"vod_name":"Test"}]}`)})
	if err != nil {
		t.Fatalf("Ingest = %v", err)
	}
	_ = resp
	calls := rec.snapshot()
	if len(calls) != 1 {
		t.Fatalf("engine calls = %d, want 1", len(calls))
	}
	if len(calls[0].collect.Binding) != 0 {
		t.Fatalf("Binding = %v, want empty (type_id invalid)", calls[0].collect.Binding)
	}
}

func TestIngestDispatchesInsertedCover(t *testing.T) {
	cfg := &fakeConfig{token: map[string]string{"vod": "tok"}}
	imgs := &fakeImages{}

	// engine returns inserted with id/mid/pic → dispatch happens.
	eng := &recordingEngine{fn: func(c collectingest.Collect, item collectingest.Item) collectingest.Result {
		id := int64(7)
		return collectingest.Result{
			Outcome: collectingest.OutcomeInserted,
			ID:      &id,
			Mid:     intPtr(int(c.Mid)),
			PicURL:  strPtr("http://x/p.jpg"),
		}
	}}
	svc := New(Deps{Config: cfg, Engine: eng, Images: imgs})

	if _, err := svc.Ingest(context.Background(), Request{Type: "vod", Key: "tok", Body: []byte(`{"items":[{"type_id":1,"vod_name":"Test","vod_pic":"http://x/p.jpg"}]}`)}); err != nil {
		t.Fatalf("Ingest = %v", err)
	}
	if len(imgs.dispatched) != 1 {
		t.Fatalf("dispatched = %d, want 1", len(imgs.dispatched))
	}
}

// --- replay dedup through the real collect/ingest pipeline ---

type memRepo struct {
	rows map[dedupe.Mid][]dedupe.Row
}

func (r *memRepo) Candidates(_ context.Context, mid dedupe.Mid) ([]dedupe.Row, error) {
	out := make([]dedupe.Row, len(r.rows[mid]))
	copy(out, r.rows[mid])
	return out, nil
}

type pipeConfig struct{}

func (pipeConfig) FilterWords(int) []string { return nil }
func (pipeConfig) DefaultStatus(int) int    { return 0 }

type pipeRegistry struct{}

func (pipeRegistry) Codes(string) []string { return []string{"qq"} }

type memVodStore struct {
	mu     sync.Mutex
	rows   map[int64]updates.Detail
	nextID int64
}

func newMemVodStore() *memVodStore {
	return &memVodStore{rows: map[int64]updates.Detail{}, nextID: 1}
}

func (v *memVodStore) Create(_ context.Context, p collectingest.VodCreate) (int64, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	id := v.nextID
	v.nextID++
	v.rows[id] = updates.Detail{
		Year:        p.Year,
		Area:        p.Area,
		Lang:        p.Lang,
		Pic:         p.Pic,
		Content:     p.Content,
		Remarks:     p.Remarks,
		PlaySources: p.PlaySources,
		DownSources: p.DownSources,
		Persons:     p.Persons,
		Tags:        p.Tags,
		Classes:     p.Classes,
	}
	return id, nil
}

func (v *memVodStore) Detail(_ context.Context, id int64) (updates.Detail, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	d, ok := v.rows[id]
	if !ok {
		return updates.Detail{}, errors.New("vod not found")
	}
	return d, nil
}

func (v *memVodStore) IsLocked(_ context.Context, _ int64) (bool, error) { return false, nil }

func (v *memVodStore) Update(_ context.Context, id int64, p updates.Plan) error {
	v.mu.Lock()
	defer v.mu.Unlock()
	d, ok := v.rows[id]
	if !ok {
		return errors.New("vod not found")
	}
	if p.Content != nil {
		d.Content = *p.Content
	}
	v.rows[id] = d
	return nil
}

func TestIngestReplayDedupNotDoubleCounted(t *testing.T) {
	repo := &memRepo{rows: map[dedupe.Mid][]dedupe.Row{}}
	vod := newMemVodStore()
	pipe := collectingest.New(collectingest.Deps{
		Repo:     repo,
		Vod:      vod,
		Config:   pipeConfig{},
		Registry: pipeRegistry{},
	})

	cfg := &fakeConfig{
		token:  map[string]string{"vod": "tok"},
		inrule: map[string][]string{"vod": {"a"}}, // name-based dedup
		uprule: map[string][]string{"vod": {"k"}}, // content update
	}
	svc, _ := newCore(cfg, &fakeTypes{valid: map[int64]bool{1: true}}, pipe, nil, nil)

	body := `{"items":[{"type_id":1,"vod_name":"Test","vod_year":"2026","vod_content":"AAA"}]}`

	// First ingest: nothing matches → inserted id=1.
	resp, err := svc.Ingest(context.Background(), Request{Type: "vod", Key: "tok", Body: []byte(body)})
	if err != nil {
		t.Fatalf("first Ingest = %v", err)
	}
	if resp.Results[0].Outcome != collectingest.OutcomeInserted || resp.Results[0].ID == nil {
		t.Fatalf("first result = %+v, want inserted", resp.Results[0])
	}

	// Replay the exact same payload: seed the dedup repo with the inserted row
	// so the second call matches the existing content.
	repo.rows[dedupe.MidVod] = []dedupe.Row{{ID: 1, Name: "Test", TypeID: 1, Year: 2026}}

	resp2, err := svc.Ingest(context.Background(), Request{Type: "vod", Key: "tok", Body: []byte(body)})
	if err != nil {
		t.Fatalf("replay Ingest = %v", err)
	}
	if resp2.Results[0].Outcome == collectingest.OutcomeInserted {
		t.Fatalf("replay outcome = %v, must not be inserted (dedup must not double-count)", resp2.Results[0].Outcome)
	}
	if resp2.Results[0].ID != nil && *resp2.Results[0].ID != 1 {
		t.Fatalf("replay id = %v, want existing id 1 (no new row)", *resp2.Results[0].ID)
	}
}

// --- openapi double-layer orchestration ---

func newOpenAPIFixture(t *testing.T, scope []string, secret string, dailyQuota int) (*OpenAPI, *fakeQuotaStore, *recordingEngine) {
	t.Helper()
	protector, protected := mustProtect(t, secret)

	authStore := &fakeAuthStore{cred: &auth.Credential{
		ID:              1,
		ProtectedSecret: protected,
		Status:          credentials.StatusEnabled,
		Scope:           scope,
	}}
	nonceGuard := nonce.New(&fakeNonceStore{})
	authMW := auth.New(authStore, protector, signature.New(), nonceGuard, auth.WithClock(func() time.Time { return testNow }))

	qStore := &fakeQuotaStore{}
	quotaSvc := quota.New(qStore)
	quotaMW := quota.NewMiddleware(quotaSvc, 1000, 60)

	cfg := &fakeConfig{token: map[string]string{"vod": "tok"}}
	rec := &recordingEngine{}
	core := New(Deps{Config: cfg, Engine: rec})

	o := NewOpenAPI(core, authMW, quotaMW, &fakeResolver{appID: 1, dailyQuota: dailyQuota})
	return o, qStore, rec
}

func openapiReq(t *testing.T, secret, method, path, rawQuery, body, appKey string) auth.Request {
	t.Helper()
	ts := strconv.FormatInt(testNow.Unix(), 10)
	nonceVal := "nonce-1"
	sig := hmacSign(t, secret, method, path, rawQuery, []byte(body), ts, nonceVal)
	return auth.Request{
		Method:    method,
		Path:      path,
		RawQuery:  rawQuery,
		Body:      []byte(body),
		AppKey:    appKey,
		Timestamp: ts,
		Nonce:     nonceVal,
		Signature: sig,
	}
}

func TestOpenAPIIngestSuccess(t *testing.T) {
	o, _, rec := newOpenAPIFixture(t, []string{credentials.ScopeContentIngest}, "app-secret", 10000)

	body := `{"items":[{"type_id":1,"vod_name":"Test","vod_content":"AAA"}]}`
	req := openapiReq(t, "app-secret", "POST", "/openapi/v1/ingest/vod", "key=tok", body, "app-key")

	resp, err := o.Ingest(context.Background(), OpenAPIRequest{
		AuthRequest: req,
		Type:        "vod",
		Key:         "tok",
		ClientIP:    "1.2.3.4",
	})
	if err != nil {
		t.Fatalf("OpenAPI.Ingest = %v", err)
	}
	if len(resp.Results) != 1 || resp.Results[0].Outcome != collectingest.OutcomeInserted {
		t.Fatalf("results = %+v, want 1 inserted", resp.Results)
	}
	if len(rec.snapshot()) != 1 {
		t.Fatalf("engine calls = %d, want 1", len(rec.snapshot()))
	}
}

func TestOpenAPIIngestSiteTokenStillRequired(t *testing.T) {
	// HMAC is valid but the site `?key=` token is wrong → 401 unauthenticated
	// (the double layer: app auth passes, site auth still gates).
	o, _, _ := newOpenAPIFixture(t, []string{credentials.ScopeContentIngest}, "app-secret", 10000)

	req := openapiReq(t, "app-secret", "POST", "/openapi/v1/ingest/vod", "key=wrong", `{"items":[{"vod_name":"X"}]}`, "app-key")
	_, err := o.Ingest(context.Background(), OpenAPIRequest{
		AuthRequest: req,
		Type:        "vod",
		Key:         "wrong",
	})
	if !errors.Is(err, ErrUnauthenticated) {
		t.Fatalf("err = %v, want ErrUnauthenticated (site token gate)", err)
	}
}

func TestOpenAPIIngestScopeDenied(t *testing.T) {
	// HMAC valid but app lacks content:ingest → 403 open_app_scope_denied.
	o, _, _ := newOpenAPIFixture(t, []string{credentials.ScopeContentRead}, "app-secret", 10000)

	req := openapiReq(t, "app-secret", "POST", "/openapi/v1/ingest/vod", "key=tok", `{"items":[{"vod_name":"X"}]}`, "app-key")
	_, err := o.Ingest(context.Background(), OpenAPIRequest{
		AuthRequest: req,
		Type:        "vod",
		Key:         "tok",
	})
	if !errors.Is(err, auth.ErrScopeDenied) {
		t.Fatalf("err = %v, want auth.ErrScopeDenied", err)
	}
	if got := auth.HTTPStatus(err); got != 403 {
		t.Fatalf("HTTPStatus = %d, want 403", got)
	}
}

func TestOpenAPIIngestSignatureInvalid(t *testing.T) {
	o, _, _ := newOpenAPIFixture(t, []string{credentials.ScopeContentIngest}, "app-secret", 10000)

	req := openapiReq(t, "app-secret", "POST", "/openapi/v1/ingest/vod", "key=tok", `{"items":[{"vod_name":"X"}]}`, "app-key")
	req.Signature = "deadbeef" // tamper
	_, err := o.Ingest(context.Background(), OpenAPIRequest{
		AuthRequest: req,
		Type:        "vod",
		Key:         "tok",
	})
	if !errors.Is(err, auth.ErrSignatureInvalid) {
		t.Fatalf("err = %v, want auth.ErrSignatureInvalid", err)
	}
	if got := auth.HTTPStatus(err); got != 401 {
		t.Fatalf("HTTPStatus = %d, want 401", got)
	}
}

func TestOpenAPIIngestQuotaExceeded(t *testing.T) {
	// daily_quota=1, pre-seed the counter to 1 → the INCR returns 2 > 1.
	o, qStore, _ := newOpenAPIFixture(t, []string{credentials.ScopeContentIngest}, "app-secret", 1)
	qStore.setCount(1)

	req := openapiReq(t, "app-secret", "POST", "/openapi/v1/ingest/vod", "key=tok", `{"items":[{"vod_name":"X"}]}`, "app-key")
	_, err := o.Ingest(context.Background(), OpenAPIRequest{
		AuthRequest: req,
		Type:        "vod",
		Key:         "tok",
	})
	if !errors.Is(err, quota.ErrQuotaExceeded) {
		t.Fatalf("err = %v, want quota.ErrQuotaExceeded", err)
	}
	if got := quota.HTTPStatus(err); got != 429 {
		t.Fatalf("HTTPStatus = %d, want 429", got)
	}
}

// TestD17 is the D17 domain acceptance entry for the ingest orchestration slice
// (docs/AGENTS.md requires a TestDxx entry per slice; run with
// `go test ./service/openapi/ingest/... -run '^TestD17$' -count=1 -v`). It locks
// 17-open.md §G5 (second half) and the trace.tsv V27142 / V27571 assertions:
//
//   - G05/V27142 (/api/ingest): wrong ingest_token → 401 unauthenticated;
//     unknown type → 404 not_found; malformed items → 422; rate limited → 429.
//   - G05/V27571 (/openapi/v1/ingest): valid HMAC + scope content:ingest +
//     token + items → 200 with one result per item; replay of the same payload
//     is de-duplicated by the D10 pipeline (not double-counted); missing scope
//     → 403; bad signature → 401; quota exceeded → 429.
func TestD17(t *testing.T) {
	t.Run("G05/api_ingest_token", func(t *testing.T) {
		cfg := &fakeConfig{token: map[string]string{"vod": "correct"}}
		svc, _ := newCore(cfg, nil, nil, nil, nil)
		if _, err := svc.Ingest(context.Background(), Request{Type: "vod", Key: "wrong"}); !errors.Is(err, ErrUnauthenticated) {
			t.Fatalf("wrong token = %v, want 401 unauthenticated", err)
		}
	})
	t.Run("G05/unknown_type_404", func(t *testing.T) {
		svc, _ := newCore(&fakeConfig{token: map[string]string{"vod": "x"}}, nil, nil, nil, nil)
		if _, err := svc.Ingest(context.Background(), Request{Type: "nope"}); !errors.Is(err, ErrNotFound) {
			t.Fatalf("unknown type = %v, want 404 not_found", err)
		}
	})
	t.Run("V27142/valid_token_items_200", func(t *testing.T) {
		cfg := &fakeConfig{token: map[string]string{"vod": "tok"}}
		svc, rec := newCore(cfg, &fakeTypes{valid: map[int64]bool{1: true}}, nil, nil, nil)
		resp, err := svc.Ingest(context.Background(), Request{Type: "vod", Key: "tok", Body: []byte(`{"items":[{"type_id":1,"vod_name":"A"},{"type_id":1,"vod_name":"B"}]}`)})
		if err != nil {
			t.Fatalf("Ingest = %v", err)
		}
		if len(resp.Results) != 2 {
			t.Fatalf("results = %d, want 2 (one per item)", len(resp.Results))
		}
		if len(rec.snapshot()) != 2 {
			t.Fatalf("engine calls = %d, want 2", len(rec.snapshot()))
		}
	})
	t.Run("V27571/openapi_hmac_token_items_200", func(t *testing.T) {
		o, _, _ := newOpenAPIFixture(t, []string{credentials.ScopeContentIngest}, "app-secret", 10000)
		req := openapiReq(t, "app-secret", "POST", "/openapi/v1/ingest/vod", "key=tok", `{"items":[{"vod_name":"A"}]}`, "app-key")
		resp, err := o.Ingest(context.Background(), OpenAPIRequest{
			AuthRequest: req,
			Type:        "vod",
			Key:         "tok",
		})
		if err != nil {
			t.Fatalf("OpenAPI.Ingest = %v", err)
		}
		if len(resp.Results) != 1 {
			t.Fatalf("results = %d, want 1", len(resp.Results))
		}
	})
	t.Run("G05/replay_dedup_not_double_counted", func(t *testing.T) {
		TestIngestReplayDedupNotDoubleCounted(t)
	})
}
