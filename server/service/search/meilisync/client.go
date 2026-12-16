package meilisync

import "context"

// Client is the Meilisearch document-writing boundary (the write side of the
// v11 MeiliClient). The production adapter performs the POST
// /indexes/{uid}/documents?primaryKey=id and POST
// /indexes/{uid}/documents/delete-batch requests; any failure (unreachable,
// timeout, non-2xx, undecodable body) must return a non-nil error. The sync
// service logs and swallows that error — the client itself never decides how
// the failure is handled.
//
// This is distinct from gateway.Client (the read/search side): the write
// pipeline needs add-or-update and delete-batch, not search.
type Client interface {
	// AddOrUpdateDocuments upserts docs into uid with primaryKey=id. A nil or
	// empty docs slice must be a no-op (the caller never invokes it empty, but
	// the contract mirrors v11 MeiliClient::addOrUpdateDocuments).
	AddOrUpdateDocuments(ctx context.Context, uid string, docs []map[string]any) error
	// DeleteDocuments deletes the given document ids (the `{mid}_{rid}` primary
	// keys) from uid. A nil or empty ids slice must be a no-op.
	DeleteDocuments(ctx context.Context, uid string, ids []string) error
}
