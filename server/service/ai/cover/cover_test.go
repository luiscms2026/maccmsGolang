package cover

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/budget"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/driver"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

func testConfig() Config {
	return Config{Enabled: true, APIKey: "synthetic-key", PromptSuffix: ""}
}

func newService(store Store, cfg Config, img ImageGenerator, imgStore ImageStore, bg BudgetGuard) *Service {
	return New(store, func() Config { return cfg }, img, imgStore, bg, nil)
}

func assertCode(t *testing.T, err error, want string) {
	t.Helper()
	if got := Code(err); got != want {
		t.Fatalf("code = %q, want %q (err=%v)", got, want, err)
	}
}

func pngDataURL(b []byte) string {
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(b)
}

// ───────────────────── gates ─────────────────────

func TestPrepareGates(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(Vod{ID: 1, Name: "Foo"})

	t.Run("disabled", func(t *testing.T) {
		svc := newService(store, Config{Enabled: false, APIKey: "k"}, nil, nil, nil)
		_, err := svc.Prepare(context.Background(), 1, "")
		assertCode(t, err, CodeDisabled)
	})

	t.Run("key_missing", func(t *testing.T) {
		svc := newService(store, Config{Enabled: true, APIKey: "  "}, nil, nil, nil)
		_, err := svc.Prepare(context.Background(), 1, "")
		assertCode(t, err, CodeKeyMissing)
	})

	t.Run("not_found", func(t *testing.T) {
		svc := newService(store, testConfig(), nil, nil, nil)
		_, err := svc.Prepare(context.Background(), 999, "")
		assertCode(t, err, CodeNotFound)
	})
}

// ───────────────────── generate / revert ─────────────────────

func TestGenerateUpdatesPicAndBacksUpOriginal(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(Vod{ID: 1, Name: "Interstellar", Pic: "old.jpg", PicThumb: "old-thumb.jpg", PicOriginal: "", TypeID: 2})

	raw := []byte("synthetic-png-bytes")
	img := &FakeImageGenerator{Result: ImageResult{Pic: pngDataURL(raw), OutputTokens: 7}}
	imgStore := &fakeImageStore{Stored: Stored{Pic: "uploads/20261217/abc.png", PicThumb: "uploads/20261217/abc-thumb.png"}}
	svc := newService(store, testConfig(), img, imgStore, nil)

	p, err := svc.Prepare(context.Background(), 1, "")
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	res, err := svc.Generate(context.Background(), p)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}

	if len(img.Calls) != 1 || !strings.Contains(img.Calls[0], "Title: Interstellar") {
		t.Fatalf("image prompt = %q, want it to contain the title", img.Calls)
	}
	if len(imgStore.storedBytes) != 1 || string(imgStore.storedBytes[0]) != string(raw) {
		t.Fatalf("stored bytes = %v, want the decoded data URL bytes", imgStore.storedBytes)
	}

	v, _ := store.Vod(1)
	if v.Pic != "uploads/20261217/abc.png" {
		t.Fatalf("vod.pic = %q, want generated pic", v.Pic)
	}
	if v.PicThumb != "uploads/20261217/abc-thumb.png" {
		t.Fatalf("vod.pic_thumb = %q, want generated thumb", v.PicThumb)
	}
	if v.PicOriginal != "old.jpg" {
		t.Fatalf("vod.pic_original = %q, want first-generation backup %q", v.PicOriginal, "old.jpg")
	}
	if res.Pic != "uploads/20261217/abc.png" || res.PicOriginal != "old.jpg" {
		t.Fatalf("result = %+v, want pic + backed-up original", res)
	}

	// revert restores the pre-generation cover and clears the backup.
	rev, err := svc.Revert(context.Background(), 1)
	if err != nil {
		t.Fatalf("Revert: %v", err)
	}
	v2, _ := store.Vod(1)
	if v2.Pic != "old.jpg" {
		t.Fatalf("after revert vod.pic = %q, want %q", v2.Pic, "old.jpg")
	}
	if v2.PicOriginal != "" {
		t.Fatalf("after revert vod.pic_original = %q, want empty", v2.PicOriginal)
	}
	if rev.Pic != "old.jpg" || rev.PicOriginal != "" {
		t.Fatalf("revert result = %+v, want restored pic + empty original", rev)
	}
}

func TestGenerateHTTPSFetch(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(Vod{ID: 1, Name: "Foo", Pic: "old.jpg"})

	img := &FakeImageGenerator{Result: ImageResult{Pic: "https://cdn.example/covers/x.png", OutputTokens: 3}}
	imgStore := &fakeImageStore{Stored: Stored{Pic: "uploads/x.png", PicThumb: ""}}
	svc := newService(store, testConfig(), img, imgStore, nil)

	p, _ := svc.Prepare(context.Background(), 1, "")
	if _, err := svc.Generate(context.Background(), p); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(imgStore.fetchedURLs) != 1 || imgStore.fetchedURLs[0] != "https://cdn.example/covers/x.png" {
		t.Fatalf("fetched URLs = %v, want the https URL", imgStore.fetchedURLs)
	}
	if len(imgStore.storedBytes) != 0 {
		t.Fatalf("data path must not be used for an https cover, got %d stored blobs", len(imgStore.storedBytes))
	}
}

func TestGenerateInvalidImageResponse(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(Vod{ID: 1, Name: "Foo", Pic: "old.jpg"})

	img := &FakeImageGenerator{Err: &driver.ResponseInvalidError{Reason: "missing data"}}
	svc := newService(store, testConfig(), img, nil, nil)

	p, _ := svc.Prepare(context.Background(), 1, "")
	_, err := svc.Generate(context.Background(), p)
	assertCode(t, err, CodeResponseInvalid)

	if v, _ := store.Vod(1); v.Pic != "old.jpg" {
		t.Fatalf("failed generate must not write vod.pic, got %q", v.Pic)
	}
}

func TestGenerateInvalidDataURL(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(Vod{ID: 1, Name: "Foo", Pic: "old.jpg"})

	img := &FakeImageGenerator{Result: ImageResult{Pic: "data:image/png;base64,!!!not-base64!!!"}}
	svc := newService(store, testConfig(), img, nil, nil)

	p, _ := svc.Prepare(context.Background(), 1, "")
	_, err := svc.Generate(context.Background(), p)
	assertCode(t, err, CodeResponseInvalid)
}

func TestGenerateUnsupportedScheme(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(Vod{ID: 1, Name: "Foo", Pic: "old.jpg"})

	img := &FakeImageGenerator{Result: ImageResult{Pic: "ftp://cdn.example/x.png"}}
	svc := newService(store, testConfig(), img, nil, nil)

	p, _ := svc.Prepare(context.Background(), 1, "")
	_, err := svc.Generate(context.Background(), p)
	assertCode(t, err, CodeResponseInvalid)
}

func TestPicThumbKeptWhenNoThumbProduced(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(Vod{ID: 1, Name: "Foo", Pic: "old.jpg", PicThumb: "old-thumb.jpg"})

	img := &FakeImageGenerator{Result: ImageResult{Pic: pngDataURL([]byte("x"))}}
	imgStore := &fakeImageStore{Stored: Stored{Pic: "uploads/x.png", PicThumb: ""}} // no thumb produced
	svc := newService(store, testConfig(), img, imgStore, nil)

	p, _ := svc.Prepare(context.Background(), 1, "")
	if _, err := svc.Generate(context.Background(), p); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	v, _ := store.Vod(1)
	if v.PicThumb != "old-thumb.jpg" {
		t.Fatalf("pic_thumb = %q, want unchanged %q (v11 issue #794)", v.PicThumb, "old-thumb.jpg")
	}
}

func TestSubsequentGenerateDoesNotOverwriteOriginal(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(Vod{ID: 1, Name: "Foo", Pic: "gen1.png", PicThumb: "t1.png", PicOriginal: "old.jpg"})

	img := &FakeImageGenerator{Result: ImageResult{Pic: pngDataURL([]byte("y"))}}
	imgStore := &fakeImageStore{Stored: Stored{Pic: "gen2.png", PicThumb: "t2.png"}}
	svc := newService(store, testConfig(), img, imgStore, nil)

	p, _ := svc.Prepare(context.Background(), 1, "")
	if _, err := svc.Generate(context.Background(), p); err != nil {
		t.Fatalf("Generate: %v", err)
	}
	v, _ := store.Vod(1)
	if v.Pic != "gen2.png" {
		t.Fatalf("pic = %q, want gen2.png", v.Pic)
	}
	if v.PicOriginal != "old.jpg" {
		t.Fatalf("pic_original = %q, want first backup kept (not overwritten)", v.PicOriginal)
	}
}

func TestRevertNoOriginal(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(Vod{ID: 1, Name: "Foo", Pic: "pic.jpg", PicOriginal: ""})

	svc := newService(store, testConfig(), nil, nil, nil)
	_, err := svc.Revert(context.Background(), 1)
	assertCode(t, err, CodeOriginalMissing)
}

func TestRevertWhitespaceOriginal(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(Vod{ID: 1, Name: "Foo", Pic: "pic.jpg", PicOriginal: "   "})

	svc := newService(store, testConfig(), nil, nil, nil)
	_, err := svc.Revert(context.Background(), 1)
	assertCode(t, err, CodeOriginalMissing)
}

func TestRevertNotFound(t *testing.T) {
	store := NewMemoryStore()
	svc := newService(store, testConfig(), nil, nil, nil)
	_, err := svc.Revert(context.Background(), 999)
	assertCode(t, err, CodeNotFound)
}

// ───────────────────── budget (真实调用点) ─────────────────────

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

func TestGenerateConsumesDailyCallBudget(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(Vod{ID: 1, Name: "Foo", Pic: "old.jpg"})

	bg := budget.New(budget.NewMemoryStore(), func(string) budget.Config {
		return budget.Config{MaxOutputTokens: 100, DailyCallLimit: 1, DailySpendLimitCents: 100000}
	}, nil)
	img := &FakeImageGenerator{Result: ImageResult{Pic: pngDataURL([]byte("x")), OutputTokens: 2}}
	imgStore := &fakeImageStore{Stored: Stored{Pic: "uploads/x.png"}}
	svc := newService(store, testConfig(), img, imgStore, bg)

	p, _ := svc.Prepare(context.Background(), 1, "")
	if _, err := svc.Generate(context.Background(), p); err != nil {
		t.Fatalf("first generate: %v", err)
	}
	_, err := svc.Generate(context.Background(), p)
	assertCode(t, err, CodeDailyQuotaExceeded)
}

func TestGenerateSpendStop(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(Vod{ID: 1, Name: "Foo", Pic: "old.jpg"})

	// spend limit 0 → HasSpendBudgetRemaining false (fail closed).
	bg := budget.New(budget.NewMemoryStore(), func(string) budget.Config {
		return budget.Config{DailyCallLimit: 100000, DailySpendLimitCents: 0}
	}, nil)
	img := &FakeImageGenerator{Result: ImageResult{Pic: pngDataURL([]byte("x"))}}
	svc := newService(store, testConfig(), img, nil, bg)

	p, _ := svc.Prepare(context.Background(), 1, "")
	_, err := svc.Generate(context.Background(), p)
	assertCode(t, err, CodeDailyQuotaExceeded)
	if len(img.Calls) != 0 {
		t.Fatalf("spend stop must not call the image generator, got %d calls", len(img.Calls))
	}
}

func TestGenerateRecordsSpend(t *testing.T) {
	store := NewMemoryStore()
	store.Seed(Vod{ID: 1, Name: "Foo", Pic: "old.jpg"})

	mem := budget.NewMemoryStore()
	clock := fixedClock{t: time.Date(2006, 1, 2, 0, 0, 0, 0, time.UTC)}
	bg := budget.New(mem, func(string) budget.Config {
		return budget.Config{DailyCallLimit: 100000, DailySpendLimitCents: 100000, CostPer1kOutputTokensCents: 1000}
	}, clock)
	img := &FakeImageGenerator{Result: ImageResult{Pic: pngDataURL([]byte("x")), OutputTokens: 7}}
	imgStore := &fakeImageStore{Stored: Stored{Pic: "uploads/x.png"}}
	svc := newService(store, testConfig(), img, imgStore, bg)

	p, _ := svc.Prepare(context.Background(), 1, "")
	if _, err := svc.Generate(context.Background(), p); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	spent, ok, err := mem.Get(context.Background(), "ai_budget:spend_cents:ai:20060102")
	if err != nil || !ok {
		t.Fatalf("spend counter missing: ok=%v err=%v", ok, err)
	}
	if spent != 7 {
		t.Fatalf("spend = %d, want 7 (7 tokens × 1000/1k)", spent)
	}
}

// ───────────────────── annex (附件台账替身验证) ─────────────────────

func TestAnnexImageStoreStoresViaAnnex(t *testing.T) {
	annexStore := annex.NewMemoryStore()
	objects := annex.NewMemoryObjectStore()
	asvc := annex.New(annexStore, objects)
	imgStore := &AnnexImageStore{Annex: asvc}

	raw := []byte("synthetic-png-bytes")
	stored, err := imgStore.StoreGenerated(context.Background(), 42, raw)
	if err != nil {
		t.Fatalf("StoreGenerated: %v", err)
	}
	if stored.Pic == "" {
		t.Fatal("stored pic is empty")
	}

	recs := annexStore.IDs()
	if len(recs) != 1 {
		t.Fatalf("annex rows = %d, want 1", len(recs))
	}
	rec, err := annexStore.FindByID(context.Background(), recs[0])
	if err != nil || rec == nil {
		t.Fatalf("annex row not found: err=%v rec=%v", err, rec)
	}
	if rec.MID != annex.MidVod || rec.RID != 42 {
		t.Fatalf("annex reference = mid %d rid %d, want mid %d rid 42", rec.MID, rec.RID, annex.MidVod)
	}
	if objects.Count() != 1 {
		t.Fatalf("object count = %d, want 1", objects.Count())
	}
	// the object bytes round-trip through the bucket
	got, _ := objects.Get(context.Background(), rec.Path)
	if string(got) != string(raw) {
		t.Fatalf("stored object = %q, want %q", got, raw)
	}
}

func TestAnnexImageStoreRefusesRemote(t *testing.T) {
	imgStore := &AnnexImageStore{Annex: annex.New(annex.NewMemoryStore(), annex.NewMemoryObjectStore())}
	_, err := imgStore.FetchRemote(context.Background(), 1, "https://cdn.example/x.png")
	assertCode(t, err, CodeResponseInvalid)
}

// ───────────────────── pure helpers ─────────────────────

func TestBuildPrompt(t *testing.T) {
	vod := Vod{
		Name:  "Interstellar",
		Sub:   "A journey",
		Class: "Sci-Fi",
		Area:  "USA",
		Year:  "2014",
		Blurb: "<p>Space <b>exploration</b>.</p>",
	}
	got := BuildPrompt(vod, "SUFFIX", "EXTRA")
	// v11 buildPrompt ends with `return clip($prompt, 3900)`, and clip strips the
	// whole 0x00–0x1F control range — including the '\n' separators — so the
	// final prompt is a single line. Reproduced faithfully (not "fixed").
	want := "Create a vertical cinematic poster illustration. No text or watermark." +
		"Title: InterstellarSubtitle: A journeyGenre: Sci-FiRegion: USAYear: 2014" +
		"Summary: Space exploration.SUFFIXEXTRA"
	if got != want {
		t.Fatalf("BuildPrompt:\n got: %q\nwant: %q", got, want)
	}
}

func TestClipStripsControlsAndTruncates(t *testing.T) {
	if got := clip("a\x00b\x1Fc", 10); got != "abc" {
		t.Fatalf("clip = %q, want %q", got, "abc")
	}
	if got := clip("你好世界", 2); got != "你好" {
		t.Fatalf("clip = %q, want %q (2 runes)", got, "你好")
	}
}

func TestDecodeDataURL(t *testing.T) {
	raw := []byte("hello")
	got, err := decodeDataURL(pngDataURL(raw))
	if err != nil || string(got) != string(raw) {
		t.Fatalf("decodeDataURL = %q, %v; want %q", got, err, raw)
	}
	if _, err := decodeDataURL("data:image/png;base64,!!!"); err == nil {
		t.Fatal("invalid base64 must error")
	}
	if _, err := decodeDataURL("no-comma-here"); err == nil {
		t.Fatal("missing comma must error")
	}
}

func TestMapImageError(t *testing.T) {
	if Code(mapImageError(&driver.ResponseInvalidError{Reason: "bad"})) != CodeResponseInvalid {
		t.Fatal("ResponseInvalidError must map to ai_cover_response_invalid")
	}
	ne := &driver.NetworkError{Kind: driver.KindTimeout, URL: "https://x.example", Reason: "t"}
	if mapImageError(ne) != ne {
		t.Fatal("network error must pass through unchanged")
	}
	if Code(mapImageError(ne)) != "" {
		t.Fatal("network error must not carry a cover code")
	}
}

// ───────────────────── contract assertions ─────────────────────

func TestContractSatisfied(t *testing.T) {
	var _ BudgetGuard = (*budget.Service)(nil)
	var _ ImageGenerator = (*FakeImageGenerator)(nil)
	var _ ImageStore = (*AnnexImageStore)(nil)
	var _ ImageStore = (*fakeImageStore)(nil)
}
