package topic

import "context"

// Repository is the persistence boundary for topic related content. The
// integrator implements it against the vod/art/type/content_relation tables;
// tests use an in-memory implementation.
type Repository interface {
	// Relations returns the topic's content_relation rows. Ordering is not
	// required: Service sorts them (SortRelations) so ordering stays a service
	// concern.
	Relations(ctx context.Context, topicID int32) ([]Relation, error)
	// DisabledTypeIDs returns the ascending ids of disabled taxonomy types.
	DisabledTypeIDs(ctx context.Context) ([]int16, error)
	// ContentByIDs returns the content rows for the given target module and
	// ids. It must return at most one row per id.
	ContentByIDs(ctx context.Context, mid int8, ids []int32) ([]ContentRow, error)
}

// Service implements the D03 topic related-content slice: ordered, visible
// related content.
type Service struct {
	repo Repository
}

// New returns a Service backed by repo.
func New(repo Repository) *Service {
	return &Service{repo: repo}
}

type contentKey struct {
	mid int8
	id  int32
}

// Related returns the topic's related content in relation order, dropping
// invisible targets (status != 1, recycled, or under a disabled type).
func (s *Service) Related(ctx context.Context, topicID int32) ([]RelatedItem, error) {
	rels, err := s.repo.Relations(ctx, topicID)
	if err != nil {
		return nil, err
	}
	SortRelations(rels)

	disabled, err := s.repo.DisabledTypeIDs(ctx)
	if err != nil {
		return nil, err
	}
	disabledSet := make(map[int16]struct{}, len(disabled))
	for _, id := range disabled {
		disabledSet[id] = struct{}{}
	}

	byMid := make(map[int8][]int32)
	for _, r := range rels {
		if r.DstMid == MIDVod || r.DstMid == MIDArt {
			byMid[r.DstMid] = append(byMid[r.DstMid], r.DstID)
		}
	}

	visible := make(map[contentKey]ContentRow)
	for mid, ids := range byMid {
		rows, err := s.repo.ContentByIDs(ctx, mid, uniqueIDs(ids))
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if IsContentVisible(row, disabledSet) {
				visible[contentKey{mid: row.Mid, id: row.ID}] = row
			}
		}
	}

	return ExactRelated(rels, func(mid int8, id int32) (RelatedItem, bool) {
		row, ok := visible[contentKey{mid: mid, id: id}]
		if !ok {
			return RelatedItem{}, false
		}
		return RelatedItem{
			Mid:       row.Mid,
			ID:        row.ID,
			Name:      row.Name,
			En:        row.En,
			Pic:       row.Pic,
			Hits:      row.Hits,
			UpdatedAt: row.UpdatedAt,
		}, true
	}), nil
}

// uniqueIDs returns ids with duplicates removed, preserving first-seen order.
func uniqueIDs(ids []int32) []int32 {
	seen := make(map[int32]struct{}, len(ids))
	out := make([]int32, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
