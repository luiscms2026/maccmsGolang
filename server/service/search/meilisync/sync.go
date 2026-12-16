package meilisync

import (
	"context"
	"strconv"
	"strings"
)

// RowReader fetches content rows by id from the master table for one module
// (v11 `Db::name($table)->whereIn('id', $ids)->master(true)->select()`). The
// integrator implements it against the seven content tables. Rows for ids that
// do not exist are simply absent; the service computes the missing set itself.
type RowReader interface {
	RowsByIDs(ctx context.Context, mid int, ids []int) ([]Row, error)
}

// Logger is the minimal logging boundary. The sync service logs failures at
// error level (v11 Log::record(..., 'error')).
type Logger interface {
	Errorf(format string, args ...any)
}

// nopLogger is the nil-logger fallback.
type nopLogger struct{}

func (nopLogger) Errorf(string, ...any) {}

// MeiliSyncService is the incremental content→Meili sync entry, mirroring v11
// MeiliSyncService (MeiliSyncService.php:64). D02/03 bumpDomain and D10 collect
// callbacks invoke SyncMany after their own write transaction has committed; a
// search-side failure must never surface to or fail that caller.
type MeiliSyncService struct {
	config ConfigProvider
	naming *MeiliIndexNaming
	client Client
	mapper *MeiliDocumentMapper
	rows   RowReader
	logger Logger
}

// NewSyncService returns a MeiliSyncService. A nil logger is replaced with a
// no-op logger so a mis-wired service cannot panic.
func NewSyncService(config ConfigProvider, naming *MeiliIndexNaming, client Client, mapper *MeiliDocumentMapper, rows RowReader, logger Logger) *MeiliSyncService {
	if logger == nil {
		logger = nopLogger{}
	}
	return &MeiliSyncService{config: config, naming: naming, client: client, mapper: mapper, rows: rows, logger: logger}
}

// SyncOne syncs a single content id (v11 MeiliSyncService::syncOne).
func (s *MeiliSyncService) SyncOne(ctx context.Context, mid, id int) {
	s.SyncMany(ctx, mid, []int{id})
}

// SyncMany syncs the given content ids. It is best-effort and idempotent: an
// empty id list is a no-op; when meili.enabled is false the whole call is a
// no-op (no HTTP, no log noise). Every other failure — config read, row fetch,
// document mapping, HTTP add/delete — is caught inside, logged at error level
// and swallowed. SyncMany never returns an error and never panics (a recover
// guards even against a misbehaving ConfigProvider).
//
// ids may contain rows that have not actually changed (e.g. a recycle-bin batch
// passing a wider candidate set): the current DB visibility is re-derived per
// row, so extra unchanged ids are simply re-upserted idempotently.
func (s *MeiliSyncService) SyncMany(ctx context.Context, mid int, ids []int) {
	if len(ids) == 0 {
		return
	}
	defer func() {
		if r := recover(); r != nil {
			s.logger.Errorf("meili 增量同步 panic mid=%d ids=%s: %v", mid, joinIDs(ids), r)
		}
	}()

	cfg := s.configOf()
	if !cfg.Enabled {
		return
	}

	if err := s.doSync(ctx, mid, dedup(ids), cfg.SyncOnSave); err != nil {
		s.logger.Errorf("meili 增量同步失败 mid=%d ids=%s: %v", mid, joinIDs(ids), err)
	}
}

func (s *MeiliSyncService) configOf() Config {
	if s.config == nil {
		return Config{}
	}
	return s.config()
}

// doSync fetches the current rows, splits visible (upsert) from invisible/
// missing (delete) and pushes both batches to Meili. When syncOnSave is false
// only physically-deleted rows are removed; visible/invisible rows are left
// untouched (v11 issue #604).
func (s *MeiliSyncService) doSync(ctx context.Context, mid int, ids []int, syncOnSave bool) error {
	rows, err := s.rows.RowsByIDs(ctx, mid, ids)
	if err != nil {
		return err
	}

	found := make(map[int]Row, len(rows))
	for _, row := range rows {
		found[intOf(row["id"])] = row
	}

	var upsert []map[string]any
	var deleteIDs []string

	for _, id := range ids {
		row, ok := found[id]
		if !ok {
			// Row no longer exists (physically deleted): always remove its doc.
			deleteIDs = append(deleteIDs, DocumentID(mid, id))
			continue
		}
		if !syncOnSave {
			continue
		}
		if s.mapper.IsVisible(row) {
			doc, err := s.mapper.Map(ctx, mid, row)
			if err != nil {
				return err
			}
			upsert = append(upsert, doc)
		} else {
			deleteIDs = append(deleteIDs, DocumentID(mid, id))
		}
	}

	uid := s.naming.ContentIndexUid()

	if len(upsert) > 0 {
		if err := s.client.AddOrUpdateDocuments(ctx, uid, upsert); err != nil {
			return err
		}
	}
	if len(deleteIDs) > 0 {
		if err := s.client.DeleteDocuments(ctx, uid, deleteIDs); err != nil {
			return err
		}
	}
	return nil
}

func dedup(ids []int) []int {
	seen := make(map[int]struct{}, len(ids))
	out := make([]int, 0, len(ids))
	for _, id := range ids {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func joinIDs(ids []int) string {
	parts := make([]string, len(ids))
	for i, id := range ids {
		parts[i] = strconv.Itoa(id)
	}
	return strings.Join(parts, ",")
}
