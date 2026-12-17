package ingest

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/chapters"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/updates"
)

// VodCreate is the create payload for a new vod (v11 buildVodCreatePayload).
// It carries the already-parsed, registry-filtered source groups and persons.
type VodCreate struct {
	TypeID      int64
	Name        string
	Year        int
	Area        string
	Lang        string
	Content     string
	Pic         string
	Remarks     string
	Persons     updates.Persons
	PlaySources []updates.Source
	DownSources []updates.Source
	Sub         string
	Version     string
	State       string
	Blurb       string
	TV          string
	Weekday     string
	Serial      string
	Total       int
	IsEnd       int
	DoubanID    int64
	Tags        []string
	Classes     []string
	Plots       []updates.Plot
	// Status is the ingest status for new content (v11 status_<type>), applied
	// only on the insert path.
	Status int
}

// ArtCreate is the create payload for a new art article (v11
// buildArtCreatePayload). Pages are already split from the "$$$"-joined
// title/note/content columns.
type ArtCreate struct {
	TypeID     int64
	Name       string
	Remarks    string
	Pic        string
	Pages      []chapters.Page
	Author     string
	SourceName string
	Blurb      string
	Tags       []string
	Classes    []string
	Status     int
}

// MangaCreate is the create payload for a new manga (v11
// buildMangaCreatePayload). ChapterSources are already parsed.
type MangaCreate struct {
	TypeID         int64
	Name           string
	Remarks        string
	Content        string
	Pic            string
	ChapterSources []chapters.MangaSource
	Tags           []string
	Classes        []string
	Status         int
}

// ArtDetail is the subset of ArtService::detail() the art update plan reads.
type ArtDetail struct {
	Author     string
	SourceName string
	Pic        string
	Blurb      string
	Pages      []chapters.Page
	Tags       []string
	Classes    []string
}

// MangaDetail is the subset of MangaService::detail() the manga update plan
// reads.
type MangaDetail struct {
	ChapterSources []chapters.MangaSource
	Tags           []string
	Classes        []string
}

// ArtUpdate is the field-level art update plan (v11 planArtUpdate). Scalar
// pointers are nil when unchanged; Pages/Tags/Classes are always carried
// forward verbatim (missing-field retention, same contract as the vod plan).
type ArtUpdate struct {
	Pages      []chapters.Page
	Tags       []string
	Classes    []string
	Author     *string
	SourceName *string
	Pic        *string
	Blurb      *string
	Changed    bool
	PicChanged bool
}

// MangaUpdate is the field-level manga update plan (v11 planMangaUpdate).
// URLsChanged mirrors v11's manga urls_changed (equal to Changed: only the
// chapter-source append can change).
type MangaUpdate struct {
	ChapterSources []chapters.MangaSource
	Tags           []string
	Classes        []string
	Changed        bool
	URLsChanged    bool
}

// VodStore is the persistence boundary for vod content (v11 VodService::
// create/detail/update). The integrator wires a GORM adapter; tests use an
// in-memory double.
type VodStore interface {
	Create(ctx context.Context, p VodCreate) (int64, error)
	Detail(ctx context.Context, id int64) (updates.Detail, error)
	IsLocked(ctx context.Context, id int64) (bool, error)
	Update(ctx context.Context, id int64, p updates.Plan) error
}

// ArtStore is the persistence boundary for art content (v11 ArtService).
type ArtStore interface {
	Create(ctx context.Context, p ArtCreate) (int64, error)
	Detail(ctx context.Context, id int64) (ArtDetail, error)
	IsLocked(ctx context.Context, id int64) (bool, error)
	Update(ctx context.Context, id int64, p ArtUpdate) error
}

// MangaStore is the persistence boundary for manga content (v11 MangaService).
type MangaStore interface {
	Create(ctx context.Context, p MangaCreate) (int64, error)
	Detail(ctx context.Context, id int64) (MangaDetail, error)
	IsLocked(ctx context.Context, id int64) (bool, error)
	Update(ctx context.Context, id int64, p MangaUpdate) error
}
