package admin

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"gorm.io/gorm"
)

// GormStore adapts MemberStore + GroupStore to a *gorm.DB over the v11 `user`,
// `user_group` and `user_group_map` tables. It maps only the columns this slice
// reads and writes — the migration layer owns the schema (and the three default
// group seeds). The full `user` row shape (and columns like `random`) are the
// migration/registration owners' concern; this adapter touches exactly the
// admin-slice columns.
//
// Datetime columns (vip_end_at / login_at / last_login_at / created_at /
// updated_at) are read as strings and normalized to local time — the same
// location the service's now() formats to (DateTimeLayout). MySQL with
// parseTime=true may return RFC3339(Nano) text; parseDateTime accepts both.
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db.
func NewGormStore(db *gorm.DB) *GormStore { return &GormStore{db: db} }

var (
	_ MemberStore = (*GormStore)(nil)
	_ GroupStore  = (*GormStore)(nil)
)

// userRow is the read shape for the v11 `user` table columns this slice
// exposes (v11 AdminUserService::USER_FIELDS, no password).
type userRow struct {
	ID          uint32         `gorm:"column:id"`
	Name        string         `gorm:"column:name"`
	NickName    string         `gorm:"column:nick_name"`
	QQ          string         `gorm:"column:qq"`
	Email       string         `gorm:"column:email"`
	Phone       string         `gorm:"column:phone"`
	Status      uint8          `gorm:"column:status"`
	Points      uint32         `gorm:"column:points"`
	PointsFroze uint32         `gorm:"column:points_froze"`
	VipEndAt    sql.NullString `gorm:"column:vip_end_at"`
	PID         uint32         `gorm:"column:pid"`
	PID2        uint32         `gorm:"column:pid_2"`
	PID3        uint32         `gorm:"column:pid_3"`
	InviteCode  string         `gorm:"column:invite_code"`
	InviteCount uint32         `gorm:"column:invite_count"`
	LoginCount  uint32         `gorm:"column:login_count"`
	LoginAt     sql.NullString `gorm:"column:login_at"`
	LastLoginAt sql.NullString `gorm:"column:last_login_at"`
	CreatedAt   sql.NullString `gorm:"column:created_at"`
	UpdatedAt   sql.NullString `gorm:"column:updated_at"`
}

func (r userRow) toUser() *User {
	u := &User{
		ID:          r.ID,
		Name:        r.Name,
		NickName:    r.NickName,
		QQ:          r.QQ,
		Email:       r.Email,
		Phone:       r.Phone,
		Status:      r.Status,
		Points:      r.Points,
		PointsFroze: r.PointsFroze,
		PID:         r.PID,
		PID2:        r.PID2,
		PID3:        r.PID3,
		InviteCode:  r.InviteCode,
		InviteCount: r.InviteCount,
		LoginCount:  r.LoginCount,
		CreatedAt:   r.CreatedAt.String,
		UpdatedAt:   r.UpdatedAt.String,
	}
	if r.VipEndAt.Valid {
		u.VipEndAt = parseDateTimeOrNil(r.VipEndAt.String)
	}
	if r.LoginAt.Valid {
		u.LoginAt = parseDateTimeOrNil(r.LoginAt.String)
	}
	if r.LastLoginAt.Valid {
		u.LastLoginAt = parseDateTimeOrNil(r.LastLoginAt.String)
	}
	return u
}

// userInsert is the write shape for MemberStore.Create (v11 AdminUserService::
// create attributes). The write-only columns (portrait/question/answer) are
// stored but never read back by this slice.
type userInsert struct {
	ID           uint32 `gorm:"column:id;primaryKey;autoIncrement"`
	Name         string `gorm:"column:name"`
	Password     string `gorm:"column:password"`
	NickName     string `gorm:"column:nick_name"`
	QQ           string `gorm:"column:qq"`
	Email        string `gorm:"column:email"`
	Phone        string `gorm:"column:phone"`
	Status       uint8  `gorm:"column:status"`
	Portrait     string `gorm:"column:portrait"`
	Question     string `gorm:"column:question"`
	Answer       string `gorm:"column:answer"`
	CreatedAtCol string `gorm:"column:created_at"`
	UpdatedAtCol string `gorm:"column:updated_at"`
}

// TableName pins the v11 table name.
func (userInsert) TableName() string { return "user" }

// List implements MemberStore.
func (g *GormStore) List(ctx context.Context) ([]User, error) {
	var rows []userRow
	if err := g.db.WithContext(ctx).
		Table("user").
		Select("id", "name", "nick_name", "qq", "email", "phone", "status",
			"points", "points_froze", "vip_end_at", "pid", "pid_2", "pid_3",
			"invite_code", "invite_count", "login_count", "login_at",
			"last_login_at", "created_at", "updated_at").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]User, 0, len(rows))
	for i := range rows {
		out = append(out, *rows[i].toUser())
	}
	return out, nil
}

// MappedGroups implements MemberStore.
func (g *GormStore) MappedGroups(ctx context.Context, userIDs []uint32) (map[uint32][]MappedGroup, error) {
	if len(userIDs) == 0 {
		return map[uint32][]MappedGroup{}, nil
	}
	type mapRow struct {
		UserID  uint32 `gorm:"column:user_id"`
		GroupID uint16 `gorm:"column:group_id"`
		Sort    uint16 `gorm:"column:sort"`
	}
	var rows []mapRow
	if err := g.db.WithContext(ctx).
		Raw(`SELECT user_id, group_id, sort FROM user_group_map WHERE user_id IN ? ORDER BY user_id ASC, sort ASC, group_id ASC`, userIDs).
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make(map[uint32][]MappedGroup)
	for _, r := range rows {
		out[r.UserID] = append(out[r.UserID], MappedGroup{GroupID: r.GroupID, Sort: r.Sort})
	}
	return out, nil
}

// Find implements MemberStore.
func (g *GormStore) Find(ctx context.Context, id uint32) (*User, bool, error) {
	var row userRow
	err := g.db.WithContext(ctx).
		Table("user").
		Select("id", "name", "nick_name", "qq", "email", "phone", "status",
			"points", "points_froze", "vip_end_at", "pid", "pid_2", "pid_3",
			"invite_code", "invite_count", "login_count", "login_at",
			"last_login_at", "created_at", "updated_at").
		Where("id = ?", id).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return row.toUser(), true, nil
}

// Create implements MemberStore. A uk_name unique-constraint violation maps to
// ErrUserNameDuplicate (v11 MySQL 1062 → user_name_duplicate).
func (g *GormStore) Create(ctx context.Context, u NewUser) (*User, error) {
	row := userInsert{
		Name:         u.Name,
		Password:     u.Password,
		NickName:     u.NickName,
		QQ:           u.QQ,
		Email:        u.Email,
		Phone:        u.Phone,
		Status:       u.Status,
		Portrait:     u.Portrait,
		Question:     u.Question,
		Answer:       u.Answer,
		CreatedAtCol: u.CreatedAt,
		UpdatedAtCol: u.UpdatedAt,
	}
	if err := g.db.WithContext(ctx).Create(&row).Error; err != nil {
		if isDuplicateKey(err) {
			return nil, ErrUserNameDuplicate
		}
		return nil, err
	}
	return &User{
		ID:        row.ID,
		Name:      row.Name,
		NickName:  row.NickName,
		QQ:        row.QQ,
		Email:     row.Email,
		Phone:     row.Phone,
		Status:    row.Status,
		CreatedAt: u.CreatedAt,
		UpdatedAt: u.UpdatedAt,
	}, nil
}

// UpdateStatus implements MemberStore.
func (g *GormStore) UpdateStatus(ctx context.Context, id uint32, status uint8) error {
	now := time.Now().Format(DateTimeLayout)
	return g.db.WithContext(ctx).
		Exec(`UPDATE user SET status = ?, updated_at = ? WHERE id = ?`, status, now, id).Error
}

// NameTakenExcluding implements MemberStore.
func (g *GormStore) NameTakenExcluding(ctx context.Context, name string, excludeID uint32) (bool, error) {
	var count int64
	err := g.db.WithContext(ctx).Table("user").
		Where("name = ? AND id <> ?", name, excludeID).Count(&count).Error
	return count > 0, err
}

// UpdateProfile implements MemberStore: writes only the submitted profile
// fields (+ updated_at), leaving absent fields unchanged (partial update).
func (g *GormStore) UpdateProfile(ctx context.Context, id uint32, p ProfileFields) error {
	sets := map[string]any{}
	if p.Name != nil {
		sets["name"] = *p.Name
	}
	if p.NickName != nil {
		sets["nick_name"] = *p.NickName
	}
	if p.QQ != nil {
		sets["qq"] = *p.QQ
	}
	if p.Email != nil {
		sets["email"] = *p.Email
	}
	if p.Phone != nil {
		sets["phone"] = *p.Phone
	}
	if p.Portrait != nil {
		sets["portrait"] = *p.Portrait
	}
	if p.Question != nil {
		sets["question"] = *p.Question
	}
	if p.Answer != nil {
		sets["answer"] = *p.Answer
	}
	sets["updated_at"] = time.Now().Format(DateTimeLayout)
	return g.db.WithContext(ctx).Table("user").Where("id = ?", id).Updates(sets).Error
}

// SetGroups implements MemberStore: it replaces the user's user_group_map rows
// and (when setVIP) the user's vip_end_at in one transaction (v11
// AdminUserService::updateGroups).
func (g *GormStore) SetGroups(ctx context.Context, id uint32, groups []MappedGroup, vipEndAt *time.Time, setVIP bool) error {
	return g.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`DELETE FROM user_group_map WHERE user_id = ?`, id).Error; err != nil {
			return err
		}
		if len(groups) > 0 {
			for _, mg := range groups {
				if err := tx.Exec(
					`INSERT INTO user_group_map (user_id, group_id, sort) VALUES (?, ?, ?)`,
					id, mg.GroupID, mg.Sort,
				).Error; err != nil {
					return err
				}
			}
		}
		if setVIP {
			var v any
			if vipEndAt != nil {
				v = vipEndAt.Format(DateTimeLayout)
			}
			if err := tx.Exec(
				`UPDATE user SET vip_end_at = ?, updated_at = ? WHERE id = ?`,
				v, time.Now().Format(DateTimeLayout), id,
			).Error; err != nil {
				return err
			}
		}
		return nil
	})
}

// SetPassword implements MemberStore.
func (g *GormStore) SetPassword(ctx context.Context, id uint32, hash string) error {
	return g.db.WithContext(ctx).
		Exec(`UPDATE user SET password = ?, updated_at = ? WHERE id = ?`,
			hash, time.Now().Format(DateTimeLayout), id).Error
}

// DeleteBatch implements MemberStore: it physically deletes the users and their
// user_group_map rows in one transaction (v11 AdminUserService::batchDelete).
func (g *GormStore) DeleteBatch(ctx context.Context, ids []uint32) (int, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var deleted int
	err := g.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec(`DELETE FROM user_group_map WHERE user_id IN ?`, ids).Error; err != nil {
			return err
		}
		res := tx.Exec(`DELETE FROM user WHERE id IN ?`, ids)
		if res.Error != nil {
			return res.Error
		}
		deleted = int(res.RowsAffected)
		return nil
	})
	if err != nil {
		return 0, err
	}
	return deleted, nil
}

// ActiveGroupIDs implements MemberStore.
func (g *GormStore) ActiveGroupIDs(ctx context.Context, ids []uint16) (map[uint16]bool, error) {
	if len(ids) == 0 {
		return map[uint16]bool{}, nil
	}
	var raw []int64
	if err := g.db.WithContext(ctx).
		Raw(`SELECT id FROM user_group WHERE id IN ? AND status = 1`, ids).
		Scan(&raw).Error; err != nil {
		return nil, err
	}
	out := make(map[uint16]bool, len(raw))
	for _, v := range raw {
		out[uint16(v)] = true
	}
	return out, nil
}

// groupRow is the read shape for the v11 `user_group` table columns this slice
// exposes (name/status/type_rules/popedom + timestamps).
type groupRow struct {
	ID        uint16         `gorm:"column:id"`
	Name      string         `gorm:"column:name"`
	Status    int            `gorm:"column:status"`
	TypeRules sql.NullString `gorm:"column:type_rules"`
	Popedom   sql.NullString `gorm:"column:popedom"`
	CreatedAt sql.NullString `gorm:"column:created_at"`
	UpdatedAt sql.NullString `gorm:"column:updated_at"`
}

func (r groupRow) toGroup() *Group {
	return &Group{
		ID:        r.ID,
		Name:      r.Name,
		Status:    r.Status,
		TypeRules: decodeTypeRules(r.TypeRules.String),
		Popedom:   decodePopedom(r.Popedom.String),
		CreatedAt: r.CreatedAt.String,
		UpdatedAt: r.UpdatedAt.String,
	}
}

// groupInsert is the write shape for GroupStore.CreateGroup / SaveGroup.
type groupInsert struct {
	ID           uint16 `gorm:"column:id;primaryKey;autoIncrement"`
	Name         string `gorm:"column:name"`
	Status       int    `gorm:"column:status"`
	TypeRules    string `gorm:"column:type_rules"`
	Popedom      string `gorm:"column:popedom"`
	CreatedAtCol string `gorm:"column:created_at"`
	UpdatedAtCol string `gorm:"column:updated_at"`
}

// TableName pins the v11 table name.
func (groupInsert) TableName() string { return "user_group" }

// ListGroups implements GroupStore.
func (g *GormStore) ListGroups(ctx context.Context) ([]Group, error) {
	var rows []groupRow
	if err := g.db.WithContext(ctx).
		Table("user_group").
		Select("id", "name", "status", "type_rules", "popedom", "created_at", "updated_at").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Group, 0, len(rows))
	for i := range rows {
		out = append(out, *rows[i].toGroup())
	}
	return out, nil
}

// FindGroup implements GroupStore.
func (g *GormStore) FindGroup(ctx context.Context, id uint16) (*Group, bool, error) {
	var row groupRow
	err := g.db.WithContext(ctx).
		Table("user_group").
		Select("id", "name", "status", "type_rules", "popedom", "created_at", "updated_at").
		Where("id = ?", id).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return row.toGroup(), true, nil
}

// CreateGroup implements GroupStore.
func (g *GormStore) CreateGroup(ctx context.Context, grp Group) (*Group, error) {
	tr, err := json.Marshal(grp.TypeRules)
	if err != nil {
		return nil, err
	}
	po, err := marshalPopedom(grp.Popedom)
	if err != nil {
		return nil, err
	}
	row := groupInsert{
		Name:         grp.Name,
		Status:       grp.Status,
		TypeRules:    string(tr),
		Popedom:      po,
		CreatedAtCol: grp.CreatedAt,
		UpdatedAtCol: grp.UpdatedAt,
	}
	if err := g.db.WithContext(ctx).Create(&row).Error; err != nil {
		return nil, err
	}
	grp.ID = row.ID
	return &grp, nil
}

// SaveGroup implements GroupStore.
func (g *GormStore) SaveGroup(ctx context.Context, id uint16, grp Group) (*Group, error) {
	tr, err := json.Marshal(grp.TypeRules)
	if err != nil {
		return nil, err
	}
	po, err := marshalPopedom(grp.Popedom)
	if err != nil {
		return nil, err
	}
	res := g.db.WithContext(ctx).
		Exec(`UPDATE user_group SET name = ?, status = ?, type_rules = ?, popedom = ?, updated_at = ? WHERE id = ?`,
			grp.Name, grp.Status, string(tr), po, grp.UpdatedAt, id)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		// Same-value update reports 0 rows (MySQL without CLIENT_FOUND_ROWS).
		// Re-read to decide between "still exists" and "gone".
		if _, found, ferr := g.FindGroup(ctx, id); ferr != nil {
			return nil, ferr
		} else if !found {
			return nil, ErrNotFound
		}
	}
	grp.ID = id
	return &grp, nil
}

// DeleteGroup implements GroupStore: existence + reference + delete in one
// transaction.
func (g *GormStore) DeleteGroup(ctx context.Context, id uint16) error {
	return g.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var n int64
		if err := tx.Raw(`SELECT COUNT(*) FROM user_group WHERE id = ?`, id).Row().Scan(&n); err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		var refs int64
		if err := tx.Raw(`SELECT COUNT(*) FROM user_group_map WHERE group_id = ?`, id).Row().Scan(&refs); err != nil {
			return err
		}
		if refs > 0 {
			return ErrUserGroupInUse
		}
		return tx.Exec(`DELETE FROM user_group WHERE id = ?`, id).Error
	})
}

// --- JSON helpers ---

// decodeTypeRules parses the `user_group.type_rules` JSON column (an array of
// the wildcard `"*"` and/or numeric type ids) into []TypeRule. NULL/empty
// folds to nil (no rules).
func decodeTypeRules(raw string) []TypeRule {
	if raw == "" {
		return nil
	}
	var arr []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &arr); err != nil {
		return nil
	}
	rules := make([]TypeRule, 0, len(arr))
	for _, el := range arr {
		var r TypeRule
		if err := json.Unmarshal(el, &r); err != nil {
			continue
		}
		rules = append(rules, r)
	}
	if len(rules) == 0 {
		return nil
	}
	return rules
}

// decodePopedom parses the `user_group.popedom` JSON column (an object mapping
// `*` or a numeric type-id key to an object of column 1..5 -> bool). NULL/empty
// folds to an empty map.
func decodePopedom(raw string) map[string]map[int]bool {
	if raw == "" {
		return map[string]map[int]bool{}
	}
	var m map[string]map[int]bool
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return map[string]map[int]bool{}
	}
	if m == nil {
		return map[string]map[int]bool{}
	}
	return m
}

// marshalPopedom encodes popedom as the v11 JSON object form. An empty map
// encodes as `{}` (v11 stores an empty object, not null).
func marshalPopedom(p map[string]map[int]bool) (string, error) {
	if p == nil || len(p) == 0 {
		return "{}", nil
	}
	b, err := json.Marshal(p)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// isDuplicateKey reports whether err is a unique-constraint violation: MySQL
// 1062 (translated to gorm.ErrDuplicatedKey when TranslateError is on) or the
// SQLite *gosqlite.Error code 2067 (SQLITE_CONSTRAINT_UNIQUE) / 1555
// (SQLITE_CONSTRAINT_PRIMARYKEY). The SQLite branch is detected structurally
// (Code() int) so this package needs no direct driver dependency.
func isDuplicateKey(err error) bool {
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	type coder interface{ Code() int }
	var c coder
	if errors.As(err, &c) {
		switch c.Code() {
		case 2067, 1555: // SQLITE_CONSTRAINT_UNIQUE, SQLITE_CONSTRAINT_PRIMARYKEY
			return true
		}
	}
	return false
}

// parseDateTimeOrNil parses a datetime string in either the v11 `Y-m-d H:i:s`
// layout or RFC3339(Nano) (MySQL parseTime=true). A blank/unparseable value
// folds to nil (fail-closed).
func parseDateTimeOrNil(s string) *time.Time {
	if s == "" {
		return nil
	}
	if t, err := time.ParseInLocation(DateTimeLayout, s, time.Local); err == nil {
		return &t
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return &t
		}
	}
	return nil
}
