package meiliadmin

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/meilisync"
)

// Reindex batch-size bounds (v11 MeiliReindexService).
const (
	DefaultBatchSize = 500
	MinBatchSize     = 1
	MaxBatchSize     = 5000
)

// ResolveBatchSize clamps a batch size to [MinBatchSize, MaxBatchSize]; values
// <= 0 use DefaultBatchSize (the "absent" default). The HTTP adapter owns the
// 422 on an explicit out-of-range value; this is the service-side defensive
// clamp.
func ResolveBatchSize(n int) int {
	if n < MinBatchSize {
		return DefaultBatchSize
	}
	if n > MaxBatchSize {
		return MaxBatchSize
	}
	return n
}

// ModuleResult is one module's reindex outcome (v11 MeiliReindexService's
// $modules entries): the table name, the visible-row count, the processed
// count, and the per-module failure flag/error (a per-batch push failure does
// not abort the whole reindex, it only ends that module early).
type ModuleResult struct {
	Table        string
	TotalVisible int
	Processed    int
	Failed       bool
	Error        string
}

// ReindexResult is the full-reindex outcome (v11 MeiliReindexService::run):
// the index uid, the interrupt flag (always false for the HTTP path), the total
// processed count, the elapsed milliseconds and the per-module breakdown.
type ReindexResult struct {
	IndexUID       string
	Interrupted    bool
	TotalProcessed int
	ElapsedMS      int64
	Modules        []ModuleResult
}

// ReindexService is the full reindex core (v11 MeiliReindexService), shared by
// the HTTP reindex endpoint (and, via the integrator, the CLI meili:reindex
// command). It ensures the index, pushes the settings, clears the index and
// then re-ingests the seven modules in batches.
type ReindexService struct {
	naming   *meilisync.MeiliIndexNaming
	client   Client
	mapper   *meilisync.MeiliDocumentMapper
	source   ContentSource
	settings meilisync.MeiliIndexSettings
}

// NewReindexService returns a ReindexService. A nil settings uses the zero
// value (v11 MeiliIndexSettings::toArray).
func NewReindexService(naming *meilisync.MeiliIndexNaming, client Client, mapper *meilisync.MeiliDocumentMapper, source ContentSource, settings meilisync.MeiliIndexSettings) *ReindexService {
	return &ReindexService{naming: naming, client: client, mapper: mapper, source: source, settings: settings}
}

// Run executes the full reindex. Init failures (ensureIndex / updateSettings /
// deleteAllDocuments) and row-enumeration/mapping failures abort and return the
// raw error (the Service translates them to 503 meili_unreachable); a
// per-module document-push failure marks that module failed and continues to
// the next module (v11 MeiliReindexService::run).
func (r *ReindexService) Run(ctx context.Context, batchSize int) (ReindexResult, error) {
	uid := r.naming.ContentIndexUid()
	batchSize = ResolveBatchSize(batchSize)

	if err := r.client.EnsureIndex(ctx, uid, "id"); err != nil {
		return ReindexResult{}, err
	}
	if _, err := r.client.UpdateSettings(ctx, uid, r.settings.ToArray()); err != nil {
		return ReindexResult{}, err
	}
	if err := r.client.DeleteAllDocuments(ctx, uid); err != nil {
		return ReindexResult{}, err
	}

	start := time.Now()
	result := ReindexResult{IndexUID: uid}

	for _, mid := range meilisync.AllMids() {
		table, _ := meilisync.TableForMid(mid)

		total, err := r.source.VisibleCount(ctx, mid)
		if err != nil {
			return result, err
		}

		processed, failed, errMsg, err := r.reindexTable(ctx, uid, mid, batchSize)
		if err != nil {
			return result, err
		}

		result.Modules = append(result.Modules, ModuleResult{
			Table:        table,
			TotalVisible: total,
			Processed:    processed,
			Failed:       failed,
			Error:        errMsg,
		})
		result.TotalProcessed += processed
	}

	result.ElapsedMS = time.Since(start).Milliseconds()
	return result, nil
}

// reindexTable walks one module's visible rows in id-ascending batches, maps
// each batch to Meili documents and pushes them. A row-enumeration or mapping
// failure aborts (returned as err); a push failure marks the module failed and
// ends it early (returned as failed/errMsg with err==nil).
func (r *ReindexService) reindexTable(ctx context.Context, uid string, mid int, batchSize int) (processed int, failed bool, errMsg string, err error) {
	lastID := 0
	for {
		rows, err := r.source.VisibleBatch(ctx, mid, lastID, batchSize)
		if err != nil {
			return processed, false, "", err
		}
		if len(rows) == 0 {
			break
		}

		docs := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			doc, err := r.mapper.Map(ctx, mid, row)
			if err != nil {
				return processed, false, "", err
			}
			docs = append(docs, doc)
		}

		if err := r.client.AddOrUpdateDocuments(ctx, uid, docs); err != nil {
			return processed, true, err.Error(), nil
		}

		processed += len(rows)
		lastID = rowID(rows[len(rows)-1])
	}
	return processed, false, "", nil
}

// rowID extracts the integer "id" column from a content row for key-set
// pagination (v11 `(int) end($rows)['id']`). It mirrors meilisync's defensive
// column reading: an absent/mis-typed id yields 0.
func rowID(row meilisync.Row) int {
	switch v := row["id"].(type) {
	case int:
		return v
	case int8:
		return int(v)
	case int16:
		return int(v)
	case int32:
		return int(v)
	case int64:
		return int(v)
	case uint:
		return int(v)
	case uint32:
		return int(v)
	case uint64:
		return int(v)
	case float32:
		return int(v)
	case float64:
		return int(v)
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(v))
		return n
	default:
		return 0
	}
}
