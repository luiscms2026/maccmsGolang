package records

import (
	"context"
	"errors"
	"testing"
)

func ctx() context.Context { return context.Background() }

func pageOK(rid, nid uint32) PageExists {
	return func(_ context.Context, gotRid, gotNid uint32) (bool, error) {
		return gotRid == rid && gotNid == nid, nil
	}
}

func chapterOK(rid, sid, nid uint32) ChapterExists {
	return func(_ context.Context, gotRid, gotSid, gotNid uint32) (bool, error) {
		return gotRid == rid && gotSid == sid && gotNid == nid, nil
	}
}

func neverFound() (PageExists, ChapterExists) {
	noPage := func(_ context.Context, _, _ uint32) (bool, error) { return false, nil }
	noChapter := func(_ context.Context, _, _, _ uint32) (bool, error) { return false, nil }
	return noPage, noChapter
}

func key(mid, typ uint8, rid uint32, sid uint8, nid uint16) ObjectKey {
	return ObjectKey{MID: mid, Type: typ, RID: rid, SID: sid, NID: nid}
}

// --- type constants & classification ---

func TestTypeConstants(t *testing.T) {
	cases := []struct {
		name string
		got  uint8
		want uint8
	}{
		{"browse", TypeBrowse, 1},
		{"collect", TypeCollect, 2},
		{"want", TypeWant, 3},
		{"play", TypePlay, 4},
		{"download", TypeDownload, 5},
	}
	for _, c := range cases {
		if c.got != c.want {
			t.Errorf("Type%s = %d, want %d", c.name, c.got, c.want)
		}
	}
}

func TestIsWritableType(t *testing.T) {
	want := map[uint8]bool{
		TypeBrowse: false, TypeCollect: true, TypeWant: true,
		TypePlay: true, TypeDownload: false, 0: false, 6: false, 7: false,
	}
	for typ, w := range want {
		if got := IsWritableType(typ); got != w {
			t.Errorf("IsWritableType(%d) = %v, want %v", typ, got, w)
		}
	}
}

func TestWritableTypes(t *testing.T) {
	got := WritableTypes()
	want := []uint8{TypeCollect, TypeWant, TypePlay}
	if len(got) != len(want) {
		t.Fatalf("WritableTypes() = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("WritableTypes() = %v, want %v", got, want)
		}
	}
}

func TestTypeWhitelistAccessors(t *testing.T) {
	if !IsReadableOnlyType(TypeDownload) || IsReadableOnlyType(TypeCollect) {
		t.Errorf("IsReadableOnlyType: only download must be readable-only")
	}
	if !IsClearOnlyType(TypeBrowse) || IsClearOnlyType(TypeCollect) {
		t.Errorf("IsClearOnlyType: only browse must be clear-only")
	}
	for typ := uint8(1); typ <= 5; typ++ {
		if !IsKnownType(typ) {
			t.Errorf("IsKnownType(%d) = false, want true", typ)
		}
	}
	for _, typ := range []uint8{0, 6, 7, 255} {
		if IsKnownType(typ) {
			t.Errorf("IsKnownType(%d) = true, want false", typ)
		}
	}
}

func TestMidWhitelists(t *testing.T) {
	if got := IsCollectWantMid(MIDRole); !got {
		t.Errorf("IsCollectWantMid(MIDRole) = false, want true (role is collectable)")
	}
	if got := IsPlayMid(MIDTopic); got {
		t.Errorf("IsPlayMid(MIDTopic) = true, want false (topic has no play progress)")
	}
	if got := IsDownloadMid(MIDManga); !got {
		t.Errorf("IsDownloadMid(MIDManga) = false, want true")
	}
	if got := IsDownloadMid(MIDRole); got {
		t.Errorf("IsDownloadMid(MIDRole) = true, want false (role not in DOWNLOAD_RECORD_MIDS)")
	}
	if got := IsDownloadMid(MIDWebsite); got {
		t.Errorf("IsDownloadMid(MIDWebsite) = true, want false (website not in DOWNLOAD_RECORD_MIDS)")
	}

	if got := CollectWantMids(); len(got) != 7 {
		t.Errorf("CollectWantMids() len = %d, want 7", len(got))
	}
	if got := PlayMids(); len(got) != 3 {
		t.Errorf("PlayMids() len = %d, want 3", len(got))
	}
	if got := DownloadMids(); len(got) != 5 {
		t.Errorf("DownloadMids() len = %d, want 5", len(got))
	}
}

// --- NormalizeKey: collect / want ---

func TestNormalizeCollectForcesSidNidZero(t *testing.T) {
	// A stray sid/nid from the client must fold to 0 so the same content
	// object maps to the same uk_user_obj key (no duplicate rows).
	svc := New(nil, nil)
	got, err := svc.NormalizeKey(ctx(), Write{MID: MIDVod, Type: TypeCollect, RID: 42, SID: 3, NID: 7})
	if err != nil {
		t.Fatalf("NormalizeKey() err = %v, want nil", err)
	}
	if got != key(MIDVod, TypeCollect, 42, 0, 0) {
		t.Fatalf("NormalizeKey() = %+v, want %+v", got, key(MIDVod, TypeCollect, 42, 0, 0))
	}
}

func TestNormalizeWantForcesSidNidZero(t *testing.T) {
	svc := New(nil, nil)
	got, err := svc.NormalizeKey(ctx(), Write{MID: MIDManga, Type: TypeWant, RID: 9, SID: 5, NID: 2})
	if err != nil {
		t.Fatalf("NormalizeKey() err = %v, want nil", err)
	}
	if got != key(MIDManga, TypeWant, 9, 0, 0) {
		t.Fatalf("NormalizeKey() = %+v, want %+v", got, key(MIDManga, TypeWant, 9, 0, 0))
	}
}

func TestNormalizeCollectEveryMid(t *testing.T) {
	svc := New(nil, nil)
	for _, mid := range CollectWantMids() {
		got, err := svc.NormalizeKey(ctx(), Write{MID: mid, Type: TypeCollect, RID: 1})
		if err != nil {
			t.Fatalf("NormalizeKey(mid=%d) err = %v, want nil", mid, err)
		}
		if got != key(mid, TypeCollect, 1, 0, 0) {
			t.Fatalf("NormalizeKey(mid=%d) = %+v, want %+v", mid, got, key(mid, TypeCollect, 1, 0, 0))
		}
	}
}

func TestNormalizeCollectBadRID(t *testing.T) {
	svc := New(nil, nil)
	if _, err := svc.NormalizeKey(ctx(), Write{MID: MIDVod, Type: TypeCollect, RID: 0}); !errors.Is(err, ErrRID) {
		t.Fatalf("NormalizeKey() err = %v, want ErrRID", err)
	}
}

func TestNormalizeRidZeroRejectedAcrossWritePaths(t *testing.T) {
	// v11 rejects rid < 1 (validation_failed) for every record type:
	// upsert() for collect/want/play, recordBrowse() for browse and
	// recordClientDownload() for download. The collect/want path is covered by
	// TestNormalizeCollectBadRID; browse, play and download each carry their
	// own independent rid check, so a regression in one would not be caught by
	// the collect test.
	svc := New(nil, nil)
	cases := []Write{
		{MID: MIDVod, Type: TypeBrowse, RID: 0},
		{MID: MIDVod, Type: TypePlay, RID: 0, SID: 1, NID: 1},
		{MID: MIDVod, Type: TypeDownload, RID: 0, SID: 1, NID: 1},
	}
	for _, w := range cases {
		if _, err := svc.NormalizeKey(ctx(), w); !errors.Is(err, ErrRID) {
			t.Fatalf("NormalizeKey(%+v) err = %v, want ErrRID", w, err)
		}
	}
}

// --- NormalizeKey: browse ---

func TestNormalizeBrowseForcesSidNidZero(t *testing.T) {
	svc := New(nil, nil)
	got, err := svc.NormalizeKey(ctx(), Write{MID: MIDArt, Type: TypeBrowse, RID: 7, SID: 1, NID: 9})
	if err != nil {
		t.Fatalf("NormalizeKey() err = %v, want nil", err)
	}
	if got != key(MIDArt, TypeBrowse, 7, 0, 0) {
		t.Fatalf("NormalizeKey() = %+v, want %+v", got, key(MIDArt, TypeBrowse, 7, 0, 0))
	}
}

func TestNormalizeBrowseBadMid(t *testing.T) {
	svc := New(nil, nil)
	// mid=0 is not in any whitelist.
	if _, err := svc.NormalizeKey(ctx(), Write{MID: 0, Type: TypeBrowse, RID: 1}); !errors.Is(err, ErrMID) {
		t.Fatalf("NormalizeKey() err = %v, want ErrMID", err)
	}
}

// --- NormalizeKey: play ---

func TestNormalizePlayVodKeepsSidNid(t *testing.T) {
	svc := New(nil, nil)
	got, err := svc.NormalizeKey(ctx(), Write{MID: MIDVod, Type: TypePlay, RID: 100, SID: 2, NID: 33})
	if err != nil {
		t.Fatalf("NormalizeKey() err = %v, want nil", err)
	}
	if got != key(MIDVod, TypePlay, 100, 2, 33) {
		t.Fatalf("NormalizeKey() = %+v, want %+v", got, key(MIDVod, TypePlay, 100, 2, 33))
	}
}

func TestNormalizePlayVodNoExistenceCheck(t *testing.T) {
	// vod play progress never checks content existence (deleted content may
	// leave residual rows). A hook wired but returning not-found must not fire.
	svc := New(func(_ context.Context, _ uint32, _ uint32) (bool, error) { return false, nil },
		func(_ context.Context, _ uint32, _ uint32, _ uint32) (bool, error) { return false, nil })
	got, err := svc.NormalizeKey(ctx(), Write{MID: MIDVod, Type: TypePlay, RID: 999, SID: 0, NID: 5})
	if err != nil {
		t.Fatalf("NormalizeKey() err = %v, want nil (vod must not hit page/chapter hooks)", err)
	}
	if got != key(MIDVod, TypePlay, 999, 0, 5) {
		t.Fatalf("NormalizeKey() = %+v, want %+v", got, key(MIDVod, TypePlay, 999, 0, 5))
	}
}

func TestNormalizePlayArtForcesSidZero(t *testing.T) {
	svc := New(pageOK(10, 3), nil)
	got, err := svc.NormalizeKey(ctx(), Write{MID: MIDArt, Type: TypePlay, RID: 10, SID: 8, NID: 3})
	if err != nil {
		t.Fatalf("NormalizeKey() err = %v, want nil", err)
	}
	// v11 "文章记录恒存 sid=0" — the client's sid is discarded.
	if got != key(MIDArt, TypePlay, 10, 0, 3) {
		t.Fatalf("NormalizeKey() = %+v, want %+v", got, key(MIDArt, TypePlay, 10, 0, 3))
	}
}

func TestNormalizePlayArtNidZero(t *testing.T) {
	svc := New(nil, nil)
	if _, err := svc.NormalizeKey(ctx(), Write{MID: MIDArt, Type: TypePlay, RID: 10, NID: 0}); !errors.Is(err, ErrNID) {
		t.Fatalf("NormalizeKey() err = %v, want ErrNID", err)
	}
}

func TestNormalizePlayArtPageMissing(t *testing.T) {
	page, _ := neverFound()
	svc := New(page, nil)
	_, err := svc.NormalizeKey(ctx(), Write{MID: MIDArt, Type: TypePlay, RID: 10, NID: 3})
	if !errors.Is(err, ErrPageNotFound) {
		t.Fatalf("NormalizeKey() err = %v, want ErrPageNotFound", err)
	}
	if Code(err) != CodeNotFound {
		t.Fatalf("Code() = %q, want %q", Code(err), CodeNotFound)
	}
}

func TestNormalizePlayArtNilHookSkipsLookup(t *testing.T) {
	// Contract/pure-test mode: without a DB adapter the existence check is
	// skipped.
	svc := New(nil, nil)
	got, err := svc.NormalizeKey(ctx(), Write{MID: MIDArt, Type: TypePlay, RID: 10, NID: 3})
	if err != nil {
		t.Fatalf("NormalizeKey() err = %v, want nil", err)
	}
	if got != key(MIDArt, TypePlay, 10, 0, 3) {
		t.Fatalf("NormalizeKey() = %+v, want %+v", got, key(MIDArt, TypePlay, 10, 0, 3))
	}
}

func TestNormalizePlayMangaSidZero(t *testing.T) {
	svc := New(nil, nil)
	if _, err := svc.NormalizeKey(ctx(), Write{MID: MIDManga, Type: TypePlay, RID: 5, SID: 0, NID: 2}); !errors.Is(err, ErrSID) {
		t.Fatalf("NormalizeKey() err = %v, want ErrSID", err)
	}
}

func TestNormalizePlayMangaNidZero(t *testing.T) {
	svc := New(nil, nil)
	if _, err := svc.NormalizeKey(ctx(), Write{MID: MIDManga, Type: TypePlay, RID: 5, SID: 1, NID: 0}); !errors.Is(err, ErrNID) {
		t.Fatalf("NormalizeKey() err = %v, want ErrNID", err)
	}
}

func TestNormalizePlayMangaOK(t *testing.T) {
	svc := New(nil, chapterOK(5, 2, 17))
	got, err := svc.NormalizeKey(ctx(), Write{MID: MIDManga, Type: TypePlay, RID: 5, SID: 2, NID: 17})
	if err != nil {
		t.Fatalf("NormalizeKey() err = %v, want nil", err)
	}
	if got != key(MIDManga, TypePlay, 5, 2, 17) {
		t.Fatalf("NormalizeKey() = %+v, want %+v", got, key(MIDManga, TypePlay, 5, 2, 17))
	}
}

func TestNormalizePlayMangaChapterMissing(t *testing.T) {
	_, chapter := neverFound()
	svc := New(nil, chapter)
	_, err := svc.NormalizeKey(ctx(), Write{MID: MIDManga, Type: TypePlay, RID: 5, SID: 2, NID: 17})
	if !errors.Is(err, ErrChapterNotFound) {
		t.Fatalf("NormalizeKey() err = %v, want ErrChapterNotFound", err)
	}
	if Code(err) != CodeNotFound {
		t.Fatalf("Code() = %q, want %q", Code(err), CodeNotFound)
	}
}

func TestNormalizePlayBadMid(t *testing.T) {
	svc := New(nil, nil)
	// topic (3) is collectable but not a play target.
	if _, err := svc.NormalizeKey(ctx(), Write{MID: MIDTopic, Type: TypePlay, RID: 1}); !errors.Is(err, ErrMID) {
		t.Fatalf("NormalizeKey() err = %v, want ErrMID", err)
	}
}

// --- NormalizeKey: download ---

func TestNormalizeDownloadKeepsSidNid(t *testing.T) {
	svc := New(nil, nil)
	got, err := svc.NormalizeKey(ctx(), Write{MID: MIDVod, Type: TypeDownload, RID: 8, SID: 4, NID: 12})
	if err != nil {
		t.Fatalf("NormalizeKey() err = %v, want nil", err)
	}
	if got != key(MIDVod, TypeDownload, 8, 4, 12) {
		t.Fatalf("NormalizeKey() = %+v, want %+v", got, key(MIDVod, TypeDownload, 8, 4, 12))
	}
}

func TestNormalizeDownloadBadMid(t *testing.T) {
	svc := New(nil, nil)
	// role (9) and website (11) are not in DOWNLOAD_RECORD_MIDS.
	if _, err := svc.NormalizeKey(ctx(), Write{MID: MIDRole, Type: TypeDownload, RID: 1}); !errors.Is(err, ErrMID) {
		t.Fatalf("NormalizeKey(role) err = %v, want ErrMID", err)
	}
	if _, err := svc.NormalizeKey(ctx(), Write{MID: MIDWebsite, Type: TypeDownload, RID: 1}); !errors.Is(err, ErrMID) {
		t.Fatalf("NormalizeKey(website) err = %v, want ErrMID", err)
	}
}

// --- NormalizeKey: invalid type / hook errors ---

func TestNormalizeInvalidType(t *testing.T) {
	svc := New(nil, nil)
	for _, typ := range []uint8{0, 6, 7, 255} {
		if _, err := svc.NormalizeKey(ctx(), Write{MID: MIDVod, Type: typ, RID: 1}); !errors.Is(err, ErrType) {
			t.Fatalf("NormalizeKey(type=%d) err = %v, want ErrType", typ, err)
		}
	}
}

func TestNormalizeHookErrorPropagated(t *testing.T) {
	sentinel := errors.New("db down")
	svc := New(func(_ context.Context, _ uint32, _ uint32) (bool, error) { return false, sentinel }, nil)
	if _, err := svc.NormalizeKey(ctx(), Write{MID: MIDArt, Type: TypePlay, RID: 1, NID: 2}); !errors.Is(err, sentinel) {
		t.Fatalf("NormalizeKey() err = %v, want sentinel", err)
	}

	svc2 := New(nil, func(_ context.Context, _ uint32, _ uint32, _ uint32) (bool, error) { return false, sentinel })
	if _, err := svc2.NormalizeKey(ctx(), Write{MID: MIDManga, Type: TypePlay, RID: 1, SID: 1, NID: 2}); !errors.Is(err, sentinel) {
		t.Fatalf("NormalizeKey() err = %v, want sentinel", err)
	}
}

// --- Code mapping ---

func TestCode(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{ErrType, CodeValidationFailed},
		{ErrRID, CodeValidationFailed},
		{ErrMID, CodeValidationFailed},
		{ErrSID, CodeValidationFailed},
		{ErrNID, CodeValidationFailed},
		{ErrPageNotFound, CodeNotFound},
		{ErrChapterNotFound, CodeNotFound},
		{errors.New("other"), ""},
	}
	for _, c := range cases {
		if got := Code(c.err); got != c.want {
			t.Errorf("Code(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}

// --- object-key uniqueness (the core uk_user_obj semantics) ---

func TestSameObjectFoldsToSameKey(t *testing.T) {
	// Two writes that differ only in stray sid/nid for a collect must fold to
	// the same object key, so the DB upsert updates one row instead of
	// inserting two.
	svc := New(nil, nil)
	a, err := svc.NormalizeKey(ctx(), Write{MID: MIDVod, Type: TypeCollect, RID: 42, SID: 0, NID: 0})
	if err != nil {
		t.Fatalf("NormalizeKey(a) err = %v", err)
	}
	b, err := svc.NormalizeKey(ctx(), Write{MID: MIDVod, Type: TypeCollect, RID: 42, SID: 9, NID: 9})
	if err != nil {
		t.Fatalf("NormalizeKey(b) err = %v", err)
	}
	if a != b {
		t.Fatalf("collect keys differ: %+v vs %+v", a, b)
	}
}

func TestDistinctPlayKeysForDistinctSid(t *testing.T) {
	// For vod play, sid is part of the key (per-line progress rows are
	// distinct objects).
	svc := New(nil, nil)
	a, _ := svc.NormalizeKey(ctx(), Write{MID: MIDVod, Type: TypePlay, RID: 1, SID: 1, NID: 3})
	b, _ := svc.NormalizeKey(ctx(), Write{MID: MIDVod, Type: TypePlay, RID: 1, SID: 2, NID: 3})
	if a == b {
		t.Fatalf("vod play keys must differ by sid: %+v", a)
	}
}
