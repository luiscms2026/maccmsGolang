package staticbuild

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seometa"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
)

// --- synthetic providers (no database / network / object storage) ---

// fakeDomains implements DomainProvider over synthetic data.
type fakeDomains struct {
	rows       []seo.DomainRow
	mainDomain string
	err        error
}

func (f *fakeDomains) Rows(context.Context) ([]seo.DomainRow, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.rows, nil
}

func (f *fakeDomains) MainDomain(context.Context) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	return f.mainDomain, nil
}

// fakeContent implements ContentStore over pre-filtered synthetic rows (the
// status/recycled/disabled filtering is the GormStore's responsibility, tested
// in gorm_store_test.go; here the rows are already visible).
type fakeContent struct {
	types []TypeRow
	vods  []VodRow
	err   error
}

func (f *fakeContent) FetchTypes(_ context.Context, afterID int64, limit int) ([]TypeRow, error) {
	if f.err != nil {
		return nil, f.err
	}
	var out []TypeRow
	for _, t := range f.types {
		if t.ID > afterID && len(out) < limit {
			out = append(out, t)
		}
	}
	return out, nil
}

func (f *fakeContent) FetchVods(_ context.Context, afterID int64, limit int) ([]VodRow, error) {
	if f.err != nil {
		return nil, f.err
	}
	var out []VodRow
	for _, v := range f.vods {
		if v.ID > afterID && len(out) < limit {
			out = append(out, v)
		}
	}
	return out, nil
}

// fakeMeta implements MetaProvider; canonical derives from the path so the
// artifact path and meta.canonical are provably consistent (the real
// *seometa.Service does the same via url_rule, exercised in d05_test.go).
type fakeMeta struct {
	domain string
	err    error
}

func (f *fakeMeta) Meta(_ context.Context, path string, _ *int64) (seometa.Meta, error) {
	if f.err != nil {
		return seometa.Meta{}, f.err
	}
	canonical := f.domain + path
	return seometa.Meta{
		Title:       "t",
		Description: "d",
		Keywords:    "k",
		Canonical:   canonical,
		OG:          seometa.OG{Title: "t", Description: "d", Type: "website", URL: canonical},
	}, nil
}

// memStore is an in-memory ObjectStore recording write order and deleted keys.
type memStore struct {
	objects map[string][]byte
	deleted []string
}

func newMemStore() *memStore { return &memStore{objects: map[string][]byte{}} }

func (m *memStore) Write(_ context.Context, key string, data []byte) error {
	m.objects[key] = append([]byte(nil), data...)
	return nil
}

func (m *memStore) Read(_ context.Context, key string) ([]byte, error) {
	if b, ok := m.objects[key]; ok {
		return append([]byte(nil), b...), nil
	}
	return nil, ErrNotFound
}

func (m *memStore) Delete(_ context.Context, key string) error {
	delete(m.objects, key)
	m.deleted = append(m.deleted, key)
	return nil
}

// fixedConfig implements Config with a fixed StaticConfig.
type fixedConfig struct{ cfg StaticConfig }

func (f *fixedConfig) StaticConfig(context.Context) (StaticConfig, error) { return f.cfg, nil }

// defaultURLRule returns a real urlrule.Service with the factory default config
// (id_mode=0 → numeric {en}), so path assertions are meaningful.
func defaultURLRule() URLRule {
	return urlrule.New(urlrule.DefaultConfig(), nil)
}

// newHarness builds a Service over the given synthetic providers.
func newHarness(urlRule URLRule, domains *fakeDomains, content *fakeContent, meta MetaProvider, store *memStore, cfg StaticConfig) *Service {
	s := New(urlRule, domains, content, meta, store, &fixedConfig{cfg: cfg})
	s.now = func() time.Time { return time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC) }
	return s
}

// decodeArtifact unmarshals an artifact's meta.canonical and path for assertions.
func decodeArtifactMeta(t *testing.T, store *memStore, key string) (path, canonical string) {
	t.Helper()
	raw, ok := store.objects[key]
	if !ok {
		t.Fatalf("artifact %q not written", key)
	}
	var probe struct {
		Path string `json:"path"`
		Meta struct {
			Canonical *string `json:"canonical"`
		} `json:"meta"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		t.Fatalf("decode %q: %v", key, err)
	}
	if probe.Meta.Canonical == nil {
		return probe.Path, ""
	}
	return probe.Path, *probe.Meta.Canonical
}

// --- scope / limit validation ---

func TestBuildInvalidScope(t *testing.T) {
	svc := newHarness(defaultURLRule(), &fakeDomains{mainDomain: "main.example"},
		&fakeContent{}, &fakeMeta{domain: "https://main.example"}, newMemStore(),
		StaticConfig{Enabled: true})
	for _, bad := range []string{"", "all", "Vod", "HOME", "typo"} {
		if _, err := svc.Build(context.Background(), bad, 10, nil); err == nil {
			t.Fatalf("Build(scope=%q) err = nil, want invalid-scope error", bad)
		}
	}
}

func TestBuildInvalidLimit(t *testing.T) {
	svc := newHarness(defaultURLRule(), &fakeDomains{mainDomain: "main.example"},
		&fakeContent{}, &fakeMeta{domain: "https://main.example"}, newMemStore(),
		StaticConfig{Enabled: true})
	for _, bad := range []int{0, -1} {
		if _, err := svc.Build(context.Background(), ScopeVod, bad, nil); !errors.Is(err, ErrInvalidLimit) {
			t.Fatalf("Build(limit=%d) err = %v, want ErrInvalidLimit", bad, err)
		}
	}
}

func TestBuildDisabledFailsClosed(t *testing.T) {
	store := newMemStore()
	svc := newHarness(defaultURLRule(), &fakeDomains{mainDomain: "main.example"},
		&fakeContent{vods: []VodRow{{ID: 1}}}, &fakeMeta{domain: "https://main.example"}, store,
		StaticConfig{Enabled: false})

	if _, err := svc.Build(context.Background(), ScopeVod, 10, nil); !errors.Is(err, ErrDisabled) {
		t.Fatalf("Build(disabled) err = %v, want ErrDisabled", err)
	}
	if len(store.objects) != 0 {
		t.Fatalf("disabled build wrote %d objects, want 0 (no side effects)", len(store.objects))
	}
}

func TestBuildMissingDepsFailsClosed(t *testing.T) {
	urlRule := defaultURLRule()
	domains := &fakeDomains{mainDomain: "main.example"}
	content := &fakeContent{}
	meta := &fakeMeta{domain: "https://main.example"}
	store := newMemStore()
	cfg := &fixedConfig{cfg: StaticConfig{Enabled: true}}

	for name, svc := range map[string]*Service{
		"urlRule": New(nil, domains, content, meta, store, cfg),
		"domains": New(urlRule, nil, content, meta, store, cfg),
		"content": New(urlRule, domains, nil, meta, store, cfg),
		"meta":    New(urlRule, domains, content, nil, store, cfg),
		"store":   New(urlRule, domains, content, meta, nil, cfg),
		"config":  New(urlRule, domains, content, meta, store, nil),
	} {
		if _, err := svc.Build(context.Background(), ScopeVod, 10, nil); err == nil {
			t.Fatalf("Build(missing %s) err = nil, want ErrNotWired", name)
		}
	}
}

// --- no_domain skip ---

func TestBuildNoDomainSkips(t *testing.T) {
	store := newMemStore()
	svc := newHarness(defaultURLRule(), &fakeDomains{rows: nil, mainDomain: ""},
		&fakeContent{vods: []VodRow{{ID: 1}}}, &fakeMeta{}, store, StaticConfig{Enabled: true})

	res, err := svc.Build(context.Background(), ScopeVod, 10, nil)
	if err != nil {
		t.Fatalf("Build(no domain) err = %v, want nil (exit-0 skip)", err)
	}
	if res.SkippedReason != "no_domain" || res.Generated != 0 {
		t.Fatalf("Build(no domain) = %+v, want skipped no_domain generated 0", res)
	}
	if len(store.objects) != 0 {
		t.Fatalf("no-domain skip wrote %d objects, want 0", len(store.objects))
	}
}

// --- home ---

func TestBuildHome(t *testing.T) {
	store := newMemStore()
	svc := newHarness(defaultURLRule(), &fakeDomains{mainDomain: "main.example"},
		&fakeContent{}, &fakeMeta{domain: "https://main.example"}, store, StaticConfig{Enabled: true})

	res, err := svc.Build(context.Background(), ScopeHome, 1, nil)
	if err != nil {
		t.Fatalf("Build(home) err = %v", err)
	}
	if res.Generated != 1 || res.Domain != "main.example" {
		t.Fatalf("Build(home) = %+v, want generated 1 domain main.example", res)
	}

	path, canonical := decodeArtifactMeta(t, store, "static/main.example/home/index.json")
	if path != "/" {
		t.Fatalf("home path = %q, want /", path)
	}
	if canonical != "https://main.example/" {
		t.Fatalf("home canonical = %q, want https://main.example/", canonical)
	}

	manifest := store.objects["static/main.example/home/manifest.json"]
	if manifest == nil {
		t.Fatal("home manifest not written")
	}
	var m manifestJSON
	if err := json.Unmarshal(manifest, &m); err != nil {
		t.Fatalf("home manifest decode: %v", err)
	}
	if m.Count != 1 || len(m.Keys) != 1 || m.Keys[0] != "static/main.example/home/index.json" {
		t.Fatalf("home manifest = %+v", m)
	}
}

// --- type / vod path & meta consistency ---

func TestBuildTypeVodPathsAndMetaConsistency(t *testing.T) {
	store := newMemStore()
	svc := newHarness(defaultURLRule(), &fakeDomains{mainDomain: "main.example"},
		&fakeContent{
			types: []TypeRow{{ID: 5, EN: "drama"}},
			vods:  []VodRow{{ID: 42, EN: ""}},
		}, &fakeMeta{domain: "https://main.example"}, store, StaticConfig{Enabled: true})

	if _, err := svc.Build(context.Background(), ScopeType, 10, nil); err != nil {
		t.Fatalf("Build(type) err = %v", err)
	}
	if _, err := svc.Build(context.Background(), ScopeVod, 10, nil); err != nil {
		t.Fatalf("Build(vod) err = %v", err)
	}

	// id_mode=0 factory default → numeric {en} in the path.
	if path, canonical := decodeArtifactMeta(t, store, "static/main.example/type/5.json"); path != "/type/5.html" || canonical != "https://main.example/type/5.html" {
		t.Fatalf("type artifact path=%q canonical=%q, want /type/5.html / https://main.example/type/5.html", path, canonical)
	}
	if path, canonical := decodeArtifactMeta(t, store, "static/main.example/vod/42.json"); path != "/vod/42.html" || canonical != "https://main.example/vod/42.html" {
		t.Fatalf("vod artifact path=%q canonical=%q, want /vod/42.html / https://main.example/vod/42.html", path, canonical)
	}
}

// --- limit hard cap ---

func TestBuildLimitHardCap(t *testing.T) {
	store := newMemStore()
	vods := make([]VodRow, 8)
	for i := range vods {
		vods[i] = VodRow{ID: int64(i + 1)}
	}
	svc := newHarness(defaultURLRule(), &fakeDomains{mainDomain: "main.example"},
		&fakeContent{vods: vods}, &fakeMeta{domain: "https://main.example"}, store, StaticConfig{Enabled: true})

	res, err := svc.Build(context.Background(), ScopeVod, 3, nil)
	if err != nil {
		t.Fatalf("Build(limit=3) err = %v", err)
	}
	if res.Generated != 3 {
		t.Fatalf("generated = %d, want 3", res.Generated)
	}
	for i := 1; i <= 3; i++ {
		if _, ok := store.objects["static/main.example/vod/"+itoa(i)+".json"]; !ok {
			t.Fatalf("vod/%d.json not written", i)
		}
	}
	if _, ok := store.objects["static/main.example/vod/4.json"]; ok {
		t.Fatal("vod/4.json written despite limit=3")
	}
}

// --- idempotency + stale cleanup ---

func TestBuildIdempotentAndCleansStaleOnShrink(t *testing.T) {
	store := newMemStore()
	vods := make([]VodRow, 6)
	for i := range vods {
		vods[i] = VodRow{ID: int64(i + 1)}
	}
	svc := newHarness(defaultURLRule(), &fakeDomains{mainDomain: "main.example"},
		&fakeContent{vods: vods}, &fakeMeta{domain: "https://main.example"}, store, StaticConfig{Enabled: true})

	if _, err := svc.Build(context.Background(), ScopeVod, 4, nil); err != nil {
		t.Fatalf("first Build: %v", err)
	}
	m1 := append([]byte(nil), store.objects["static/main.example/vod/manifest.json"]...)

	if _, err := svc.Build(context.Background(), ScopeVod, 4, nil); err != nil {
		t.Fatalf("second Build: %v", err)
	}
	m2 := store.objects["static/main.example/vod/manifest.json"]
	if string(m2) != string(m1) {
		t.Fatalf("idempotent re-run changed manifest:\n%s\n%s", m1, m2)
	}

	// Shrink to limit=2: stale vod/3.json and vod/4.json must be deleted.
	store.deleted = nil
	if _, err := svc.Build(context.Background(), ScopeVod, 2, nil); err != nil {
		t.Fatalf("third Build: %v", err)
	}
	for _, key := range []string{"static/main.example/vod/1.json", "static/main.example/vod/2.json"} {
		if _, ok := store.objects[key]; !ok {
			t.Fatalf("surviving key %q missing", key)
		}
	}
	for _, key := range []string{"static/main.example/vod/3.json", "static/main.example/vod/4.json"} {
		if _, ok := store.objects[key]; ok {
			t.Fatalf("stale key %q not deleted", key)
		}
	}
}

// --- interruption ---

func TestBuildInterruptionSkipsManifest(t *testing.T) {
	store := newMemStore()
	vods := make([]VodRow, 6)
	for i := range vods {
		vods[i] = VodRow{ID: int64(i + 1)}
	}
	svc := newHarness(defaultURLRule(), &fakeDomains{mainDomain: "main.example"},
		&fakeContent{vods: vods}, &fakeMeta{domain: "https://main.example"}, store, StaticConfig{Enabled: true})

	calls := 0
	shouldStop := func() bool { calls++; return calls > 2 }

	res, err := svc.Build(context.Background(), ScopeVod, 6, shouldStop)
	if err != nil {
		t.Fatalf("Build(interrupted) err = %v", err)
	}
	if !res.Interrupted || res.Generated != 2 {
		t.Fatalf("Build(interrupted) = %+v, want interrupted generated 2", res)
	}
	// 中断运行不落 manifest。
	if _, ok := store.objects["static/main.example/vod/manifest.json"]; ok {
		t.Fatal("interrupted run wrote a manifest")
	}
	// 已写的产物完整。
	if path, canonical := decodeArtifactMeta(t, store, "static/main.example/vod/1.json"); path != "/vod/1.html" || canonical != "https://main.example/vod/1.html" {
		t.Fatalf("interrupted artifact path=%q canonical=%q", path, canonical)
	}

	// 下一次完整运行：结果与从未中断一致。
	res2, err := svc.Build(context.Background(), ScopeVod, 6, nil)
	if err != nil {
		t.Fatalf("complete Build: %v", err)
	}
	if res2.Interrupted || res2.Generated != 6 {
		t.Fatalf("complete Build = %+v, want not-interrupted generated 6", res2)
	}
}

// --- error propagation ---

func TestBuildPropagatesErrors(t *testing.T) {
	t.Run("domain_error", func(t *testing.T) {
		boom := errors.New("domain read failed")
		svc := newHarness(defaultURLRule(), &fakeDomains{err: boom}, &fakeContent{}, &fakeMeta{}, newMemStore(), StaticConfig{Enabled: true})
		if _, err := svc.Build(context.Background(), ScopeVod, 10, nil); err != boom {
			t.Fatalf("Build(domain error) err = %v, want raw error", err)
		}
	})
	t.Run("content_error", func(t *testing.T) {
		boom := errors.New("content read failed")
		svc := newHarness(defaultURLRule(), &fakeDomains{mainDomain: "d.example"}, &fakeContent{err: boom}, &fakeMeta{}, newMemStore(), StaticConfig{Enabled: true})
		if _, err := svc.Build(context.Background(), ScopeVod, 10, nil); err != boom {
			t.Fatalf("Build(content error) err = %v, want raw error", err)
		}
	})
	t.Run("meta_error", func(t *testing.T) {
		boom := errors.New("meta render failed")
		svc := newHarness(defaultURLRule(), &fakeDomains{mainDomain: "d.example"}, &fakeContent{vods: []VodRow{{ID: 1}}}, &fakeMeta{err: boom}, newMemStore(), StaticConfig{Enabled: true})
		if _, err := svc.Build(context.Background(), ScopeVod, 10, nil); err != boom {
			t.Fatalf("Build(meta error) err = %v, want raw error", err)
		}
	})
}

// itoa is a tiny helper to avoid importing strconv in tests.
func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	digits := []byte{}
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

// TestMetaJSONShape pins the artifact meta JSON shape: empty alternate/hreflang
// marshal to [] (not null) and an empty canonical marshal to null (v11
// json_encode of an empty-array / null value).
func TestMetaJSONShape(t *testing.T) {
	m := metaJSONFrom(seometa.Meta{Title: "t", OG: seometa.OG{Title: "t"}})
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	got := string(b)
	want := `{"title":"t","description":"","keywords":"","canonical":null,"alternate":[],"hreflang":[],"og":{"title":"t","description":"","type":"","url":null}}`
	if got != want {
		t.Fatalf("metaJSON = %s\nwant      %s", got, want)
	}
}
