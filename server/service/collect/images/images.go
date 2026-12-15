// Package images implements the D10 「图片更新策略」 slice for the collect
// domain: the decisions that govern whether, and when, an ingested content
// cover (pic) is asynchronously downloaded after collection.
//
// It owns exactly three rules from v11 and nothing else:
//
//  1. SyncPolicy.Enabled(syncPicOpt, mid) mirrors
//     CollectImageSyncPolicy::enabled() — sync_pic_opt=1 is always on, =2 is
//     always off, and 0 (follow the global) reads the per-type
//     collect.sync_pic_<type> flag for the content type.
//  2. PicReplaceable(new, old) mirrors CollectIngestService::picReplaceable()
//     (CollectIngestService.php:775) — a cover is only replaced when the new
//     value is non-empty, the old value is still remote (empty or
//     http-prefixed), and either the values differ or the old value carries
//     the #err failure marker.
//  3. Dispatcher.Dispatch / DispatchIngestResult mirror
//     CollectImageDispatcher::dispatch / dispatchIngestResult
//     (CollectImageDispatcher.php:25,52) — whether to enqueue the
//     collect.image download job for a remote http(s) cover.
//
// It is pure and self-contained: the collect config and the job queue are
// injected through small interfaces, so a later adapter can wire ConfigService
// and the real queue driver without touching this package. The download
// execution itself (RemoteImageFetcher, ImageJob, ImageSyncFailureRecorder)
// is out of this slice — it needs real HTTP, object storage and DB and belongs
// to the integration layer.
package images

import "strings"

// Content type identifiers, mirroring v11 CollectIngestService MID_* constants.
const (
	MIDVod     = 1
	MIDArt     = 2
	MIDActor   = 8
	MIDRole    = 9
	MIDWebsite = 11
	MIDManga   = 12
)

// Ingest outcomes, mirroring v11 CollectIngestService OUTCOME_* constants.
// Dispatcher.DispatchIngestResult only dispatches for inserted/updated.
const (
	OutcomeInserted = "inserted"
	OutcomeUpdated  = "updated"
)

// PicReplaceable mirrors v11 CollectIngestService::picReplaceable(): the
// cover-update condition used by the ingest update plan (letter "j" for vod,
// "d" for art). It reports whether the incoming new cover may replace the
// existing old cover:
//
//   - an empty new value never replaces (v10 would clear the cover — a bug);
//   - a non-empty old value that is not http-prefixed is already localised and
//     is not overwritten;
//   - otherwise the cover is replaceable when the values differ, or when the
//     old value carries the #err failure marker (retry a previously failed
//     download).
func PicReplaceable(newPic, oldPic string) bool {
	if newPic == "" {
		return false
	}
	if oldPic != "" && !strings.HasPrefix(oldPic, "http") {
		return false
	}
	return newPic != oldPic || strings.Contains(oldPic, "#err")
}

// isHTTPURL mirrors v11 `preg_match('#^https?://#i', $picUrl)`: a
// case-insensitive "http://" or "https://" prefix.
func isHTTPURL(s string) bool {
	lower := strings.ToLower(s)
	return strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://")
}

// syncType maps a content mid to the collect-scope sync_pic_<type> config key
// (v11 CollectImageSyncPolicy::TYPES). The second result is false for a mid
// this policy does not know, which makes Enabled return false under the
// "follow global" branch.
func syncType(mid int) (string, bool) {
	switch mid {
	case MIDVod:
		return "sync_pic_vod", true
	case MIDArt:
		return "sync_pic_art", true
	case MIDManga:
		return "sync_pic_manga", true
	case MIDActor:
		return "sync_pic_actor", true
	case MIDRole:
		return "sync_pic_role", true
	case MIDWebsite:
		return "sync_pic_website", true
	default:
		return "", false
	}
}

// Config reads the collect scope's sync_pic_<type> boolean flags (v11
// ConfigService::get('collect')['sync_pic_<type>'] ?? false). It is injected so
// the policy stays free of any concrete config-store dependency.
type Config interface {
	// Bool returns the configured bool for a collect-scope key (e.g.
	// "sync_pic_vod"), defaulting to false when the key is absent.
	Bool(key string) bool
}

// SyncPolicy mirrors v11 CollectImageSyncPolicy: it decides whether an ingested
// content cover should be downloaded based on the per-run sync_pic_opt override
// and, when that override is 0 (follow the global), the per-type global flag.
type SyncPolicy struct {
	cfg Config
}

// NewSyncPolicy builds a SyncPolicy reading the global sync_pic_<type> flags
// through cfg. cfg may be nil; a nil config makes the "follow global" branch
// always return false (nothing is downloaded unless the run forces it on).
func NewSyncPolicy(cfg Config) *SyncPolicy {
	return &SyncPolicy{cfg: cfg}
}

// Enabled mirrors v11 CollectImageSyncPolicy::enabled():
//
//   - syncPicOpt == 1 -> true (always download);
//   - syncPicOpt == 2 -> false (never download);
//   - any other value (0 = follow the global) -> the configured
//     collect.sync_pic_<type> flag for mid's type, defaulting to false.
//
// An unknown mid is false under the follow-global branch (v11's isset() guard).
func (p *SyncPolicy) Enabled(syncPicOpt, mid int) bool {
	switch syncPicOpt {
	case 1:
		return true
	case 2:
		return false
	default:
		key, ok := syncType(mid)
		if !ok || p.cfg == nil {
			return false
		}
		return p.cfg.Bool(key)
	}
}

// ImageJobData is the payload pushed to the collect.image queue, mirroring the
// v11 ImageJobData shape {mid, id, field, url}. The JSON tags keep the
// marshalled keys identical to the PHP array keys that v11 ImageJob::fire reads
// ($data['mid'], $data['id'], $data['field'], $data['url']), so a JSON-encoding
// queue adapter can marshal this struct directly without a separate mapping.
type ImageJobData struct {
	Mid   int    `json:"mid"`
	ID    int    `json:"id"`
	Field string `json:"field"`
	URL   string `json:"url"`
}

// Queue is the injected image-job queue. It mirrors the single v11 call
// `Queue::push(ImageJob::class, $data, 'collect.image')`. This slice only
// decides whether and with what payload to dispatch; the queue adapter performs
// the actual enqueue.
type Queue interface {
	PushImage(data ImageJobData)
}

// IngestResult is the subset of v11 CollectIngestService::ingestItem()'s return
// value that the dispatcher consumes: {outcome, id, mid, pic_url}. Message is
// carried for shape compatibility but is not read here. Pointer fields mirror
// PHP null: a nil pointer means the field is absent and blocks dispatch.
type IngestResult struct {
	Outcome string
	ID      *int
	Mid     *int
	PicURL  *string
	Message *string
}

// Dispatcher mirrors v11 CollectImageDispatcher: it decides whether an ingested
// cover should be enqueued for asynchronous download, and enqueues it.
type Dispatcher struct {
	policy *SyncPolicy
	queue  Queue
}

// NewDispatcher builds a Dispatcher that consults policy and enqueues through
// queue. queue may be nil (download queue not wired yet), in which case
// Dispatch never enqueues and returns false after the decision gates pass.
func NewDispatcher(policy *SyncPolicy, queue Queue) *Dispatcher {
	return &Dispatcher{policy: policy, queue: queue}
}

// Dispatch mirrors v11 CollectImageDispatcher::dispatch(): it returns true and
// enqueues one collect.image job when id > 0, the policy enables downloading
// for (syncPicOpt, mid), and picURL is a remote http(s) URL. The job field is
// always "pic". A nil queue short-circuits to false (nothing enqueued).
func (d *Dispatcher) Dispatch(syncPicOpt, mid, id int, picURL string) bool {
	if id <= 0 || !d.policy.Enabled(syncPicOpt, mid) {
		return false
	}
	if !isHTTPURL(picURL) {
		return false
	}
	if d.queue == nil {
		return false
	}
	d.queue.PushImage(ImageJobData{Mid: mid, ID: id, Field: "pic", URL: picURL})
	return true
}

// DispatchIngestResult mirrors v11 CollectImageDispatcher::dispatchIngestResult():
// it only dispatches for an inserted/updated outcome whose id, mid and pic_url
// are all present (non-nil), delegating to Dispatch.
func (d *Dispatcher) DispatchIngestResult(syncPicOpt int, result IngestResult) bool {
	if result.Outcome != OutcomeInserted && result.Outcome != OutcomeUpdated {
		return false
	}
	if result.PicURL == nil || result.ID == nil || result.Mid == nil {
		return false
	}
	return d.Dispatch(syncPicOpt, *result.Mid, *result.ID, *result.PicURL)
}
