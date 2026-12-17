package cjnode

import (
	"context"
	"fmt"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/cj"
)

// cj_content status states (v11 CjContentService::STATUS_*): 1=待取正文
// (pending content) → 2=待发布 (pending publish) → 3=已发布 (published).
const (
	StatusPendingContent = 1
	StatusPendingPublish = 2
	StatusPublished      = 3
)

// Content bounds mirrored from v11 CjContentService.
const (
	// maxContentBatch is MAX_CONTENT_BATCH: startContentFetch caps the batch.
	maxContentBatch = 2000
	// maxPublishIDs is MAX_PUBLISH_IDS: startPublish caps the id list.
	maxPublishIDs = 500
	// publishAllBatch is PUBLISH_ALL_BATCH: startPublishAll's cursor page size.
	publishAllBatch = 100
	// allRunContentLimit is ALL_RUN_CONTENT_LIMIT (the chained stage=all
	// content-fetch limit).
	allRunContentLimit = 20
)

// ContentRow is a cj_content row (the stored representation). Data is the
// serialized extracted-field map (title/type/content/custom); it stays as a Go
// map here and the GORM adapter owns JSON encoding.
type ContentRow struct {
	ID        int64
	NodeID    int64
	Status    int
	URL       string
	Title     string
	Data      map[string]any
	CreatedAt string
}

// ContentSummary is the admin-facing cj_content list projection (v11
// formatSummary): the status is mapped to its label.
type ContentSummary struct {
	ID        int64
	NodeID    int64
	Status    string
	URL       string
	Title     string
	CreatedAt string
}

// ContentPage is a paginated content list result.
type ContentPage struct {
	Items []ContentSummary
	Total int64
}

// Queue is the injected CJ job queue. It mirrors the three v11
// think-queue pushes the service performs: `cj.url` (UrlJob), `cj.content`
// (ContentJob) and `cj.publish` (PublishJob). This slice only decides whether
// and with what payload to dispatch; the queue adapter performs the actual
// enqueue, and the later job slices perform the network fetching.
type Queue interface {
	// PushURL enqueues one list-page fetch (v11 cj.url UrlJob payload
	// {node_id, list_url}).
	PushURL(nodeID int64, listURL string)
	// PushContent enqueues one content fetch (v11 cj.content ContentJob
	// payload {content_id, auto_publish}).
	PushContent(contentID int64, autoPublish bool)
	// PushPublish enqueues one publish (v11 cj.publish PublishJob payload
	// {content_id}).
	PushPublish(contentID int64)
}

// ContentStore is the persistence boundary for the cj_content and cj_history
// tables. A GORM adapter implements it in production; MemoryStore backs tests
// and local dev. The three conditional operations — InsertURLIfNew,
// AdvanceContent, CompleteContent — must each be implemented as a single
// atomic operation guarded by the stated condition, because that guard is what
// makes think-queue at-least-once re-delivery idempotent:
//
//   - InsertURLIfNew is the v11 `INSERT IGNORE INTO cj_history` + cj_content
//     insert pair: the md5(url) history slot is claimed first, and only a
//     genuinely new URL writes a cj_content row;
//   - AdvanceContent is `UPDATE cj_content SET data=?, status=2 WHERE id=?
//     AND status=1` (1→2);
//   - CompleteContent is `UPDATE cj_content SET status=3 WHERE id=? AND
//     status=2` (2→3).
type ContentStore interface {
	// FindNode returns the node owning the operation or ErrNotFound (v11
	// findNodeOrFail). Shared with the node store.
	FindNode(ctx context.Context, nodeID int64) (*Node, error)
	// ListContentIDs returns up to limit cj_content ids for nodeID with the
	// given status, ascending by id (v11 startContentFetch's select).
	ListContentIDs(ctx context.Context, nodeID int64, status, limit int) ([]int64, error)
	// ListContentIDsIn returns, ascending by id, the ids in the ids set that
	// belong to nodeID and are in the given status (v11 startPublish's
	// whereIn select). Non-matching ids are silently dropped.
	ListContentIDsIn(ctx context.Context, nodeID int64, status int, ids []int64) ([]int64, error)
	// ListContentIDsAfter returns up to limit cj_content ids for nodeID with
	// the given status and id > afterID, ascending by id (v11 startPublishAll's
	// cursor select).
	ListContentIDsAfter(ctx context.Context, nodeID int64, status int, afterID int64, limit int) ([]int64, error)
	// InsertURLIfNew claims the md5(url) cj_history slot and, only when it is
	// new, inserts a cj_content row (status=1). It returns whether a row was
	// inserted (false means the URL was already fingerprinted).
	InsertURLIfNew(ctx context.Context, nodeID int64, url, title string) (bool, error)
	// AdvanceContent performs the status 1→2 conditional update and returns
	// whether it applied (false means the row was absent or already advanced).
	AdvanceContent(ctx context.Context, contentID int64, data map[string]any) (bool, error)
	// CompleteContent performs the status 2→3 conditional update and returns
	// whether it applied.
	CompleteContent(ctx context.Context, contentID int64) (bool, error)
	// ListContent returns cj_content rows for nodeID (optionally filtered by
	// status), newest-first, page is 1-based, with the total count.
	ListContent(ctx context.Context, nodeID int64, status *int, page, perPage int) ([]ContentRow, int64, error)
	// FindContent returns one cj_content row or ErrNotFound.
	FindContent(ctx context.Context, id int64) (*ContentRow, error)
	// DeleteContent deletes cj_content rows for nodeID — all rows when all is
	// true, otherwise only the ids that belong to nodeID — and cascades their
	// cj_history fingerprints. It returns the number of rows deleted.
	DeleteContent(ctx context.Context, nodeID int64, ids []int64, all bool) (int, error)
}

// ContentService implements the D10 CJ three-stage dispatch and the job-core
// persistence operations the stages rely on.
type ContentService struct {
	store ContentStore
	queue Queue
}

// NewContentService returns a ContentService backed by store, dispatching jobs
// through queue. queue may be nil (queue not wired yet): dispatch methods then
// still validate and select but enqueue nothing.
func NewContentService(store ContentStore, queue Queue) *ContentService {
	return &ContentService{store: store, queue: queue}
}

// StartURLFetch mirrors v11 CjContentService::startUrlFetch: read the node,
// build the full list-page URL set (reusing cj.BuildListPageURLs — one job per
// list page), and dispatch one cj.url job per URL. It returns the number of
// dispatched jobs. A missing node is ErrNotFound.
func (s *ContentService) StartURLFetch(ctx context.Context, nodeID int64) (int, error) {
	node, err := s.store.FindNode(ctx, nodeID)
	if err != nil {
		return 0, err
	}
	urls := buildListPageURLs(node)
	for _, u := range urls {
		if s.queue != nil {
			s.queue.PushURL(nodeID, u)
		}
	}
	return len(urls), nil
}

// StartContentFetch mirrors v11 CjContentService::startContentFetch: read the
// node, select up to limit status=1 (pending content) rows (nil limit means
// uncapped → maxContentBatch), and dispatch one cj.content job per id. When
// autoPublish is true the payload carries the chain marker (the later ContentJob
// chains into startPublish). It returns the number of dispatched jobs.
func (s *ContentService) StartContentFetch(ctx context.Context, nodeID int64, limit *int, autoPublish bool) (int, error) {
	if _, err := s.store.FindNode(ctx, nodeID); err != nil {
		return 0, err
	}
	perBatch := maxContentBatch
	if limit != nil && *limit < maxContentBatch {
		perBatch = *limit
	}
	ids, err := s.store.ListContentIDs(ctx, nodeID, StatusPendingContent, perBatch)
	if err != nil {
		return 0, err
	}
	for _, id := range ids {
		if s.queue != nil {
			s.queue.PushContent(id, autoPublish)
		}
	}
	return len(ids), nil
}

// StartPublish mirrors v11 CjContentService::startPublish: read the node,
// validate the id list (non-empty, at most maxPublishIDs, positive integers),
// select only the ids that belong to nodeID and are in status=2 (pending
// publish), and dispatch one cj.publish job per matched id. Ids that do not
// exist / belong to another node / are not pending-publish are silently
// ignored (batch-selection semantics: a concurrently-finished row must not fail
// the whole batch). It returns the number of dispatched jobs.
func (s *ContentService) StartPublish(ctx context.Context, nodeID int64, ids []int64) (int, error) {
	if _, err := s.store.FindNode(ctx, nodeID); err != nil {
		return 0, err
	}
	if len(ids) == 0 || len(ids) > maxPublishIDs {
		return 0, fmt.Errorf("%w: publish ids must be non-empty and at most %d", ErrValidation, maxPublishIDs)
	}
	for _, id := range ids {
		if id <= 0 {
			return 0, fmt.Errorf("%w: publish ids must be positive integers", ErrValidation)
		}
	}
	matched, err := s.store.ListContentIDsIn(ctx, nodeID, StatusPendingPublish, ids)
	if err != nil {
		return 0, err
	}
	for _, id := range matched {
		if s.queue != nil {
			s.queue.PushPublish(id)
		}
	}
	return len(matched), nil
}

// StartPublishAll mirrors v11 CjContentService::startPublishAll: cursor-paginate
// the node's status=2 rows (ascending id, page size publishAllBatch) and
// dispatch a cj.publish job per id until none remain. It returns the number of
// dispatched jobs.
func (s *ContentService) StartPublishAll(ctx context.Context, nodeID int64) (int, error) {
	if _, err := s.store.FindNode(ctx, nodeID); err != nil {
		return 0, err
	}
	queued := 0
	lastID := int64(0)
	for {
		ids, err := s.store.ListContentIDsAfter(ctx, nodeID, StatusPendingPublish, lastID, publishAllBatch)
		if err != nil {
			return queued, err
		}
		if len(ids) == 0 {
			return queued, nil
		}
		for _, id := range ids {
			if s.queue != nil {
				s.queue.PushPublish(id)
			}
			queued++
			lastID = id
		}
	}
}

// IngestURL is the stage-one job-core (v11 UrlJob::handle's dedupe+insert):
// skip empty url/title, then atomically claim the md5(url) cj_history slot and
// insert a status=1 cj_content row only when the URL is genuinely new. It
// returns whether a row was inserted — false means the fingerprint was already
// present and no duplicate cj_content row was written.
func (s *ContentService) IngestURL(ctx context.Context, nodeID int64, url, title string) (bool, error) {
	if url == "" || title == "" {
		return false, nil
	}
	return s.store.InsertURLIfNew(ctx, nodeID, url, title)
}

// AdvanceContent is the stage-two job-core (v11 ContentJob's conditional
// update): move a content row from status 1 to 2 and store the extracted data.
// It returns whether the update applied (false when the row was absent or not
// in status=1 — a re-delivered or concurrently-finished row is a no-op).
func (s *ContentService) AdvanceContent(ctx context.Context, contentID int64, data map[string]any) (bool, error) {
	return s.store.AdvanceContent(ctx, contentID, data)
}

// CompleteContent is the stage-three job-core (v11 PublishJob's conditional
// update): move a content row from status 2 to 3 after the ingest write
// succeeded. It returns whether the update applied.
func (s *ContentService) CompleteContent(ctx context.Context, contentID int64) (bool, error) {
	return s.store.CompleteContent(ctx, contentID)
}

// ListContent mirrors v11 CjContentService::list: the node's content rows,
// optionally filtered by status, newest-first, paginated, with status labels.
func (s *ContentService) ListContent(ctx context.Context, nodeID int64, status *int, page, perPage int) (*ContentPage, error) {
	if _, err := s.store.FindNode(ctx, nodeID); err != nil {
		return nil, err
	}
	rows, total, err := s.store.ListContent(ctx, nodeID, status, page, perPage)
	if err != nil {
		return nil, err
	}
	items := make([]ContentSummary, 0, len(rows))
	for i := range rows {
		items = append(items, ContentSummary{
			ID:        rows[i].ID,
			NodeID:    rows[i].NodeID,
			Status:    statusLabel(rows[i].Status),
			URL:       rows[i].URL,
			Title:     rows[i].Title,
			CreatedAt: rows[i].CreatedAt,
		})
	}
	return &ContentPage{Items: items, Total: total}, nil
}

// ShowContent mirrors v11 CjContentService::show: one content row with its data
// decoded, or ErrNotFound.
func (s *ContentService) ShowContent(ctx context.Context, id int64) (*ContentRow, error) {
	return s.store.FindContent(ctx, id)
}

// DeleteContent mirrors v11 CjContentService::delete: delete the node's content
// rows — all when all is true, otherwise only the given ids that belong to the
// node — and cascade their cj_history fingerprints (so the freed URLs can be
// re-collected). It returns the number of rows deleted.
func (s *ContentService) DeleteContent(ctx context.Context, nodeID int64, ids []int64, all bool) (int, error) {
	if _, err := s.store.FindNode(ctx, nodeID); err != nil {
		return 0, err
	}
	return s.store.DeleteContent(ctx, nodeID, ids, all)
}

// statusLabel maps a cj_content status to its v11 label.
func statusLabel(status int) string {
	switch status {
	case StatusPendingContent:
		return "pending_content"
	case StatusPendingPublish:
		return "pending_publish"
	case StatusPublished:
		return "published"
	default:
		return "unknown"
	}
}

// buildListPageURLs reuses the pure cj slice to fan out the node's list-page
// URL set (the startUrlFetch job set).
func buildListPageURLs(node *Node) []string {
	return cj.BuildListPageURLs(cj.ListPageConfig{
		SourceType:    cj.SourceType(node.SourceType),
		URLPage:       node.URLPage,
		PagesizeStart: node.PagesizeStart,
		PagesizeEnd:   node.PagesizeEnd,
		ParNum:        node.ParNum,
	})
}
