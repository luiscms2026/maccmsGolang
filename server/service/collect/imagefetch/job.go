package imagefetch

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/images"
)

// fieldPic is the content field a collect.image job updates. The dispatcher
// (images.Dispatcher) hardcodes Field: "pic", so this package mirrors that
// single field rather than generalising to arbitrary columns.
const fieldPic = "pic"

// tableByMid mirrors v11 ImageJob::TABLE_BY_MID: the content table whose pic
// field a collect.image job updates for a given content mid.
var tableByMid = map[int]string{
	images.MIDVod:     "vod",
	images.MIDArt:     "art",
	images.MIDManga:   "manga",
	images.MIDActor:   "actor",
	images.MIDRole:    "role",
	images.MIDWebsite: "website",
}

// ContentStore is the content-table boundary for the conditional pic write-back
// (v11 `Db::name($table)->where('id',$id)->where($field,$url)->update(...)`).
// It rewrites pic from→to on row id, reporting whether the field still held
// from (false = the row is missing or the pic was changed concurrently — e.g.
// already localised — and must never be overwritten). A GORM adapter implements
// it in production; MemoryContentStore backs tests.
type ContentStore interface {
	UpdatePic(ctx context.Context, table string, id int64, from, to string) (bool, error)
}

// ImageJob is the collect.image queue worker (v11 ImageJob::fire): fetch the
// cover, then conditionally switch the content row's pic field from the remote
// URL to the stored object key. A fetch failure records the image_sync_failure
// ledger and leaves pic untouched (no #err marker, no half write); a success
// clears the ledger. An unknown mid is a no-op (the job is dropped), matching
// v11's table-lookup guard.
type ImageJob struct {
	fetcher  *RemoteImageFetcher
	recorder *ImageSyncFailureRecorder
	content  ContentStore
}

// NewImageJob returns an ImageJob over the given fetcher, recorder and content
// store.
func NewImageJob(fetcher *RemoteImageFetcher, recorder *ImageSyncFailureRecorder, content ContentStore) *ImageJob {
	return &ImageJob{fetcher: fetcher, recorder: recorder, content: content}
}

// Run processes one collect.image job. It mirrors v11 ImageJob::fire, which
// always acknowledges (deletes) the job — even on failure, because the failure
// is already recorded and the remote URL is deliberately left in place for a
// later re-dispatch. handled reports whether the job was recognised (mid known
// and id positive); an unrecognised job is dropped without side effects.
func (j *ImageJob) Run(ctx context.Context, data images.ImageJobData) (handled bool) {
	table, ok := tableByMid[data.Mid]
	if !ok {
		return false
	}
	if data.ID <= 0 {
		return true
	}

	path, err := j.fetcher.Fetch(ctx, data.URL, data.Mid, int64(data.ID))
	if err != nil {
		_ = j.recorder.RecordFailure(ctx, data.Mid, int64(data.ID), fieldPic, data.URL, classifyReason(err))
		return true
	}

	// Conditional write-back: only when the field still equals the original
	// remote URL, so a concurrent admin edit or an already-localised cover is
	// never overwritten. The result is deliberately ignored — a concurrent
	// edit is a normal avoidance, not a failure (v11 discards update()'s
	// affected count the same way).
	_, _ = j.content.UpdatePic(ctx, table, int64(data.ID), data.URL, path)
	_ = j.recorder.ClearFailure(ctx, data.Mid, int64(data.ID), fieldPic)
	return true
}
