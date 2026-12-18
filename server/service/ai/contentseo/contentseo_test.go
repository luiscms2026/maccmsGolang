package contentseo

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/driver"
)

func seoConfig() ConfigProvider {
	return func() Config {
		return Config{
			Enabled:  true,
			APIKey:   "synthetic-key",
			Provider: "openai",
			APIBase:  "https://example.invalid/v1",
			Model:    "gpt-4o-mini",
			Timeout:  20,
			SiteName: "Test Site",
		}
	}
}

func newService(store Store, cfg ConfigProvider, d driver.Driver, inv Invalidator) *Service {
	return New(store, cfg, d, inv)
}

func assertCode(t *testing.T, err error, want string) {
	t.Helper()
	if got := Code(err); got != want {
		t.Fatalf("code = %q, want %q (err=%v)", got, want, err)
	}
}

func sha1hex(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// recordInvalidator records every (mid, rid) it is asked to invalidate.
type recordInvalidator struct{ calls [][2]int64 }

func (r *recordInvalidator) Invalidate(_ context.Context, mid, rid int64) {
	r.calls = append(r.calls, [2]int64{mid, rid})
}

func seedVod(store *MemoryStore) {
	store.SeedContent(MidVod, 7, Content{
		Name:    "Interstellar",
		Sub:     "A journey",
		Content: "$$$<p>Space <b>exploration</b>.</p>",
		Blurb:   "A crew travels through a wormhole.",
		Year:    "2014",
		Area:    "USA",
		Lang:    "en",
	})
	store.SeedClassNames(MidVod, 7, []string{"Sci-Fi"})
	store.SeedTagNames(MidVod, 7, []string{"space"})
}

// seedArt seeds an article row for mid=2 (v11 SeoAiService 2=>art).
func seedArt(store *MemoryStore) {
	store.SeedContent(MidArt, 11, Content{
		Name:    "The Art of Go",
		Sub:     "",
		Content: "$$$<p>An in-depth article.</p>",
		Blurb:   "A deep dive into Go.",
		Year:    "2024",
		Area:    "CN",
		Lang:    "zh-Hans",
	})
	store.SeedClassNames(MidArt, 11, []string{"Tech"})
	store.SeedTagNames(MidArt, 11, []string{"go"})
}

// seedManga seeds a manga row for mid=8 (v11 SeoAiService 8=>manga).
func seedManga(store *MemoryStore) {
	store.SeedContent(MidManga, 21, Content{
		Name:    "Comic Title",
		Sub:     "Vol 1",
		Content: "$$$<p>Comic pages.</p>",
		Blurb:   "A comic synopsis.",
		Year:    "2023",
		Area:    "JP",
		Lang:    "ja",
	})
	store.SeedClassNames(MidManga, 21, []string{"Action"})
	store.SeedTagNames(MidManga, 21, []string{"hero"})
}

func modelJSON() string {
	return `{"title":"Interstellar (2014)","keywords":["sci-fi","space"],"description":"A journey through a wormhole."}`
}

// TestD14 is the domain acceptance entry for the D14 content-SEO slice
// (docs/AGENTS.md TestDxx; run with -run '^TestD14$'). It aggregates the two
// trace.tsv contract items for /admin/ai/content/{mid}/{id}/seo:
//
//	V03332 (GET  read,     permission ai_suggestion.read)
//	V03373 (POST generate, permission ai_suggestion.create)
//
// covering the three required outcomes: generate → read-back status=1 with a
// correct source_hash; AI failure → fallback status=2; invalid mid/lang → 422.
func TestD14(t *testing.T) {
	ctx := context.Background()

	t.Run("V03373/generate_persists_status_1_and_readback_matches_source_hash", func(t *testing.T) {
		store := NewMemoryStore()
		seedVod(store)
		fake := &driver.FakeDriver{Result: driver.Result{Text: modelJSON(), OutputTokens: 42}}
		svc := newService(store, seoConfig(), fake, nil)

		p, err := svc.Prepare(ctx, MidVod, 7, "en")
		if err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		wantHash := p.SourceHash()
		if len(wantHash) != 40 {
			t.Fatalf("source_hash = %q, want a 40-char sha1 hex", wantHash)
		}

		got, err := svc.Generate(ctx, p)
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if got.GenerationStatus != "generated" {
			t.Fatalf("GenerationStatus = %q, want generated", got.GenerationStatus)
		}
		if got.SourceHash != wantHash {
			t.Fatalf("Generate SourceHash = %q, want %q", got.SourceHash, wantHash)
		}
		if len(fake.Calls) != 1 {
			t.Fatalf("driver calls = %d, want 1", len(fake.Calls))
		}

		// Read back through the service (V03332).
		found, err := svc.Find(ctx, MidVod, 7, "en")
		if err != nil {
			t.Fatalf("Find: %v", err)
		}
		if found == nil {
			t.Fatal("Find returned nil, want the generated result")
		}
		if found.GenerationStatus != "generated" {
			t.Fatalf("Find GenerationStatus = %q, want generated", found.GenerationStatus)
		}
		if found.SourceHash != wantHash {
			t.Fatalf("Find SourceHash = %q, want %q", found.SourceHash, wantHash)
		}
		if found.Title != "Interstellar (2014)" || found.Description == "" || found.Keywords == "" {
			t.Fatalf("Find result = %+v, want title/keywords/description", found)
		}

		// The stored row carries status=1, provider/model and the same hash.
		row, err := store.FindResult(ctx, MidVod, 7, "en")
		if err != nil {
			t.Fatalf("store.FindResult: %v", err)
		}
		if row == nil {
			t.Fatal("store.FindResult returned nil")
		}
		if row.Status != StatusGenerated {
			t.Fatalf("stored status = %d, want 1", row.Status)
		}
		if row.SourceHash != wantHash {
			t.Fatalf("stored SourceHash = %q, want %q", row.SourceHash, wantHash)
		}
		if row.Provider != "openai" || row.Model != "gpt-4o-mini" {
			t.Fatalf("stored provider/model = %q/%q, want openai/gpt-4o-mini", row.Provider, row.Model)
		}
	})

	t.Run("V03332/read_without_prior_generation_returns_nil", func(t *testing.T) {
		store := NewMemoryStore()
		seedVod(store)
		svc := newService(store, seoConfig(), &driver.FakeDriver{}, nil)

		if _, err := svc.Prepare(ctx, MidVod, 7, "en"); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		found, err := svc.Find(ctx, MidVod, 7, "en")
		if err != nil {
			t.Fatalf("Find: %v", err)
		}
		if found != nil {
			t.Fatalf("Find = %+v, want nil when nothing generated", found)
		}
	})

	t.Run("V03373/ai_failure_falls_back_to_status_2", func(t *testing.T) {
		store := NewMemoryStore()
		seedVod(store)
		fake := &driver.FakeDriver{Err: &driver.NetworkError{Kind: driver.KindServerError, StatusCode: 500}}
		svc := newService(store, seoConfig(), fake, nil)

		p, err := svc.Prepare(ctx, MidVod, 7, "en")
		if err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		got, err := svc.Generate(ctx, p)
		if err != nil {
			t.Fatalf("Generate: %v", err)
		}
		if got.GenerationStatus != "fallback" {
			t.Fatalf("GenerationStatus = %q, want fallback", got.GenerationStatus)
		}
		if len(fake.Calls) != 1 {
			t.Fatalf("driver calls = %d, want 1 (the failing call)", len(fake.Calls))
		}

		row, err := store.FindResult(ctx, MidVod, 7, "en")
		if err != nil {
			t.Fatalf("store.FindResult: %v", err)
		}
		if row == nil {
			t.Fatal("store.FindResult returned nil, want a persisted fallback row")
		}
		if row.Status != StatusFallback {
			t.Fatalf("stored status = %d, want 2 (fallback)", row.Status)
		}
		if row.Provider != "fallback" {
			t.Fatalf("stored provider = %q, want fallback", row.Provider)
		}
		if row.Title == "" {
			t.Fatal("fallback title is empty")
		}
	})

	t.Run("V03373/invalid_mid_or_lang_returns_422", func(t *testing.T) {
		store := NewMemoryStore()
		seedVod(store)
		svc := newService(store, seoConfig(), &driver.FakeDriver{}, nil)

		_, err := svc.Prepare(ctx, 999, 7, "en")
		assertCode(t, err, CodeValidationFailed)

		_, err = svc.Prepare(ctx, MidVod, 7, "xx")
		assertCode(t, err, CodeValidationFailed)
	})

	t.Run("V03373/meili_mid_12_is_not_a_seo_manga_mid", func(t *testing.T) {
		// The seo_ai_result domain uses 8=manga (v11 SeoAiService), not the
		// site-wide MeiliMid 12=manga used by search/ai_suggestion. mid=12 must
		// be rejected with 422 here.
		store := NewMemoryStore()
		seedVod(store)
		svc := newService(store, seoConfig(), &driver.FakeDriver{}, nil)

		_, err := svc.Prepare(ctx, 12, 21, "en")
		assertCode(t, err, CodeValidationFailed)
	})

	t.Run("V03373/nonpositive_rid_returns_422", func(t *testing.T) {
		store := NewMemoryStore()
		seedVod(store)
		svc := newService(store, seoConfig(), &driver.FakeDriver{}, nil)

		for _, rid := range []int64{0, -1} {
			if _, err := svc.Prepare(ctx, MidVod, rid, "en"); Code(err) != CodeValidationFailed {
				t.Fatalf("Prepare(mid=1, rid=%d) code = %q, want validation_failed", rid, Code(err))
			}
		}
	})

	t.Run("V03373/art_mid_2_generates_and_reads_back", func(t *testing.T) {
		store := NewMemoryStore()
		seedArt(store)
		fake := &driver.FakeDriver{Result: driver.Result{Text: modelJSON(), OutputTokens: 9}}
		svc := newService(store, seoConfig(), fake, nil)

		p, err := svc.Prepare(ctx, MidArt, 11, "zh-Hans")
		if err != nil {
			t.Fatalf("Prepare(art): %v", err)
		}
		if p.Mid != MidArt {
			t.Fatalf("payload mid = %d, want %d", p.Mid, MidArt)
		}
		got, err := svc.Generate(ctx, p)
		if err != nil {
			t.Fatalf("Generate(art): %v", err)
		}
		if got.GenerationStatus != "generated" {
			t.Fatalf("art GenerationStatus = %q, want generated", got.GenerationStatus)
		}
		if req := fake.Calls[0]; !strings.Contains(req.Prompt, "an article") {
			t.Fatalf("art prompt kind = %q, want 'an article'", req.Prompt)
		}
		found, err := svc.Find(ctx, MidArt, 11, "zh-Hans")
		if err != nil || found == nil || found.GenerationStatus != "generated" {
			t.Fatalf("art read-back = %+v, err=%v, want generated", found, err)
		}
	})

	t.Run("V03373/manga_mid_8_generates_and_prompt_says_comic", func(t *testing.T) {
		store := NewMemoryStore()
		seedManga(store)
		fake := &driver.FakeDriver{Result: driver.Result{Text: modelJSON(), OutputTokens: 9}}
		svc := newService(store, seoConfig(), fake, nil)

		p, err := svc.Prepare(ctx, MidManga, 21, "ja")
		if err != nil {
			t.Fatalf("Prepare(manga): %v", err)
		}
		if p.Mid != 8 {
			t.Fatalf("payload mid = %d, want 8", p.Mid)
		}
		got, err := svc.Generate(ctx, p)
		if err != nil {
			t.Fatalf("Generate(manga): %v", err)
		}
		if got.GenerationStatus != "generated" {
			t.Fatalf("manga GenerationStatus = %q, want generated", got.GenerationStatus)
		}
		if req := fake.Calls[0]; !strings.Contains(req.Prompt, "a comic") {
			t.Fatalf("manga prompt kind = %q, want 'a comic'", req.Prompt)
		}
		row, err := store.FindResult(ctx, MidManga, 21, "ja")
		if err != nil || row == nil || row.Status != StatusGenerated || row.Mid != 8 {
			t.Fatalf("manga stored row = %+v, err=%v, want status=1 mid=8", row, err)
		}
	})

	t.Run("V03373/missing_content_returns_404", func(t *testing.T) {
		store := NewMemoryStore()
		seedVod(store)
		svc := newService(store, seoConfig(), &driver.FakeDriver{}, nil)

		_, err := svc.Prepare(ctx, MidVod, 4242, "en")
		assertCode(t, err, CodeNotFound)
	})
}

func TestGenerateDisabledConfigFallsBackWithoutDriverCall(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	seedVod(store)
	fake := &driver.FakeDriver{Result: driver.Result{Text: modelJSON()}}
	cfg := func() Config {
		return Config{Enabled: false, APIKey: "synthetic-key", Provider: "openai", SiteName: "Test Site"}
	}
	svc := newService(store, cfg, fake, nil)

	p, err := svc.Prepare(ctx, MidVod, 7, "en")
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	got, err := svc.Generate(ctx, p)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if got.GenerationStatus != "fallback" {
		t.Fatalf("GenerationStatus = %q, want fallback", got.GenerationStatus)
	}
	if len(fake.Calls) != 0 {
		t.Fatalf("disabled config must not call the driver, got %d calls", len(fake.Calls))
	}
}

func TestGenerateNonOpenAIProviderFallsBack(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	seedVod(store)
	fake := &driver.FakeDriver{Result: driver.Result{Text: modelJSON()}}
	cfg := func() Config {
		return Config{Enabled: true, APIKey: "synthetic-key", Provider: "gemini", SiteName: "Test Site"}
	}
	svc := newService(store, cfg, fake, nil)

	p, _ := svc.Prepare(ctx, MidVod, 7, "en")
	got, err := svc.Generate(ctx, p)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if got.GenerationStatus != "fallback" {
		t.Fatalf("GenerationStatus = %q, want fallback (provider != openai)", got.GenerationStatus)
	}
	if len(fake.Calls) != 0 {
		t.Fatalf("non-openai provider must not call the driver, got %d calls", len(fake.Calls))
	}
}

func TestGenerateInvalidJSONFallsBack(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	seedVod(store)
	fake := &driver.FakeDriver{Result: driver.Result{Text: "not json at all"}}
	svc := newService(store, seoConfig(), fake, nil)

	p, _ := svc.Prepare(ctx, MidVod, 7, "en")
	got, err := svc.Generate(ctx, p)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if got.GenerationStatus != "fallback" {
		t.Fatalf("GenerationStatus = %q, want fallback (invalid JSON)", got.GenerationStatus)
	}
}

func TestGenerateEmptyTitleFallsBack(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	seedVod(store)
	fake := &driver.FakeDriver{Result: driver.Result{Text: `{"title":"   ","keywords":["x"],"description":"d"}`}}
	svc := newService(store, seoConfig(), fake, nil)

	p, _ := svc.Prepare(ctx, MidVod, 7, "en")
	got, err := svc.Generate(ctx, p)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if got.GenerationStatus != "fallback" {
		t.Fatalf("GenerationStatus = %q, want fallback (empty normalized title)", got.GenerationStatus)
	}
}

func TestGenerateShapesDriverRequest(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	seedVod(store)
	fake := &driver.FakeDriver{Result: driver.Result{Text: modelJSON()}}
	svc := newService(store, seoConfig(), fake, nil)

	p, _ := svc.Prepare(ctx, MidVod, 7, "en")
	if _, err := svc.Generate(ctx, p); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	req := fake.Calls[0]
	if req.Endpoint != "https://example.invalid/v1/chat/completions" {
		t.Fatalf("endpoint = %q", req.Endpoint)
	}
	if req.Model != "gpt-4o-mini" || req.Secret != "synthetic-key" {
		t.Fatalf("model/secret = %q/%q", req.Model, req.Secret)
	}
	if req.MaxOutputTokens != 512 {
		t.Fatalf("max_output_tokens = %d, want 512", req.MaxOutputTokens)
	}
	if req.Temperature == nil || *req.Temperature != 0.4 {
		t.Fatalf("temperature = %v, want 0.4", req.Temperature)
	}
	if !req.JSONObject {
		t.Fatal("json_object must be true")
	}
	if req.SystemPrompt != "Return strict JSON with keys title, keywords, description." {
		t.Fatalf("system prompt = %q", req.SystemPrompt)
	}
}

func TestFallbackBuildsFromPayload(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	store.SeedContent(MidVod, 7, Content{
		Name: "Interstellar", Sub: "A journey", Content: "$$$<p>Deep space.</p>",
		Blurb: "", Year: "2014", Area: "USA", Lang: "en",
	})
	store.SeedClassNames(MidVod, 7, []string{"Sci-Fi"})
	store.SeedTagNames(MidVod, 7, []string{"space"})
	// No driver → failClosedDriver → fallback.
	svc := newService(store, seoConfig(), nil, nil)

	p, err := svc.Prepare(ctx, MidVod, 7, "en")
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if p.Content != "Deep space." {
		t.Fatalf("prepared content = %q, want tags and $$$ stripped", p.Content)
	}

	got, err := svc.Generate(ctx, p)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if got.GenerationStatus != "fallback" {
		t.Fatalf("GenerationStatus = %q, want fallback", got.GenerationStatus)
	}
	if got.Title != "Interstellar - Test Site" {
		t.Fatalf("fallback title = %q, want %q", got.Title, "Interstellar - Test Site")
	}
	if got.Description != "Deep space." {
		t.Fatalf("fallback description = %q, want the content (blurb empty)", got.Description)
	}
	// keywords join name/subtitle/class/tag/year/area/content_lang (name and
	// content_lang are both "en"; de-duplication keeps one).
	if got.Keywords != "Interstellar,A journey,Sci-Fi,space,2014,USA,en" {
		t.Fatalf("fallback keywords = %q", got.Keywords)
	}
}

func TestRegenerateOverwritesSameUniqueKey(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	seedVod(store)
	fake := &driver.FakeDriver{Result: driver.Result{Text: modelJSON()}}
	svc := newService(store, seoConfig(), fake, nil)

	p, _ := svc.Prepare(ctx, MidVod, 7, "en")
	if _, err := svc.Generate(ctx, p); err != nil {
		t.Fatalf("first Generate: %v", err)
	}
	first, _ := store.FindResult(ctx, MidVod, 7, "en")
	if first == nil {
		t.Fatal("first row missing")
	}

	// Different model response, same (mid, rid, lang) → update in place.
	fake.Result = driver.Result{Text: `{"title":"Interstellar 2","keywords":["x"],"description":"y"}`}
	if _, err := svc.Generate(ctx, p); err != nil {
		t.Fatalf("second Generate: %v", err)
	}
	second, _ := store.FindResult(ctx, MidVod, 7, "en")
	if second == nil {
		t.Fatal("second row missing")
	}
	if second.ID != first.ID {
		t.Fatalf("id changed on re-generate: %d → %d (must keep the UK row)", first.ID, second.ID)
	}
	if second.CreatedAt != first.CreatedAt {
		t.Fatalf("created_at changed on re-generate: %q → %q", first.CreatedAt, second.CreatedAt)
	}
	if second.Title != "Interstellar 2" {
		t.Fatalf("title not refreshed: %q", second.Title)
	}
	if store.RowCount() != 1 {
		t.Fatalf("row count = %d, want 1 (single UK row)", store.RowCount())
	}
}

func TestInvalidatorCalledAfterPersist(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	seedVod(store)
	fake := &driver.FakeDriver{Result: driver.Result{Text: modelJSON()}}
	inv := &recordInvalidator{}
	svc := newService(store, seoConfig(), fake, inv)

	p, _ := svc.Prepare(ctx, MidVod, 7, "en")
	if _, err := svc.Generate(ctx, p); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(inv.calls) != 1 || inv.calls[0] != [2]int64{MidVod, 7} {
		t.Fatalf("invalidator calls = %v, want [(1,7)]", inv.calls)
	}
}

func TestSourceHashMatchesCanonicalJSON(t *testing.T) {
	p := Payload{
		Mid: 1, RID: 2, ObjID: 2, Lang: "en",
		TargetLang: "English", TargetLanguage: "English",
		Name: "A", Subtitle: "", Blurb: "", Content: "", Class: "", Tag: "",
		Year: "2020", Area: "", ContentLang: "", SiteName: "",
	}
	canonical := `{"mid":1,"rid":2,"obj_id":2,"lang":"en","target_lang":"English","target_language":"English","name":"A","subtitle":"","blurb":"","content":"","class":"","tag":"","year":"2020","area":"","content_lang":"","site_name":""}`
	want := sha1hex(canonical)
	if got := p.SourceHash(); got != want {
		t.Fatalf("SourceHash = %q, want %q", got, want)
	}
}

func TestSourceHashChangesWithContent(t *testing.T) {
	a := Payload{Mid: 1, RID: 2, Lang: "en", Name: "A", Year: "2020"}
	b := a
	b.Year = "2021"
	if a.SourceHash() == b.SourceHash() {
		t.Fatal("source_hash must change when the source payload changes")
	}
}

func TestNormalize(t *testing.T) {
	seo := normalizeDecoded(map[string]any{
		"title":       "  <b>Hello</b> World  ",
		"keywords":    " sci-fi, space ，科幻、sci-fi;space|adventure ",
		"description": "  A <i>long</i>\n\n  journey   through space.  ",
	})
	if seo.Title != "Hello World" {
		t.Fatalf("title = %q", seo.Title)
	}
	if seo.Keywords != "sci-fi,space,科幻,adventure" {
		t.Fatalf("keywords = %q", seo.Keywords)
	}
	if seo.Description != "A long journey through space." {
		t.Fatalf("description = %q", seo.Description)
	}
}

func TestNormalizeKeywordsArrayInput(t *testing.T) {
	seo := normalizeDecoded(map[string]any{
		"title":    "T",
		"keywords": []any{"b", "a", "b", "  c  "},
	})
	if seo.Keywords != "b,a,c" {
		t.Fatalf("keywords = %q, want b,a,c (deduped, trimmed)", seo.Keywords)
	}
}

func TestNormalizeKeywordsCap12And500(t *testing.T) {
	parts := make([]any, 20)
	for i := range parts {
		parts[i] = "k" + string(rune('a'+i))
	}
	seo := normalizeDecoded(map[string]any{"title": "T", "keywords": parts})
	// 12 keywords, joined by "," → 12*2 + 11 commas = 35 chars < 500.
	want := "ka,kb,kc,kd,ke,kf,kg,kh,ki,kj,kk,kl"
	if seo.Keywords != want {
		t.Fatalf("keywords = %q, want %q", seo.Keywords, want)
	}
}

func TestCutRunesAndStripTags(t *testing.T) {
	if got := cutRunes("你好世界", 2); got != "你好" {
		t.Fatalf("cutRunes = %q, want 你好", got)
	}
	if got := stripTags("<p>a<b>b</b>c"); got != "abc" {
		t.Fatalf("stripTags = %q, want abc", got)
	}
	if got := stripTags("dangling <tag"); got != "dangling " {
		t.Fatalf("stripTags dangling = %q", got)
	}
}

// TestAllNineLanguagesAccepted locks the nine-language whitelist (v11
// SeoAiService::LANGUAGES): every code must pass Prepare, and none may be
// silently rejected.
func TestAllNineLanguagesAccepted(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	seedVod(store)
	svc := newService(store, seoConfig(), &driver.FakeDriver{}, nil)

	if len(LANGUAGES) != 9 {
		t.Fatalf("LANGUAGES = %d entries, want 9", len(LANGUAGES))
	}
	for lang := range LANGUAGES {
		p, err := svc.Prepare(ctx, MidVod, 7, lang)
		if err != nil {
			t.Fatalf("Prepare(lang=%q): %v", lang, err)
		}
		if p.Lang != lang || p.TargetLanguage != LANGUAGES[lang] {
			t.Fatalf("payload lang/target = %q/%q, want %q/%q", p.Lang, p.TargetLanguage, lang, LANGUAGES[lang])
		}
	}
}

// errorStore is a Store whose operations return a synthetic failure, used to
// assert that store failures propagate to the caller (never silently swallowed).
type errorStore struct{ err error }

func (e errorStore) FindContent(context.Context, int64, int64) (*Content, bool, error) {
	return nil, false, e.err
}
func (e errorStore) ClassNames(context.Context, int64, int64) ([]string, error) {
	return nil, e.err
}
func (e errorStore) TagNames(context.Context, int64, int64) ([]string, error) {
	return nil, e.err
}
func (e errorStore) FindResult(context.Context, int64, int64, string) (*Row, error) {
	return nil, e.err
}
func (e errorStore) UpsertResult(context.Context, Row) error { return e.err }

func TestStoreErrorPropagates(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("synthetic store failure")
	svc := newService(errorStore{err: boom}, seoConfig(), &driver.FakeDriver{}, nil)

	if _, err := svc.Prepare(ctx, MidVod, 7, "en"); err == nil || err.Error() != boom.Error() {
		t.Fatalf("Prepare store error = %v, want %v", err, boom)
	}

	// Upsert path: build a valid payload, then fail the persist.
	store := NewMemoryStore()
	seedVod(store)
	failing := &failOnUpsertStore{MemoryStore: store, err: boom}
	svc = newService(failing, seoConfig(), &driver.FakeDriver{}, nil)
	p, err := svc.Prepare(ctx, MidVod, 7, "en")
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	if _, err := svc.Generate(ctx, p); err == nil || err.Error() != boom.Error() {
		t.Fatalf("Generate upsert error = %v, want %v", err, boom)
	}
}

// failOnUpsertStore delegates everything to the embedded MemoryStore except
// UpsertResult, which returns a synthetic error.
type failOnUpsertStore struct {
	*MemoryStore
	err error
}

func (f *failOnUpsertStore) UpsertResult(context.Context, Row) error { return f.err }

func TestContractSatisfied(t *testing.T) {
	var _ Store = (*MemoryStore)(nil)
	var _ Store = nilStore{}
	var _ driver.Driver = (*driver.FakeDriver)(nil)
	var _ Invalidator = noopInvalidator{}
	var _ Invalidator = (*recordInvalidator)(nil)
}
