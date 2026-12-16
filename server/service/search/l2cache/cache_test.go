package l2cache

import (
	"reflect"
	"testing"
	"time"
)

func TestKey(t *testing.T) {
	// Golden md5 values verified against `md5sum` / PHP's md5():
	//   md5("hello")               = 5d41402abc4b2a76b9719d911017c592
	//   md5("index:hello")         = 1f44c44ef4b6e6ce0f4812b25f702369
	//   md5("suggest:hello")       = b61b00195f5c2478ea534dc6bbcf9f44
	//   md5("hello:abc123")        = 6f2b1c8b40df49a68db76b35f846f445
	cases := []struct {
		name     string
		word     string
		profile  Profile
		identity string
		want     string
	}{
		{"native_default_identity", "hello", ProfileNative, "", "5d41402abc4b2a76b9719d911017c592"},
		{"native_with_identity", "hello", ProfileNative, ":abc123", "6f2b1c8b40df49a68db76b35f846f445"},
		{"legacy_index", "hello", ProfileLegacyIndex, "ignored", "1f44c44ef4b6e6ce0f4812b25f702369"},
		{"legacy_suggest", "hello", ProfileLegacySuggest, "ignored", "b61b00195f5c2478ea534dc6bbcf9f44"},
		{"native_unicode_keyword", "影片", ProfileNative, "", md5Hex("影片")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Key(c.word, c.profile, c.identity); got != c.want {
				t.Fatalf("Key(%q, %q, %q) = %q, want %q", c.word, c.profile, c.identity, got, c.want)
			}
		})
	}

	if len(Key("hello", ProfileNative, "")) != 32 {
		t.Fatalf("Key length = %d, want 32 (char(32) ascii_bin pk)", len(Key("hello", ProfileNative, "")))
	}
}

func TestMatchIdentity(t *testing.T) {
	// Default config collapses to the empty identity (native key = md5(word)).
	if got := MatchIdentity(DefaultMatchColumns); got != "" {
		t.Fatalf("MatchIdentity(default) = %q, want empty", got)
	}
	// nil slices must behave like the empty default slices.
	if got := MatchIdentity(MatchColumns{}); got != "" {
		t.Fatalf("MatchIdentity(zero) = %q, want empty", got)
	}

	// Non-default config: ":" + sha256 of the exact v11 json_encode bytes.
	// sha256('{"match_vod":["en","sub"],"match_art":["en","sub"],"match_manga":["actor"]}')
	//   = e3e979b8251dfe5d56a191918989ca147a7537cde4143db224fa9d45c8b44c68
	got := MatchIdentity(MatchColumns{Vod: []string{"en", "sub"}, Art: []string{"en", "sub"}, Manga: []string{"actor"}})
	want := ":e3e979b8251dfe5d56a191918989ca147a7537cde4143db224fa9d45c8b44c68"
	if got != want {
		t.Fatalf("MatchIdentity(non-default) = %q, want %q", got, want)
	}
}

func TestEncodeDecodeResultIDs(t *testing.T) {
	ids := []ResultID{{Mid: 1, ID: 10}, {Mid: 12, ID: 3}, {Mid: 2, ID: 7}}

	enc := EncodeResultIDs(ids)
	if want := `[{"mid":1,"id":10},{"mid":12,"id":3},{"mid":2,"id":7}]`; enc != want {
		t.Fatalf("EncodeResultIDs = %s, want %s", enc, want)
	}

	got := DecodeResultIDs(enc)
	if !reflect.DeepEqual(got, ids) {
		t.Fatalf("round-trip = %+v, want %+v", got, ids)
	}

	// Truncation to MaxCachedIDs.
	big := make([]ResultID, MaxCachedIDs+50)
	for i := range big {
		big[i] = ResultID{Mid: 1, ID: int32(i + 1)}
	}
	if got := DecodeResultIDs(EncodeResultIDs(big)); len(got) != MaxCachedIDs {
		t.Fatalf("truncated encode/decode len = %d, want %d", len(got), MaxCachedIDs)
	}
}

func TestDecodeResultIDsTolerant(t *testing.T) {
	// Empty / non-array / non-decodable → empty (v11 decodeIds returns []).
	for _, raw := range []string{"", "null", `{"mid":1}`, "[1,2]", "not-json"} {
		if got := DecodeResultIDs(raw); got != nil {
			t.Fatalf("DecodeResultIDs(%q) = %+v, want nil", raw, got)
		}
	}
	// Entries missing a usable mid/id are dropped (v11 isset guard).
	if got := DecodeResultIDs(`[{"mid":1,"id":5},{"mid":1},{"id":9},{"mid":0,"id":4},{"mid":2,"id":0}]`); !reflect.DeepEqual(got, []ResultID{{Mid: 1, ID: 5}}) {
		t.Fatalf("tolerant decode = %+v, want only {1,5}", got)
	}
}

func TestIsFreshAndExpiryCutoff(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	// At exactly now - cacheMinutes*60 the row is expired: not fresh, and at
	// the delete boundary (updated_at <= cutoff).
	boundary := now.Add(-10 * time.Minute)
	if IsFresh(boundary, 10, now) {
		t.Fatalf("boundary updated_at must not be fresh (strict >)")
	}
	if cutoff := ExpiryCutoff(10, now); !boundary.Equal(cutoff) {
		t.Fatalf("ExpiryCutoff = %v, want %v", cutoff, boundary)
	}

	// One second later is fresh, and not at/before the delete boundary.
	justFresh := boundary.Add(time.Second)
	if !IsFresh(justFresh, 10, now) {
		t.Fatalf("justFresh updated_at must be fresh")
	}

	// cacheMinutes clamps to at least 1: cacheMinutes=0 behaves as 1, so a row
	// updated at now is still fresh (now + 1 minute > now).
	if !IsFresh(now, 0, now) {
		t.Fatalf("updated_at == now with cacheMinutes=0 must be fresh (clamped to 1 minute)")
	}
	if IsFresh(now.Add(time.Second), 0, now) != IsFresh(now.Add(time.Second), 1, now) {
		t.Fatalf("cacheMinutes<1 must clamp to 1")
	}

	// Zero time (NULL) is never fresh.
	if IsFresh(time.Time{}, 10, now) {
		t.Fatalf("zero updated_at must not be fresh")
	}
}
