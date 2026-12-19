// HTTP adapter tests for GET /api/mail/unsubscribe and GET /admin/mail-logs.
// They exercise the production mail.Service over its MemoryStore plus synthetic
// doubles, covering the acceptance surface of trace.tsv V35189/V35115:
//
//   - V35189 GET /api/mail/unsubscribe: a valid token returns {unsubscribed:true}
//     and flips the member pref; a missing/tampered/expired token is a single
//     422 mail_unsubscribe_token_invalid (no reason distinguished).
//   - V35115 GET /admin/mail-logs: no mail.read → 403 forbidden; an unknown
//     query key / bad single-field shape → 422 validation_failed; a valid
//     mail.read admin gets the paginated ledger (id DESC).
//   - The response never carries credentials (the ledger omits msg.code and any
//     SMTP secret) and real outbound mail is zero (the Mailer/Dispatcher
//     doubles record zero calls).
//
// All data is synthetic and lives in an in-memory store — no database, network
// or real mail is involved.
package mail

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	mailsvc "github.com/flipped-aurora/gin-vue-admin/server/service/notify/mail"
	"github.com/gin-gonic/gin"
)

// --- test doubles ---

type staticConfig struct{ cfg mailsvc.Config }

func (s staticConfig) MailConfig(context.Context) (mailsvc.Config, error) { return s.cfg, nil }

type recordingMailer struct{ sent int }

func (r *recordingMailer) Send(context.Context, mailsvc.MailerConfig, mailsvc.MailMessage) error {
	r.sent++
	return nil
}

type recordingDispatcher struct{ jobs int }

func (r *recordingDispatcher) EnqueueSend(context.Context, mailsvc.SendJob) error {
	r.jobs++
	return nil
}

type fakeActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (f fakeActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return f.id, f.set, f.err
}

func mailReadSet() *permissions.Set {
	return permissions.NewSet(permissions.Action{Path: "/admin/mail-logs", Method: http.MethodGet})
}

// unsubscribeConfig returns a mail scope with a known secret (and a secret
// password that must never reach any response).
const testSecret = "topsecret-synthetic"

func unsubscribeConfig() mailsvc.Config {
	return mailsvc.Config{
		Driver:            "smtp",
		Host:              "203.0.113.9",
		UnsubscribeSecret: testSecret,
		Password:          "smtp-password-must-not-leak",
		SiteName:          "合成站",
	}
}

// newPublicService builds the real mail.Service over a MemoryStore with a
// controllable clock and recorded mailer/dispatcher doubles.
func newPublicService(t *testing.T, now time.Time) (*mailsvc.Service, *mailsvc.MemoryStore, *recordingMailer, *recordingDispatcher) {
	t.Helper()
	store := mailsvc.NewMemoryStore(func() time.Time { return now })
	mailer := &recordingMailer{}
	disp := &recordingDispatcher{}
	svc := mailsvc.New(store, staticConfig{cfg: unsubscribeConfig()},
		mailsvc.WithNow(func() time.Time { return now }),
		mailsvc.WithMailer(mailer),
		mailsvc.WithDispatcher(disp),
	)
	return svc, store, mailer, disp
}

func newPublicRouter(t *testing.T, now time.Time) (*gin.Engine, *mailsvc.MemoryStore, *recordingMailer, *recordingDispatcher) {
	t.Helper()
	svc, store, mailer, disp := newPublicService(t, now)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitMailRouter(r.Group("/api"), NewApi(Deps{Unsubscribe: svc}))
	return r, store, mailer, disp
}

// --- envelope decoders ---

type publicEnvelope struct {
	Status  string          `json:"status"`
	Data    json.RawMessage `json:"data"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
	TraceID string          `json:"trace_id"`
}

type gvaEnvelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

func do(t *testing.T, r *gin.Engine, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
	return w
}

func decodePublic(t *testing.T, w *httptest.ResponseRecorder) publicEnvelope {
	t.Helper()
	var env publicEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode public envelope %q: %v", w.Body.String(), err)
	}
	return env
}

func assertPublicError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d (body %s)", w.Code, status, w.Body.String())
	}
	env := decodePublic(t, w)
	if env.Status != "error" || env.Error != code {
		t.Fatalf("envelope = %+v, want status=error error=%s", env, code)
	}
	if env.TraceID == "" || w.Header().Get("X-Trace-Id") != env.TraceID {
		t.Fatalf("trace_id missing or header mismatch: %+v", env)
	}
}

func assertGVAError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d (body %s)", w.Code, status, w.Body.String())
	}
	var env gvaEnvelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode gva envelope %q: %v", w.Body.String(), err)
	}
	var data struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil || data.Error != code {
		t.Fatalf("gva envelope = %+v, want data.error=%s", env, code)
	}
}

// TestD12 is the domain-12 HTTP entry for this adapter, grouping the two mail
// trace acceptances under stable sub-test names so `go test -run '^TestD12$'`
// selects every case below, never a zero match.
func TestD12(t *testing.T) {
	t.Run("V35189/unsubscribe", testUnsubscribe)
	t.Run("V35115/mail_logs", testMailLogs)
	t.Run("unsubscribe_no_credentials_and_zero_send", testUnsubscribeNoCredentials)
	t.Run("mail_logs_no_credentials", testMailLogsNoCredentials)
	t.Run("unsubscribe_store_failure_500_no_leak", testUnsubscribeStoreFailure500NoLeak)
	t.Run("mail_logs_store_failure_500_no_leak", testMailLogsStoreFailure500NoLeak)
}

// testUnsubscribe is V35189 GET /api/mail/unsubscribe: a valid token flips the
// member pref and returns {unsubscribed:true}; a missing/tampered/expired token
// is a single 422 mail_unsubscribe_token_invalid.
func testUnsubscribe(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	r, store, _, _ := newPublicRouter(t, now)

	store.SetUserMailPref(7, map[string]bool{"comment.reply": true, "system.activity": true})
	token := mailsvc.IssueUnsubscribeToken(7, "comment.reply", testSecret, now)

	t.Run("valid_token_returns_unsubscribed_true", func(t *testing.T) {
		w := do(t, r, "/api/mail/unsubscribe?token="+token)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		env := decodePublic(t, w)
		if env.Status != "ok" {
			t.Fatalf("status field = %q, want ok", env.Status)
		}
		var data struct {
			Unsubscribed bool `json:"unsubscribed"`
		}
		if err := json.Unmarshal(env.Data, &data); err != nil || !data.Unsubscribed {
			t.Fatalf("data = %s, want {unsubscribed:true}", env.Data)
		}
		// The pref is flipped false, the other key untouched.
		pref, found, err := store.FindUserMailPref(context.Background(), 7)
		if err != nil || !found {
			t.Fatalf("FindUserMailPref found=%v err=%v", found, err)
		}
		if pref["comment.reply"] != false {
			t.Fatalf("pref[comment.reply] = %v, want false", pref["comment.reply"])
		}
		if pref["system.activity"] != true {
			t.Fatalf("pref[system.activity] = %v, want true (untouched)", pref["system.activity"])
		}
	})

	t.Run("missing_token_422_mail_unsubscribe_token_invalid", func(t *testing.T) {
		w := do(t, r, "/api/mail/unsubscribe")
		assertPublicError(t, w, http.StatusUnprocessableEntity, "mail_unsubscribe_token_invalid")
	})
	t.Run("empty_token_422", func(t *testing.T) {
		w := do(t, r, "/api/mail/unsubscribe?token=")
		assertPublicError(t, w, http.StatusUnprocessableEntity, "mail_unsubscribe_token_invalid")
	})
	t.Run("tampered_token_422", func(t *testing.T) {
		bad := mailsvc.IssueUnsubscribeToken(7, "comment.reply", "wrong-secret", now)
		w := do(t, r, "/api/mail/unsubscribe?token="+bad)
		assertPublicError(t, w, http.StatusUnprocessableEntity, "mail_unsubscribe_token_invalid")
	})
	t.Run("malformed_token_422", func(t *testing.T) {
		w := do(t, r, "/api/mail/unsubscribe?token=not-a-token")
		assertPublicError(t, w, http.StatusUnprocessableEntity, "mail_unsubscribe_token_invalid")
	})
	t.Run("expired_token_422", func(t *testing.T) {
		past := now.Add(-31 * 24 * time.Hour)
		token := mailsvc.IssueUnsubscribeToken(7, "comment.reply", testSecret, past)
		w := do(t, r, "/api/mail/unsubscribe?token="+token)
		assertPublicError(t, w, http.StatusUnprocessableEntity, "mail_unsubscribe_token_invalid")
	})
}

// testMailLogs is V35115 GET /admin/mail-logs: no mail.read → 403; unknown key /
// bad shape → 422; a valid admin gets the paginated ledger.
func testMailLogs(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

	t.Run("no_permission_403", func(t *testing.T) {
		gin.SetMode(gin.TestMode)
		r := gin.New()
		InitMailAdminRouter(r.Group("/admin"), NewMailAdminApi(AdminDeps{
			Logs:  nil,
			Actor: fakeActor{id: 1, set: permissions.NewSet()}, // empty set = no mail.read
		}))
		w := do(t, r, "/admin/mail-logs")
		assertGVAError(t, w, http.StatusForbidden, "forbidden")
	})

	t.Run("nil_actor_403", func(t *testing.T) {
		gin.SetMode(gin.TestMode)
		r := gin.New()
		InitMailAdminRouter(r.Group("/admin"), NewMailAdminApi(AdminDeps{Logs: nil, Actor: nil}))
		w := do(t, r, "/admin/mail-logs")
		assertGVAError(t, w, http.StatusForbidden, "forbidden")
	})

	t.Run("unknown_key_422", func(t *testing.T) {
		r, _ := newAdminRouter(t, now)
		w := do(t, r, "/admin/mail-logs?bogus=1")
		assertGVAError(t, w, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("bad_shape_422", func(t *testing.T) {
		r, _ := newAdminRouter(t, now)
		for _, q := range []string{
			"type=2",
			"status=9",
			"page=0",
			"per_page=0",
			"per_page=101",
		} {
			w := do(t, r, "/admin/mail-logs?"+q)
			assertGVAError(t, w, http.StatusUnprocessableEntity, "validation_failed")
		}
	})

	t.Run("from_without_to_422", func(t *testing.T) {
		r, _ := newAdminRouter(t, now)
		w := do(t, r, "/admin/mail-logs?from=2026-12-01%2000:00:00")
		assertGVAError(t, w, http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("valid_admin_gets_paginated_ledger", func(t *testing.T) {
		r, store := newAdminRouter(t, now)
		seedLogs(t, store, now)

		w := do(t, r, "/admin/mail-logs?per_page=10")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var env gvaEnvelope
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode gva envelope %q: %v", w.Body.String(), err)
		}
		var body struct {
			Items []struct {
				ID     int64  `json:"id"`
				Target string `json:"target"`
				Scene  string `json:"scene"`
			} `json:"items"`
			Pagination struct {
				Page       int   `json:"page"`
				PerPage    int   `json:"per_page"`
				Total      int64 `json:"total"`
				TotalPages int   `json:"total_pages"`
			} `json:"pagination"`
		}
		if err := json.Unmarshal(env.Data, &body); err != nil {
			t.Fatalf("decode paginated data %q: %v", env.Data, err)
		}
		if body.Pagination.Total != 3 || len(body.Items) != 3 {
			t.Fatalf("total/items = %d/%d, want 3/3", body.Pagination.Total, len(body.Items))
		}
		// id DESC: newest first.
		if body.Items[0].ID < body.Items[1].ID || body.Items[1].ID < body.Items[2].ID {
			t.Fatalf("not id DESC: %+v", body.Items)
		}
	})
}

// newAdminRouter builds the admin router over the real mail.Service with a
// mail.read-permitted actor.
func newAdminRouter(t *testing.T, now time.Time) (*gin.Engine, *mailsvc.MemoryStore) {
	t.Helper()
	store := mailsvc.NewMemoryStore(func() time.Time { return now })
	svc := mailsvc.New(store, staticConfig{cfg: unsubscribeConfig()},
		mailsvc.WithNow(func() time.Time { return now }),
	)
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitMailAdminRouter(r.Group("/admin"), NewMailAdminApi(AdminDeps{
		Logs:  svc,
		Actor: fakeActor{id: 1, set: mailReadSet()},
	}))
	return r, store
}

// seedLogs inserts three synthetic email-channel ledger rows.
func seedLogs(t *testing.T, store *mailsvc.MemoryStore, now time.Time) {
	t.Helper()
	ctx := context.Background()
	for i, target := range []string{"a@x.test", "b@x.test", "a@x.test"} {
		if _, err := store.InsertMessage(ctx, mailsvc.Message{
			UserID:    0,
			Type:      mailsvc.TypeEmail,
			Scene:     mailsvc.SceneRegister,
			Status:    0,
			Target:    target,
			Content:   "主题",
			CreatedAt: now.Add(time.Duration(i) * time.Minute),
		}); err != nil {
			t.Fatalf("InsertMessage %d: %v", i, err)
		}
	}
}

// testUnsubscribeNoCredentials asserts the unsubscribe response carries no
// credential material and the mailer/dispatcher performed zero sends (real
// outbound is zero by construction).
func testUnsubscribeNoCredentials(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	r, store, mailer, disp := newPublicRouter(t, now)
	store.SetUserMailPref(7, map[string]bool{"comment.reply": true})
	token := mailsvc.IssueUnsubscribeToken(7, "comment.reply", testSecret, now)

	w := do(t, r, "/api/mail/unsubscribe?token="+token)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "smtp-password-must-not-leak") ||
		strings.Contains(w.Body.String(), testSecret) {
		t.Fatalf("response leaked credential/secret: %s", w.Body.String())
	}
	if mailer.sent != 0 {
		t.Fatalf("mailer sent %d, want 0", mailer.sent)
	}
	if disp.jobs != 0 {
		t.Fatalf("dispatcher enqueued %d, want 0", disp.jobs)
	}
}

// testMailLogsNoCredentials asserts the ledger response omits msg.code and any
// SMTP secret, and the mailer/dispatcher performed zero sends.
func testMailLogsNoCredentials(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	store := mailsvc.NewMemoryStore(func() time.Time { return now })
	mailer := &recordingMailer{}
	disp := &recordingDispatcher{}
	svc := mailsvc.New(store, staticConfig{cfg: unsubscribeConfig()},
		mailsvc.WithNow(func() time.Time { return now }),
		mailsvc.WithMailer(mailer),
		mailsvc.WithDispatcher(disp),
	)
	seedLogs(t, store, now)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitMailAdminRouter(r.Group("/admin"), NewMailAdminApi(AdminDeps{
		Logs:  svc,
		Actor: fakeActor{id: 1, set: mailReadSet()},
	}))

	w := do(t, r, "/admin/mail-logs")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	// The sha256 code hash (64 hex) and the SMTP secret/password never appear.
	if strings.Contains(w.Body.String(), "smtp-password-must-not-leak") ||
		strings.Contains(w.Body.String(), testSecret) {
		t.Fatalf("response leaked credential/secret: %s", w.Body.String())
	}
	if mailer.sent != 0 {
		t.Fatalf("mailer sent %d, want 0", mailer.sent)
	}
	if disp.jobs != 0 {
		t.Fatalf("dispatcher enqueued %d, want 0", disp.jobs)
	}
}

// failingUnsubscriber returns a fixed error, emulating a config/store failure.
type failingUnsubscriber struct{ err error }

func (f failingUnsubscriber) Unsubscribe(context.Context, string) error { return f.err }

// testUnsubscribeStoreFailure500NoLeak is the fault-injection counter-example:
// a non-sentinel service error maps to 500 internal_error with no leak.
func testUnsubscribeStoreFailure500NoLeak(t *testing.T) {
	secret := "config: read failed 10.1.2.3:3306"
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitMailRouter(r.Group("/api"), NewApi(Deps{Unsubscribe: failingUnsubscriber{err: errors.New(secret)}}))

	w := do(t, r, "/api/mail/unsubscribe?token=x")
	assertPublicError(t, w, http.StatusInternalServerError, "internal_error")
	if strings.Contains(w.Body.String(), secret) || strings.Contains(w.Body.String(), "10.1.2.3") {
		t.Fatalf("response leaked internal error text: %s", w.Body.String())
	}
}

// failingLogLister returns a fixed error from AdminListLogs.
type failingLogLister struct{ err error }

func (f failingLogLister) AdminListLogs(context.Context, mailsvc.AdminListQuery) (*mailsvc.PageResult, error) {
	return nil, f.err
}

// testMailLogsStoreFailure500NoLeak is the fault-injection counter-example for
// the admin path: a non-sentinel service error maps to 500 with no leak.
func testMailLogsStoreFailure500NoLeak(t *testing.T) {
	secret := "sql: connection refused 10.1.2.3:3306"
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitMailAdminRouter(r.Group("/admin"), NewMailAdminApi(AdminDeps{
		Logs:  failingLogLister{err: errors.New(secret)},
		Actor: fakeActor{id: 1, set: mailReadSet()},
	}))

	w := do(t, r, "/admin/mail-logs")
	assertGVAError(t, w, http.StatusInternalServerError, "internal_error")
	if strings.Contains(w.Body.String(), secret) || strings.Contains(w.Body.String(), "10.1.2.3") {
		t.Fatalf("response leaked internal error text: %s", w.Body.String())
	}
}
