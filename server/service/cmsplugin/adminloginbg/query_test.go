package adminloginbg

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/lifecycle"
)

func testCtx() context.Context { return context.Background() }

// memoryRepo is a synthetic ImageRepo for tests: rows are filtered to status=1
// and returned in sort ASC, id ASC order.
type memoryRepo struct {
	rows []ImageRow
	err  error
}

func (m *memoryRepo) ListEnabled(context.Context) ([]ImageRow, error) {
	if m.err != nil {
		return nil, m.err
	}
	var out []ImageRow
	for _, r := range m.rows {
		if r.Status == 1 {
			out = append(out, r)
		}
	}
	// Stable sort by (Sort, ID).
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Sort != out[j].Sort {
			return out[i].Sort < out[j].Sort
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// memoryAnnex is a synthetic AnnexResolver keyed by annex id.
type memoryAnnex struct {
	urls map[int64]string
}

func (m *memoryAnnex) ResolveURL(_ context.Context, id int64) (string, bool, error) {
	u, ok := m.urls[id]
	return u, ok, nil
}

// errorAnnex is a synthetic AnnexResolver that always fails, standing in for a
// storage/filesystem outage while resolving an annex URL.
type errorAnnex struct{ err error }

func (e errorAnnex) ResolveURL(context.Context, int64) (string, bool, error) {
	return "", false, e.err
}

func enabledStatus() (lifecycle.Status, error) { return lifecycle.StatusEnabled, nil }

func fixedToday(t time.Time) func() time.Time { return func() time.Time { return t } }

func fixedRand(v uint32) func() uint32 { return func() uint32 { return v } }

func TestPresentDisabledReturnsEmpty(t *testing.T) {
	repo := &memoryRepo{rows: []ImageRow{{ID: 1, AnnexID: 10, Status: 1}}}
	s := New(func() (lifecycle.Status, error) { return lifecycle.StatusNotInstalled, nil },
		nil, repo, &memoryAnnex{urls: map[int64]string{10: "http://x/a.jpg"}})

	res, err := s.Present(testCtx())
	if err != nil {
		t.Fatal(err)
	}
	if res.Images == nil || len(res.Images) != 0 {
		t.Fatalf("Images = %#v, want non-nil empty slice", res.Images)
	}
}

func TestPresentInstalledButDisabledReturnsEmpty(t *testing.T) {
	repo := &memoryRepo{rows: []ImageRow{{ID: 1, AnnexID: 10, Status: 1}}}
	s := New(func() (lifecycle.Status, error) { return lifecycle.StatusInstalled, nil },
		nil, repo, &memoryAnnex{urls: map[int64]string{10: "http://x/a.jpg"}})

	res, err := s.Present(testCtx())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Images) != 0 {
		t.Fatalf("Images = %#v, want empty (status=1 is not enabled)", res.Images)
	}
}

func TestPresentStatusErrorPropagates(t *testing.T) {
	upstream := errors.New("db down")
	s := New(func() (lifecycle.Status, error) { return 0, upstream }, nil, nil, nil)
	if _, err := s.Present(testCtx()); !errors.Is(err, upstream) {
		t.Fatalf("Present() err = %v, want upstream error", err)
	}
}

func TestPresentWallpaperRandom(t *testing.T) {
	cases := []struct {
		name  string
		rand  uint32
		index int
	}{
		{"0 -> 1", 0, 1},
		{"1000 -> 1001", 1000, 1001},
		{"3999 -> 4000", 3999, 4000},
		{"4000 -> 1", 4000, 1},
		{"uint32 max -> 3296", 4294967295, 3296},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := New(enabledStatus, func() Config { return Config{Source: SourceWallpaper, Mode: ModeRandom} },
				nil, nil, WithRandom(fixedRand(tc.rand)))
			res, err := s.Present(testCtx())
			if err != nil {
				t.Fatal(err)
			}
			want := []Image{{URL: wallpaperURLFor(tc.index), Copyright: ""}}
			if !reflect.DeepEqual(res.Images, want) {
				t.Fatalf("Images = %#v, want %#v", res.Images, want)
			}
		})
	}
}

func TestPresentWallpaperDaily(t *testing.T) {
	cases := []struct {
		date  time.Time
		index int
	}{
		{time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC), 1009},
		{time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC), 1010},
	}
	for _, tc := range cases {
		s := New(enabledStatus, func() Config { return Config{Source: SourceWallpaper, Mode: ModeDaily} },
			nil, nil, WithNow(fixedToday(tc.date)), WithRandom(fixedRand(777)))
		res, err := s.Present(testCtx())
		if err != nil {
			t.Fatal(err)
		}
		// daily must not consult the random source.
		want := []Image{{URL: wallpaperURLFor(tc.index), Copyright: ""}}
		if !reflect.DeepEqual(res.Images, want) {
			t.Fatalf("date %v: Images = %#v, want %#v", tc.date, res.Images, want)
		}
	}
}

func TestPresentWallpaperCarouselFallsBackToRandom(t *testing.T) {
	s := New(enabledStatus, func() Config { return Config{Source: SourceWallpaper, Mode: ModeCarousel} },
		&memoryRepo{rows: []ImageRow{{ID: 1, AnnexID: 10, Status: 1}}},
		&memoryAnnex{urls: map[int64]string{10: "http://x/a.jpg"}},
		WithRandom(fixedRand(41)))

	res, err := s.Present(testCtx())
	if err != nil {
		t.Fatal(err)
	}
	want := []Image{{URL: wallpaperURLFor(42), Copyright: ""}}
	if !reflect.DeepEqual(res.Images, want) {
		t.Fatalf("Images = %#v, want %#v (carousel on wallpaper is random)", res.Images, want)
	}
}

func TestPresentWallpaperIgnoresUploadedRows(t *testing.T) {
	repo := &memoryRepo{rows: []ImageRow{{ID: 1, AnnexID: 10, Status: 1, Copyright: "should-not-appear"}}}
	s := New(enabledStatus, func() Config { return Config{Source: SourceWallpaper, Mode: ModeDaily} },
		repo, nil, WithNow(fixedToday(time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC))))

	res, err := s.Present(testCtx())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Images) != 1 || res.Images[0].Copyright != "" {
		t.Fatalf("Images = %#v, want a single wallpaper with empty copyright", res.Images)
	}
}

func TestPresentUploadRandom(t *testing.T) {
	repo := &memoryRepo{rows: []ImageRow{
		{ID: 1, AnnexID: 11, Status: 1, Copyright: "a"},
		{ID: 2, AnnexID: 12, Status: 1, Copyright: "b"},
		{ID: 3, AnnexID: 13, Status: 0, Copyright: "disabled"},
	}}
	annex := &memoryAnnex{urls: map[int64]string{11: "u/11", 12: "u/12", 13: "u/13"}}
	s := New(enabledStatus, func() Config { return Config{Source: SourceUpload, Mode: ModeRandom} },
		repo, annex, WithRandom(fixedRand(1))) // index 1 -> "b"

	res, err := s.Present(testCtx())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Images) != 1 || res.Images[0].Copyright != "b" || res.Images[0].URL != "u/12" {
		t.Fatalf("Images = %#v, want the single random enabled row (b)", res.Images)
	}
}

func TestPresentUploadCarousel(t *testing.T) {
	repo := &memoryRepo{rows: []ImageRow{
		{ID: 1, AnnexID: 11, Status: 1, Copyright: "c2", Sort: 2},
		{ID: 2, AnnexID: 12, Status: 1, Copyright: "c0", Sort: 0},
		{ID: 3, AnnexID: 13, Status: 0, Copyright: "disabled", Sort: 1},
		{ID: 4, AnnexID: 14, Status: 1, Copyright: "c1", Sort: 1},
	}}
	annex := &memoryAnnex{urls: map[int64]string{11: "u/11", 12: "u/12", 14: "u/14"}}
	s := New(enabledStatus, func() Config { return Config{Source: SourceUpload, Mode: ModeCarousel} },
		repo, annex)

	res, err := s.Present(testCtx())
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, im := range res.Images {
		got = append(got, im.Copyright)
	}
	if !reflect.DeepEqual(got, []string{"c0", "c1", "c2"}) {
		t.Fatalf("copyrights = %v, want [c0 c1 c2] (sort ASC, id ASC, disabled excluded)", got)
	}
}

func TestPresentUploadDaily(t *testing.T) {
	repo := &memoryRepo{rows: []ImageRow{
		{ID: 1, AnnexID: 11, Status: 1, Copyright: "c", Sort: 30},
		{ID: 2, AnnexID: 12, Status: 1, Copyright: "a", Sort: 10},
		{ID: 3, AnnexID: 13, Status: 1, Copyright: "b", Sort: 20},
	}}
	annex := &memoryAnnex{urls: map[int64]string{11: "u/c", 12: "u/a", 13: "u/b"}}

	s := New(enabledStatus, func() Config { return Config{Source: SourceUpload, Mode: ModeDaily} },
		repo, annex, WithNow(fixedToday(time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC))))
	res, err := s.Present(testCtx())
	if err != nil {
		t.Fatal(err)
	}
	// 20261009 % 3 = 2 -> the sort-30 row "c".
	if len(res.Images) != 1 || res.Images[0].Copyright != "c" {
		t.Fatalf("Images = %#v, want [c] for 2026-10-09", res.Images)
	}

	s2 := New(enabledStatus, func() Config { return Config{Source: SourceUpload, Mode: ModeDaily} },
		repo, annex, WithNow(fixedToday(time.Date(2026, 10, 10, 12, 0, 0, 0, time.UTC))))
	res, err = s2.Present(testCtx())
	if err != nil {
		t.Fatal(err)
	}
	// 20261010 % 3 = 0 -> the sort-10 row "a".
	if len(res.Images) != 1 || res.Images[0].Copyright != "a" {
		t.Fatalf("Images = %#v, want [a] for 2026-10-10", res.Images)
	}
}

func TestPresentUploadEmptyIsFallback(t *testing.T) {
	s := New(enabledStatus, DefaultConfig, &memoryRepo{}, nil)
	res, err := s.Present(testCtx())
	if err != nil {
		t.Fatal(err)
	}
	if res.Images == nil || len(res.Images) != 0 {
		t.Fatalf("Images = %#v, want non-nil empty slice (no selectable image)", res.Images)
	}
}

func TestPresentMissingAnnexSkipped(t *testing.T) {
	repo := &memoryRepo{rows: []ImageRow{
		{ID: 1, AnnexID: 11, Status: 1, Copyright: "present"},
		{ID: 2, AnnexID: 99, Status: 1, Copyright: "dangling"},
	}}
	annex := &memoryAnnex{urls: map[int64]string{11: "u/11"}} // 99 missing
	s := New(enabledStatus, func() Config { return Config{Source: SourceUpload, Mode: ModeCarousel} },
		repo, annex)

	res, err := s.Present(testCtx())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Images) != 1 || res.Images[0].Copyright != "present" {
		t.Fatalf("Images = %#v, want only the row with a resolvable annex", res.Images)
	}
}

func TestPresentAllAnnexMissingYieldsEmptyNotError(t *testing.T) {
	repo := &memoryRepo{rows: []ImageRow{{ID: 1, AnnexID: 99, Status: 1, Copyright: "dangling"}}}
	s := New(enabledStatus, func() Config { return Config{Source: SourceUpload, Mode: ModeRandom} },
		repo, &memoryAnnex{urls: map[int64]string{}})

	res, err := s.Present(testCtx())
	if err != nil {
		t.Fatal(err)
	}
	if res.Images == nil || len(res.Images) != 0 {
		t.Fatalf("Images = %#v, want empty slice (all annexes dangling)", res.Images)
	}
}

func TestPresentUnknownModeDefaultsToRandom(t *testing.T) {
	repo := &memoryRepo{rows: []ImageRow{{ID: 1, AnnexID: 11, Status: 1, Copyright: "a"}}}
	s := New(enabledStatus, func() Config { return Config{Source: SourceUpload, Mode: "not_a_mode"} },
		repo, &memoryAnnex{urls: map[int64]string{11: "u/11"}}, WithRandom(fixedRand(0)))

	res, err := s.Present(testCtx())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Images) != 1 {
		t.Fatalf("Images = %#v, want one random row for unknown mode", res.Images)
	}
}

func TestPresentUnknownSourceDefaultsToUpload(t *testing.T) {
	repo := &memoryRepo{rows: []ImageRow{{ID: 1, AnnexID: 11, Status: 1, Copyright: "a"}}}
	s := New(enabledStatus, func() Config { return Config{Source: "bing", Mode: ModeCarousel} },
		repo, &memoryAnnex{urls: map[int64]string{11: "u/11"}})

	res, err := s.Present(testCtx())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Images) != 1 || res.Images[0].URL != "u/11" {
		t.Fatalf("Images = %#v, want the uploaded row (unknown source -> upload)", res.Images)
	}
}

func TestPresentEmptyConfigFallsBackToDefaults(t *testing.T) {
	repo := &memoryRepo{rows: []ImageRow{{ID: 1, AnnexID: 11, Status: 1, Copyright: "a"}}}
	s := New(enabledStatus, func() Config { return Config{} },
		repo, &memoryAnnex{urls: map[int64]string{11: "u/11"}}, WithRandom(fixedRand(0)))

	res, err := s.Present(testCtx())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Images) != 1 || res.Images[0].Copyright != "a" {
		t.Fatalf("Images = %#v, want the single uploaded row via defaults", res.Images)
	}
}

func TestPresentRepoErrorPropagates(t *testing.T) {
	upstream := errors.New("repo down")
	s := New(enabledStatus, DefaultConfig, &memoryRepo{err: upstream}, nil)
	if _, err := s.Present(testCtx()); !errors.Is(err, upstream) {
		t.Fatalf("Present() err = %v, want repo error", err)
	}
}

func TestPresentAnnexErrorPropagates(t *testing.T) {
	upstream := errors.New("annex fs down")
	repo := &memoryRepo{rows: []ImageRow{{ID: 1, AnnexID: 11, Status: 1, Copyright: "c"}}}
	s := New(enabledStatus, func() Config { return Config{Source: SourceUpload, Mode: ModeCarousel} },
		repo, errorAnnex{err: upstream})

	if _, err := s.Present(testCtx()); !errors.Is(err, upstream) {
		t.Fatalf("Present() err = %v, want annex resolution error", err)
	}
}

func TestDefaultConfig(t *testing.T) {
	c := DefaultConfig()
	if c.Source != SourceUpload || c.Mode != ModeRandom || c.IntervalSeconds != 5 {
		t.Fatalf("DefaultConfig() = %+v, want upload/random/5", c)
	}
}

func wallpaperURLFor(index int) string {
	return "https://img.infinitynewtab.com/wallpaper/" + itoa(index) + ".jpg"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}
