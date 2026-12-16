package audit

import (
	"context"
	"encoding/json"
)

// Service is the read side (v11 AdminAuditService): the append-only list and
// detail over admin_audit. There are deliberately no update/delete methods —
// the only cleanup is the (out-of-scope) audit:prune command. Encrypted
// request_summary values are decrypted on read with the current crypto secret;
// a value that no longer decrypts (secret rotated) surfaces as
// RequestSummary=nil + RequestSummaryEncrypted=true.
type Service struct {
	config ConfigStore
	store  Store
}

// NewService returns a Service backed by config and store.
func NewService(config ConfigStore, store Store) *Service {
	return &Service{config: config, store: store}
}

// List returns a page of formatted audit rows plus the total before pagination
// (v11 AdminAuditService::adminList). Filters are applied by Store; every
// returned row has its request_summary decoded/decrypted.
func (s *Service) List(ctx context.Context, f ListFilter, page, perPage int) (ListResult, error) {
	secret, err := s.cryptoSecret(ctx)
	if err != nil {
		return ListResult{}, err
	}

	rows, total, err := s.store.List(ctx, f, page, perPage)
	if err != nil {
		return ListResult{}, err
	}

	items := make([]Entry, 0, len(rows))
	for _, row := range rows {
		items = append(items, formatRow(row, secret))
	}
	return ListResult{Items: items, Total: total}, nil
}

// Show returns one formatted audit row by id (v11 AdminAuditService::adminShow),
// or ErrNotFound when the id does not exist.
func (s *Service) Show(ctx context.Context, id int64) (Entry, error) {
	secret, err := s.cryptoSecret(ctx)
	if err != nil {
		return Entry{}, err
	}

	row, err := s.store.FindByID(ctx, id)
	if err != nil {
		return Entry{}, err
	}
	return formatRow(*row, secret), nil
}

// cryptoSecret resolves the security.admin_audit_crypto_secret for read-time
// decryption ("" when absent, the v11 factory default).
func (s *Service) cryptoSecret(ctx context.Context) (string, error) {
	values, err := s.config.Load(ctx, SecurityScope)
	if err != nil {
		return "", err
	}
	return asString(values[KeyAdminAuditCryptoSecret]), nil
}

// formatRow maps a persisted Row onto the public Entry view (v11
// AdminAuditService::formatRow): Success becomes a bool and RequestSummary is
// decoded (and decrypted when needed).
func formatRow(row Row, secret string) Entry {
	summary, undecryptable := decodeSummary(row.RequestSummary, secret)
	return Entry{
		ID:                      row.ID,
		AdminID:                 row.AdminID,
		AdminUsername:           row.AdminUsername,
		Action:                  row.Action,
		TargetMID:               row.TargetMID,
		TargetRID:               row.TargetRID,
		TargetResource:          row.TargetResource,
		TargetID:                row.TargetID,
		RequestSummary:          summary,
		RequestSummaryEncrypted: undecryptable,
		Success:                 row.Success != 0,
		ErrorCode:               row.ErrorCode,
		IPTruncated:             row.IPTruncated,
		UACategory:              row.UACategory,
		CreatedAt:               row.CreatedAt,
	}
}

// decodeSummary decodes the stored request_summary JSON text into the public
// value plus an undecryptable flag (v11 AdminAuditService::summary):
//   - empty/"null" → (nil, false)
//   - a JSON value that is not an encrypted string → (value, false)
//   - a "MACENC1:…" string that decrypts → (decoded value, false)
//   - a "MACENC1:…" string that does not decrypt → (nil, true)
func decodeSummary(stored, secret string) (any, bool) {
	if stored == "" || stored == "null" {
		return nil, false
	}
	var decoded any
	if err := json.Unmarshal([]byte(stored), &decoded); err != nil {
		return nil, false
	}
	s, isStr := decoded.(string)
	if !isStr || !IsEncrypted(s) {
		return decoded, false
	}
	plain, ok := Decrypt(s, secret)
	if !ok {
		return nil, true
	}
	var out any
	if err := json.Unmarshal([]byte(plain), &out); err != nil {
		return nil, false
	}
	return out, false
}
