package templatemarket

import "context"

// AuditEntry is one template-market install audit record (v11
// TemplateMarketAuditService::record). It carries the fields the service can
// observe that the generic admin-audit middleware cannot: catalog_item_id, dir,
// version, result category and package hash. The production adapter maps these
// into the admin_audit row (request_summary JSON, success/error_code) and
// truncates the hash for the summary.
type AuditEntry struct {
	AdminID     uint
	ItemID      string
	Dir         string
	Version     string
	Result      string // "success" or the v11 machine code (e.g. template_dir_conflict)
	PackageHash string // full sha256:<64 hex>
}

// Audit records one install attempt. Write failures only log and never affect
// the install outcome (v11 TemplateMarketAuditService). The production adapter
// is a GORM admin_audit writer; tests use an in-memory recorder.
type Audit interface {
	Record(ctx context.Context, entry AuditEntry)
}
