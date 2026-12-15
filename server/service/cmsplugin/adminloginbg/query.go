package adminloginbg

import (
	"context"
	crand "crypto/rand"
	"encoding/binary"
	"fmt"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/lifecycle"
)

// StatusProvider returns the adminloginbg plugin's current lifecycle status
// (plugin.status), mirroring isEnabled()'s read of the `plugin` table. A
// missing row is reported as lifecycle.StatusNotInstalled (0).
type StatusProvider func() (lifecycle.Status, error)

// ConfigProvider returns the resolved `plugin.adminloginbg` scope for one
// request, read fresh per call (mirroring ConfigService::get). A nil provider
// yields DefaultConfig.
type ConfigProvider func() Config

// ImageRepo lists the enabled (status=1) background-image rows ordered by
// sort ASC, id ASC. The status=1 filter and the ordering are the repository's
// contract, mirroring v11's `where status=1 order sort asc, id asc`.
type ImageRepo interface {
	ListEnabled(ctx context.Context) ([]ImageRow, error)
}

// AnnexResolver resolves an annex_id to the public absolute URL of the stored
// image (v11 AnnexService::find + Filesystem::disk(...)->url(...)). found=false
// means the referenced annex row no longer exists and the image must be
// skipped rather than erroring the whole response.
type AnnexResolver interface {
	ResolveURL(ctx context.Context, annexID int64) (url string, found bool, err error)
}

// Service implements the D07 background-login selection strategy and its
// fallbacks. The zero value is not usable; construct via New.
type Service struct {
	status StatusProvider
	config ConfigProvider
	images ImageRepo
	annex  AnnexResolver
	now    func() time.Time
	loc    *time.Location
	rand   func() uint32
}

// Option configures a Service.
type Option func(*Service)

// WithNow injects the clock used to compute the site-local Ymd date for daily
// selection (default: time.Now).
func WithNow(fn func() time.Time) Option {
	return func(s *Service) { s.now = fn }
}

// WithLocation injects the site timezone used to derive the Ymd date (default:
// time.UTC; the wiring layer passes the site default_timezone).
func WithLocation(loc *time.Location) Option {
	return func(s *Service) { s.loc = loc }
}

// WithRandom injects the non-negative random uint32 source used to pick a
// random index (default: crypto/rand). The value is the big-endian 32-bit
// reading of the random bytes, mirroring v11 RandomSource::bytes(4) via
// unpack('N', ...).
func WithRandom(fn func() uint32) Option {
	return func(s *Service) { s.rand = fn }
}

// New returns a Service backed by the given capabilities. Any nil capability
// falls back to a conservative no-op: a nil status reports "not installed", a
// nil config reports the defaults, a nil image repo reports no rows, a nil
// annex resolver reports every row as missing. now defaults to time.Now, loc to
// time.UTC and rand to crypto/rand.
func New(status StatusProvider, config ConfigProvider, images ImageRepo, annex AnnexResolver, opts ...Option) *Service {
	s := &Service{
		status: status,
		config: config,
		images: images,
		annex:  annex,
		now:    time.Now,
		loc:    time.UTC,
		rand:   secureRand,
	}
	if s.status == nil {
		s.status = func() (lifecycle.Status, error) { return lifecycle.StatusNotInstalled, nil }
	}
	if s.config == nil {
		s.config = DefaultConfig
	}
	if s.images == nil {
		s.images = noopImageRepo{}
	}
	if s.annex == nil {
		s.annex = noopAnnexResolver{}
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Present returns the selected background images for the current config and
// enabled rows. It is the single query strategy shared by the public endpoint
// and the login-page hook. Every code path returns a non-nil Images slice; a
// nil/empty slice always serializes to [] (never null).
func (s *Service) Present(ctx context.Context) (Result, error) {
	status, err := s.status()
	if err != nil {
		return Result{}, err
	}
	if status != lifecycle.StatusEnabled {
		return Result{Images: []Image{}}, nil
	}

	cfg := s.config()
	source := cfg.Source
	if source == "" {
		source = DefaultSource
	}
	mode := cfg.Mode
	if mode == "" {
		mode = DefaultMode
	}

	if source == SourceWallpaper {
		return Result{Images: []Image{{URL: wallpaperURL(mode, s.today(), s.rand), Copyright: ""}}}, nil
	}

	rows, err := s.images.ListEnabled(ctx)
	if err != nil {
		return Result{}, err
	}
	if len(rows) == 0 {
		// "无可选图回退"：没有启用中的图片，返回空集合而不是报错。
		return Result{Images: []Image{}}, nil
	}

	selected := selectRows(rows, mode, s.today(), s.rand)
	images := make([]Image, 0, len(selected))
	for _, row := range selected {
		url, found, err := s.annex.ResolveURL(ctx, row.AnnexID)
		if err != nil {
			return Result{}, err
		}
		if !found {
			// 引用的 annex 行已不存在：跳过这一张，不让整个响应报错。
			continue
		}
		images = append(images, Image{URL: url, Copyright: row.Copyright})
	}
	return Result{Images: images}, nil
}

// today returns the site-local date as a Ymd integer (e.g. 20261009), mirroring
// v11 `(int) date('Ymd', clock->now())` in the site timezone.
func (s *Service) today() int {
	loc := s.loc
	if loc == nil {
		loc = time.UTC
	}
	t := s.now().In(loc)
	return t.Year()*10000 + int(t.Month())*100 + t.Day()
}

// wallpaperURL builds the external wallpaper address for the given mode. daily
// uses `Ymd % 4000` (0..3999, v10 semantics), every other mode falls back to
// the random `1 + rand % 4000` (1..4000); carousel has no meaning for an
// external source and is treated as random, exactly as v11 does.
func wallpaperURL(mode string, today int, rand func() uint32) string {
	index := 1 + int(rand())%WallpaperCount
	if mode == ModeDaily {
		index = today % WallpaperCount
	}
	return fmt.Sprintf(WallpaperURL, index)
}

// selectRows picks the rows to present for the given mode. carousel returns
// every row; daily returns the `today % len`-th; any other mode (including
// unknown values) falls back to a single random row. rows must be non-empty
// and already ordered (sort ASC, id ASC); the returned slice reuses the input
// backing array for the carousel case and is never mutated by callers.
func selectRows(rows []ImageRow, mode string, today int, rand func() uint32) []ImageRow {
	switch mode {
	case ModeCarousel:
		return rows
	case ModeDaily:
		return []ImageRow{rows[today%len(rows)]}
	default:
		return []ImageRow{rows[int(rand())%len(rows)]}
	}
}

// secureRand returns a non-negative random uint32 read from crypto/rand as a
// big-endian 32-bit value, mirroring v11 `unpack('N', random->bytes(4))`. On a
// crypto/rand failure it returns 0 (the slice never fails selection because the
// entropy source hiccuped).
func secureRand() uint32 {
	var b [4]byte
	if _, err := crand.Read(b[:]); err != nil {
		return 0
	}
	return binary.BigEndian.Uint32(b[:])
}

// noopImageRepo is the nil-image-repo fallback: no rows.
type noopImageRepo struct{}

func (noopImageRepo) ListEnabled(context.Context) ([]ImageRow, error) { return nil, nil }

// noopAnnexResolver is the nil-annex fallback: every annex is missing, so every
// selected row is skipped (the conservative, no-network default).
type noopAnnexResolver struct{}

func (noopAnnexResolver) ResolveURL(context.Context, int64) (string, bool, error) {
	return "", false, nil
}
