package meiliadmin

import (
	"context"
	"regexp"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/meilisync"
)

// listIndexesLimit is the ListIndexes limit for orphan detection (v11
// MeiliClient::listIndexes default 100 — this site only ever produces a handful
// of indices, one per config.lang.default value).
const listIndexesLimit = 100

// DeleteOrphansResult reports which uids were deleted and which were skipped
// with a reason (v11 MeiliOrphanIndexService::deleteOrphans).
type DeleteOrphansResult struct {
	Deleted []string
	Skipped []SkippedOrphan
}

// SkippedOrphan is one uid that was not deleted, with the reason
// (current_index / not_found / not_orphan).
type SkippedOrphan struct {
	UID    string
	Reason string
}

// OrphanIndexService detects and deletes indices in the site's own naming
// family `{index_prefix}_content_*` that are not the current active index
// (v11 MeiliOrphanIndexService). It reuses meilisync.MeiliIndexNaming so the
// candidate family and the active uid share the same cleaning rules, and it
// never deletes the current active index.
type OrphanIndexService struct {
	naming *meilisync.MeiliIndexNaming
	client Client
}

// NewOrphanIndexService returns an OrphanIndexService backed by naming/client.
func NewOrphanIndexService(naming *meilisync.MeiliIndexNaming, client Client) *OrphanIndexService {
	return &OrphanIndexService{naming: naming, client: client}
}

// ListOrphans returns the indices that exist on the instance, belong to the
// site's naming family and are not the current active index.
func (o *OrphanIndexService) ListOrphans(ctx context.Context) ([]Index, error) {
	indexes, err := o.client.ListIndexes(ctx, listIndexesLimit)
	if err != nil {
		return nil, err
	}
	current := o.naming.ContentIndexUid()

	out := make([]Index, 0, len(indexes))
	for _, idx := range indexes {
		if idx.UID == "" || idx.UID == current || !o.isOrphanCandidate(idx.UID) {
			continue
		}
		out = append(out, idx)
	}
	return out, nil
}

// CountOrphans returns the number of orphan indices (v11 countOrphans).
func (o *OrphanIndexService) CountOrphans(ctx context.Context) (int, error) {
	orphans, err := o.ListOrphans(ctx)
	if err != nil {
		return 0, err
	}
	return len(orphans), nil
}

// DeleteOrphans deletes only the uids that are still present AND still orphans;
// everything else (the active index, a uid outside the naming family, or an
// already-gone uid) is recorded in Skipped and never treated as an error
// (v11 MeiliOrphanIndexService::deleteOrphans).
func (o *OrphanIndexService) DeleteOrphans(ctx context.Context, uids []string) (DeleteOrphansResult, error) {
	orphans, err := o.ListOrphans(ctx)
	if err != nil {
		return DeleteOrphansResult{}, err
	}
	existing := make(map[string]Index, len(orphans))
	for _, idx := range orphans {
		existing[idx.UID] = idx
	}
	current := o.naming.ContentIndexUid()

	var result DeleteOrphansResult
	for _, uid := range uids {
		if uid == current {
			result.Skipped = append(result.Skipped, SkippedOrphan{UID: uid, Reason: "current_index"})
			continue
		}
		if _, ok := existing[uid]; !ok {
			reason := "not_orphan"
			if o.isOrphanCandidate(uid) {
				reason = "not_found"
			}
			result.Skipped = append(result.Skipped, SkippedOrphan{UID: uid, Reason: reason})
			continue
		}
		if err := o.client.DeleteIndex(ctx, uid); err != nil {
			return DeleteOrphansResult{}, err
		}
		result.Deleted = append(result.Deleted, uid)
	}
	return result, nil
}

// orphanCandidateRe matches `content_[a-z0-9_-]+`, the family-name tail.
var orphanCandidateRe = regexp.MustCompile(`^content_[a-z0-9_-]+$`)

// isOrphanCandidate reports whether uid belongs to the site's index naming
// family `{sanitize(index_prefix)}_content_*` (prefix empty → `content_*`),
// mirroring v11 MeiliOrphanIndexService::isOrphanCandidate. The prefix has
// already been cleaned by MeiliIndexNaming::SanitizedPrefix, so it is quoted
// verbatim to keep regex special characters out of the match.
func (o *OrphanIndexService) isOrphanCandidate(uid string) bool {
	prefix := o.naming.SanitizedPrefix()
	if prefix == "" {
		return orphanCandidateRe.MatchString(uid)
	}
	re := regexp.MustCompile("^" + regexp.QuoteMeta(prefix) + `_content_[a-z0-9_-]+$`)
	return re.MatchString(uid)
}
