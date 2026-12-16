package audit

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/ingest"
)

// ConfigStore is the persistence boundary for the security config scope. A
// config-table adapter implements it in production (the same Load/Save shape as
// the cmsadmin/settings and cmsplugin/config slices); MemoryConfigStore backs
// tests and local development.
type ConfigStore interface {
	// Load returns the stored values for a scope, or an empty map when none
	// exist.
	Load(ctx context.Context, scope string) (map[string]any, error)
	// Save atomically replaces the stored values for a scope.
	Save(ctx context.Context, scope string, values map[string]any) error
}

// AdminIdentity identifies the authenticated admin for the write path (v11
// Admin model). A nil *AdminIdentity means "not identified" (the 401 path) and
// is never recorded.
type AdminIdentity struct {
	ID       uint64
	Username string
}

// RecordRequest is the input to Recorder.RecordFromRequest: the final state of
// a backend request the admin-audit middleware has already run through. Body is
// the request body (form/JSON) for POST/PUT/PATCH/DELETE; Query is the query
// string, used both for GET payloads and for target resolution.
type RecordRequest struct {
	Admin        *AdminIdentity
	Method       string
	Controller   string
	Action       string
	Body         map[string]any
	Query        map[string]any
	RouteID      *int64
	ClientIP     string
	UserAgent    string
	HTTPStatus   int
	ResponseBody []byte
}

// securityConfig is the resolved security-scope switch set this slice reads.
type securityConfig struct {
	adminAuditEnabled      bool
	adminAuditGet          bool
	adminAuditExtraRedact  string
	adminAuditEncrypt      bool
	adminAuditCryptoSecret string
}

// target is the resolved audit addressing (v11 AdminAuditRecorder::resolveTarget).
// Either (mid, rid) are set, or (resource, id) are set; the two pairs are
// mutually exclusive.
type target struct {
	mid      *int64
	rid      *int64
	resource *string
	id       *int64
}

// Recorder is the write side (v11 AdminAuditRecorder). It reads the security
// switch set through ConfigStore and persists rows through Store.
type Recorder struct {
	config ConfigStore
	store  Store
	now    func() time.Time
}

// RecorderOption configures a Recorder.
type RecorderOption func(*Recorder)

// WithRecorderClock overrides the time source (used by tests).
func WithRecorderClock(now func() time.Time) RecorderOption {
	return func(r *Recorder) { r.now = now }
}

// NewRecorder returns a Recorder backed by config and store. now defaults to
// time.Now.
func NewRecorder(config ConfigStore, store Store, opts ...RecorderOption) *Recorder {
	r := &Recorder{config: config, store: store, now: time.Now}
	for _, o := range opts {
		o(r)
	}
	return r
}

// ShouldLog reports whether method is one of LogMethods (v11
// AdminAuditRecorder::shouldLog).
func ShouldLog(method string) bool { return shouldLog(method) }

// ShouldRecord reports whether a request should be audited (v11
// AdminAuditRecorder::shouldRecord): the master switch must be on, and the
// request is either a logged write method, or a GET with security.admin_audit_get
// on and a controller other than the audit list/detail controller itself (the
// audit page never records itself). A config-read failure is returned so the
// caller can log-and-ignore without blocking the request.
func (r *Recorder) ShouldRecord(ctx context.Context, method, controller string) (bool, error) {
	sec, err := r.security(ctx)
	if err != nil {
		return false, err
	}
	if !sec.adminAuditEnabled {
		return false, nil
	}
	if ShouldLog(method) {
		return true, nil
	}
	return strings.EqualFold(method, "GET") && sec.adminAuditGet && !strings.EqualFold(controller, "Audit"), nil
}

// RecordFromRequest writes one audit row (v11 AdminAuditRecorder::recordFromRequest).
// A nil req.Admin means the admin was not identified (the 401 path) and is not
// recorded. The returned error is for the caller (middleware) to log and ignore:
// audit write failure must never affect the main request.
func (r *Recorder) RecordFromRequest(ctx context.Context, req RecordRequest) error {
	if req.Admin == nil {
		return nil
	}

	sec, err := r.security(ctx)
	if err != nil {
		return err
	}

	method := strings.ToUpper(req.Method)
	body := req.Body
	if method == "GET" {
		body = req.Query
	}

	tg := resolveTarget(req.Query, req.Body, req.Controller, req.RouteID)

	success := req.HTTPStatus < 400
	var errorCode *string
	if !success {
		errorCode = extractErrorCode(req.ResponseBody)
	}

	stored, err := r.storedSummary(ctx, sec, Mask(body, ExtraRedact(sec.adminAuditExtraRedact)))
	if err != nil {
		return err
	}

	row := &Row{
		AdminID:        req.Admin.ID,
		AdminUsername:  req.Admin.Username,
		Action:         req.Controller + "/" + req.Action,
		TargetMID:      tg.mid,
		TargetRID:      tg.rid,
		TargetResource: tg.resource,
		TargetID:       tg.id,
		RequestSummary: stored,
		Success:        boolToInt8(success),
		ErrorCode:      errorCode,
		IPTruncated:    ingest.Truncate(req.ClientIP),
		UACategory:     ingest.Classify(req.UserAgent),
		CreatedAt:      r.now().Format(DateTimeLayout),
	}
	return r.store.Insert(ctx, row)
}

// security loads and resolves the security-scope switches. Missing keys use the
// v11 factory defaults (all false/empty).
func (r *Recorder) security(ctx context.Context) (securityConfig, error) {
	values, err := r.config.Load(ctx, SecurityScope)
	if err != nil {
		return securityConfig{}, err
	}
	return securityConfig{
		adminAuditEnabled:      asBool(values[KeyAdminAuditEnabled]),
		adminAuditGet:          asBool(values[KeyAdminAuditGet]),
		adminAuditExtraRedact:  asString(values[KeyAdminAuditExtraRedact]),
		adminAuditEncrypt:      asBool(values[KeyAdminAuditEncrypt]),
		adminAuditCryptoSecret: asString(values[KeyAdminAuditCryptoSecret]),
	}, nil
}

// storedSummary returns the request_summary column value for a masked summary:
// the JSON text of the summary, or — when admin_audit_encrypt is on — the JSON
// string "MACENC1:…" (v11 AdminAuditRecorder::storedSummary). On first use with
// an empty secret it generates one and persists it back to the security scope.
func (r *Recorder) storedSummary(ctx context.Context, sec securityConfig, summary map[string]string) (string, error) {
	raw, err := json.Marshal(summary)
	if err != nil {
		return "", err
	}
	if !sec.adminAuditEncrypt {
		return string(raw), nil
	}

	secret := sec.adminAuditCryptoSecret
	if secret == "" {
		secret, err = generateSecret()
		if err != nil {
			return "", err
		}
		if err := r.persistSecret(ctx, secret); err != nil {
			return "", err
		}
	}

	encrypted := Encrypt(string(raw), secret)
	b, err := json.Marshal(encrypted)
	return string(b), err
}

// persistSecret writes the auto-generated crypto secret back to the security
// scope, preserving every other stored key (v11 ConfigService::update of the
// single admin_audit_crypto_secret key).
func (r *Recorder) persistSecret(ctx context.Context, secret string) error {
	values, err := r.config.Load(ctx, SecurityScope)
	if err != nil {
		return err
	}
	if values == nil {
		values = make(map[string]any)
	}
	values[KeyAdminAuditCryptoSecret] = secret
	return r.config.Save(ctx, SecurityScope, values)
}

// generateSecret returns a 32-byte random secret as 64 lowercase hex chars
// (v11 bin2hex(random_bytes(32))).
func generateSecret() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// resolveTarget resolves the audit target addressing (v11
// AdminAuditRecorder::resolveTarget): a merged query+body carrying a non-empty
// mid and rid wins; otherwise the controller name + route :id are used. The
// two pairs are mutually exclusive.
func resolveTarget(query, body map[string]any, controller string, routeID *int64) target {
	merged := make(map[string]any, len(query)+len(body))
	for k, v := range query {
		merged[k] = v
	}
	for k, v := range body { // body wins on collision, like PHP array_merge
		merged[k] = v
	}

	if mid, ok := nonEmptyInt(merged["mid"]); ok {
		if rid, ok := nonEmptyInt(merged["rid"]); ok {
			return target{mid: &mid, rid: &rid}
		}
	}

	var resource *string
	if controller != "" {
		resource = &controller
	}
	return target{resource: resource, id: routeID}
}

// extractErrorCode parses the v11 failure envelope's `error` field (v11
// AdminAuditRecorder::recordFromRequest): only a string-valued `error` key is
// returned; a missing/null/non-string `error` yields nil (like PHP isset +
// json_decode semantics for the real envelope).
func extractErrorCode(body []byte) *string {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return nil
	}
	raw, ok := m["error"]
	if !ok {
		return nil
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return nil
	}
	return &s
}
