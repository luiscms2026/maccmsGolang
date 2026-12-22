// Package livepage implements the LIVE01 live-channel browsing read service
// for the internal page resolve contract: the real GORM-backed live list and
// detail projections that fill page.data.lives for the default/kanju/lulu live
// index and detail pages.
//
// It mirrors v11 LivePublicService (app/common/service/LivePublicService.php)
// and the web controller (app/web/controller/Live.php index/show). Every read
// is a real GORM query against `live` / `live_url` / `live_category`; there is
// no in-memory store in the production path.
//
// Faithful v11 rules:
//   - visibility: status=1 only (live has no recycled_at — no recycle bin);
//   - no multilingual support: live_i18n is never read (the admin side never
//     wrote it), so the data is language-independent;
//   - list: cate_id/page/per_page, cate_id given -> sort DESC, id ASC,
//     otherwise updated_at DESC, id DESC;
//   - detail: the channel + its live_url lines (sort ASC, numbers preserved);
//   - no show verification wall, no identity/permission boundary (guest-cached).
//
// Cross-domain wiring (W07): the `live` main table has no Go schema slice yet
// (live_url/live_i18n/live_category slices exist). See the handoff.
package livepage

import (
	"context"
	"strconv"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"gorm.io/gorm"
)

// Service is the LIVE01 live browsing read service.
type Service struct {
	db   *gorm.DB
	urls *urlrule.Service
}

// New returns a Service over the real database and the url_rule service.
func New(db *gorm.DB, urls *urlrule.Service) *Service {
	return &Service{db: db, urls: urls}
}

// List returns the paginated live channel list (v11 LivePublicService::list).
// cateID is nil for the whole-channel list.
func (s *Service) List(ctx context.Context, cateID *int32, page, perPage int) (ListResult, error) {
	if page < 1 || perPage < 1 {
		return ListResult{}, ErrValidationFailed
	}
	rows, total, err := s.queryList(ctx, cateID, page, perPage)
	if err != nil {
		return ListResult{}, err
	}

	items := make([]LiveCard, 0, len(rows))
	for _, r := range rows {
		path, err := s.buildLivePath(ctx, r.ID, r.En)
		if err != nil {
			return ListResult{}, err
		}
		items = append(items, cardFromLiveRow(r, path, false))
	}
	return ListResult{Items: items, Total: total, Page: page, PerPage: perPage}, nil
}

// Detail returns the live channel detail (v11 LivePublicService::webDetail).
func (s *Service) Detail(ctx context.Context, idRaw string) (*LiveCard, error) {
	id, err := parseLiveID(idRaw)
	if err != nil {
		return nil, ErrNotFound
	}
	row, err := s.findVisibleLive(ctx, id)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, ErrNotFound
	}

	path, err := s.buildLivePath(ctx, id, row.En)
	if err != nil {
		return nil, err
	}
	card := cardFromLiveRow(*row, path, true)

	urls, err := s.liveURLs(ctx, id)
	if err != nil {
		return nil, err
	}
	for _, u := range urls {
		card.Urls = append(card.Urls, LiveURL{Sort: int(u.Sort), Quality: u.Quality, Protocol: u.Protocol, URL: u.URL})
	}
	return &card, nil
}

// Categories returns the enabled live categories (v11 LiveCategoryPublicService::list).
func (s *Service) Categories(ctx context.Context) ([]LiveCategory, error) {
	rows, err := s.categories(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]LiveCategory, 0, len(rows))
	for _, r := range rows {
		out = append(out, LiveCategory{ID: int64(r.ID), Name: r.Name, En: r.En, Pic: r.Pic})
	}
	return out, nil
}

// cardFromLiveRow projects a live row into a LiveCard. detail fills content.
func cardFromLiveRow(row liveRow, url string, detail bool) LiveCard {
	card := LiveCard{
		ID:        int64(row.ID),
		CateID:    int64(row.CateID),
		Name:      row.Name,
		Sub:       row.Sub,
		En:        row.En,
		Pic:       row.Pic,
		Blurb:     row.Blurb,
		Hits:      int64(row.Hits),
		HitsDay:   int64(row.HitsDay),
		HitsWeek:  int64(row.HitsWeek),
		HitsMonth: int64(row.HitsMonth),
		UpdatedAt: fmtTime(row.UpdatedAt),
		URL:       url,
	}
	if detail {
		card.Content = row.Content
	}
	return card
}

func parseLiveID(raw string) (uint32, error) {
	if raw == "" {
		return 0, ErrNotFound
	}
	n, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || n == 0 {
		return 0, ErrNotFound
	}
	return uint32(n), nil
}

func fmtTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("2006-01-02 15:04:05")
}
