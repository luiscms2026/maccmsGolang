// Package topic implements the D03 topic related-content slice: resolving a
// topic's content_relation rows (src_mid=MID) to visible related content while
// preserving relation order (sort ascending, id tiebreak) and dropping
// invisible targets.
//
// The package is self-contained and side-effect free. Persistence is expressed
// through the Repository interface (see service.go) so the integrator can plug
// the vod/art/type/content_relation tables without editing this package; until
// then tests run against a synthetic in-memory repository. No database, network
// or real content is touched.
//
// Out of scope here and left to the integrator: the fuzzy tag-match merge, the
// result pagination, and the cache/i18n layers that wrap this slice in the full
// topic detail path (see v11 TopicPublicService::relatedContent()).
package topic

import (
	"sort"
	"time"
)

// Module ids used by content_relation/content_tag, mirroring v11
// TopicService::MID and TopicService::ALLOWED_DST_MID. MID is the topic module
// id; MIDVod/MIDArt are the related-content target modules.
const (
	MID    = 3
	MIDVod = 1
	MIDArt = 2
)

// Relation is a single content_relation row owned by a topic. Name-based
// relations (v10 `dst_name`, stored as dst_id=0) are intentionally not
// represented as a separate field: the public related-content path only
// resolves dst_id>0 targets, and such rows are dropped by ExactRelated because
// no visible content has id 0.
type Relation struct {
	// ID is the content_relation primary key (bigint) and the stable tiebreak
	// for equal Sort values.
	ID int64
	// DstMid is the target module (1=vod, 2=art).
	DstMid int8
	// DstID is the target content id in the DstMid table.
	DstID int32
	// Sort is the 0-based position assigned on write (smallint).
	Sort int16
}

// RelatedItem is the minimal public field set for one related-content entry,
// mirroring v11 TopicPublicService::formatRelatedItem(). It is a lightweight
// cross-module reference; each item's full data is served by its own module.
type RelatedItem struct {
	Mid       int8
	ID        int32
	Name      string
	En        string
	Pic       string
	Hits      int32
	UpdatedAt time.Time
}

// SortRelations orders relations by Sort ascending with an ID tiebreak,
// matching v11 ContentRelationService::read() (ORDER BY sort ASC, id ASC). It
// sorts in place and is stable.
func SortRelations(rels []Relation) {
	sort.SliceStable(rels, func(i, j int) bool {
		if rels[i].Sort != rels[j].Sort {
			return rels[i].Sort < rels[j].Sort
		}
		return rels[i].ID < rels[j].ID
	})
}

// RelatedLookup resolves a target (mid, id) to its visible RelatedItem. ok is
// false when the target is missing or not visible, in which case ExactRelated
// drops that relation without disturbing the relative order of the rest.
type RelatedLookup func(mid int8, id int32) (RelatedItem, bool)

// ExactRelated returns a topic's related content in relation order, dropping
// relations whose target is not visible. It is pure: rels must already be
// ordered (see SortRelations) and lookup is the visibility boundary the
// adapter builds from the content tables plus the disabled-type set.
func ExactRelated(rels []Relation, lookup RelatedLookup) []RelatedItem {
	out := make([]RelatedItem, 0, len(rels))
	for _, r := range rels {
		if item, ok := lookup(r.DstMid, r.DstID); ok {
			out = append(out, item)
		}
	}
	return out
}
