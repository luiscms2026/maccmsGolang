package unlock

import (
	"context"
	"errors"
	"testing"
)

func ctx() context.Context { return context.Background() }

// wholeType / perEpisodeType are synthetic PointsType hooks.
func wholeType() PointsType      { return func(string) bool { return true } }
func perEpisodeType() PointsType { return func(string) bool { return false } }

func TestDimensionsVod(t *testing.T) {
	dims, ok := Dimensions(MidVod)
	if !ok {
		t.Fatalf("Dimensions(vod) ok = false, want true")
	}
	want := []string{DimensionView, DimensionPlay, DimensionDown}
	if len(dims) != len(want) {
		t.Fatalf("Dimensions(vod) = %v, want %v", dims, want)
	}
	for i := range want {
		if dims[i] != want[i] {
			t.Fatalf("Dimensions(vod)[%d] = %q, want %q", i, dims[i], want[i])
		}
	}
}

func TestDimensionsArtAndMangaSingleView(t *testing.T) {
	for _, mid := range []string{MidArt, MidManga} {
		dims, ok := Dimensions(mid)
		if !ok {
			t.Fatalf("Dimensions(%s) ok = false, want true", mid)
		}
		if len(dims) != 1 || dims[0] != DimensionView {
			t.Fatalf("Dimensions(%s) = %v, want [view]", mid, dims)
		}
	}
}

func TestDimensionsUnknownMid(t *testing.T) {
	if dims, ok := Dimensions("topic"); ok || dims != nil {
		t.Fatalf("Dimensions(topic) = %v, %v; want nil, false", dims, ok)
	}
}

func TestDimensionsReturnsDefensiveCopy(t *testing.T) {
	dims, _ := Dimensions(MidVod)
	dims[0] = "corrupted"
	again, _ := Dimensions(MidVod)
	if again[0] != DimensionView {
		t.Fatalf("Dimensions(vod) mutated shared state: got %q, want view", again[0])
	}
}

func TestValidDimension(t *testing.T) {
	cases := []struct {
		mid, dim string
		want     bool
	}{
		{MidVod, DimensionView, true},
		{MidVod, DimensionPlay, true},
		{MidVod, DimensionDown, true},
		{MidVod, "weird", false},
		{MidArt, DimensionView, true},
		{MidArt, DimensionPlay, false}, // art has no play/down dimensions
		{MidArt, DimensionDown, false},
		{MidManga, DimensionView, true},
		{MidManga, DimensionPlay, false},
		{"topic", DimensionView, false},
	}
	for _, c := range cases {
		if got := ValidDimension(c.mid, c.dim); got != c.want {
			t.Fatalf("ValidDimension(%q, %q) = %v, want %v", c.mid, c.dim, got, c.want)
		}
	}
}

func TestDefaultPointsType(t *testing.T) {
	cases := []struct {
		mid  string
		want bool
	}{
		{MidVod, true},
		{MidArt, true},
		{MidManga, false},
		{"topic", false},
	}
	for _, c := range cases {
		if got := DefaultPointsType(c.mid); got != c.want {
			t.Fatalf("DefaultPointsType(%q) = %v, want %v", c.mid, got, c.want)
		}
	}
}

func TestIsPerEpisode(t *testing.T) {
	// Nil hook falls back to the v11 defaults: vod/art whole, manga per-episode.
	def := New(nil, nil, nil)
	if def.IsPerEpisode(MidVod) || def.IsPerEpisode(MidArt) {
		t.Fatalf("IsPerEpisode defaults: vod/art should be whole-content (false)")
	}
	if !def.IsPerEpisode(MidManga) {
		t.Fatalf("IsPerEpisode defaults: manga should be per-episode (true)")
	}

	whole := New(wholeType(), nil, nil)
	if whole.IsPerEpisode(MidManga) {
		t.Fatalf("IsPerEpisode(whole) = true, want false")
	}
	perEpisode := New(perEpisodeType(), nil, nil)
	if !perEpisode.IsPerEpisode(MidVod) {
		t.Fatalf("IsPerEpisode(perEpisode) = false, want true")
	}
}

func TestResolvePriceVodViewAlwaysPoints(t *testing.T) {
	row := PriceRow{Points: 100, PointsPlay: 5, PointsDown: 7, PointsDetail: 999}
	// view is always the points column, regardless of the pricing flag.
	if got := New(wholeType(), nil, nil).ResolvePrice(MidVod, DimensionView, row); got != 100 {
		t.Fatalf("ResolvePrice(vod,view,whole) = %d, want 100", got)
	}
	if got := New(perEpisodeType(), nil, nil).ResolvePrice(MidVod, DimensionView, row); got != 100 {
		t.Fatalf("ResolvePrice(vod,view,perEpisode) = %d, want 100", got)
	}
}

func TestResolvePriceVodPlayDown(t *testing.T) {
	row := PriceRow{Points: 100, PointsPlay: 50, PointsDown: 70}

	whole := New(wholeType(), nil, nil)
	if got := whole.ResolvePrice(MidVod, DimensionPlay, row); got != 100 {
		t.Fatalf("ResolvePrice(vod,play,whole) = %d, want 100 (points ignored points_play)", got)
	}
	if got := whole.ResolvePrice(MidVod, DimensionDown, row); got != 100 {
		t.Fatalf("ResolvePrice(vod,down,whole) = %d, want 100 (points ignored points_down)", got)
	}

	perEpisode := New(perEpisodeType(), nil, nil)
	if got := perEpisode.ResolvePrice(MidVod, DimensionPlay, row); got != 50 {
		t.Fatalf("ResolvePrice(vod,play,perEpisode) = %d, want 50", got)
	}
	if got := perEpisode.ResolvePrice(MidVod, DimensionDown, row); got != 70 {
		t.Fatalf("ResolvePrice(vod,down,perEpisode) = %d, want 70", got)
	}
}

func TestResolvePriceVodInvalidDimension(t *testing.T) {
	row := PriceRow{Points: 100}
	if got := New(wholeType(), nil, nil).ResolvePrice(MidVod, "weird", row); got != 0 {
		t.Fatalf("ResolvePrice(vod,weird) = %d, want 0", got)
	}
}

func TestResolvePriceArtManga(t *testing.T) {
	rowDetail := PriceRow{Points: 100, PointsDetail: 30}
	rowNoDetail := PriceRow{Points: 100, PointsDetail: 0}

	for _, mid := range []string{MidArt, MidManga} {
		whole := New(wholeType(), nil, nil)
		if got := whole.ResolvePrice(mid, DimensionView, rowDetail); got != 100 {
			t.Fatalf("ResolvePrice(%s,view,whole) = %d, want 100 (points_detail ignored)", mid, got)
		}

		perEpisode := New(perEpisodeType(), nil, nil)
		if got := perEpisode.ResolvePrice(mid, DimensionView, rowDetail); got != 30 {
			t.Fatalf("ResolvePrice(%s,view,perEpisode) = %d, want 30 (points_detail)", mid, got)
		}
		if got := perEpisode.ResolvePrice(mid, DimensionView, rowNoDetail); got != 100 {
			t.Fatalf("ResolvePrice(%s,view,perEpisode,noDetail) = %d, want 100 (fallback points)", mid, got)
		}
	}
}

func TestResolvePriceNotChargeable(t *testing.T) {
	// v11 ContentUnlockService::unlock maps `resolvePrice(...) <= 0` to
	// validation_failed (the content/dimension is not chargeable). The pure
	// slice expresses that as ResolvePrice returning 0; the existing
	// TestResolvePriceVodInvalidDimension only covers the unknown-dimension
	// branch, so pin the zero-price rows too.
	whole := New(wholeType(), nil, nil)
	perEpisode := New(perEpisodeType(), nil, nil)

	cases := []struct {
		name string
		svc  *Service
		mid  string
		dim  string
		row  PriceRow
	}{
		// vod view always prices from points; a zero points column is not chargeable.
		{"vod view whole zero points", whole, MidVod, DimensionView, PriceRow{Points: 0, PointsPlay: 5, PointsDown: 7}},
		{"vod view per-episode zero points", perEpisode, MidVod, DimensionView, PriceRow{Points: 0, PointsPlay: 5, PointsDown: 7}},
		// whole-content play/down use points and ignore the independent columns.
		{"vod play whole zero points", whole, MidVod, DimensionPlay, PriceRow{Points: 0, PointsPlay: 5}},
		{"vod down whole zero points", whole, MidVod, DimensionDown, PriceRow{Points: 0, PointsDown: 7}},
		// per-episode play/down use only the independent column, ignoring points.
		{"vod play per-episode zero points_play", perEpisode, MidVod, DimensionPlay, PriceRow{Points: 100, PointsPlay: 0}},
		{"vod down per-episode zero points_down", perEpisode, MidVod, DimensionDown, PriceRow{Points: 100, PointsDown: 0}},
		// art/manga whole only reads points; per-episode falls back to points when detail is not > 0.
		{"art whole zero points", whole, MidArt, DimensionView, PriceRow{Points: 0, PointsDetail: 30}},
		{"manga whole zero points", whole, MidManga, DimensionView, PriceRow{Points: 0, PointsDetail: 30}},
		{"art per-episode zero points and detail", perEpisode, MidArt, DimensionView, PriceRow{Points: 0, PointsDetail: 0}},
		{"manga per-episode zero points and detail", perEpisode, MidManga, DimensionView, PriceRow{Points: 0, PointsDetail: 0}},
	}

	for _, c := range cases {
		if got := c.svc.ResolvePrice(c.mid, c.dim, c.row); got != 0 {
			t.Fatalf("ResolvePrice(%s,%s,%+v) = %d, want 0 (not chargeable)", c.mid, c.dim, c.row, got)
		}
	}
}

func TestRequiresCoordinates(t *testing.T) {
	// vod view is always whole, even under per-episode pricing.
	if New(perEpisodeType(), nil, nil).RequiresCoordinates(MidVod, DimensionView) {
		t.Fatalf("RequiresCoordinates(vod,view,perEpisode) = true, want false")
	}

	whole := New(wholeType(), nil, nil)
	for _, c := range []struct{ mid, dim string }{
		{MidVod, DimensionPlay},
		{MidVod, DimensionDown},
		{MidArt, DimensionView},
		{MidManga, DimensionView},
	} {
		if whole.RequiresCoordinates(c.mid, c.dim) {
			t.Fatalf("RequiresCoordinates(%s,%s,whole) = true, want false", c.mid, c.dim)
		}
	}

	perEpisode := New(perEpisodeType(), nil, nil)
	for _, c := range []struct{ mid, dim string }{
		{MidVod, DimensionPlay},
		{MidVod, DimensionDown},
		{MidArt, DimensionView},
		{MidManga, DimensionView},
	} {
		if !perEpisode.RequiresCoordinates(c.mid, c.dim) {
			t.Fatalf("RequiresCoordinates(%s,%s,perEpisode) = false, want true", c.mid, c.dim)
		}
	}
}

func TestCoordinatesNormalization(t *testing.T) {
	perEpisode := New(perEpisodeType(), nil, nil)

	// Whole-content and vod view always (0,0).
	whole := New(wholeType(), nil, nil)
	if sid, nid := whole.Coordinates(MidVod, DimensionPlay, 3, 5); sid != 0 || nid != 0 {
		t.Fatalf("Coordinates(vod,play,whole) = (%d,%d), want (0,0)", sid, nid)
	}
	if sid, nid := perEpisode.Coordinates(MidVod, DimensionView, 3, 5); sid != 0 || nid != 0 {
		t.Fatalf("Coordinates(vod,view,perEpisode) = (%d,%d), want (0,0)", sid, nid)
	}

	// art keeps only the page number (sid) and drops nid.
	if sid, nid := perEpisode.Coordinates(MidArt, DimensionView, 4, 9); sid != 4 || nid != 0 {
		t.Fatalf("Coordinates(art,view,perEpisode) = (%d,%d), want (4,0)", sid, nid)
	}

	// vod/manga keep (sid, nid).
	for _, mid := range []string{MidVod, MidManga} {
		dim := DimensionPlay
		if mid == MidManga {
			dim = DimensionView
		}
		if sid, nid := perEpisode.Coordinates(mid, dim, 2, 6); sid != 2 || nid != 6 {
			t.Fatalf("Coordinates(%s,%s,perEpisode) = (%d,%d), want (2,6)", mid, dim, sid, nid)
		}
	}
}

func TestCoordinatesClampNegative(t *testing.T) {
	perEpisode := New(perEpisodeType(), nil, nil)
	if sid, nid := perEpisode.Coordinates(MidVod, DimensionPlay, -1, -2); sid != 0 || nid != 0 {
		t.Fatalf("Coordinates(vod,play,-1,-2) = (%d,%d), want (0,0)", sid, nid)
	}
	if sid, _ := perEpisode.Coordinates(MidArt, DimensionView, -5, 3); sid != 0 {
		t.Fatalf("Coordinates(art,view,-5,3) sid = %d, want 0", sid)
	}
}

func TestArtPages(t *testing.T) {
	if got := ArtPages(ArtContent{}); got != 0 {
		t.Fatalf("ArtPages(empty) = %d, want 0", got)
	}
	if got := ArtPages(ArtContent{Title: "p1$$$p2"}); got != 2 {
		t.Fatalf("ArtPages(title=2 pages) = %d, want 2", got)
	}
	// The max across the three fields wins.
	if got := ArtPages(ArtContent{Title: "a", Note: "b$$$c$$$d", Content: "e$$$f"}); got != 3 {
		t.Fatalf("ArtPages(max across fields) = %d, want 3", got)
	}
	// Empty string counts 0, not 1.
	if got := ArtPages(ArtContent{Title: "", Note: "", Content: "x"}); got != 1 {
		t.Fatalf("ArtPages(only content single) = %d, want 1", got)
	}
}

func TestCoordinateExistsNoCoordinatesNeeded(t *testing.T) {
	// vod view never needs coordinates, so even nil hooks return true.
	perEpisode := New(perEpisodeType(), nil, nil)
	ok, err := perEpisode.CoordinateExists(ctx(), MidVod, DimensionView, 1, 0, 0)
	if err != nil || !ok {
		t.Fatalf("CoordinateExists(vod,view) = (%v, %v), want (true, nil)", ok, err)
	}

	// Whole-content never needs coordinates either.
	whole := New(wholeType(), nil, nil)
	ok, err = whole.CoordinateExists(ctx(), MidArt, DimensionView, 1, 0, 0)
	if err != nil || !ok {
		t.Fatalf("CoordinateExists(art,whole) = (%v, %v), want (true, nil)", ok, err)
	}
}

func TestCoordinateExistsNonPositiveSid(t *testing.T) {
	perEpisode := New(perEpisodeType(), nil, nil)
	ok, err := perEpisode.CoordinateExists(ctx(), MidVod, DimensionPlay, 1, 0, 3)
	if err != nil || ok {
		t.Fatalf("CoordinateExists(sid=0) = (%v, %v), want (false, nil)", ok, err)
	}
}

func TestCoordinateExistsArt(t *testing.T) {
	artRow := func(pages int) ArtRowLookup {
		return func(_ context.Context, id uint32) (*ArtContent, error) {
			if id != 42 {
				return nil, nil
			}
			title := ""
			for i := 0; i < pages; i++ {
				if i > 0 {
					title += "$$$"
				}
				title += "p"
			}
			return &ArtContent{Title: title}, nil
		}
	}

	svc := New(perEpisodeType(), artRow(3), nil)
	if ok, err := svc.CoordinateExists(ctx(), MidArt, DimensionView, 42, 2, 0); err != nil || !ok {
		t.Fatalf("CoordinateExists(art page 2 of 3) = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := svc.CoordinateExists(ctx(), MidArt, DimensionView, 42, 4, 0); err != nil || ok {
		t.Fatalf("CoordinateExists(art page 4 of 3) = (%v, %v), want (false, nil)", ok, err)
	}
	// Art row not found -> false.
	if ok, err := svc.CoordinateExists(ctx(), MidArt, DimensionView, 999, 1, 0); err != nil || ok {
		t.Fatalf("CoordinateExists(art missing row) = (%v, %v), want (false, nil)", ok, err)
	}
}

func TestCoordinateExistsArtHookNotWired(t *testing.T) {
	svc := New(perEpisodeType(), nil, nil)
	if _, err := svc.CoordinateExists(ctx(), MidArt, DimensionView, 42, 1, 0); !errors.Is(err, ErrHookNotWired) {
		t.Fatalf("CoordinateExists(art, nil hook) err = %v, want ErrHookNotWired", err)
	}
}

func TestCoordinateExistsEpisode(t *testing.T) {
	exists := func(_ context.Context, id uint32, sid, nid int) (bool, error) {
		return id == 42 && sid == 1 && nid == 7, nil
	}

	svc := New(perEpisodeType(), nil, exists)
	if ok, err := svc.CoordinateExists(ctx(), MidVod, DimensionPlay, 42, 1, 7); err != nil || !ok {
		t.Fatalf("CoordinateExists(vod play 1:7) = (%v, %v), want (true, nil)", ok, err)
	}
	if ok, err := svc.CoordinateExists(ctx(), MidVod, DimensionDown, 42, 2, 7); err != nil || ok {
		t.Fatalf("CoordinateExists(vod down 2:7) = (%v, %v), want (false, nil)", ok, err)
	}
	// nid < 1 short-circuits before any hook.
	if ok, err := svc.CoordinateExists(ctx(), MidVod, DimensionPlay, 42, 1, 0); err != nil || ok {
		t.Fatalf("CoordinateExists(nid=0) = (%v, %v), want (false, nil)", ok, err)
	}
}

func TestCoordinateExistsEpisodeHookNotWired(t *testing.T) {
	svc := New(perEpisodeType(), nil, nil)
	if _, err := svc.CoordinateExists(ctx(), MidManga, DimensionView, 42, 1, 2); !errors.Is(err, ErrHookNotWired) {
		t.Fatalf("CoordinateExists(manga, nil hook) err = %v, want ErrHookNotWired", err)
	}
}

func TestCoordinateExistsHookErrorPropagated(t *testing.T) {
	sentinel := errors.New("db down")
	svc := New(perEpisodeType(), nil, func(_ context.Context, _ uint32, _, _ int) (bool, error) {
		return false, sentinel
	})
	if _, err := svc.CoordinateExists(ctx(), MidVod, DimensionPlay, 42, 1, 1); !errors.Is(err, sentinel) {
		t.Fatalf("CoordinateExists hook error = %v, want sentinel", err)
	}
}
