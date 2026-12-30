// Package plotpage implements the PLOT01 episode-plot channel read service:
// the real GORM-backed list of films with episode plots (has_plot=1) and the
// film detail with its vod_plot lines. It mirrors v11 Plot controller
// (app/web/controller/Plot.php) which reuses VodPublicService::list/
// webVodPage; reads go through the `vod` / `vod_plot` / `vod_i18n` / `type` /
// `type_i18n` tables. No in-memory store.
package plotpage

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"gorm.io/gorm"
)

const defaultLangTag = "zh-Hans"
const phpTrimChars = " \t\n\r\x00\x0B"

type Config struct {
	SiteName     string
	DefaultLang  string
	EnabledLangs []string
}

func (c Config) defaultLang() string {
	if c.DefaultLang == "" {
		return defaultLangTag
	}
	return c.DefaultLang
}

func (c Config) enabledLangs() []string {
	if len(c.EnabledLangs) == 0 {
		return []string{c.defaultLang()}
	}
	return c.EnabledLangs
}

type Identity struct {
	UserID        int64
	GroupIDs      []int32
	Authenticated bool
}

var Guest = Identity{}

// AccessPolicy is the member-group detail permission (v11 assertPopedom detail).
type AccessPolicy interface {
	AllowDetail(ctx context.Context, identity Identity, typeID int32) (bool, error)
}

type Service struct {
	db     *gorm.DB
	urls   *urlrule.Service
	cfg    Config
	policy AccessPolicy
}

func New(db *gorm.DB, urls *urlrule.Service, cfg Config) *Service {
	return &Service{db: db, urls: urls, cfg: cfg}
}

func (s *Service) WithAccessPolicy(p AccessPolicy) *Service { s.policy = p; return s }

const (
	CodeNotFound         = "not_found"
	CodeValidationFailed = "validation_failed"
	CodeForbidden        = "forbidden"
)

var (
	ErrNotFound         = errors.New("plotpage: not_found")
	ErrValidationFailed = errors.New("plotpage: validation_failed")
	ErrForbidden        = errors.New("plotpage: forbidden")
)

func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrForbidden):
		return CodeForbidden
	default:
		return ""
	}
}

type vodRow struct {
	ID         uint32     `gorm:"column:id"`
	TypeID     uint16     `gorm:"column:type_id"`
	Name       string     `gorm:"column:name"`
	Sub        string     `gorm:"column:sub"`
	En         string     `gorm:"column:en"`
	Status     int        `gorm:"column:status"`
	Pic        string     `gorm:"column:pic"`
	PicThumb   string     `gorm:"column:pic_thumb"`
	Blurb      string     `gorm:"column:blurb"`
	Area       string     `gorm:"column:area"`
	Year       uint16     `gorm:"column:year"`
	Hits       uint32     `gorm:"column:hits"`
	HasPlot    uint8      `gorm:"column:has_plot"`
	UpdatedAt  *time.Time `gorm:"column:updated_at"`
	RecycledAt *time.Time `gorm:"column:recycled_at"`
}

type vodI18nRow struct {
	VodID uint32 `gorm:"column:vod_id"`
	Lang  string `gorm:"column:lang"`
	Name  string `gorm:"column:name"`
	Sub   string `gorm:"column:sub"`
	Blurb string `gorm:"column:blurb"`
}

type vodPlotRow struct {
	Nid    uint16 `gorm:"column:nid"`
	Name   string `gorm:"column:name"`
	Detail string `gorm:"column:detail"`
}

type typeRow struct {
	ID   uint16 `gorm:"column:id"`
	En   string `gorm:"column:en"`
	Name string `gorm:"column:name"`
}

type typeI18nRow struct {
	TypeID uint16 `gorm:"column:type_id"`
	Lang   string `gorm:"column:lang"`
	Name   string `gorm:"column:name"`
}

func (s *Service) List(ctx context.Context, lang string, page, perPage int, wd string, identity Identity) (PlotData, error) {
	if err := s.requireLang(lang); err != nil {
		return PlotData{}, err
	}
	if page < 1 || perPage < 1 || perPage > 100 {
		return PlotData{}, ErrValidationFailed
	}
	q := visibility.Exclude(s.db.WithContext(ctx).Table("vod"), "type_id", visibility.From(ctx).PublicIDs()).Where("status = ? AND recycled_at IS NULL AND has_plot = ?", 1, 1)
	if wd != "" {
		p := "%" + escapeLike(wd) + "%"
		q = q.Where("(name LIKE ? ESCAPE '\\' OR sub LIKE ? ESCAPE '\\' OR en LIKE ? ESCAPE '\\')", p, p, p)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return PlotData{}, err
	}
	var rows []vodRow
	if err := q.Select("id", "type_id", "name", "sub", "en", "status", "pic", "pic_thumb", "blurb", "area", "year", "hits", "updated_at", "recycled_at", "has_plot").
		Order("updated_at DESC").Order("id DESC").
		Offset((page - 1) * perPage).Limit(perPage).Find(&rows).Error; err != nil {
		return PlotData{}, err
	}
	ids := make([]uint32, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	i18n, err := s.vodI18n(ctx, ids, lang)
	if err != nil {
		return PlotData{}, err
	}
	items := make([]PlotCard, 0, len(rows))
	for _, r := range rows {
		path, err := s.buildVodPath(ctx, r.ID, r.En)
		if err != nil {
			return PlotData{}, err
		}
		tr := i18n[r.ID]
		year := ""
		if r.Year > 0 {
			year = strconv.Itoa(int(r.Year))
		}
		items = append(items, PlotCard{
			ID: int64(r.ID), TypeID: int64(r.TypeID), Name: overlay(tr.Name, r.Name), Sub: overlay(tr.Sub, r.Sub),
			En: r.En, Pic: r.Pic, PicThumb: r.PicThumb, Blurb: overlay(tr.Blurb, r.Blurb), Area: r.Area, Year: year,
			Hits: int64(r.Hits), UpdatedAt: fmtTime(r.UpdatedAt), URL: path,
		})
	}
	return PlotData{
		SiteName: s.cfg.SiteName, Lang: lang, Module: "plot", ChannelBase: "/plot", Wd: wd,
		Items:      items,
		Pagination: PlotPagination{Page: page, PerPage: perPage, Total: total, TotalPages: totalPages(total, perPage)},
		Alternates: s.listAlternates(),
	}, nil
}

func (s *Service) Detail(ctx context.Context, lang, idRaw string, identity Identity) (PlotData, error) {
	if err := s.requireLang(lang); err != nil {
		return PlotData{}, err
	}
	id, err := parseID(idRaw)
	if err != nil {
		return PlotData{}, ErrNotFound
	}
	var row vodRow
	err = visibility.From(ctx).ExcludeDisabled(s.db.WithContext(ctx).Table("vod"), "type_id").
		Select("id", "type_id", "name", "sub", "en", "status", "pic", "pic_thumb", "blurb", "area", "year", "hits", "updated_at", "recycled_at", "has_plot").
		Where("id = ? AND status = ? AND recycled_at IS NULL", id, 1).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return PlotData{}, ErrNotFound
	}
	if err != nil {
		return PlotData{}, err
	}
	if s.policy == nil {
		return PlotData{}, ErrDependencyUnavailable
	}
	allowed, err := s.policy.AllowDetail(ctx, identity, int32(row.TypeID))
	if err != nil {
		return PlotData{}, err
	}
	if !allowed {
		return PlotData{}, ErrForbidden
	}
	i18n, err := s.vodI18n(ctx, []uint32{id}, lang)
	if err != nil {
		return PlotData{}, err
	}
	path, err := s.buildVodPath(ctx, id, row.En)
	if err != nil {
		return PlotData{}, err
	}
	tr := i18n[id]
	year := ""
	if row.Year > 0 {
		year = strconv.Itoa(int(row.Year))
	}
	vod := PlotVod{PlotCard: PlotCard{
		ID: int64(id), TypeID: int64(row.TypeID), Name: overlay(tr.Name, row.Name), Sub: overlay(tr.Sub, row.Sub),
		En: row.En, Pic: row.Pic, PicThumb: row.PicThumb, Blurb: overlay(tr.Blurb, row.Blurb), Area: row.Area, Year: year,
		Hits: int64(row.Hits), UpdatedAt: fmtTime(row.UpdatedAt), URL: path,
	}}
	plots, err := s.plots(ctx, id)
	if err != nil {
		return PlotData{}, err
	}
	vod.Plots = plots

	typeRef, err := s.resolveType(ctx, row.TypeID, lang)
	if err != nil {
		return PlotData{}, err
	}

	return PlotData{SiteName: s.cfg.SiteName, Lang: lang, Module: "plot", Vod: &vod, Type: &typeRef, Alternates: s.detailAlternates(path)}, nil
}

func (s *Service) plots(ctx context.Context, vodID uint32) ([]PlotItem, error) {
	var rows []vodPlotRow
	if err := s.db.WithContext(ctx).Table("vod_plot").Select("nid", "name", "detail").Where("vod_id = ?", vodID).Order("nid ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]PlotItem, 0, len(rows))
	for _, r := range rows {
		out = append(out, PlotItem{Nid: int(r.Nid), Name: r.Name, Detail: r.Detail})
	}
	return out, nil
}

func (s *Service) vodI18n(ctx context.Context, ids []uint32, lang string) (map[uint32]vodI18nRow, error) {
	out := map[uint32]vodI18nRow{}
	if len(ids) == 0 || lang == s.cfg.defaultLang() {
		return out, nil
	}
	var rows []vodI18nRow
	if err := s.db.WithContext(ctx).Table("vod_i18n").Where("vod_id IN ? AND lang = ?", ids, lang).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.VodID] = r
	}
	return out, nil
}

func (s *Service) resolveType(ctx context.Context, typeID uint16, lang string) (PlotTypeRef, error) {
	var t typeRow
	err := s.db.WithContext(ctx).Table("type").Select("id", "en", "name").Where("id = ?", typeID).First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return PlotTypeRef{ID: int64(typeID)}, nil
	}
	if err != nil {
		return PlotTypeRef{}, err
	}
	tr := typeI18nRow{}
	if lang != s.cfg.defaultLang() {
		_ = s.db.WithContext(ctx).Table("type_i18n").Select("type_id", "lang", "name").Where("type_id = ? AND lang = ?", typeID, lang).First(&tr).Error
	}
	return PlotTypeRef{ID: int64(t.ID), En: t.En, Name: overlay(tr.Name, t.Name)}, nil
}

func (s *Service) buildVodPath(ctx context.Context, id uint32, rawEn string) (string, error) {
	alias, err := s.urls.ResolveAlias(urlrule.KindVod, int64(id), rawEn)
	if err != nil {
		return "", err
	}
	return s.urls.Build(ctx, urlrule.KindVod, urlrule.Params{"id": int64(id), "en": alias})
}

func (s *Service) listAlternates() []PlotAlternate {
	out := make([]PlotAlternate, 0, len(s.cfg.enabledLangs()))
	for _, alt := range s.cfg.enabledLangs() {
		path := "/plot"
		if alt != s.cfg.defaultLang() {
			path = "/" + alt + "/plot"
		}
		out = append(out, PlotAlternate{Lang: alt, Href: path})
	}
	return out
}

func (s *Service) detailAlternates(contentPath string) []PlotAlternate {
	out := make([]PlotAlternate, 0, len(s.cfg.enabledLangs()))
	for _, alt := range s.cfg.enabledLangs() {
		href := contentPath
		if alt != s.cfg.defaultLang() {
			href = "/" + alt + contentPath
		}
		out = append(out, PlotAlternate{Lang: alt, Href: href})
	}
	return out
}

func (s *Service) requireLang(lang string) error {
	if lang == "" {
		lang = s.cfg.defaultLang()
	}
	for _, l := range s.cfg.enabledLangs() {
		if l == lang {
			return nil
		}
	}
	return ErrNotFound
}

func parseID(raw string) (uint32, error) {
	if raw == "" {
		return 0, ErrNotFound
	}
	n, err := strconv.ParseUint(raw, 10, 32)
	if err != nil || n == 0 {
		return 0, ErrNotFound
	}
	return uint32(n), nil
}

func overlay(translated, original string) string {
	if translated == "" {
		return original
	}
	return translated
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

func fmtTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("2006-01-02 15:04:05")
}

func totalPages(total int64, perPage int) int {
	if perPage <= 0 {
		return 0
	}
	return int((total + int64(perPage) - 1) / int64(perPage))
}

var ErrDependencyUnavailable = errors.New("plotpage: dependency_unavailable")
