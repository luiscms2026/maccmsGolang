package d15

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	auditapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/ops/audit"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	auditsvc "github.com/flipped-aurora/gin-vue-admin/server/service/ops/audit"
	"github.com/gin-gonic/gin"
)

// fixedActor is the read-side actor resolver: it resolves a fixed admin id and
// a super-admin (Wildcard) permission set, so GET /admin/audits is authorized
// exactly as an integrator's JWT+Casbin resolver would for a super admin.
type fixedActor struct {
	id  uint
	set *permissions.Set
}

func (a fixedActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return a.id, a.set, nil
}

// recordingWriter captures the response body while still forwarding it to the
// underlying writer, so the audit middleware can hand the recorder the final
// response bytes (for error_code extraction) after the handler has run.
type recordingWriter struct {
	gin.ResponseWriter
	buf bytes.Buffer
}

func (w *recordingWriter) Write(b []byte) (int, error) {
	_, _ = w.buf.Write(b)
	return w.ResponseWriter.Write(b)
}

func (w *recordingWriter) WriteString(s string) (int, error) {
	_, _ = w.buf.WriteString(s)
	return w.ResponseWriter.WriteString(s)
}

// auditWriteMiddleware is the test-side stand-in for the production admin-audit
// logger middleware (which is the integrator's serial wiring, out of slice
// scope): it captures the request body, runs the handler, then — only when the
// recorder's switch approves and an admin is identified — writes one audit row
// through the real audit.Recorder. It mirrors v11 AdminAuditLogger's
// after-response recording contract.
func auditWriteMiddleware(rec *auditsvc.Recorder, controller, action string) gin.HandlerFunc {
	return func(c *gin.Context) {
		bodyBytes, _ := io.ReadAll(c.Request.Body)
		c.Request.Body = io.NopCloser(bytes.NewReader(bodyBytes))
		var body map[string]any
		_ = json.Unmarshal(bodyBytes, &body)

		rw := &recordingWriter{ResponseWriter: c.Writer}
		c.Writer = rw

		c.Next()

		adminID, _ := strconv.ParseUint(c.GetHeader("X-Admin-Id"), 10, 64)
		var admin *auditsvc.AdminIdentity
		if adminID != 0 {
			admin = &auditsvc.AdminIdentity{ID: adminID, Username: c.GetHeader("X-Admin-Username")}
		}

		ok, err := rec.ShouldRecord(c.Request.Context(), c.Request.Method, controller)
		if err != nil || !ok {
			return
		}
		_ = rec.RecordFromRequest(c.Request.Context(), auditsvc.RecordRequest{
			Admin:        admin,
			Method:       c.Request.Method,
			Controller:   controller,
			Action:       action,
			Body:         body,
			ClientIP:     c.ClientIP(),
			UserAgent:    c.GetHeader("User-Agent"),
			HTTPStatus:   c.Writer.Status(),
			ResponseBody: rw.buf.Bytes(),
		})
	}
}

// auditFixture wires the full production path: the real audit.Recorder +
// audit.Service + audit.GormStore over real MySQL, the real api/v1/ops/audit
// read handler for GET /admin/audits, and two real gin write endpoints wrapped
// by the audit middleware.
type auditFixture struct {
	router *gin.Engine
}

func newAuditFixture(t *testing.T) *auditFixture {
	t.Helper()
	db := openMySQL(t).db

	store := auditsvc.NewGormStore(db)
	config := auditsvc.NewMemoryConfigStore()
	config.Seed(auditsvc.SecurityScope, auditsvc.KeyAdminAuditEnabled, true)
	rec := auditsvc.NewRecorder(config, store)
	svc := auditsvc.NewService(config, store)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	admin := r.Group("/admin")
	auditapi.InitAuditRouter(admin, auditapi.NewAuditApi(svc, fixedActor{id: 7, set: permissions.NewSet(permissions.Wildcard)}))
	admin.POST("vods/:id/update", auditWriteMiddleware(rec, "Vod", "update"), vodUpdateOK)
	admin.POST("vods/:id/destroy", auditWriteMiddleware(rec, "Vod", "destroy"), vodDestroyFail)

	return &auditFixture{router: r}
}

func vodUpdateOK(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

func vodDestroyFail(c *gin.Context) {
	// Flat v11 failure envelope: the recorder extracts the top-level `error`.
	c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"error": "vod_destroy_failed"})
}

// auditItem is the wire shape of one /admin/audits row.
type auditItem struct {
	ID             uint64         `json:"id"`
	AdminID        uint64         `json:"admin_id"`
	AdminUsername  string         `json:"admin_username"`
	Action         string         `json:"action"`
	Success        bool           `json:"success"`
	ErrorCode      *string        `json:"error_code"`
	IPTruncated    string         `json:"ip_truncated"`
	UACategory     string         `json:"ua_category"`
	RequestSummary map[string]any `json:"request_summary"`
}

// doWrite performs an admin write request as the given admin, with the
// synthetic client IP and UA that the audit recorder must de-identify.
func doWrite(t *testing.T, r *gin.Engine, method, path, adminID, adminName, body string) *httptest.ResponseRecorder {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	req.RemoteAddr = "203.0.113.199:5555"
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64)")
	if adminID != "" {
		req.Header.Set("X-Admin-Id", adminID)
		req.Header.Set("X-Admin-Username", adminName)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// doListAudits performs GET /admin/audits as admin 7 and returns the items.
func doListAudits(t *testing.T, r *gin.Engine) []auditItem {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/admin/audits", nil)
	req.Header.Set("X-Admin-Id", "7")
	req.Header.Set("X-Admin-Username", "alice")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /admin/audits status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var env struct {
		Data struct {
			Items []auditItem `json:"items"`
		} `json:"data"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode audits response: %v", err)
	}
	return env.Data.Items
}

// testG06WriteSuccessRecordedMasked is the G06 positive acceptance over the
// full real gin + real MySQL path: an identified admin POSTing a write endpoint
// (200) produces exactly one audit row with action <controller>/<action>,
// success=true (status<400), the IP truncated to /24 and the sensitive params
// masked in request_summary.
func testG06WriteSuccessRecordedMasked(t *testing.T) {
	f := newAuditFixture(t)

	w := doWrite(t, f.router, http.MethodPost, "/admin/vods/7/update", "7", "alice",
		`{"name":"合成影片","password":"super-secret","token":"t0k3n","mid":3}`)
	if w.Code != http.StatusOK {
		t.Fatalf("write status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}

	items := doListAudits(t, f.router)
	if len(items) != 1 {
		t.Fatalf("audit items = %d, want exactly 1", len(items))
	}
	it := items[0]
	if it.Action != "Vod/update" {
		t.Errorf("action = %q, want Vod/update", it.Action)
	}
	if !it.Success {
		t.Errorf("success = %v, want true (200 < 400)", it.Success)
	}
	if it.ErrorCode != nil {
		t.Errorf("error_code = %v, want nil on success", *it.ErrorCode)
	}
	if it.IPTruncated != "203.0.113.0" {
		t.Errorf("ip_truncated = %q, want 203.0.113.0 (/24 truncation)", it.IPTruncated)
	}
	if it.UACategory != "desktop" {
		t.Errorf("ua_category = %q, want desktop", it.UACategory)
	}
	if it.RequestSummary == nil {
		t.Fatalf("request_summary is nil, want a masked object")
	}
	if got := it.RequestSummary["name"]; got != "合成影片" {
		t.Errorf("summary[name] = %v, want 合成影片 (safe field kept)", got)
	}
	if got := it.RequestSummary["password"]; got != auditsvc.SecretMask {
		t.Errorf("summary[password] = %v, want %q (secret masked)", got, auditsvc.SecretMask)
	}
	if got := it.RequestSummary["token"]; got != auditsvc.SecretMask {
		t.Errorf("summary[token] = %v, want %q (secret masked)", got, auditsvc.SecretMask)
	}
	// mid is a safe field recorded verbatim (stringified).
	if got := it.RequestSummary["mid"]; got != "3" {
		t.Errorf("summary[mid] = %v, want \"3\" (safe field kept)", got)
	}
}

// testG06WriteFailureErrorCode is the G06 failure counter-example: a write that
// responds 500 is recorded with success=false and the response envelope's
// `error` field captured as error_code, proving the "success by http status
// < 400" contract in both directions.
func testG06WriteFailureErrorCode(t *testing.T) {
	f := newAuditFixture(t)

	w := doWrite(t, f.router, http.MethodPost, "/admin/vods/7/destroy", "7", "alice", `{"name":"x"}`)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("write status = %d, want 500", w.Code)
	}

	items := doListAudits(t, f.router)
	if len(items) != 1 {
		t.Fatalf("audit items = %d, want exactly 1", len(items))
	}
	it := items[0]
	if it.Action != "Vod/destroy" {
		t.Errorf("action = %q, want Vod/destroy", it.Action)
	}
	if it.Success {
		t.Errorf("success = true, want false (500 >= 400)")
	}
	if it.ErrorCode == nil || *it.ErrorCode != "vod_destroy_failed" {
		t.Errorf("error_code = %v, want vod_destroy_failed", it.ErrorCode)
	}
}
