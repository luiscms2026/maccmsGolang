// Package playpage implements the PLAY01 play/download read service: the real
// GORM-backed play page (/play/{id}/{sid}/{nid}) and download page
// (/down/{id}/{sid}/{nid}) — the play/down url by (sid,nid) plus the source
// lines. It mirrors v11 Play/Down controllers which reuse VodPublicService.
package playpage

import (
	"context"
	"errors"

	"gorm.io/gorm"
)

const (
	CodeNotFound              = "not_found"
	CodeForbidden             = "forbidden"
	CodeDependencyUnavailable = "dependency_unavailable"
)

var (
	ErrNotFound              = errors.New("playpage: not_found")
	ErrForbidden             = errors.New("playpage: forbidden")
	ErrDependencyUnavailable = errors.New("playpage: dependency_unavailable")
)

func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrForbidden):
		return CodeForbidden
	case errors.Is(err, ErrDependencyUnavailable):
		return CodeDependencyUnavailable
	default:
		return ""
	}
}

type Identity struct {
	UserID        int64
	GroupIDs      []int32
	Authenticated bool
}

var Guest = Identity{}

type AccessPolicy interface {
	AllowPlay(ctx context.Context, identity Identity, typeID int32) (bool, error)
	AllowDown(ctx context.Context, identity Identity, typeID int32) (bool, error)
}

type Config struct {
	SiteName    string
	DefaultLang string
}

func (c Config) defaultLang() string {
	if c.DefaultLang == "" {
		return "zh-Hans"
	}
	return c.DefaultLang
}

type SourceLine struct {
	Sid        int    `json:"sid"`
	Flag       string `json:"flag,omitempty"`
	Name       string `json:"name,omitempty"`
	Note       string `json:"note,omitempty"`
	EpisodeNum int    `json:"episode_num,omitempty"`
	Urls       []URL  `json:"urls,omitempty"`
}

type URL struct {
	Nid  int    `json:"nid"`
	Name string `json:"name"`
	URL  string `json:"url"`
}

type Page struct {
	Sid  int    `json:"sid"`
	Nid  int    `json:"nid"`
	Name string `json:"name"`
	URL  string `json:"url,omitempty"`
}

type PlayData struct {
	SiteName string       `json:"site_name,omitempty"`
	Lang     string       `json:"lang,omitempty"`
	VodID    int64        `json:"vod_id,omitempty"`
	Page     *Page        `json:"page,omitempty"`
	Sources  []SourceLine `json:"sources,omitempty"`
}

type Service struct {
	db     *gorm.DB
	cfg    Config
	policy AccessPolicy
}

func New(db *gorm.DB, cfg Config) *Service                  { return &Service{db: db, cfg: cfg} }
func (s *Service) WithAccessPolicy(p AccessPolicy) *Service { s.policy = p; return s }

func (s *Service) Play(ctx context.Context, lang, idRaw string, sid, nid int, identity Identity) (PlayData, error) {
	return s.page(ctx, lang, idRaw, sid, nid, identity, "play")
}

func (s *Service) Down(ctx context.Context, lang, idRaw string, sid, nid int, identity Identity) (PlayData, error) {
	return s.page(ctx, lang, idRaw, sid, nid, identity, "down")
}

func (s *Service) page(ctx context.Context, lang, idRaw string, sid, nid int, identity Identity, mode string) (PlayData, error) {
	if err := s.requireLang(lang); err != nil {
		return PlayData{}, err
	}
	id, err := parseID(idRaw)
	if err != nil {
		return PlayData{}, ErrNotFound
	}
	var typeRow struct {
		TypeID int64 `gorm:"column:type_id"`
	}
	if err := s.db.WithContext(ctx).Table("vod").Select("type_id").Where("id = ? AND status = ? AND recycled_at IS NULL", id, 1).First(&typeRow).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return PlayData{}, ErrNotFound
		}
		return PlayData{}, err
	}
	if s.policy == nil {
		return PlayData{}, ErrDependencyUnavailable
	}
	var allowed bool
	if mode == "play" {
		allowed, err = s.policy.AllowPlay(ctx, identity, int32(typeRow.TypeID))
	} else {
		allowed, err = s.policy.AllowDown(ctx, identity, int32(typeRow.TypeID))
	}
	if err != nil {
		return PlayData{}, err
	}
	if !allowed {
		return PlayData{}, ErrForbidden
	}

	urlTable := "vod_play_url"
	sourceTable := "vod_play_source"
	if mode == "down" {
		urlTable = "vod_down_url"
		sourceTable = "vod_down_source"
	}

	var urlRow struct {
		Name string `gorm:"column:name"`
		URL  string `gorm:"column:url"`
	}
	if err := s.db.WithContext(ctx).Table(urlTable).Select("name", "url").Where("vod_id = ? AND sid = ? AND nid = ?", id, sid, nid).First(&urlRow).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return PlayData{}, ErrNotFound
		}
		return PlayData{}, err
	}

	var srcs []struct {
		Sid        int    `gorm:"column:sid"`
		Flag       string `gorm:"column:flag"`
		Server     string `gorm:"column:server"`
		Note       string `gorm:"column:note"`
		EpisodeNum int    `gorm:"column:episode_num"`
	}
	if err := s.db.WithContext(ctx).Table(sourceTable).Select("sid", "flag", "server", "note", "episode_num").Where("vod_id = ?", id).Order("sid ASC").Find(&srcs).Error; err != nil {
		return PlayData{}, err
	}
	var urls []struct {
		Sid  int    `gorm:"column:sid"`
		Nid  int    `gorm:"column:nid"`
		Name string `gorm:"column:name"`
		URL  string `gorm:"column:url"`
	}
	if err := s.db.WithContext(ctx).Table(urlTable).Select("sid", "nid", "name", "url").Where("vod_id = ?", id).Order("sid ASC").Order("nid ASC").Find(&urls).Error; err != nil {
		return PlayData{}, err
	}
	bySid := map[int][]URL{}
	for _, u := range urls {
		bySid[u.Sid] = append(bySid[u.Sid], URL{Nid: u.Nid, Name: u.Name, URL: u.URL})
	}
	sources := make([]SourceLine, 0, len(srcs))
	for _, s := range srcs {
		sources = append(sources, SourceLine{Sid: s.Sid, Flag: s.Flag, Name: s.Server, Note: s.Note, EpisodeNum: s.EpisodeNum, Urls: bySid[s.Sid]})
	}

	return PlayData{
		SiteName: s.cfg.SiteName, Lang: lang, VodID: int64(id),
		Page:    &Page{Sid: sid, Nid: nid, Name: urlRow.Name, URL: urlRow.URL},
		Sources: sources,
	}, nil
}

func (s *Service) requireLang(lang string) error {
	if lang == "" {
		lang = s.cfg.defaultLang()
	}
	return nil
}

func parseID(raw string) (uint32, error) {
	if raw == "" {
		return 0, ErrNotFound
	}
	var n uint32
	for _, c := range raw {
		if c < '0' || c > '9' {
			return 0, ErrNotFound
		}
		n = n*10 + uint32(c-'0')
	}
	if n == 0 {
		return 0, ErrNotFound
	}
	return n, nil
}
