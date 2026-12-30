// Package vodpage implements the VOD01 video browsing read service for the
// internal page resolve contract: the real GORM-backed vod list, detail and
// play projections that fill page.data.vods. It mirrors v11 VodPublicService +
// the web controller (app/web/controller/Vod.php show/play). Reads go through
// `vod` / `vod_i18n` / `vod_person` / `vod_plot` / `vod_play_source` /
// `vod_play_url` / `content_tag` / `content_class`; no in-memory store.
package vodpage

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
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

type AccessPolicy interface {
	AllowList(ctx context.Context, identity Identity, typeID int32) (bool, error)
	AllowDetail(ctx context.Context, identity Identity, typeID int32) (bool, error)
	AllowPlay(ctx context.Context, identity Identity, typeID int32) (bool, error)
	HiddenTypeIDs(ctx context.Context, identity Identity) ([]int32, error)
}

type PasswordUnlock interface {
	IsUnlocked(ctx context.Context, vodID int32, identity Identity) (bool, error)
}

type Service struct {
	db       *gorm.DB
	urls     *urlrule.Service
	cfg      Config
	policy   AccessPolicy
	password PasswordUnlock
}

func New(db *gorm.DB, urls *urlrule.Service, cfg Config) *Service {
	return &Service{db: db, urls: urls, cfg: cfg}
}
func (s *Service) WithAccessPolicy(p AccessPolicy) *Service     { s.policy = p; return s }
func (s *Service) WithPasswordUnlock(p PasswordUnlock) *Service { s.password = p; return s }

const (
	CodeNotFound              = "not_found"
	CodeValidationFailed      = "validation_failed"
	CodeForbidden             = "forbidden"
	CodeDependencyUnavailable = "dependency_unavailable"
)

var (
	ErrNotFound              = errors.New("vodpage: not_found")
	ErrValidationFailed      = errors.New("vodpage: validation_failed")
	ErrForbidden             = errors.New("vodpage: forbidden")
	ErrDependencyUnavailable = errors.New("vodpage: dependency_unavailable")
)

func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrValidationFailed):
		return CodeValidationFailed
	case errors.Is(err, ErrForbidden):
		return CodeForbidden
	case errors.Is(err, ErrDependencyUnavailable):
		return CodeDependencyUnavailable
	default:
		return ""
	}
}

func PageQueryKeys() []string { return append([]string(nil), listKeys...) }

var listKeys = []string{"type_id", "tid", "area", "lang", "state", "version", "letter", "level", "year", "plot", "is_end", "ids", "name", "actor", "director", "wd", "order", "sort", "page", "per_page"}
var listKeySet = func() map[string]bool {
	m := make(map[string]bool, len(listKeys))
	for _, k := range listKeys {
		m[k] = true
	}
	return m
}()

type listQuery struct {
	Page, PerPage              int
	Order, Sort                string
	TypeID                     *int32
	Area, Lang, State, Version *string
	Letter                     []string
	Levels                     []int
	YearMin, YearMax           *int
	Plot, IsEnd                *int32
	IDs                        []int32
	Name                       []string
	WD                         *string
}

func (s *Service) List(ctx context.Context, lang string, query map[string][]string, identity Identity) (VodData, error) {
	if err := s.requireLang(lang); err != nil {
		return VodData{}, err
	}
	raw := newRaw(query)
	lq, err := parseListQuery(raw)
	if err != nil {
		return VodData{}, err
	}
	if lq.TypeID != nil {
		if s.policy == nil {
			return VodData{}, ErrDependencyUnavailable
		}
		ok, err := s.policy.AllowList(ctx, identity, *lq.TypeID)
		if err != nil {
			return VodData{}, err
		}
		if !ok {
			return VodData{}, ErrForbidden
		}
	}
	hidden, err := s.hidden(ctx, identity)
	if err != nil {
		return VodData{}, err
	}

	q := visibility.Exclude(s.db.WithContext(ctx).Table("vod"), "type_id", visibility.From(ctx).PublicIDs()).Where("status = ? AND recycled_at IS NULL", 1)
	if len(hidden) > 0 {
		q = q.Where("type_id NOT IN ?", hidden)
	}
	q = applyVodFilters(q, lq)
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return VodData{}, err
	}
	q = applyVodOrder(q, lq, s.db)

	var rows []entity.Vod
	if err := q.Select("id", "type_id", "type_id_1", "name", "sub", "en", "pic", "pic_thumb", "remarks", "year", "area", "lang", "state", "version", "score", "hits", "hits_day", "hits_week", "hits_month", "is_end", "updated_at").Offset((lq.Page - 1) * lq.PerPage).Limit(lq.PerPage).Find(&rows).Error; err != nil {
		return VodData{}, err
	}
	ids := make([]uint32, len(rows))
	for i, r := range rows {
		ids[i] = r.ID
	}
	i18n, err := s.vodI18n(ctx, ids, lang)
	if err != nil {
		return VodData{}, err
	}
	items := make([]VodCard, 0, len(rows))
	for _, r := range rows {
		path, _ := s.buildVodPath(ctx, r.ID, r.En)
		items = append(items, cardFromVod(r, i18n[r.ID], path, false).VodCard)
	}
	return VodData{
		SiteName: s.cfg.SiteName, Lang: lang, Module: "vod", ListQuery: listQueryMap(raw),
		Pagination: VodPagination{Page: lq.Page, PerPage: lq.PerPage, Total: total, TotalPages: totalPages(total, lq.PerPage)},
		Items:      items, Alternates: s.listAlternates(queryString(listQueryMap(raw))),
	}, nil
}

func (s *Service) Detail(ctx context.Context, lang, idRaw string, identity Identity) (VodData, error) {
	if err := s.requireLang(lang); err != nil {
		return VodData{}, err
	}
	id, err := parseID(idRaw)
	if err != nil {
		return VodData{}, ErrNotFound
	}
	var row entity.Vod
	err = s.db.WithContext(ctx).Table("vod").Where("id = ? AND status = ? AND recycled_at IS NULL", id, 1).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return VodData{}, ErrNotFound
	}
	if err != nil {
		return VodData{}, err
	}
	if s.policy == nil {
		return VodData{}, ErrDependencyUnavailable
	}
	allowed, err := s.policy.AllowDetail(ctx, identity, int32(row.TypeID))
	if err != nil {
		return VodData{}, err
	}
	if !allowed {
		return VodData{}, ErrForbidden
	}
	i18n, err := s.vodI18n(ctx, []uint32{id}, lang)
	if err != nil {
		return VodData{}, err
	}
	path, _ := s.buildVodPath(ctx, id, row.En)
	tr := i18n[id]
	card := cardFromVod(row, tr, path, true)

	persons, err := s.persons(ctx, id)
	if err != nil {
		return VodData{}, err
	}
	card.Persons = persons
	plots, err := s.plots(ctx, id)
	if err != nil {
		return VodData{}, err
	}
	card.Plots = plots
	tags, err := s.namesFor(ctx, id, "content_tag", "tag", "tag_id")
	if err != nil {
		return VodData{}, err
	}
	classes, err := s.namesFor(ctx, id, "content_class", "class", "class_id")
	if err != nil {
		return VodData{}, err
	}
	card.Tags = tags
	card.Classes = classes
	password := s.detailPassword(ctx, row, identity)
	card.AccessRestricted = password != nil && password.Pending

	sources, err := s.playSources(ctx, id)
	if err != nil {
		return VodData{}, err
	}
	typeRef, err := s.resolveType(ctx, row.TypeID, lang)
	if err != nil {
		return VodData{}, err
	}
	translated, _ := s.translatedLangs(ctx, id)

	return VodData{
		SiteName: s.cfg.SiteName, Lang: lang, Module: "vod", Vod: &card, Type: &typeRef,
		PlaySources: sources, Password: password, Alternates: s.detailAlternates(translated, path),
	}, nil
}

func (s *Service) Play(ctx context.Context, lang, idRaw string, sid, nid int, identity Identity) (VodData, error) {
	if err := s.requireLang(lang); err != nil {
		return VodData{}, err
	}
	id, err := parseID(idRaw)
	if err != nil {
		return VodData{}, ErrNotFound
	}
	var row entity.Vod
	err = s.db.WithContext(ctx).Table("vod").Where("id = ? AND status = ? AND recycled_at IS NULL", id, 1).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return VodData{}, ErrNotFound
	}
	if err != nil {
		return VodData{}, err
	}
	if s.policy == nil {
		return VodData{}, ErrDependencyUnavailable
	}
	allowed, err := s.policy.AllowPlay(ctx, identity, int32(row.TypeID))
	if err != nil {
		return VodData{}, err
	}
	if !allowed {
		return VodData{}, ErrForbidden
	}
	var url entity.VodPlayURL
	err = s.db.WithContext(ctx).Table("vod_play_url").Where("vod_id = ? AND sid = ? AND nid = ?", id, sid, nid).First(&url).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return VodData{}, ErrNotFound
	}
	if err != nil {
		return VodData{}, err
	}
	play := VodPlayPage{Sid: sid, Nid: nid, Name: url.Name, URL: url.URL}
	sources, _ := s.playSources(ctx, id)
	return VodData{SiteName: s.cfg.SiteName, Lang: lang, Module: "vod", Play: &play, PlaySources: sources}, nil
}

func (s *Service) playSources(ctx context.Context, vodID uint32) ([]VodPlaySource, error) {
	var srcs []entity.VodPlaySource
	if err := s.db.WithContext(ctx).Table("vod_play_source").Where("vod_id = ?", vodID).Order("sid ASC").Find(&srcs).Error; err != nil {
		return nil, err
	}
	var urls []entity.VodPlayURL
	if err := s.db.WithContext(ctx).Table("vod_play_url").Where("vod_id = ?", vodID).Order("sid ASC").Order("nid ASC").Find(&urls).Error; err != nil {
		return nil, err
	}
	bySid := map[uint8][]VodPlayURL{}
	for _, u := range urls {
		bySid[u.SID] = append(bySid[u.SID], VodPlayURL{Nid: int(u.NID), Name: u.Name, URL: u.URL})
	}
	out := make([]VodPlaySource, 0, len(srcs))
	for _, s := range srcs {
		out = append(out, VodPlaySource{Sid: int(s.SID), Flag: s.Flag, Name: s.Server, Note: s.Note, EpisodeNum: int(s.EpisodeNum), Urls: bySid[s.SID]})
	}
	return out, nil
}

func (s *Service) persons(ctx context.Context, vodID uint32) (PersonGroups, error) {
	var rows []entity.VodPerson
	if err := s.db.WithContext(ctx).Table("vod_person").Where("vod_id = ?", vodID).Order("role ASC").Order("sort ASC").Find(&rows).Error; err != nil {
		return PersonGroups{}, err
	}
	g := PersonGroups{Actor: []string{}, Director: []string{}, Writer: []string{}, Behind: []string{}}
	for _, p := range rows {
		switch p.Role {
		case 1:
			g.Actor = append(g.Actor, p.Name)
		case 2:
			g.Director = append(g.Director, p.Name)
		case 3:
			g.Writer = append(g.Writer, p.Name)
		case 4:
			g.Behind = append(g.Behind, p.Name)
		}
	}
	return g, nil
}

func (s *Service) plots(ctx context.Context, vodID uint32) ([]Plot, error) {
	var rows []entity.VodPlot
	if err := s.db.WithContext(ctx).Table("vod_plot").Where("vod_id = ?", vodID).Order("nid ASC").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Plot, 0, len(rows))
	for _, p := range rows {
		out = append(out, Plot{Nid: int(p.NID), Name: p.Name, Detail: p.Detail})
	}
	return out, nil
}

func (s *Service) namesFor(ctx context.Context, vodID uint32, rel, dict, col string) ([]string, error) {
	var ids []uint32
	if err := s.db.WithContext(ctx).Table(rel).Where("mid = ? AND rid = ?", 1, vodID).Order("sort ASC").Pluck(col, &ids).Error; err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return []string{}, nil
	}
	var names []string
	if err := s.db.WithContext(ctx).Table(dict).Where("id IN ?", ids).Order("id ASC").Pluck("name", &names).Error; err != nil {
		return nil, err
	}
	out := make([]string, 0, len(names))
	for _, n := range names {
		if n = strings.TrimSpace(n); n != "" {
			out = append(out, n)
		}
	}
	return out, nil
}

func (s *Service) vodI18n(ctx context.Context, ids []uint32, lang string) (map[uint32]entity.VodI18n, error) {
	out := map[uint32]entity.VodI18n{}
	if len(ids) == 0 || lang == s.cfg.defaultLang() {
		return out, nil
	}
	var rows []entity.VodI18n
	if err := s.db.WithContext(ctx).Table("vod_i18n").Where("vod_id IN ? AND lang = ?", ids, lang).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.VodID] = r
	}
	return out, nil
}

func (s *Service) translatedLangs(ctx context.Context, id uint32) ([]string, error) {
	langs := []string{s.cfg.defaultLang()}
	var rows []struct {
		Lang string `gorm:"column:lang"`
		Name string `gorm:"column:name"`
	}
	if err := s.db.WithContext(ctx).Table("vod_i18n").Select("lang", "name").Where("vod_id = ?", id).Find(&rows).Error; err != nil {
		return nil, err
	}
	for _, r := range rows {
		if r.Lang != s.cfg.defaultLang() && r.Name != "" {
			langs = append(langs, r.Lang)
		}
	}
	return langs, nil
}

func (s *Service) resolveType(ctx context.Context, typeID uint16, lang string) (VodTypeRef, error) {
	var t struct {
		ID   uint16 `gorm:"column:id"`
		En   string `gorm:"column:en"`
		Name string `gorm:"column:name"`
	}
	err := s.db.WithContext(ctx).Table("type").Select("id", "en", "name").Where("id = ?", typeID).First(&t).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return VodTypeRef{ID: int64(typeID)}, nil
	}
	if err != nil {
		return VodTypeRef{}, err
	}
	name := t.Name
	if lang != s.cfg.defaultLang() {
		var tr struct {
			Name string `gorm:"column:name"`
		}
		if err := s.db.WithContext(ctx).Table("type_i18n").Select("name").Where("type_id = ? AND lang = ?", typeID, lang).First(&tr).Error; err == nil && tr.Name != "" {
			name = tr.Name
		}
	}
	return VodTypeRef{ID: int64(t.ID), En: t.En, Name: name}, nil
}

func (s *Service) detailPassword(ctx context.Context, row entity.Vod, identity Identity) *VodPassword {
	if row.Pwd == "" {
		return nil
	}
	pending := true
	if s.password != nil {
		if unlocked, err := s.password.IsUnlocked(ctx, int32(row.ID), identity); err == nil {
			pending = !unlocked
		}
	}
	text := ""
	if row.PwdURL == "" {
		text = row.Pwd
	}
	return &VodPassword{Pending: pending, URL: row.PwdURL, Text: text}
}

func (s *Service) hidden(ctx context.Context, identity Identity) ([]int32, error) {
	if s.policy == nil {
		return nil, nil
	}
	return s.policy.HiddenTypeIDs(ctx, identity)
}

func (s *Service) buildVodPath(ctx context.Context, id uint32, rawEn string) (string, error) {
	alias, err := s.urls.ResolveAlias(urlrule.KindVod, int64(id), rawEn)
	if err != nil {
		return "", err
	}
	return s.urls.Build(ctx, urlrule.KindVod, urlrule.Params{"id": int64(id), "en": alias})
}

func (s *Service) listAlternates(qs string) []VodAlternate {
	out := make([]VodAlternate, 0, len(s.cfg.enabledLangs()))
	for _, alt := range s.cfg.enabledLangs() {
		path := "/vod"
		if alt != s.cfg.defaultLang() {
			path = "/" + alt + "/vod"
		}
		href := path
		if qs != "" {
			href = path + "?" + qs
		}
		out = append(out, VodAlternate{Lang: alt, Href: href})
	}
	return out
}

func (s *Service) detailAlternates(translated []string, contentPath string) []VodAlternate {
	enabled := map[string]bool{}
	for _, l := range s.cfg.enabledLangs() {
		enabled[l] = true
	}
	out := make([]VodAlternate, 0, len(translated))
	for _, alt := range translated {
		if !enabled[alt] {
			continue
		}
		href := contentPath
		if alt != s.cfg.defaultLang() {
			href = "/" + alt + contentPath
		}
		out = append(out, VodAlternate{Lang: alt, Href: href})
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

func totalPages(total int64, perPage int) int {
	if perPage <= 0 {
		return 0
	}
	return int((total + int64(perPage) - 1) / int64(perPage))
}

func cardFromVod(r entity.Vod, tr entity.VodI18n, url string, detail bool) VodDetail {
	useDefault := tr.VodID == 0
	name, nameFall := pick(useDefault, r.Name, tr.Name)
	sub, subFall := pick(useDefault, r.Sub, tr.Sub)
	remarks, remFall := pick(useDefault, r.Remarks, tr.Remarks)
	card := VodDetail{VodCard: VodCard{
		ID: int64(r.ID), TypeID: int64(r.TypeID), TypeID1: int64(r.TypeID1),
		Name: name, NameFall: nameFall, Sub: sub, SubFall: subFall, En: r.En,
		Pic: r.Pic, PicThumb: r.PicThumb, Remarks: remarks, RemFall: remFall,
		Year: int64(r.Year), Area: r.Area, Lang: r.Lang, State: r.State, Version: r.Version,
		Score: r.Score, Hits: int64(r.Hits), HitsDay: int64(r.HitsDay), HitsWeek: int64(r.HitsWeek),
		HitsMonth: int64(r.HitsMonth), IsEnd: int64(r.IsEnd), UpdatedAt: fmtTime(r.UpdatedAt), URL: url,
	}}
	if detail {
		card.Content, card.ContentFall = pick(useDefault, r.Content, tr.Content)
		card.Blurb, card.BlurbFall = pick(useDefault, r.Blurb, tr.Blurb)
		card.Total = int64(r.Total)
		card.Serial = r.Serial
		card.TV = r.TV
		card.Weekday = r.Weekday
		card.Duration = r.Duration
		card.Pubdate = r.Pubdate
		card.JumpURL = r.JumpURL
		card.Up = int64(r.Up)
		card.Down = int64(r.Down)
		card.ScoreNum = int64(r.ScoreNum)
	}
	return card
}

func pick(useDefault bool, def, tr string) (string, bool) {
	if useDefault || tr == "" {
		return def, !useDefault
	}
	return tr, false
}

func fmtTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("2006-01-02 15:04:05")
}

func escapeLike(s string) string {
	return strings.NewReplacer(`!`, `!!`, `%`, `!%`, `_`, `!_`).Replace(s)
}

func newRaw(q map[string][]string) map[string]string {
	out := make(map[string]string, len(q))
	for k, vs := range q {
		if len(vs) > 0 {
			out[k] = vs[0]
		}
	}
	return out
}

func parseListQuery(q map[string]string) (listQuery, error) {
	for k := range q {
		if !listKeySet[k] {
			return listQuery{}, ErrValidationFailed
		}
	}
	page := intVal(q, "page", 1)
	if page < 1 || page > 1_000_000_000 {
		return listQuery{}, ErrValidationFailed
	}
	perPage := intVal(q, "per_page", 20)
	if perPage < 1 || perPage > 100 {
		return listQuery{}, ErrValidationFailed
	}
	lq := listQuery{Page: page, PerPage: perPage, Order: orderVal(q), Sort: sortVal(q)}
	if v, ok := q["type_id"]; ok {
		n, err := strconv.ParseInt(v, 10, 32)
		if err != nil || n <= 0 {
			return listQuery{}, ErrValidationFailed
		}
		x := int32(n)
		lq.TypeID = &x
	} else if v, ok := q["tid"]; ok {
		if n, err := strconv.ParseInt(v, 10, 32); err == nil && n > 0 {
			x := int32(n)
			lq.TypeID = &x
		}
	}
	if v, ok := q["area"]; ok && v != "" {
		lq.Area = &v
	}
	if v, ok := q["lang"]; ok && v != "" {
		lq.Lang = &v
	}
	if v, ok := q["state"]; ok && v != "" {
		lq.State = &v
	}
	if v, ok := q["version"]; ok && v != "" {
		lq.Version = &v
	}
	lq.Letter = commaIn(q, "letter")
	lq.Levels = levels(q)
	lq.IDs = ids(q)
	lq.Name = commaIn(q, "name")
	if v, ok := q["plot"]; ok {
		if n, err := strconv.Atoi(v); err == nil {
			x := int32(n)
			lq.Plot = &x
		}
	}
	if v, ok := q["is_end"]; ok {
		if n, err := strconv.Atoi(v); err == nil {
			x := int32(n)
			lq.IsEnd = &x
		}
	}
	if v, ok := q["year"]; ok {
		if len(v) == 4 {
			if n, err := strconv.Atoi(v); err == nil {
				lq.YearMin = &n
				lq.YearMax = &n
			}
		} else if len(v) == 9 {
			a, _ := strconv.Atoi(v[0:4])
			b, _ := strconv.Atoi(v[5:9])
			lq.YearMin, lq.YearMax = &a, &b
		}
	}
	if v, ok := q["wd"]; ok {
		if wd := strings.Trim(v, phpTrimChars); wd != "" {
			lq.WD = &wd
		}
	}
	return lq, nil
}

func applyVodFilters(q *gorm.DB, lq listQuery) *gorm.DB {
	if lq.TypeID != nil {
		q = q.Where("(type_id = ? OR type_id_1 = ?)", *lq.TypeID, *lq.TypeID)
	}
	if lq.Area != nil {
		q = q.Where("area = ?", *lq.Area)
	}
	if lq.Lang != nil {
		q = q.Where("lang = ?", *lq.Lang)
	}
	if lq.State != nil {
		q = q.Where("state = ?", *lq.State)
	}
	if lq.Version != nil {
		q = q.Where("version = ?", *lq.Version)
	}
	if len(lq.Letter) > 0 {
		q = q.Where("letter IN ?", lq.Letter)
	}
	if len(lq.Levels) > 0 {
		q = q.Where("level IN ?", lq.Levels)
	}
	if lq.YearMin != nil {
		q = q.Where("year BETWEEN ? AND ?", *lq.YearMin, *lq.YearMax)
	}
	if lq.Plot != nil {
		q = q.Where("has_plot = ?", *lq.Plot)
	}
	if lq.IsEnd != nil {
		q = q.Where("is_end = ?", *lq.IsEnd)
	}
	if lq.IDs != nil {
		if len(lq.IDs) == 0 {
			q = q.Where("1 = 0")
		} else {
			q = q.Where("id IN ?", lq.IDs)
		}
	}
	if len(lq.Name) > 0 {
		q = q.Where("name IN ?", lq.Name)
	}
	if lq.WD != nil {
		p := "%" + escapeLike(*lq.WD) + "%"
		q = q.Where("(name LIKE ? ESCAPE '!' OR sub LIKE ? ESCAPE '!' OR en LIKE ? ESCAPE '!')", p, p, p)
	}
	return q
}

func applyVodOrder(q *gorm.DB, lq listQuery, db *gorm.DB) *gorm.DB {
	if lq.Order == "rnd" {
		if db.Dialector.Name() == "sqlite" {
			return q.Order("RANDOM()")
		}
		return q.Order("RAND()")
	}
	cols := map[string]string{"time": "updated_at", "time_add": "created_at", "id": "id", "hits": "hits", "hits_day": "hits_day", "hits_week": "hits_week", "hits_month": "hits_month", "score": "score", "up": "up", "down": "down", "level": "level"}
	col := cols[lq.Order]
	if col == "" {
		col = "updated_at"
	}
	dir := "DESC"
	if lq.Sort == "asc" {
		dir = "ASC"
	}
	return q.Order(col + " " + dir).Order("id " + dir)
}

func orderVal(q map[string]string) string {
	v := q["order"]
	switch v {
	case "rnd", "time", "time_add", "id", "hits", "hits_day", "hits_week", "hits_month", "score", "up", "down", "level":
		return v
	default:
		return "time"
	}
}
func sortVal(q map[string]string) string {
	if q["sort"] == "asc" {
		return "asc"
	}
	return "desc"
}
func intVal(q map[string]string, k string, def int) int {
	if v, ok := q[k]; ok {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
			return n
		}
	}
	return def
}
func commaIn(q map[string]string, k string) []string {
	v, ok := q[k]
	if !ok || v == "" {
		return nil
	}
	parts := strings.Split(v, ",")
	out := make([]string, 0, len(parts))
	seen := map[string]bool{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" && !seen[p] {
			seen[p] = true
			out = append(out, p)
		}
	}
	return out
}
func levels(q map[string]string) []int {
	v, ok := q["level"]
	if !ok || v == "" {
		return nil
	}
	if v == "all" {
		out := make([]int, 9)
		for i := range out {
			out[i] = i + 1
		}
		return out
	}
	parts := strings.Split(v, ",")
	out := make([]int, 0, len(parts))
	seen := map[int]bool{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if n, err := strconv.Atoi(p); err == nil && n >= 0 && n <= 9 && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	return out
}
func ids(q map[string]string) []int32 {
	v, ok := q["ids"]
	if !ok || v == "" || v == "all" {
		return nil
	}
	parts := strings.Split(v, ",")
	out := make([]int32, 0, len(parts))
	seen := map[int32]bool{}
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if n, err := strconv.ParseInt(p, 10, 32); err == nil && n > 0 && !seen[int32(n)] {
			seen[int32(n)] = true
			out = append(out, int32(n))
		}
	}
	return out
}
func listQueryMap(q map[string]string) map[string]string {
	out := map[string]string{}
	for _, k := range listKeys {
		if k == "page" || k == "per_page" {
			continue
		}
		if v, ok := q[k]; ok && v != "" {
			out[k] = v
		}
	}
	return out
}
func queryString(m map[string]string) string {
	if len(m) == 0 {
		return ""
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	for i := 0; i < len(keys); i++ {
		for j := i + 1; j < len(keys); j++ {
			if keys[j] < keys[i] {
				keys[i], keys[j] = keys[j], keys[i]
			}
		}
	}
	var b strings.Builder
	for i, k := range keys {
		if i > 0 {
			b.WriteByte('&')
		}
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(escape(m[k]))
	}
	return b.String()
}
func escape(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_', c == '.':
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0xf])
		}
	}
	return b.String()
}
