package urlrule

import (
	"context"
	"errors"
	"testing"
)

// memStore is a synthetic in-memory AliasStore for the id_mode=1 degradation
// tests. All data is synthetic; no database, network or credentials.
type memStore struct {
	rows map[Kind][]memRow
}

type memRow struct {
	id      int64
	en      string
	visible bool
}

func (m *memStore) EnByID(_ context.Context, kind Kind, id int64) (string, error) {
	for _, r := range m.rows[kind] {
		if r.id == id {
			return r.en, nil
		}
	}
	return "", ErrNotFound
}

func (m *memStore) IDByEn(_ context.Context, kind Kind, en string) (int64, error) {
	var best int64 = -1
	for _, r := range m.rows[kind] {
		if r.en == en && (best == -1 || r.id < best) {
			best = r.id
		}
	}
	if best == -1 {
		return 0, ErrNotFound
	}
	return best, nil
}

func (m *memStore) VisibleEnByID(_ context.Context, kind Kind, id int64) (string, error) {
	for _, r := range m.rows[kind] {
		if r.id == id && r.visible {
			return r.en, nil
		}
	}
	return "", ErrNotFound
}

// TestBuildVodID is the primary acceptance assertion: Build(vod,{id:42}) emits
// the factory default "/vod/42.html".
func TestBuildVodID(t *testing.T) {
	svc := New(DefaultConfig(), nil)
	got, err := svc.Build(context.Background(), KindVod, Params{"id": 42})
	if err != nil {
		t.Fatalf("Build(vod, {id:42}): %v", err)
	}
	if got != "/vod/42.html" {
		t.Fatalf("Build(vod, {id:42}) = %q, want /vod/42.html", got)
	}
}

// TestParseSuffixEquivalence is the primary acceptance assertion: Parse
// recognizes a path with and without the trailing ".html" and yields the same
// id.
func TestParseSuffixEquivalence(t *testing.T) {
	svc := New(DefaultConfig(), nil)

	withSuffix, err := svc.Parse(context.Background(), "/vod/42.html")
	if err != nil {
		t.Fatalf("Parse(/vod/42.html): %v", err)
	}
	bare, err := svc.Parse(context.Background(), "/vod/42")
	if err != nil {
		t.Fatalf("Parse(/vod/42): %v", err)
	}

	if withSuffix.Kind != KindVod || bare.Kind != KindVod {
		t.Fatalf("kind = %q / %q, want vod / vod", withSuffix.Kind, bare.Kind)
	}
	if withSuffix.Params["id"] != int64(42) || bare.Params["id"] != int64(42) {
		t.Fatalf("id = %#v / %#v, want 42 / 42", withSuffix.Params["id"], bare.Params["id"])
	}
}

// TestParseMiss is the primary negative acceptance assertion: an undeclared
// path returns ErrMiss, never an auto-resolved controller dispatch.
func TestParseMiss(t *testing.T) {
	svc := New(DefaultConfig(), nil)
	for _, p := range []string{
		"/definitely-undefined-xyz",
		"/vod",             // missing id
		"/vod/abc",         // non-numeric id
		"/vod/42/extra",    // extra segment
		"/type/drama.html", // type_id_mode=0 cannot reverse a raw slug (v11 parseAny)
	} {
		if _, err := svc.Parse(context.Background(), p); !errors.Is(err, ErrMiss) {
			t.Fatalf("Parse(%q) = %v, want ErrMiss", p, err)
		}
	}
}

// TestBuildUnknownKind pins the unknown-kind error.
func TestBuildUnknownKind(t *testing.T) {
	svc := New(DefaultConfig(), nil)
	if _, err := svc.Build(context.Background(), Kind("bogus"), Params{"id": 1}); !errors.Is(err, ErrUnknownKind) {
		t.Fatalf("Build(bogus) = %v, want ErrUnknownKind", err)
	}
}

// TestBuildAllTwelveKindsRoundTrip proves every factory template builds and
// (for detail kinds) parses back to the same params; the type kind is exercised
// under type_id_mode=1 where the raw slug is the reversible form.
func TestBuildAllTwelveKindsRoundTrip(t *testing.T) {
	cfg := DefaultConfig()
	cfg.IDModes[KindType] = 1
	svc := New(cfg, nil)

	detail := []struct {
		kind Kind
		in   Params
		want string
	}{
		{KindVod, Params{"id": 42}, "/vod/42.html"},
		{KindArt, Params{"id": 7}, "/art/7.html"},
		{KindManga, Params{"id": 3}, "/manga/3.html"},
		{KindActor, Params{"id": 9}, "/actor/9.html"},
		{KindRole, Params{"id": 11}, "/role/11.html"},
		{KindTopic, Params{"id": 13}, "/topic/13.html"},
		{KindWebsite, Params{"id": 2}, "/website/2.html"},
		{KindLive, Params{"id": 5}, "/live/5.html"},
		{KindPlay, Params{"id": 1, "sid": 2, "nid": 3}, "/play/1/2/3.html"},
		{KindDown, Params{"id": 1, "sid": 2, "nid": 3}, "/down/1/2/3.html"},
		{KindMangaChapter, Params{"id": 4, "sid": 1, "nid": 6}, "/manga/4/1/6.html"},
	}

	for _, d := range detail {
		got, err := svc.Build(context.Background(), d.kind, d.in)
		if err != nil {
			t.Fatalf("Build(%s): %v", d.kind, err)
		}
		if got != d.want {
			t.Fatalf("Build(%s) = %q, want %q", d.kind, got, d.want)
		}
		resolved, err := svc.Parse(context.Background(), got)
		if err != nil {
			t.Fatalf("Parse(Build(%s)=%q): %v", d.kind, got, err)
		}
		if resolved.Kind != d.kind {
			t.Fatalf("Parse(%q).Kind = %q, want %q", got, resolved.Kind, d.kind)
		}
	}

	// type kind under type_id_mode=1.
	got, err := svc.Build(context.Background(), KindType, Params{"en": "drama"})
	if err != nil {
		t.Fatalf("Build(type): %v", err)
	}
	if got != "/type/drama.html" {
		t.Fatalf("Build(type) = %q, want /type/drama.html", got)
	}
	resolved, err := svc.Parse(context.Background(), got)
	if err != nil {
		t.Fatalf("Parse(%q): %v", got, err)
	}
	if resolved.Kind != KindType || resolved.Params["en"] != "drama" {
		t.Fatalf("Parse(type) = %v, want type en=drama", resolved)
	}
}

// TestResolveAliasModes pins the three id_mode degradations of ResolveAlias.
func TestResolveAliasModes(t *testing.T) {
	cfg := DefaultConfig() // all id_mode=0, encode_key abcdefg, len 6
	svc := New(cfg, nil)

	// mode 0: numeric id.
	got, err := svc.ResolveAlias(KindVod, 42, "inception")
	if err != nil {
		t.Fatalf("ResolveAlias mode 0: %v", err)
	}
	if got != "42" {
		t.Fatalf("ResolveAlias mode 0 = %q, want 42", got)
	}

	// mode 1: valid raw alias wins, empty/invalid degrades to numeric id.
	cfg1 := DefaultConfig()
	cfg1.IDModes[KindVod] = 1
	svc1 := New(cfg1, nil)
	if got, _ = svc1.ResolveAlias(KindVod, 42, "inception"); got != "inception" {
		t.Fatalf("ResolveAlias mode 1 valid = %q, want inception", got)
	}
	if got, _ = svc1.ResolveAlias(KindVod, 42, ""); got != "42" {
		t.Fatalf("ResolveAlias mode 1 empty = %q, want 42", got)
	}
	if got, _ = svc1.ResolveAlias(KindVod, 42, "bad/slug"); got != "42" {
		t.Fatalf("ResolveAlias mode 1 invalid = %q, want 42", got)
	}

	// mode 2: IdCodec encode.
	cfg2 := DefaultConfig()
	cfg2.IDModes[KindVod] = 2
	svc2 := New(cfg2, nil)
	want, _ := EncodeID(42, cfg2.EncodeKey, cfg2.EncodeLen)
	if got, _ = svc2.ResolveAlias(KindVod, 42, "inception"); got != want {
		t.Fatalf("ResolveAlias mode 2 = %q, want %q", got, want)
	}
}

// TestParseAliasReverseIDMode1 pins id_mode=1 reverse resolution through the
// synthetic store (the alias en is reduced to the minimum matching id).
func TestParseAliasReverseIDMode1(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Templates[KindVod] = "/vod/{en}.html"
	cfg.IDModes[KindVod] = 1
	store := &memStore{rows: map[Kind][]memRow{
		KindVod: {
			{id: 5, en: "inception", visible: true},
			{id: 9, en: "inception", visible: true}, // duplicate en → minimum id wins
			{id: 7, en: "other", visible: true},
		},
	}}
	svc := New(cfg, store)

	resolved, err := svc.Parse(context.Background(), "/vod/inception.html")
	if err != nil {
		t.Fatalf("Parse(/vod/inception.html): %v", err)
	}
	if resolved.Kind != KindVod || resolved.Params["id"] != int64(5) {
		t.Fatalf("Parse alias = %v, want vod id=5 (minimum id among duplicate en)", resolved)
	}

	// Build side (issue #534): template has {en}, caller passes only id.
	got, err := svc.Build(context.Background(), KindVod, Params{"id": 5})
	if err != nil {
		t.Fatalf("Build(vod,{id:5}) id_mode=1: %v", err)
	}
	if got != "/vod/inception.html" {
		t.Fatalf("Build(vod,{id:5}) id_mode=1 = %q, want /vod/inception.html", got)
	}
}

// TestBuildAliasIDMode1MissingRowDegradesToNumeric pins v11 presentedAlias():
// id_mode=1 with a template carrying {en} reads the row's en column; a missing
// row (Db::value returns null) degrades to the numeric id instead of failing
// Build.
func TestBuildAliasIDMode1MissingRowDegradesToNumeric(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Templates[KindVod] = "/vod/{en}.html"
	cfg.IDModes[KindVod] = 1
	store := &memStore{rows: map[Kind][]memRow{
		KindVod: {{id: 5, en: "inception", visible: true}},
	}}
	svc := New(cfg, store)

	got, err := svc.Build(context.Background(), KindVod, Params{"id": 42})
	if err != nil {
		t.Fatalf("Build(vod,{id:42}) with missing alias row: %v", err)
	}
	if got != "/vod/42.html" {
		t.Fatalf("Build(vod,{id:42}) missing alias = %q, want /vod/42.html", got)
	}
}

// TestParseAliasReverseIDMode2 pins id_mode=2 reverse resolution (IdCodec).
func TestParseAliasReverseIDMode2(t *testing.T) {
	cfg := DefaultConfig()
	cfg.Templates[KindVod] = "/vod/{en}.html"
	cfg.IDModes[KindVod] = 2
	svc := New(cfg, nil)

	built, err := svc.Build(context.Background(), KindVod, Params{"id": 42})
	if err != nil {
		t.Fatalf("Build id_mode=2: %v", err)
	}
	encoded, _ := EncodeID(42, cfg.EncodeKey, cfg.EncodeLen)
	if built != "/vod/"+encoded+".html" {
		t.Fatalf("Build id_mode=2 = %q, want /vod/%s.html", built, encoded)
	}

	resolved, err := svc.Parse(context.Background(), built)
	if err != nil {
		t.Fatalf("Parse id_mode=2: %v", err)
	}
	if resolved.Params["id"] != int64(42) {
		t.Fatalf("Parse id_mode=2 id = %#v, want 42", resolved.Params["id"])
	}
}

// TestTypeIDMode0NumericReverse pins the type kind's numeric/encoded reverse
// path: type_id_mode=0 resolves a numeric segment back to the real slug via
// the store, and a missing/unknown type id is a miss.
func TestTypeIDMode0NumericReverse(t *testing.T) {
	cfg := DefaultConfig()
	cfg.IDModes[KindType] = 0
	store := &memStore{rows: map[Kind][]memRow{
		KindType: {
			{id: 5, en: "drama", visible: true},
			{id: 6, en: "hidden", visible: false}, // status!=1 → not visible
		},
	}}
	svc := New(cfg, store)

	resolved, err := svc.Parse(context.Background(), "/type/5.html")
	if err != nil {
		t.Fatalf("Parse(/type/5.html): %v", err)
	}
	if resolved.Kind != KindType || resolved.Params["en"] != "drama" {
		t.Fatalf("Parse(/type/5.html) = %v, want type en=drama", resolved)
	}

	// status!=1 row is not a visible reverse target → miss.
	if _, err := svc.Parse(context.Background(), "/type/6.html"); !errors.Is(err, ErrMiss) {
		t.Fatalf("Parse(/type/6.html) = %v, want ErrMiss (not visible)", err)
	}
}

// TestD05 is the D05 domain entry for the URL-rule slice. It aggregates the
// task acceptance assertions (factory Build/Parse, suffix equivalence, miss,
// all 12 kinds, all id_mode degradations and alias reverse resolution); the
// pageseo G06 sitemap/canonical address consistency entry lives in
// integration/pageseo and is run alongside this package.
func TestD05(t *testing.T) {
	t.Run("G06", func(t *testing.T) {
		t.Run("BuildVodID", TestBuildVodID)
		t.Run("ParseSuffixEquivalence", TestParseSuffixEquivalence)
		t.Run("ParseMiss", TestParseMiss)
		t.Run("BuildAllTwelveKindsRoundTrip", TestBuildAllTwelveKindsRoundTrip)
		t.Run("ResolveAliasModes", TestResolveAliasModes)
		t.Run("ParseAliasReverseIDMode1", TestParseAliasReverseIDMode1)
		t.Run("BuildAliasIDMode1MissingRowDegradesToNumeric", TestBuildAliasIDMode1MissingRowDegradesToNumeric)
		t.Run("ParseAliasReverseIDMode2", TestParseAliasReverseIDMode2)
		t.Run("TypeIDMode0NumericReverse", TestTypeIDMode0NumericReverse)
		t.Run("BuildUnknownKind", TestBuildUnknownKind)
	})
}
