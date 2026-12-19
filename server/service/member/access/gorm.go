package access

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/groups"
	"gorm.io/gorm"
)

// GormDefinitions is the production Definitions adapter over the v11
// `user_group` table (status/type_rules/popedom), backing the content-gate
// decision in Service.IsAllowed. It reuses groups.GormStore.GroupDefinitions —
// the single place that reads and parses the `user_group` definition columns —
// and adapts the storage-side shapes (groups.RuleKey / groups.GroupDefinition)
// into this package's decision shapes (Key / Group).
//
// The conversion lives here, not in the groups package, because groups cannot
// import access (access's own test imports groups, which would form an import
// cycle). This adapter therefore sits at the access boundary and is the wiring
// point the integrator uses when constructing the content-gate Service over a
// real database: New(defs, groups.New(groupsStore)).
type GormDefinitions struct {
	store *groups.GormStore
}

// NewGormDefinitions returns a GormDefinitions backed by db.
func NewGormDefinitions(db *gorm.DB) *GormDefinitions {
	return &GormDefinitions{store: groups.NewGormStore(db)}
}

var _ Definitions = (*GormDefinitions)(nil)

// Get implements Definitions: it returns the requested `user_group` definition
// rows (status/type_rules/popedom) keyed by id. Ids with no row are simply
// absent from the result (mirroring v11 groupDefinitions() keyed by id, and
// the MemoryDefinitions contract); a NULL/empty type_rules or popedom folds to
// no rules / no grants (fail-closed).
func (g *GormDefinitions) Get(ctx context.Context, ids []uint16) (map[uint16]Group, error) {
	defs, err := g.store.GroupDefinitions(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[uint16]Group, len(defs))
	for id, d := range defs {
		out[id] = toGroup(d)
	}
	return out, nil
}

// toGroup adapts a storage-side groups.GroupDefinition into this package's
// decision Group shape (Key/Rules/Popedom). Popedom column maps are copied so
// the returned Group never aliases the freshly-parsed source map.
func toGroup(d groups.GroupDefinition) Group {
	g := Group{ID: d.ID, Status: d.Status}
	if len(d.Rules) > 0 {
		g.Rules = make([]Key, 0, len(d.Rules))
		for _, r := range d.Rules {
			if r.Wildcard {
				g.Rules = append(g.Rules, WildcardKey)
			} else {
				g.Rules = append(g.Rules, TypeKey(r.TypeID))
			}
		}
	}
	if len(d.Popedom) > 0 {
		g.Popedom = make(map[Key]map[int]bool, len(d.Popedom))
		for k, cols := range d.Popedom {
			key := WildcardKey
			if !k.Wildcard {
				key = TypeKey(k.TypeID)
			}
			cm := make(map[int]bool, len(cols))
			for c, v := range cols {
				cm[c] = v
			}
			g.Popedom[key] = cm
		}
	}
	return g
}
