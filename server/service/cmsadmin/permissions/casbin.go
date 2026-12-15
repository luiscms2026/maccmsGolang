package permissions

import (
	"sort"

	"github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
)

// FromCasbinInfos converts GVA Casbin policy rows (as returned by
// system.CasbinServiceApp.GetPolicyPathByAuthorityId) into a permission Set.
// This is the single bridge between the GVA Casbin service and this package:
// no second store is introduced, the rows are the same `(path, method)` pairs
// the enforcer already holds.
func FromCasbinInfos(infos []request.CasbinInfo) *Set {
	s := NewSet()
	for _, info := range infos {
		s.Add(Action{Path: info.Path, Method: info.Method})
	}
	return s
}

// ToCasbinInfos converts a Set back into GVA Casbin policy rows in a
// deterministic order. The resulting slice is ready for
// system.CasbinServiceApp.UpdateCasbin (which deduplicates internally).
func (s *Set) ToCasbinInfos() []request.CasbinInfo {
	actions := s.Actions()
	out := make([]request.CasbinInfo, 0, len(actions))
	for _, a := range actions {
		out = append(out, request.CasbinInfo{Path: a.Path, Method: a.Method})
	}
	return out
}

// ToCasbinRules renders a Set as raw Casbin `[sub, obj, act]` rule rows for a
// given authority id, matching the gorm-adapter storage format (v0=sub,
// v1=path, v2=method). It is useful for tests that assert the exact policy
// rows a grant would produce.
func (s *Set) ToCasbinRules(authorityID string) [][]string {
	actions := s.Actions()
	rules := make([][]string, 0, len(actions))
	for _, a := range actions {
		rules = append(rules, []string{authorityID, a.Path, a.Method})
	}
	return rules
}

// SortedActions is a convenience wrapper for tests and callers that want the
// deterministic ordering without mutating the set.
func SortedActions(actions []Action) []Action {
	out := append([]Action(nil), actions...)
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Method < out[j].Method
	})
	return out
}
