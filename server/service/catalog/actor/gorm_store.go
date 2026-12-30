package actor

import (
	"context"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// actorRow is the GORM shape of the `actor` table for the CRUD slice. It maps
// database/migrations/20260910000007_create_actor_topic_website_live_tables.php
// (with the 20260912000001 recycled_at ALTER merged) literally — see
// server/service/schema/actor for the owned DDL. The table carries no GORM
// deleted_at soft-delete column: the domain recycles via the real `recycled_at`
// timestamp, never a synthetic tombstone. `content` is a nullable TEXT column,
// so it is a *string here; the service model treats a NULL content as "".
type actorRow struct {
	ID         int32      `gorm:"column:id;primaryKey;autoIncrement"`
	TypeID     int32      `gorm:"column:type_id"`
	TypeID1    int32      `gorm:"column:type_id_1"`
	Name       string     `gorm:"column:name"`
	En         string     `gorm:"column:en"`
	Alias      string     `gorm:"column:alias"`
	Status     int8       `gorm:"column:status"`
	IsLocked   int8       `gorm:"column:is_locked"`
	Letter     string     `gorm:"column:letter"`
	Sex        string     `gorm:"column:sex"`
	Color      string     `gorm:"column:color"`
	Pic        string     `gorm:"column:pic"`
	Blurb      string     `gorm:"column:blurb"`
	Remarks    string     `gorm:"column:remarks"`
	Area       string     `gorm:"column:area"`
	Height     string     `gorm:"column:height"`
	Weight     string     `gorm:"column:weight"`
	Birthday   string     `gorm:"column:birthday"`
	BirthArea  string     `gorm:"column:birth_area"`
	Blood      string     `gorm:"column:blood"`
	Starsign   string     `gorm:"column:starsign"`
	School     string     `gorm:"column:school"`
	Works      string     `gorm:"column:works"`
	Level      int8       `gorm:"column:level"`
	Hits       uint32     `gorm:"column:hits"`
	HitsDay    int32      `gorm:"column:hits_day"`
	HitsWeek   int32      `gorm:"column:hits_week"`
	HitsMonth  int32      `gorm:"column:hits_month"`
	Score      float64    `gorm:"column:score"`
	ScoreAll   int32      `gorm:"column:score_all"`
	ScoreNum   int32      `gorm:"column:score_num"`
	Up         int32      `gorm:"column:up"`
	Down       int32      `gorm:"column:down"`
	Tpl        string     `gorm:"column:tpl"`
	JumpURL    string     `gorm:"column:jump_url"`
	Content    *string    `gorm:"column:content"`
	HitsAt     *time.Time `gorm:"column:hits_at"`
	MadeAt     *time.Time `gorm:"column:made_at"`
	CreatedAt  *time.Time `gorm:"column:created_at"`
	UpdatedAt  *time.Time `gorm:"column:updated_at"`
	RecycledAt *time.Time `gorm:"column:recycled_at"`
}

// TableName pins the model to v11's actor table name.
func (actorRow) TableName() string { return "actor" }

// typeRow is the minimal GORM shape of the `type` table needed by the
// type_id resolution (id / mid / pid). The full `type` DDL is owned by
// server/service/schema/type.
type typeRow struct {
	ID  int32 `gorm:"column:id;primaryKey"`
	Mid int8  `gorm:"column:mid"`
	Pid int32 `gorm:"column:pid"`
}

// TableName pins the model to v11's type table name.
func (typeRow) TableName() string { return "type" }

// GormStore is the GORM Store adapter: it binds the actor CRUD slice to the
// real `actor` table. A nil db fails closed (errMissingDependency) rather than
// panicking or reporting a fake success.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a Store backed by db.
func NewGormStore(db *gorm.DB) Store { return &GormStore{db: db} }

// errMissingDependency is the closed failure for a nil db.
var errMissingDependency = errors.New("actor: gorm store missing database dependency")

// Compile-time assertion that GormStore satisfies Store.
var _ Store = (*GormStore)(nil)

// NewTypeLookup returns a TypeLookup over the real `type` table. A nil db
// returns an error on every call (closed failure). It reports (nil, nil) when
// the type id does not exist, matching the service's lookup contract.
func NewTypeLookup(db *gorm.DB) TypeLookup {
	return func(ctx context.Context, id int32) (*TypeRef, error) {
		if db == nil {
			return nil, errMissingDependency
		}
		var t typeRow
		err := db.WithContext(ctx).Select("id", "mid", "pid").
			Where("id = ?", id).
			First(&t).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return &TypeRef{ID: t.ID, Mid: t.Mid, Pid: t.Pid}, nil
	}
}

// Find implements Store.
func (s *GormStore) Find(ctx context.Context, id int32) (*Actor, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	var row actorRow
	err := s.db.WithContext(ctx).Where("id = ?", id).First(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return fromRow(&row), nil
}

// List implements Store: a COUNT plus a paginated SELECT with the recycle
// visibility, the type_id/status/level/pic/wd filters and the
// `updated_at DESC, id DESC` ordering (v11 ActorService::list / applyFilter).
func (s *GormStore) List(ctx context.Context, f Filter, q Query) ([]ListItem, int64, error) {
	if s == nil || s.db == nil {
		return nil, 0, errMissingDependency
	}
	db := s.db.WithContext(ctx).Model(&actorRow{})
	db = applyFilter(db, f)

	var total int64
	if err := db.Count(&total).Error; err != nil {
		return nil, 0, err
	}

	page, perPage := normalizePage(q.Page, q.PerPage)
	var rows []actorRow
	err := db.
		Order("updated_at DESC").
		Order("id DESC").
		Offset((page - 1) * perPage).
		Limit(perPage).
		Find(&rows).Error
	if err != nil {
		return nil, 0, err
	}

	items := make([]ListItem, 0, len(rows))
	for i := range rows {
		items = append(items, listItemFromRow(&rows[i]))
	}
	return items, total, nil
}

// applyFilter builds the WHERE clause shared by the COUNT and the page query.
func applyFilter(db *gorm.DB, f Filter) *gorm.DB {
	if f.Recycle {
		db = db.Where("recycled_at IS NOT NULL")
	} else {
		db = db.Where("recycled_at IS NULL")
	}
	if f.TypeID != nil {
		db = db.Where("(type_id = ? OR type_id_1 = ?)", *f.TypeID, *f.TypeID)
	}
	if f.Status != nil {
		db = db.Where("status = ?", *f.Status)
	}
	if f.Level != nil {
		db = db.Where("level = ?", *f.Level)
	}
	if f.Pic != nil {
		switch *f.Pic {
		case "empty":
			db = db.Where("pic = ''")
		case "external":
			// v11 ActorService: pic LIKE 'http://%' OR pic LIKE 'https://%'
			// (the disk-image-cleaner own-disk exclusion is cross-domain and
			// not wired here).
			db = db.Where("(pic LIKE 'http://%' OR pic LIKE 'https://%')")
		case "sync_failed":
			// v11 ActorService: EXISTS image_sync_failure (mid=8, rid=actor.id,
			// field='pic'). The table is D15-provided; on a fresh install without
			// it this filter fails closed at query time rather than lying.
			db = db.Where("EXISTS (SELECT 1 FROM image_sync_failure f WHERE f.mid = 8 AND f.rid = actor.id AND f.field = 'pic')")
		}
	}
	if f.Wd != nil && *f.Wd != "" {
		w := "%" + escapeLike(*f.Wd) + "%"
		db = db.Where("(name LIKE ? OR en LIKE ? OR alias LIKE ?)", w, w, w)
	}
	return db
}

// escapeLike escapes LIKE wildcards (%, _) and the escape character (\) for a
// substring match, mirroring v11 ActorService::escapeLike.
func escapeLike(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `%`, `\%`)
	v = strings.ReplaceAll(v, `_`, `\_`)
	return v
}

// Create implements Store: a single INSERT (atomic). The assigned id is read
// back from the row.
func (s *GormStore) Create(ctx context.Context, a *Actor) (*Actor, error) {
	return s.CreateTx(ctx, s.db, a)
}

// CreateTx inserts a new actor row within an already-open transaction (the
// atomic save path shared with the taxonomy write).
func (s *GormStore) CreateTx(ctx context.Context, tx *gorm.DB, a *Actor) (*Actor, error) {
	if s == nil || tx == nil {
		return nil, errMissingDependency
	}
	row := toRow(a)
	if err := tx.WithContext(ctx).Create(row).Error; err != nil {
		return nil, err
	}
	return fromRow(row), nil
}

// Update implements Store within a transaction, mirroring v11
// ActorService::persist's `Db::transaction` + `lock(true)` body: it locks the
// row (SELECT ... FOR UPDATE), rejects a missing or recycled row (nil, nil →
// the service maps to ErrNotFound), then rewrites only the writable fields and
// refreshes updated_at. The read-only stats, created_at and recycled_at are
// never touched by this slice.
func (s *GormStore) Update(ctx context.Context, a *Actor) (*Actor, error) {
	if s == nil || s.db == nil {
		return nil, errMissingDependency
	}
	var updated *Actor
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		updated, err = updateActorInTx(ctx, tx, a)
		return err
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// UpdateTx updates an actor row within an already-open transaction.
func (s *GormStore) UpdateTx(ctx context.Context, tx *gorm.DB, a *Actor) (*Actor, error) {
	if s == nil || tx == nil {
		return nil, errMissingDependency
	}
	return updateActorInTx(ctx, tx, a)
}

// updateActorInTx is the shared update body: lock the row, reject missing/
// recycled rows (nil, nil → the service maps to ErrNotFound), then rewrite the
// writable fields and refresh updated_at.
func updateActorInTx(ctx context.Context, tx *gorm.DB, a *Actor) (*Actor, error) {
	var cur actorRow
	err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ?", a.ID).
		First(&cur).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if cur.RecycledAt != nil {
		return nil, nil
	}

	row := toRow(a)
	// Re-select only the writable columns; keep the read-only stats,
	// created_at and recycled_at from the locked row.
	updates := map[string]any{
		"type_id":    row.TypeID,
		"type_id_1":  row.TypeID1,
		"name":       row.Name,
		"en":         row.En,
		"alias":      row.Alias,
		"sex":        row.Sex,
		"color":      row.Color,
		"pic":        row.Pic,
		"blurb":      row.Blurb,
		"remarks":    row.Remarks,
		"area":       row.Area,
		"height":     row.Height,
		"weight":     row.Weight,
		"birthday":   row.Birthday,
		"birth_area": row.BirthArea,
		"blood":      row.Blood,
		"starsign":   row.Starsign,
		"school":     row.School,
		"works":      row.Works,
		"level":      row.Level,
		"is_locked":  row.IsLocked,
		"letter":     row.Letter,
		"tpl":        row.Tpl,
		"jump_url":   row.JumpURL,
		"content":    row.Content,
		"made_at":    row.MadeAt,
		"status":     row.Status,
		"updated_at": row.UpdatedAt,
	}
	if err := tx.Model(&actorRow{}).Where("id = ?", a.ID).Updates(updates).Error; err != nil {
		return nil, err
	}

	var after actorRow
	if err := tx.Where("id = ?", a.ID).First(&after).Error; err != nil {
		return nil, err
	}
	return fromRow(&after), nil
}

// toRow projects a service Actor into the GORM row shape. Content "" becomes a
// pointer to "" (not NULL), matching v11's write of the empty string.
func toRow(a *Actor) *actorRow {
	content := a.Content
	return &actorRow{
		ID:         a.ID,
		TypeID:     a.TypeID,
		TypeID1:    a.TypeID1,
		Name:       a.Name,
		En:         a.En,
		Alias:      a.Alias,
		Status:     a.Status,
		IsLocked:   a.IsLocked,
		Letter:     a.Letter,
		Sex:        a.Sex,
		Color:      a.Color,
		Pic:        a.Pic,
		Blurb:      a.Blurb,
		Remarks:    a.Remarks,
		Area:       a.Area,
		Height:     a.Height,
		Weight:     a.Weight,
		Birthday:   a.Birthday,
		BirthArea:  a.BirthArea,
		Blood:      a.Blood,
		Starsign:   a.Starsign,
		School:     a.School,
		Works:      a.Works,
		Level:      a.Level,
		Hits:       a.Hits,
		HitsDay:    a.HitsDay,
		HitsWeek:   a.HitsWeek,
		HitsMonth:  a.HitsMonth,
		Score:      a.Score,
		ScoreAll:   a.ScoreAll,
		ScoreNum:   a.ScoreNum,
		Up:         a.Up,
		Down:       a.Down,
		Tpl:        a.Tpl,
		JumpURL:    a.JumpURL,
		Content:    &content,
		HitsAt:     cloneTime(a.HitsAt),
		MadeAt:     cloneTime(a.MadeAt),
		CreatedAt:  timePtr(a.CreatedAt),
		UpdatedAt:  timePtr(a.UpdatedAt),
		RecycledAt: cloneTime(a.RecycledAt),
	}
}

// fromRow projects a GORM row into the service Actor. A NULL content becomes
// ""; NULL created_at/updated_at become the zero time (the service always
// writes them, so a NULL only appears on rows inserted outside this slice).
func fromRow(r *actorRow) *Actor {
	return &Actor{
		ID:         r.ID,
		TypeID:     r.TypeID,
		TypeID1:    r.TypeID1,
		Name:       r.Name,
		En:         r.En,
		Alias:      r.Alias,
		Sex:        r.Sex,
		Color:      r.Color,
		Pic:        r.Pic,
		Blurb:      r.Blurb,
		Remarks:    r.Remarks,
		Area:       r.Area,
		Height:     r.Height,
		Weight:     r.Weight,
		Birthday:   r.Birthday,
		BirthArea:  r.BirthArea,
		Blood:      r.Blood,
		Starsign:   r.Starsign,
		School:     r.School,
		Works:      r.Works,
		Level:      r.Level,
		IsLocked:   r.IsLocked,
		Letter:     r.Letter,
		Tpl:        r.Tpl,
		JumpURL:    r.JumpURL,
		Content:    strFromPtr(r.Content),
		MadeAt:     cloneTime(r.MadeAt),
		Status:     r.Status,
		Hits:       r.Hits,
		HitsDay:    r.HitsDay,
		HitsWeek:   r.HitsWeek,
		HitsMonth:  r.HitsMonth,
		Score:      r.Score,
		ScoreAll:   r.ScoreAll,
		ScoreNum:   r.ScoreNum,
		Up:         r.Up,
		Down:       r.Down,
		HitsAt:     cloneTime(r.HitsAt),
		CreatedAt:  timeVal(r.CreatedAt),
		UpdatedAt:  timeVal(r.UpdatedAt),
		RecycledAt: cloneTime(r.RecycledAt),
	}
}

func listItemFromRow(r *actorRow) ListItem {
	return ListItem{
		ID:         r.ID,
		TypeID:     r.TypeID,
		TypeID1:    r.TypeID1,
		Name:       r.Name,
		En:         r.En,
		Status:     r.Status,
		Level:      r.Level,
		IsLocked:   r.IsLocked,
		Pic:        r.Pic,
		Hits:       r.Hits,
		HitsDay:    r.HitsDay,
		HitsWeek:   r.HitsWeek,
		HitsMonth:  r.HitsMonth,
		UpdatedAt:  timeVal(r.UpdatedAt),
		RecycledAt: cloneTime(r.RecycledAt),
	}
}

// strFromPtr returns "" for a nil string pointer.
func strFromPtr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// timePtr returns a non-nil time pointer (used for created_at/updated_at,
// which the service always sets).
func timePtr(t time.Time) *time.Time { return &t }

// timeVal returns the zero time for a nil time pointer.
func timeVal(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return *t
}
