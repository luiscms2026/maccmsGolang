package malladmin

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"gorm.io/gorm"
)

// GormStore adapts Store to a *gorm.DB over the v11 `mall_goods` and
// `mall_order` tables. The schemas are created by migrations, not here; this
// adapter maps the Go views onto the v11 column names
// (database/migrations/20260910000009_create_points_trade_tables.php).
//
// The ext/snapshot/delivery JSON columns are carried as strings here and
// (de)serialized explicitly so the adapter never depends on a driver's JSON
// type: ext stores a JSON object, snapshot/delivery likewise (empty/missing
// JSON yields an empty map, mirroring v11 decodeJsonMap).
type GormStore struct {
	db *gorm.DB
}

// NewGormStore returns a GormStore backed by db. db must reach the v11
// `mall_goods` and `mall_order` tables (plus `user_group` when the vip ext
// existence check is wired); the migration layer owns creating them.
func NewGormStore(db *gorm.DB) *GormStore {
	return &GormStore{db: db}
}

var _ Store = (*GormStore)(nil)

// goodsRow maps the v11 `mall_goods` columns. ext is the raw JSON column text.
type goodsRow struct {
	ID        int64      `gorm:"column:id;primaryKey;autoIncrement"`
	Name      string     `gorm:"column:name"`
	Type      string     `gorm:"column:type"`
	Points    int64      `gorm:"column:points"`
	Stock     int64      `gorm:"column:stock"`
	Sort      int64      `gorm:"column:sort"`
	Status    int8       `gorm:"column:status"`
	Ext       string     `gorm:"column:ext"`
	CreatedAt *time.Time `gorm:"column:created_at"`
	UpdatedAt *time.Time `gorm:"column:updated_at"`
}

func (goodsRow) TableName() string { return "mall_goods" }

func (r goodsRow) toGoods() *Goods {
	g := &Goods{
		ID:     r.ID,
		Name:   r.Name,
		Type:   r.Type,
		Points: r.Points,
		Stock:  r.Stock,
		Sort:   r.Sort,
		Status: r.Status,
		Ext:    decodeJSONMap(r.Ext),
	}
	if r.CreatedAt != nil {
		g.CreatedAt = *r.CreatedAt
	}
	if r.UpdatedAt != nil {
		g.UpdatedAt = *r.UpdatedAt
	}
	return g
}

// orderRow maps the v11 `mall_order` columns. snapshot/delivery are raw JSON.
type orderRow struct {
	ID          int64      `gorm:"column:id;primaryKey;autoIncrement"`
	UserID      int64      `gorm:"column:user_id"`
	GoodsID     int64      `gorm:"column:goods_id"`
	GoodsName   string     `gorm:"column:goods_name"`
	GoodsType   string     `gorm:"column:goods_type"`
	Points      int64      `gorm:"column:points"`
	Quantity    int        `gorm:"column:quantity"`
	Status      int8       `gorm:"column:status"`
	Snapshot    string     `gorm:"column:snapshot"`
	Delivery    string     `gorm:"column:delivery"`
	Remarks     string     `gorm:"column:remarks"`
	CompletedAt *time.Time `gorm:"column:completed_at"`
	CreatedAt   *time.Time `gorm:"column:created_at"`
}

func (orderRow) TableName() string { return "mall_order" }

func (r orderRow) toOrder() *Order {
	o := &Order{
		ID:        r.ID,
		UserID:    r.UserID,
		GoodsID:   r.GoodsID,
		GoodsName: r.GoodsName,
		GoodsType: r.GoodsType,
		Points:    r.Points,
		Quantity:  r.Quantity,
		Status:    r.Status,
		Snapshot:  decodeJSONMap(r.Snapshot),
		Delivery:  decodeJSONMap(r.Delivery),
		Remarks:   r.Remarks,
	}
	if r.CompletedAt != nil {
		t := *r.CompletedAt
		o.CompletedAt = &t
	}
	if r.CreatedAt != nil {
		o.CreatedAt = *r.CreatedAt
	}
	return o
}

// GroupEnabled implements the vip ext existence check against the v11
// `user_group` table (`WHERE id=? AND status=1`).
func (s *GormStore) GroupEnabled(ctx context.Context, groupID int64) (bool, error) {
	var count int64
	err := s.db.WithContext(ctx).Table("user_group").
		Where("id = ? AND status = 1", groupID).Count(&count).Error
	if err != nil {
		return false, err
	}
	return count > 0, nil
}

// GoodsFind implements Store.
func (s *GormStore) GoodsFind(ctx context.Context, id int64) (*Goods, bool, error) {
	var row goodsRow
	err := s.db.WithContext(ctx).Table("mall_goods").Where("id = ?", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return row.toGoods(), true, nil
}

// GoodsCreate implements Store.
func (s *GormStore) GoodsCreate(ctx context.Context, in GoodsInput, now time.Time) (*Goods, error) {
	row := goodsRow{
		Name:      in.Name,
		Type:      in.Type,
		Points:    in.Points,
		Stock:     in.Stock,
		Sort:      in.Sort,
		Status:    in.Status,
		Ext:       encodeJSONMap(in.Ext),
		CreatedAt: &now,
		UpdatedAt: &now,
	}
	if err := s.db.WithContext(ctx).Table("mall_goods").Create(&row).Error; err != nil {
		return nil, err
	}
	return row.toGoods(), nil
}

// GoodsUpdate implements Store: full-replace. found=false when the id is
// missing (checked first, mirroring v11 assertExists).
func (s *GormStore) GoodsUpdate(ctx context.Context, id int64, in GoodsInput, now time.Time) (*Goods, bool, error) {
	var exists int64
	if err := s.db.WithContext(ctx).Table("mall_goods").Where("id = ?", id).Count(&exists).Error; err != nil {
		return nil, false, err
	}
	if exists == 0 {
		return nil, false, nil
	}
	res := s.db.WithContext(ctx).Table("mall_goods").Where("id = ?", id).Updates(map[string]any{
		"name":       in.Name,
		"type":       in.Type,
		"points":     in.Points,
		"stock":      in.Stock,
		"sort":       in.Sort,
		"status":     in.Status,
		"ext":        encodeJSONMap(in.Ext),
		"updated_at": now,
	})
	if res.Error != nil {
		return nil, false, res.Error
	}
	var row goodsRow
	if err := s.db.WithContext(ctx).Table("mall_goods").Where("id = ?", id).Take(&row).Error; err != nil {
		return nil, false, err
	}
	return row.toGoods(), true, nil
}

// GoodsDelete implements Store: hard-delete a row in one transaction, refusing
// a missing id (ErrNotFound) and a row still referenced by a mall_order
// (ErrGoodsInUse, `goods_id = ?` count > 0) before the delete.
func (s *GormStore) GoodsDelete(ctx context.Context, id int64) error {
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var exists int64
		if err := tx.Table("mall_goods").Where("id = ?", id).Count(&exists).Error; err != nil {
			return err
		}
		if exists == 0 {
			return ErrNotFound
		}

		var refs int64
		if err := tx.Table("mall_order").Where("goods_id = ?", id).Count(&refs).Error; err != nil {
			return err
		}
		if refs > 0 {
			return ErrGoodsInUse
		}

		if err := tx.Table("mall_goods").Where("id = ?", id).Delete(&goodsRow{}).Error; err != nil {
			return err
		}
		return nil
	})
}

// GoodsDeleteMany implements Store: hard-delete the ids, return the actual
// deleted count.
func (s *GormStore) GoodsDeleteMany(ctx context.Context, ids []int64) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	res := s.db.WithContext(ctx).Table("mall_goods").Where("id IN ?", ids).Delete(&goodsRow{})
	if res.Error != nil {
		return 0, res.Error
	}
	return res.RowsAffected, nil
}

// GoodsListUser implements Store: on-shelf rows ordered `sort asc, id desc`,
// optional type filter.
func (s *GormStore) GoodsListUser(ctx context.Context, typeFilter string, page, perPage int) ([]Goods, int64, error) {
	base := s.db.WithContext(ctx).Table("mall_goods").Where("status = ?", int8(StatusOnShelf))
	if typeFilter != "" {
		base = base.Where("type = ?", typeFilter)
	}
	return s.queryGoods(base, page, perPage)
}

// GoodsListAdmin implements Store: all rows ordered `sort asc, id desc`,
// optional status/type/wd filters (wd is a name LIKE with escaped wildcards).
func (s *GormStore) GoodsListAdmin(ctx context.Context, f GoodsFilter, page, perPage int) ([]Goods, int64, error) {
	base := s.db.WithContext(ctx).Table("mall_goods")
	if f.Status != nil {
		base = base.Where("status = ?", *f.Status)
	}
	if f.Type != "" {
		base = base.Where("type = ?", f.Type)
	}
	if f.Wd != "" {
		base = base.Where("name LIKE ?", "%"+escapeLike(f.Wd)+"%")
	}
	return s.queryGoods(base, page, perPage)
}

func (s *GormStore) queryGoods(base *gorm.DB, page, perPage int) ([]Goods, int64, error) {
	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []goodsRow
	if err := base.
		Order("sort asc").
		Order("id desc").
		Offset((page - 1) * perPage).
		Limit(perPage).
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	items := make([]Goods, 0, len(rows))
	for i := range rows {
		items = append(items, *rows[i].toGoods())
	}
	return items, total, nil
}

// OrderFindOwn implements Store.
func (s *GormStore) OrderFindOwn(ctx context.Context, id, userID int64) (*Order, bool, error) {
	var row orderRow
	err := s.db.WithContext(ctx).Table("mall_order").
		Where("id = ? AND user_id = ?", id, userID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return row.toOrder(), true, nil
}

// OrderListOwn implements Store: own orders ordered `id desc`.
func (s *GormStore) OrderListOwn(ctx context.Context, userID int64, page, perPage int) ([]Order, int64, error) {
	return s.queryOrders(s.db.WithContext(ctx).Table("mall_order").Where("user_id = ?", userID), page, perPage)
}

// OrderListAdmin implements Store: all orders ordered `id desc`, optional
// status/user_id filters.
func (s *GormStore) OrderListAdmin(ctx context.Context, f OrderFilter, page, perPage int) ([]Order, int64, error) {
	base := s.db.WithContext(ctx).Table("mall_order")
	if f.Status != nil {
		base = base.Where("status = ?", *f.Status)
	}
	if f.UserID != 0 {
		base = base.Where("user_id = ?", f.UserID)
	}
	return s.queryOrders(base, page, perPage)
}

func (s *GormStore) queryOrders(base *gorm.DB, page, perPage int) ([]Order, int64, error) {
	var total int64
	if err := base.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	var rows []orderRow
	if err := base.
		Order("id desc").
		Offset((page - 1) * perPage).
		Limit(perPage).
		Find(&rows).Error; err != nil {
		return nil, 0, err
	}
	items := make([]Order, 0, len(rows))
	for i := range rows {
		items = append(items, *rows[i].toOrder())
	}
	return items, total, nil
}

// OrderComplete implements Store: conditional update status 0→1 in one
// transaction. A missing id returns ErrNotFound; an existing id whose status
// is no longer 0 returns ErrOrderNotPending (0 affected rows).
func (s *GormStore) OrderComplete(ctx context.Context, id int64, delivery map[string]any, now time.Time) (*Order, error) {
	var saved *Order
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var pre orderRow
		err := tx.Table("mall_order").Where("id = ?", id).Take(&pre).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}

		res := tx.Table("mall_order").
			Where("id = ? AND status = ?", id, int8(OrderPending)).
			Updates(map[string]any{
				"status":       int8(OrderCompleted),
				"delivery":     encodeJSONMap(delivery),
				"completed_at": now,
			})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return ErrOrderNotPending
		}

		var updated orderRow
		if err := tx.Table("mall_order").Where("id = ?", id).Take(&updated).Error; err != nil {
			return err
		}
		saved = updated.toOrder()
		return nil
	})
	if err != nil {
		return nil, err
	}
	return saved, nil
}

// escapeLike escapes the LIKE wildcard characters (`\`/`%`/`_`) so the search
// term matches literally, mirroring MallGoodsService::escapeLike under MySQL's
// default `\` escape character.
func escapeLike(value string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(value)
}

// encodeJSONMap serializes a map to its JSON object text. A nil or empty map
// encodes as the JSON object "{}" — never the empty string — because the v11
// columns it feeds (mall_goods.ext, mall_order.delivery, mall_order.snapshot)
// are JSON-typed in MySQL 8.4 and reject an empty string with ERROR 3140 (Invalid JSON
// text: the document is empty). A marshal failure also degrades to "{}" so the
// write never carries invalid JSON into a JSON column.
func encodeJSONMap(m map[string]any) string {
	if len(m) == 0 {
		return "{}"
	}
	b, err := json.Marshal(m)
	if err != nil {
		return "{}"
	}
	return string(b)
}

// decodeJSONMap parses a JSON object column back into a map; ""/null/invalid
// JSON or a non-object value yields an empty map (mirroring v11 decodeJsonMap
// returning [] and this package's map-based view). Integral JSON numbers are
// decoded as int64 (not float64) so a stored ext round-trips to the same Go
// types normalizeExt produced.
func decodeJSONMap(s string) map[string]any {
	if s == "" {
		return map[string]any{}
	}
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var m map[string]any
	if dec.Decode(&m) != nil || m == nil {
		return map[string]any{}
	}
	return normalizeJSONNumbers(m).(map[string]any)
}

// normalizeJSONNumbers converts integral json.Number values to int64 (and
// non-integral ones to float64) throughout a decoded JSON object, so numeric
// ext values keep a stable integer type across a DB round-trip.
func normalizeJSONNumbers(v any) any {
	switch t := v.(type) {
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return i
		}
		if f, err := t.Float64(); err == nil {
			return f
		}
		return t.String()
	case map[string]any:
		for k, e := range t {
			t[k] = normalizeJSONNumbers(e)
		}
		return t
	case []any:
		for i, e := range t {
			t[i] = normalizeJSONNumbers(e)
		}
		return t
	default:
		return v
	}
}
