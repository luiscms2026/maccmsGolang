// Package visibility supplies request-local front-end type exclusions. It does
// not decide publication, detail permission, or password/points access.
package visibility

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/access"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/groups"
	"gorm.io/gorm"
)

type category struct {
	ID, Mid, Status int32
	PID             int32 `gorm:"column:pid"`
}

// Scope is immutable after Load. Disabled applies to vod/art/manga even on
// detail pages. Hidden is for front-end lists, Midnight for public VOD lists
// (not the plugin's own catalog). Never use a caller-provided user ID.
type Scope struct {
	UserID                       uint32 `json:"-"`
	MemberEnabled, PopedomFilter bool
	Disabled, Hidden, Midnight   []int32
}

type key struct{}

func WithScope(ctx context.Context, s *Scope) context.Context {
	return context.WithValue(ctx, key{}, s)
}

func MemberEnabled(ctx context.Context, fallback bool) bool {
	if scope := From(ctx); scope != nil {
		return scope.MemberEnabled
	}
	return fallback
}

func From(ctx context.Context) *Scope {
	s, _ := ctx.Value(key{}).(*Scope)
	return s
}

// Exclude uses only the primary type_id, never type_id_1. Category navigation
// passes id instead; qualified columns are quoted by GORM.
func Exclude(q *gorm.DB, column string, ids []int32) *gorm.DB {
	if len(ids) == 0 {
		return q
	}
	return q.Not(map[string]any{column: ids})
}

func (s *Scope) ExcludeDisabled(q *gorm.DB, column string) *gorm.DB {
	if s == nil {
		return q
	}
	return Exclude(q, column, s.Disabled)
}

// ExcludeDisabledFor is for generic multi-module queries. Actors, roles and
// topics do not inherit the disabled-category rule of their related VODs.
func (s *Scope) ExcludeDisabledFor(table string, q *gorm.DB, column string) *gorm.DB {
	switch table {
	case "vod", "art", "manga":
		return s.ExcludeDisabled(q, column)
	}
	return q
}

// PublicIDs combines public VOD and category navigation exclusions.
func (s *Scope) PublicIDs() []int32 {
	if s == nil {
		return nil
	}
	return union(s.Disabled, s.Hidden, s.Midnight)
}

func union(sets ...[]int32) []int32 {
	ids := slices.Concat(sets...)
	slices.Sort(ids)
	return slices.Compact(ids)
}

// GuestHiddenTypeIDs is independent of any signed-in request (RSS, sitemap,
// public cards). The switch and full taxonomy are read from storage.
func GuestHiddenTypeIDs(ctx context.Context, db *gorm.DB) ([]int32, error) {
	var cfg struct{ Value string }
	if err := db.WithContext(ctx).Table("config").Select("value").Where("scope='content_list' AND name='popedom_filter'").Limit(1).Find(&cfg).Error; err != nil {
		return nil, err
	}
	if cfg.Value != "true" && cfg.Value != "1" {
		return nil, nil
	}
	var ids []int32
	if err := db.WithContext(ctx).Table("type").Pluck("id", &ids).Error; err != nil {
		return nil, err
	}
	return hidden(ctx, db, 0, ids)
}

func hidden(ctx context.Context, db *gorm.DB, uid uint32, ids []int32) ([]int32, error) {
	g, err := groups.New(groups.NewGormStore(db)).EffectiveGroupIDs(ctx, uid, time.Now())
	if err != nil {
		return nil, err
	}
	defs, err := access.NewGormDefinitions(db).Get(ctx, g)
	if err != nil {
		return nil, err
	}
	return HiddenTypeIDs(defs, ids), nil
}

func HiddenTypeIDs(defs map[uint16]access.Group, ids []int32) []int32 {
	all, visible := VisibleTypeScope(defs)
	if all {
		return nil
	}
	var out []int32
	for _, id := range ids {
		if !visible[int(id)] {
			out = append(out, id)
		}
	}
	return union(out)
}

func VisibleTypeScope(defs map[uint16]access.Group) (bool, map[int]bool) {
	visible := map[int]bool{}
	for _, g := range defs {
		if g.Status != 1 {
			continue
		}
		for _, k := range g.Rules {
			if k.Wildcard {
				return true, nil
			}
			visible[k.TypeID] = true
		}
	}
	return false, visible
}

// DisabledTypeIDs also supports standalone readers without a page scope.
func DisabledTypeIDs(ctx context.Context, db *gorm.DB) ([]int32, error) {
	if s := From(ctx); s != nil {
		return s.Disabled, nil
	}
	var rows []category
	if err := db.WithContext(ctx).Table("type").Select("id,pid,status").Find(&rows).Error; err != nil {
		return nil, err
	}
	return disabled(rows), nil
}

func disabled(rows []category) []int32 {
	direct := map[int32]bool{}
	for _, r := range rows {
		direct[r.ID] = r.Status != 1
	}
	var ids []int32
	for _, r := range rows {
		if direct[r.ID] || direct[r.PID] {
			ids = append(ids, r.ID)
		}
	}
	return union(ids)
}

// Load reads policy and taxonomy once for content, chrome and the cache key.
// No long-lived memo: changes to plugin state or group grants apply on replay.
func Load(ctx context.Context, db *gorm.DB, uid uint32) (*Scope, error) {
	db = db.WithContext(ctx)
	s := &Scope{UserID: uid, MemberEnabled: true}
	var cfg []struct{ Name, Value string }
	if err := db.Table("config").Select("name,value").Where(`(scope='content_list' AND name='popedom_filter')
 OR (scope='user' AND name='status')
 OR (scope='plugin.kanjutheme' AND name IN ('midnight_type_id','midnight_eth_type_ids'))`).Find(&cfg).Error; err != nil {
		return nil, err
	}
	var roots []int32
	for _, c := range cfg {
		switch c.Name {
		case "popedom_filter":
			s.PopedomFilter = c.Value == "true" || c.Value == "1"
		case "status":
			s.MemberEnabled = c.Value != "false" && c.Value != "0"
		default:
			roots = append(roots, parseIDs(c.Value)...)
		}
	}
	var rows []category
	if err := db.Table("type").Select("id,pid,mid,status").Find(&rows).Error; err != nil {
		return nil, err
	}
	s.Disabled = disabled(rows)
	if s.PopedomFilter {
		ids := make([]int32, len(rows))
		for i, row := range rows {
			ids[i] = row.ID
		}
		var err error
		s.Hidden, err = hidden(ctx, db, uid, ids)
		if err != nil {
			return nil, err
		}
	}
	// Fresh installations need no plugin ledger until roots are configured.
	if len(roots) > 0 {
		var n int64
		if err := db.Table("plugin").Where("slug=? AND status=2", "kanjutheme").Count(&n).Error; err != nil {
			return nil, err
		}
		if n > 0 {
			s.Midnight = publicExcludedTypeIDs(rows, roots)
		}
	}
	return s, nil
}

func parseIDs(raw string) []int32 {
	var v any
	decoder := json.NewDecoder(strings.NewReader(raw))
	decoder.UseNumber()
	if decoder.Decode(&v) != nil {
		return nil
	}
	parts, ok := v.([]any)
	if !ok {
		parts = nil
		for _, part := range strings.Split(fmt.Sprint(v), ",") {
			parts = append(parts, part)
		}
	}
	var ids []int32
	for _, p := range parts {
		if id, err := strconv.ParseUint(strings.TrimSpace(fmt.Sprint(p)), 10, 31); err == nil && id > 0 {
			ids = append(ids, int32(id))
		}
	}
	return ids
}

// Only enabled VOD roots qualify, but traversal crosses disabled descendants.
func publicExcludedTypeIDs(rows []category, roots []int32) []int32 {
	children := map[int32][]int32{}
	enabled := map[int32]bool{}
	for _, r := range rows {
		if r.Mid == 1 && r.ID > 0 {
			enabled[r.ID] = r.Status == 1
			children[r.PID] = append(children[r.PID], r.ID)
		}
	}
	var ids []int32
	seen := map[int32]bool{}
	for _, id := range roots {
		if enabled[id] && !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}
	for i := 0; i < len(ids); i++ {
		for _, id := range children[ids[i]] {
			if !seen[id] {
				ids = append(ids, id)
				seen[id] = true
			}
		}
	}
	slices.Sort(ids)
	return ids
}
