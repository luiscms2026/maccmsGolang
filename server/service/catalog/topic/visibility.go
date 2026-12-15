package topic

import (
	"sort"
	"time"
)

// TypeRow is the minimal taxonomy row needed to derive the disabled-type set.
type TypeRow struct {
	ID     int16 // type.id (smallint)
	Parent int16 // type.pid (smallint)
	Status int8  // type.status (tinyint): 1=enabled
}

// DisabledTypeIDs returns the ascending ids of taxonomy types that hide their
// content on the front end, mirroring v11
// TypeVisibilityService::disabledTypeIds() (issue #1700): every type whose own
// status != 1, plus every type whose immediate parent has status != 1. This is
// exactly v11's single-level propagation — a disabled grandparent does not hide
// a grandchild whose own parent is enabled — reproduced as-is rather than
// "fixed".
func DisabledTypeIDs(types []TypeRow) []int16 {
	directly := make(map[int16]struct{})
	for _, t := range types {
		if t.Status != 1 {
			directly[t.ID] = struct{}{}
		}
	}

	seen := make(map[int16]struct{}, len(directly))
	for id := range directly {
		seen[id] = struct{}{}
	}
	for _, t := range types {
		if _, ok := directly[t.Parent]; ok {
			seen[t.ID] = struct{}{}
		}
	}

	ids := make([]int16, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	return ids
}

// ContentRow is the minimal content row (vod/art) needed for visibility and
// display in the related-content list.
type ContentRow struct {
	Mid        int8
	ID         int32
	Status     int8
	TypeID     int16
	RecycledAt *time.Time // non-nil when recycled_at is set
	Name       string
	En         string
	Pic        string
	Hits       int32
	UpdatedAt  time.Time
}

// IsContentVisible reports whether a content row is visible given the disabled
// type-id set: status=1, not recycled, and not under a disabled type.
func IsContentVisible(c ContentRow, disabled map[int16]struct{}) bool {
	if c.Status != 1 || c.RecycledAt != nil {
		return false
	}
	_, ok := disabled[c.TypeID]
	return !ok
}
