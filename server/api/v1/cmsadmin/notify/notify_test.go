package notify

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/admin"
	"github.com/flipped-aurora/gin-vue-admin/server/service/notify/message"
	"github.com/gin-gonic/gin"
)

// fakeActor is a synthetic ActorResolver. A nil set denies everything; err
// simulates an unresolved/invalid identity (mapped to 401).
type fakeActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (f fakeActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return f.id, f.set, f.err
}

// spyMsgStore wraps a message.MemoryStore and counts each persistence call, so
// tests can assert that a denied request never reaches the store.
type spyMsgStore struct {
	*message.MemoryStore
	insertCalls  int
	enqueueCalls int
}

func newSpyMsgStore() *spyMsgStore {
	return &spyMsgStore{MemoryStore: message.NewMemoryStore(time.Now)}
}

func (s *spyMsgStore) InsertNotify(ctx context.Context, n message.Notify) (int64, error) {
	s.insertCalls++
	return s.MemoryStore.InsertNotify(ctx, n)
}

func (s *spyMsgStore) EnqueuePush(ctx context.Context, q message.PushQueueRow) error {
	s.enqueueCalls++
	return s.MemoryStore.EnqueuePush(ctx, q)
}

// spyAdminStore wraps an admin.MemoryStore and counts every persistence call,
// so tests can assert the "permission before sensitive read/write" invariant.
type spyAdminStore struct {
	*admin.MemoryStore
	calls int
}

func newSpyAdminStore(notifies ...admin.Notify) *spyAdminStore {
	return &spyAdminStore{MemoryStore: admin.NewMemoryStore(notifies...)}
}

func (s *spyAdminStore) ListCount(ctx context.Context, f admin.Filter) (int, error) {
	s.calls++
	return s.MemoryStore.ListCount(ctx, f)
}

func (s *spyAdminStore) ListItems(ctx context.Context, f admin.Filter, o, l int) ([]admin.Notify, error) {
	s.calls++
	return s.MemoryStore.ListItems(ctx, f, o, l)
}

func (s *spyAdminStore) Find(ctx context.Context, id int64) (admin.Notify, bool, error) {
	s.calls++
	return s.MemoryStore.Find(ctx, id)
}

func (s *spyAdminStore) FindByIDs(ctx context.Context, ids []int64) ([]admin.Notify, error) {
	s.calls++
	return s.MemoryStore.FindByIDs(ctx, ids)
}

func (s *spyAdminStore) Delete(ctx context.Context, id int64) (int64, error) {
	s.calls++
	return s.MemoryStore.Delete(ctx, id)
}

func (s *spyAdminStore) DeleteByIDs(ctx context.Context, ids []int64) (int64, error) {
	s.calls++
	return s.MemoryStore.DeleteByIDs(ctx, ids)
}

func (s *spyAdminStore) DeleteAllBroadcasts(ctx context.Context) (int64, error) {
	s.calls++
	return s.MemoryStore.DeleteAllBroadcasts(ctx)
}

func (s *spyAdminStore) DeleteReadsByNotify(ctx context.Context, nid int64) error {
	s.calls++
	return s.MemoryStore.DeleteReadsByNotify(ctx, nid)
}

func (s *spyAdminStore) DeleteReadsByNotifies(ctx context.Context, nids []int64) error {
	s.calls++
	return s.MemoryStore.DeleteReadsByNotifies(ctx, nids)
}

func (s *spyAdminStore) DeleteAllReads(ctx context.Context) error {
	s.calls++
	return s.MemoryStore.DeleteAllReads(ctx)
}

func (s *spyAdminStore) SetRead(ctx context.Context, id int64, read bool) error {
	s.calls++
	return s.MemoryStore.SetRead(ctx, id, read)
}

var (
	readSet   = permissions.NewSet(notifyActionList)
	createSet = permissions.NewSet(notifyActionCreate)
	deleteSet = permissions.NewSet(notifyActionDelete, notifyActionBatch)
	updateSet = permissions.NewSet(notifyActionUpdate)
	readAll   = permissions.NewSet(permissions.Wildcard)
)

func newAPI(msgStore *spyMsgStore, adminStore *spyAdminStore, cache admin.Cache, actor ActorResolver) *Api {
	msgs := message.New(msgStore, message.NewFixedWindowLimiter(time.Now))
	return NewApi(msgs, adminStore, cache, actor)
}

func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitNotifyRouter(r.Group("/admin"), api)
	return r
}

type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

func do(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

func errData(env envelope) string {
	if env.Data == nil {
		return ""
	}
	s, _ := env.Data["error"].(string)
	return s
}

// seedNotify builds one admin.Notify row for list/delete/setRead tests.
func seedNotify(id, userID int64, typ, title, createdAt string) admin.Notify {
	return admin.Notify{
		ID:        id,
		UserID:    userID,
		Type:      typ,
		Title:     title,
		Content:   "content-" + title,
		Link:      "/news/" + title,
		IsRead:    false,
		CreatedAt: createdAt,
	}
}

// --- V34283: POST /admin/notifications ---

func TestCreateBroadcastWritesSingleRow(t *testing.T) {
	msg := newSpyMsgStore()
	api := newAPI(msg, newSpyAdminStore(), admin.NewMemoryCache(), fakeActor{id: 1, set: createSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/notifications",
		`{"user_id":0,"type":"announce","title":"系统公告","content":"全体会员请注意","link":"/news/1"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	if env.Data["id"] != float64(1) {
		t.Fatalf("id = %#v, want 1", env.Data["id"])
	}
	rows, pushes := msg.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("notify rows = %d, want exactly 1 (broadcast is one row, never per-user copies)", len(rows))
	}
	if rows[0].UserID != 0 || rows[0].Type != "system.broadcast" {
		t.Fatalf("row = %+v, want user_id=0 type=system.broadcast", rows[0])
	}
	if len(pushes) != 0 {
		t.Fatalf("push rows = %d, want 0 (also_push absent)", len(pushes))
	}
	if msg.insertCalls != 1 || msg.enqueueCalls != 0 {
		t.Fatalf("store calls = insert %d enqueue %d, want insert=1 enqueue=0", msg.insertCalls, msg.enqueueCalls)
	}
}

func TestCreateTargetedSendWritesRow(t *testing.T) {
	msg := newSpyMsgStore()
	api := newAPI(msg, newSpyAdminStore(), admin.NewMemoryCache(), fakeActor{id: 7, set: createSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/notifications",
		`{"user_id":42,"type":"comment.reply","title":"回复","content":"你有新回复"}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Data["id"] != float64(1) {
		t.Fatalf("id = %#v, want 1", env.Data["id"])
	}
	rows, _ := msg.Snapshot()
	if len(rows) != 1 || rows[0].UserID != 42 || rows[0].Type != "comment.reply" {
		t.Fatalf("rows = %+v, want one targeted row user_id=42 type=comment.reply", rows)
	}
}

func TestCreateUnregisteredTypeNoWrite(t *testing.T) {
	// 广播：只认 announce/activity 短名。
	t.Run("broadcast", func(t *testing.T) {
		msg := newSpyMsgStore()
		api := newAPI(msg, newSpyAdminStore(), admin.NewMemoryCache(), fakeActor{id: 1, set: createSet})
		r := newRouter(api)

		for _, typ := range []string{"system.broadcast", "comment.reply", "vip", "unknown"} {
			w, env := do(t, r, http.MethodPost, "/admin/notifications",
				`{"user_id":0,"type":"`+typ+`","title":"标题","content":"内容"}`)
			if w.Code != http.StatusUnprocessableEntity || errData(env) != "notify_type_invalid" {
				t.Fatalf("type %q: expected 422 notify_type_invalid, got %d %#v", typ, w.Code, env)
			}
		}
		rows, _ := msg.Snapshot()
		if len(rows) != 0 || msg.insertCalls != 0 {
			t.Fatalf("unregistered broadcast type must not write: rows=%d inserts=%d", len(rows), msg.insertCalls)
		}
	})

	// 定向：必须是登记类型（全名）。
	t.Run("targeted", func(t *testing.T) {
		msg := newSpyMsgStore()
		api := newAPI(msg, newSpyAdminStore(), admin.NewMemoryCache(), fakeActor{id: 1, set: createSet})
		r := newRouter(api)

		for _, typ := range []string{"announce", "activity", "system", "unknown.type"} {
			w, env := do(t, r, http.MethodPost, "/admin/notifications",
				`{"user_id":5,"type":"`+typ+`","title":"标题","content":"内容"}`)
			if w.Code != http.StatusUnprocessableEntity || errData(env) != "notify_type_invalid" {
				t.Fatalf("type %q: expected 422 notify_type_invalid, got %d %#v", typ, w.Code, env)
			}
		}
		rows, _ := msg.Snapshot()
		if len(rows) != 0 || msg.insertCalls != 0 {
			t.Fatalf("unregistered targeted type must not write: rows=%d inserts=%d", len(rows), msg.insertCalls)
		}
	})
}

func TestCreateBroadcastRateLimit429(t *testing.T) {
	msg := newSpyMsgStore()
	api := newAPI(msg, newSpyAdminStore(), admin.NewMemoryCache(), fakeActor{id: 1, set: createSet})
	r := newRouter(api)

	body := `{"user_id":0,"type":"announce","title":"标题","content":"内容"}`
	for i := 0; i < 3; i++ {
		w, _ := do(t, r, http.MethodPost, "/admin/notifications", body)
		if w.Code != http.StatusCreated {
			t.Fatalf("broadcast %d: expected 201, got %d", i+1, w.Code)
		}
	}
	w, env := do(t, r, http.MethodPost, "/admin/notifications", body)
	if w.Code != http.StatusTooManyRequests || errData(env) != "too_many_requests" {
		t.Fatalf("4th broadcast: expected 429 too_many_requests, got %d %#v", w.Code, env)
	}
	rows, _ := msg.Snapshot()
	if len(rows) != 3 {
		t.Fatalf("rate-limited write landed: rows = %d, want 3", len(rows))
	}
}

func TestCreateBroadcastAlsoPushEnqueues(t *testing.T) {
	msg := newSpyMsgStore()
	api := newAPI(msg, newSpyAdminStore(), admin.NewMemoryCache(), fakeActor{id: 1, set: createSet})
	r := newRouter(api)

	w, _ := do(t, r, http.MethodPost, "/admin/notifications",
		`{"user_id":0,"type":"announce","title":"推送标题","content":"这是一段很长的正文，这是一段很长的正文，这是一段很长的正文","also_push":true}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d (body %s)", w.Code, w.Body.String())
	}
	rows, pushes := msg.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("notify rows = %d, want 1", len(rows))
	}
	if len(pushes) != 1 {
		t.Fatalf("push rows = %d, want 1", len(pushes))
	}
	if pushes[0].Status != 0 || pushes[0].Sent != 0 || pushes[0].Failed != 0 || pushes[0].LastID != 0 {
		t.Fatalf("push row = %+v, want status 0 counters 0", pushes[0])
	}
}

func TestCreateTargetedAlsoPushRejected(t *testing.T) {
	msg := newSpyMsgStore()
	api := newAPI(msg, newSpyAdminStore(), admin.NewMemoryCache(), fakeActor{id: 1, set: createSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/notifications",
		`{"user_id":5,"type":"comment.reply","title":"标题","content":"内容","also_push":true}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("expected 422 validation_failed, got %d %#v", w.Code, env)
	}
	rows, pushes := msg.Snapshot()
	if len(rows) != 0 || len(pushes) != 0 {
		t.Fatalf("also_push targeted wrote rows=%d pushes=%d, want 0/0", len(rows), len(pushes))
	}
}

func TestCreateRequiresNotifyCreate(t *testing.T) {
	msg := newSpyMsgStore()
	api := newAPI(msg, newSpyAdminStore(), admin.NewMemoryCache(), fakeActor{id: 1, set: readSet}) // notify.read only
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/notifications",
		`{"user_id":0,"type":"announce","title":"标题","content":"内容"}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
	if msg.insertCalls != 0 || len(mustMsgRows(msg)) != 0 {
		t.Fatalf("denied create must not reach/write the store")
	}
}

func TestCreateDefaultDenyWithoutActor(t *testing.T) {
	msg := newSpyMsgStore()
	api := newAPI(msg, newSpyAdminStore(), admin.NewMemoryCache(), nil)
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/notifications",
		`{"user_id":0,"type":"announce","title":"标题","content":"内容"}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
	if msg.insertCalls != 0 {
		t.Fatalf("nil actor must write nothing")
	}
}

func TestCreateUnauthorizedWhenIdentityUnresolved(t *testing.T) {
	msg := newSpyMsgStore()
	api := newAPI(msg, newSpyAdminStore(), admin.NewMemoryCache(), fakeActor{err: errors.New("no identity")})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/notifications",
		`{"user_id":0,"type":"announce","title":"标题","content":"内容"}`)
	if w.Code != http.StatusUnauthorized || errData(env) != "unauthorized" {
		t.Fatalf("expected 401 unauthorized, got %d %#v", w.Code, env)
	}
	if msg.insertCalls != 0 {
		t.Fatalf("unauthorized create reached the store")
	}
}

func TestCreateValidationRejectsInvalidInput(t *testing.T) {
	msg := newSpyMsgStore()
	api := newAPI(msg, newSpyAdminStore(), admin.NewMemoryCache(), fakeActor{id: 1, set: createSet})
	r := newRouter(api)

	cases := map[string]string{
		"missing user_id":  `{"type":"announce","title":"t","content":"c"}`,
		"user_id null":     `{"user_id":null,"type":"announce","title":"t","content":"c"}`,
		"user_id negative": `{"user_id":-1,"type":"announce","title":"t","content":"c"}`,
		"user_id string":   `{"user_id":"0","type":"announce","title":"t","content":"c"}`,
		"missing type":     `{"user_id":0,"title":"t","content":"c"}`,
		"empty type":       `{"user_id":0,"type":"","title":"t","content":"c"}`,
		"type too long":    `{"user_id":0,"type":"` + strings.Repeat("t", 21) + `","title":"t","content":"c"}`,
		"missing title":    `{"user_id":0,"type":"announce","content":"c"}`,
		"empty title":      `{"user_id":0,"type":"announce","title":"","content":"c"}`,
		"title too long":   `{"user_id":0,"type":"announce","title":"` + strings.Repeat("长", 256) + `","content":"c"}`,
		"missing content":  `{"user_id":0,"type":"announce","title":"t"}`,
		"empty content":    `{"user_id":0,"type":"announce","title":"t","content":""}`,
		"content too long": `{"user_id":0,"type":"announce","title":"t","content":"` + strings.Repeat("文", 2001) + `"}`,
		"link too long":    `{"user_id":0,"type":"announce","title":"t","content":"c","link":"` + strings.Repeat("l", 256) + `"}`,
		"also_push string": `{"user_id":0,"type":"announce","title":"t","content":"c","also_push":"yes"}`,
		"also_push number": `{"user_id":0,"type":"announce","title":"t","content":"c","also_push":1}`,
		"not json":         `{`,
		"json array":       `[1,2]`,
	}
	for name, body := range cases {
		w, env := do(t, r, http.MethodPost, "/admin/notifications", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("case %q: expected 422 validation_failed, got %d %#v", name, w.Code, env)
		}
	}
	if msg.insertCalls != 0 || len(mustMsgRows(msg)) != 0 {
		t.Fatalf("invalid input must not write the store")
	}
}

// --- V34219: GET /admin/notifications ---

func TestListRequiresNotifyRead(t *testing.T) {
	store := newSpyAdminStore(seedNotify(1, 0, "system.broadcast", "公告", "2026-12-15 10:00:00"))
	api := newAPI(newSpyMsgStore(), store, admin.NewMemoryCache(), fakeActor{id: 1, set: createSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/notifications", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
	if store.calls != 0 {
		t.Fatalf("denied list reached the store (%d calls)", store.calls)
	}
}

func TestListPaginatedWithTypeFilter(t *testing.T) {
	store := newSpyAdminStore(
		seedNotify(1, 0, "system.broadcast", "公告", "2026-12-15 10:00:00"),
		seedNotify(2, 0, "system.activity", "活动", "2026-12-15 11:00:00"),
		seedNotify(3, 7, "comment.reply", "回复", "2026-12-15 12:00:00"),
	)
	api := newAPI(newSpyMsgStore(), store, admin.NewMemoryCache(), fakeActor{id: 1, set: readSet})
	r := newRouter(api)

	// 无筛选：3 行，id DESC 时间倒序（3,2,1）。
	w, env := do(t, r, http.MethodGet, "/admin/notifications", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("expected code 0, got %#v", env)
	}
	items := env.Data["items"].([]any)
	if len(items) != 3 || items[0].(map[string]any)["id"] != float64(3) {
		t.Fatalf("items = %#v, want 3 rows newest-first", env.Data["items"])
	}
	pag := env.Data["pagination"].(map[string]any)
	if pag["page"] != float64(1) || pag["per_page"] != float64(20) || pag["total"] != float64(3) || pag["total_pages"] != float64(1) {
		t.Fatalf("pagination = %#v, want page 1 per_page 20 total 3 total_pages 1", pag)
	}

	// type 筛选：只返回 system.activity。
	w, env = do(t, r, http.MethodGet, "/admin/notifications?type=system.activity", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	items = env.Data["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["id"] != float64(2) {
		t.Fatalf("type filter items = %#v, want only id 2", items)
	}
	if env.Data["pagination"].(map[string]any)["total"] != float64(1) {
		t.Fatalf("type filter total = %#v, want 1", env.Data["pagination"])
	}
}

func TestListUserIDAndIsReadFilters(t *testing.T) {
	store := newSpyAdminStore(
		seedNotify(1, 0, "system.broadcast", "公告", "2026-12-15 10:00:00"),
		seedNotify(2, 0, "system.activity", "活动", "2026-12-15 11:00:00"),
		seedNotify(3, 7, "comment.reply", "回复", "2026-12-15 12:00:00"),
	)
	api := newAPI(newSpyMsgStore(), store, admin.NewMemoryCache(), fakeActor{id: 1, set: readSet})
	r := newRouter(api)

	// user_id=0 只筛广播。
	w, env := do(t, r, http.MethodGet, "/admin/notifications?user_id=0", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	items := env.Data["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("user_id=0 items = %#v, want 2 broadcasts", items)
	}

	// is_read=1 只筛已读（当前均为未读 → 0 行）。
	w, env = do(t, r, http.MethodGet, "/admin/notifications?is_read=1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if env.Data["pagination"].(map[string]any)["total"] != float64(0) {
		t.Fatalf("is_read=1 total = %#v, want 0", env.Data["pagination"])
	}
}

func TestListRejectsUnknownQueryKey(t *testing.T) {
	store := newSpyAdminStore(seedNotify(1, 0, "system.broadcast", "公告", "2026-12-15 10:00:00"))
	api := newAPI(newSpyMsgStore(), store, admin.NewMemoryCache(), fakeActor{id: 1, set: readSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/notifications?foo=bar", "")
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("expected 422 validation_failed, got %d %#v", w.Code, env)
	}
	if store.calls != 0 {
		t.Fatalf("unknown query key must not reach the store (%d calls)", store.calls)
	}
}

func TestListRejectsBadPagination(t *testing.T) {
	store := newSpyAdminStore(seedNotify(1, 0, "system.broadcast", "公告", "2026-12-15 10:00:00"))
	api := newAPI(newSpyMsgStore(), store, admin.NewMemoryCache(), fakeActor{id: 1, set: readSet})
	r := newRouter(api)

	for _, q := range []string{
		"?page=0",
		"?page=-1",
		"?page=abc",
		"?page=1000000001",
		"?per_page=0",
		"?per_page=101",
		"?per_page=abc",
		"?user_id=-1",
		"?user_id=abc",
		"?is_read=2",
		"?is_read=abc",
		"?type=" + strings.Repeat("t", 21),
		"?keyword=" + strings.Repeat("k", 101),
	} {
		w, env := do(t, r, http.MethodGet, "/admin/notifications"+q, "")
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("query %q: expected 422 validation_failed, got %d %#v", q, w.Code, env)
		}
	}
	if store.calls != 0 {
		t.Fatalf("invalid query must not reach the store (%d calls)", store.calls)
	}
}

// --- V34370: DELETE /admin/notifications (batch) ---

func TestBatchDeleteRequiresNotifyDelete(t *testing.T) {
	store := newSpyAdminStore(seedNotify(1, 0, "system.broadcast", "公告", "2026-12-15 10:00:00"))
	api := newAPI(newSpyMsgStore(), store, admin.NewMemoryCache(), fakeActor{id: 1, set: readSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/notifications", `{"all":true}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
	if store.calls != 0 {
		t.Fatalf("denied batch reached the store (%d calls)", store.calls)
	}
}

func TestBatchDeleteIDs(t *testing.T) {
	store := newSpyAdminStore(
		seedNotify(1, 0, "system.broadcast", "公告", "2026-12-15 10:00:00"),
		seedNotify(2, 7, "comment.reply", "定向", "2026-12-15 11:00:00"),
		seedNotify(3, 9, "comment.reply", "定向B", "2026-12-15 12:00:00"),
	)
	api := newAPI(newSpyMsgStore(), store, admin.NewMemoryCache(), fakeActor{id: 1, set: deleteSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/notifications", `{"ids":[1,3]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Data["deleted"] != float64(2) {
		t.Fatalf("deleted = %#v, want 2", env.Data["deleted"])
	}
	rows, _ := store.Snapshot()
	if len(rows) != 1 || rows[0].ID != 2 {
		t.Fatalf("rows after batch = %+v, want only id 2", rows)
	}
}

func TestBatchDeleteAll(t *testing.T) {
	store := newSpyAdminStore(
		seedNotify(1, 0, "system.broadcast", "公告", "2026-12-15 10:00:00"),
		seedNotify(2, 0, "system.activity", "活动", "2026-12-15 11:00:00"),
		seedNotify(3, 7, "comment.reply", "定向", "2026-12-15 12:00:00"),
	)
	store.AddRead(7, 1, "2026-12-15 12:00:00")
	api := newAPI(newSpyMsgStore(), store, admin.NewMemoryCache(), fakeActor{id: 1, set: deleteSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/notifications", `{"all":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Data["deleted"] != float64(2) {
		t.Fatalf("deleted = %#v, want 2 (two broadcasts)", env.Data["deleted"])
	}
	rows, reads := store.Snapshot()
	if len(rows) != 1 || rows[0].ID != 3 || rows[0].UserID != 7 {
		t.Fatalf("rows after all = %+v, want only targeted id 3 kept", rows)
	}
	if len(reads) != 0 {
		t.Fatalf("notify_read rows after all = %d, want 0 (orphan cleanup)", len(reads))
	}
}

func TestBatchDeleteInvalidBody(t *testing.T) {
	store := newSpyAdminStore(seedNotify(1, 0, "system.broadcast", "公告", "2026-12-15 10:00:00"))
	api := newAPI(newSpyMsgStore(), store, admin.NewMemoryCache(), fakeActor{id: 1, set: deleteSet})
	r := newRouter(api)

	cases := map[string]string{
		"empty object":     `{}`,
		"both ids and all": `{"ids":[1],"all":true}`,
		"all false":        `{"all":false}`,
		"all zero":         `{"all":0}`,
		"all null":         `{"all":null}`,
		"all string":       `{"all":"true"}`,
		"ids empty":        `{"ids":[]}`,
		"ids null":         `{"ids":null}`,
		"ids not array":    `{"ids":1}`,
		"ids zero":         `{"ids":[0]}`,
		"ids negative":     `{"ids":[-1]}`,
		"ids string":       `{"ids":["1"]}`,
		"ids float":        `{"ids":[1.5]}`,
		"unknown key":      `{"ids":[1],"x":2}`,
		"not json":         `{`,
		"json array":       `[1,2]`,
	}
	for name, body := range cases {
		w, env := do(t, r, http.MethodDelete, "/admin/notifications", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("case %q: expected 422 validation_failed, got %d %#v", name, w.Code, env)
		}
	}
	if store.calls != 0 {
		t.Fatalf("invalid body must not reach the store (%d calls)", store.calls)
	}
}

func TestBatchDeleteTooManyIDs(t *testing.T) {
	store := newSpyAdminStore()
	api := newAPI(newSpyMsgStore(), store, admin.NewMemoryCache(), fakeActor{id: 1, set: deleteSet})
	r := newRouter(api)

	ids := make([]string, 1001)
	for i := range ids {
		ids[i] = strconv.Itoa(i + 1)
	}
	w, env := do(t, r, http.MethodDelete, "/admin/notifications", `{"ids":[`+strings.Join(ids, ",")+`]}`)
	if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
		t.Fatalf("1001 ids: expected 422 validation_failed, got %d %#v", w.Code, env)
	}
	if store.calls != 0 {
		t.Fatalf("1001 ids must not reach the store (%d calls)", store.calls)
	}
}

// --- V34417: PATCH /admin/notifications/:id ---

func TestSetReadRequiresNotifyUpdate(t *testing.T) {
	store := newSpyAdminStore(seedNotify(1, 0, "system.broadcast", "公告", "2026-12-15 10:00:00"))
	api := newAPI(newSpyMsgStore(), store, admin.NewMemoryCache(), fakeActor{id: 1, set: readSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPatch, "/admin/notifications/1", `{"read":true}`)
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
	if store.calls != 0 {
		t.Fatalf("denied setRead reached the store (%d calls)", store.calls)
	}
}

func TestSetReadSetsWholeSiteRead(t *testing.T) {
	store := newSpyAdminStore(seedNotify(1, 0, "system.broadcast", "公告", "2026-12-15 10:00:00"))
	api := newAPI(newSpyMsgStore(), store, admin.NewMemoryCache(), fakeActor{id: 1, set: updateSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPatch, "/admin/notifications/1", `{"read":true}`)
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	d := env.Data
	if d["is_read"] != true || d["is_broadcast"] != true || d["id"] != float64(1) {
		t.Fatalf("view = %#v, want is_read=true is_broadcast=true id=1", d)
	}
	rows, _ := store.Snapshot()
	if !rows[0].IsRead {
		t.Fatalf("stored is_read = false, want true")
	}
}

func TestSetReadNotFound(t *testing.T) {
	store := newSpyAdminStore(seedNotify(1, 0, "system.broadcast", "公告", "2026-12-15 10:00:00"))
	api := newAPI(newSpyMsgStore(), store, admin.NewMemoryCache(), fakeActor{id: 1, set: updateSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodPatch, "/admin/notifications/999", `{"read":true}`)
	if w.Code != http.StatusNotFound || errData(env) != "not_found" {
		t.Fatalf("expected 404 not_found, got %d %#v", w.Code, env)
	}
}

func TestSetReadInvalidBody(t *testing.T) {
	store := newSpyAdminStore(seedNotify(1, 0, "system.broadcast", "公告", "2026-12-15 10:00:00"))
	api := newAPI(newSpyMsgStore(), store, admin.NewMemoryCache(), fakeActor{id: 1, set: updateSet})
	r := newRouter(api)

	cases := map[string]string{
		"read string":  `{"read":"1"}`,
		"read two":     `{"read":2}`,
		"read null":    `{"read":null}`,
		"missing read": `{}`,
		"wrong key":    `{"foo":true}`,
		"extra key":    `{"read":true,"x":1}`,
		"not json":     `{`,
		"json array":   `[true]`,
	}
	for name, body := range cases {
		w, env := do(t, r, http.MethodPatch, "/admin/notifications/1", body)
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("case %q: expected 422 validation_failed, got %d %#v", name, w.Code, env)
		}
	}
	if store.calls != 0 {
		t.Fatalf("invalid body must not reach the store (%d calls)", store.calls)
	}
}

func TestSetReadAcceptsZeroAndOne(t *testing.T) {
	store := newSpyAdminStore(seedNotify(1, 0, "system.broadcast", "公告", "2026-12-15 10:00:00"))
	api := newAPI(newSpyMsgStore(), store, admin.NewMemoryCache(), fakeActor{id: 1, set: updateSet})
	r := newRouter(api)

	if w, _ := do(t, r, http.MethodPatch, "/admin/notifications/1", `{"read":1}`); w.Code != http.StatusOK {
		t.Fatalf("read=1: expected 200, got %d", w.Code)
	}
	if w, _ := do(t, r, http.MethodPatch, "/admin/notifications/1", `{"read":0}`); w.Code != http.StatusOK {
		t.Fatalf("read=0: expected 200, got %d", w.Code)
	}
}

// --- V34463: DELETE /admin/notifications/:id ---

func TestDeleteRequiresNotifyDelete(t *testing.T) {
	store := newSpyAdminStore(seedNotify(1, 0, "system.broadcast", "公告", "2026-12-15 10:00:00"))
	api := newAPI(newSpyMsgStore(), store, admin.NewMemoryCache(), fakeActor{id: 1, set: readSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/notifications/1", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("expected 403 forbidden, got %d %#v", w.Code, env)
	}
	if store.calls != 0 {
		t.Fatalf("denied delete reached the store (%d calls)", store.calls)
	}
}

func TestDeleteSingleCascadesReads(t *testing.T) {
	store := newSpyAdminStore(
		seedNotify(1, 0, "system.broadcast", "公告", "2026-12-15 10:00:00"),
		seedNotify(2, 7, "comment.reply", "定向", "2026-12-15 11:00:00"),
	)
	store.AddRead(7, 1, "2026-12-15 12:00:00")
	api := newAPI(newSpyMsgStore(), store, admin.NewMemoryCache(), fakeActor{id: 1, set: deleteSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/notifications/1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d (body %s)", w.Code, w.Body.String())
	}
	if env.Data["deleted"] != float64(1) {
		t.Fatalf("deleted = %#v, want 1", env.Data["deleted"])
	}
	rows, reads := store.Snapshot()
	if len(rows) != 1 || rows[0].ID != 2 {
		t.Fatalf("rows after delete = %+v, want only id 2", rows)
	}
	if len(reads) != 0 {
		t.Fatalf("notify_read rows after cascade = %d, want 0", len(reads))
	}
}

func TestDeleteMissingReturnsZero(t *testing.T) {
	store := newSpyAdminStore(seedNotify(1, 0, "system.broadcast", "公告", "2026-12-15 10:00:00"))
	api := newAPI(newSpyMsgStore(), store, admin.NewMemoryCache(), fakeActor{id: 1, set: deleteSet})
	r := newRouter(api)

	w, env := do(t, r, http.MethodDelete, "/admin/notifications/999", "")
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", w.Code)
	}
	if env.Data["deleted"] != float64(0) {
		t.Fatalf("deleted = %#v, want 0", env.Data["deleted"])
	}
}

func TestDeleteInvalidID(t *testing.T) {
	store := newSpyAdminStore(seedNotify(1, 0, "system.broadcast", "公告", "2026-12-15 10:00:00"))
	api := newAPI(newSpyMsgStore(), store, admin.NewMemoryCache(), fakeActor{id: 1, set: deleteSet})
	r := newRouter(api)

	for _, path := range []string{"/admin/notifications/0", "/admin/notifications/abc", "/admin/notifications/-1"} {
		w, env := do(t, r, http.MethodDelete, path, "")
		if w.Code != http.StatusUnprocessableEntity || errData(env) != "validation_failed" {
			t.Fatalf("path %q: expected 422 validation_failed, got %d %#v", path, w.Code, env)
		}
	}
	if store.calls != 0 {
		t.Fatalf("invalid id must not reach the store (%d calls)", store.calls)
	}
}

// --- 权限映射：notify.read/create/update/delete 与通配符 ---

func TestPermissionPointIsolation(t *testing.T) {
	// 每个点只放行自己的动作，不给其它动作开门。
	msg := newSpyMsgStore()
	adminStore := newSpyAdminStore(seedNotify(1, 0, "system.broadcast", "公告", "2026-12-15 10:00:00"))

	r := newRouter(newAPI(msg, adminStore, admin.NewMemoryCache(), fakeActor{id: 1, set: readSet}))
	if w, _ := do(t, r, http.MethodPost, "/admin/notifications", `{"user_id":0,"type":"announce","title":"t","content":"c"}`); w.Code != http.StatusForbidden {
		t.Fatalf("read set must not authorize create: %d", w.Code)
	}
	if w, _ := do(t, r, http.MethodPatch, "/admin/notifications/1", `{"read":true}`); w.Code != http.StatusForbidden {
		t.Fatalf("read set must not authorize update: %d", w.Code)
	}

	r = newRouter(newAPI(msg, adminStore, admin.NewMemoryCache(), fakeActor{id: 1, set: createSet}))
	if w, _ := do(t, r, http.MethodGet, "/admin/notifications", ""); w.Code != http.StatusForbidden {
		t.Fatalf("create set must not authorize read: %d", w.Code)
	}
	if w, _ := do(t, r, http.MethodDelete, "/admin/notifications/1", ""); w.Code != http.StatusForbidden {
		t.Fatalf("create set must not authorize delete: %d", w.Code)
	}

	r = newRouter(newAPI(msg, adminStore, admin.NewMemoryCache(), fakeActor{id: 1, set: updateSet}))
	if w, _ := do(t, r, http.MethodDelete, "/admin/notifications/1", ""); w.Code != http.StatusForbidden {
		t.Fatalf("update set must not authorize delete: %d", w.Code)
	}
}

func TestWildcardAuthorizesEverything(t *testing.T) {
	msg := newSpyMsgStore()
	adminStore := newSpyAdminStore(seedNotify(1, 0, "system.broadcast", "公告", "2026-12-15 10:00:00"))
	api := newAPI(msg, adminStore, admin.NewMemoryCache(), fakeActor{id: 1, set: readAll})
	r := newRouter(api)

	if w, _ := do(t, r, http.MethodGet, "/admin/notifications", ""); w.Code != http.StatusOK {
		t.Fatalf("wildcard list: expected 200, got %d", w.Code)
	}
	if w, _ := do(t, r, http.MethodPost, "/admin/notifications", `{"user_id":0,"type":"announce","title":"t","content":"c"}`); w.Code != http.StatusCreated {
		t.Fatalf("wildcard create: expected 201, got %d", w.Code)
	}
	if w, _ := do(t, r, http.MethodPatch, "/admin/notifications/1", `{"read":true}`); w.Code != http.StatusOK {
		t.Fatalf("wildcard update: expected 200, got %d", w.Code)
	}
	if w, _ := do(t, r, http.MethodDelete, "/admin/notifications/1", ""); w.Code != http.StatusOK {
		t.Fatalf("wildcard delete: expected 200, got %d", w.Code)
	}
	if w, _ := do(t, r, http.MethodDelete, "/admin/notifications", `{"all":true}`); w.Code != http.StatusOK {
		t.Fatalf("wildcard batch: expected 200, got %d", w.Code)
	}
}

// --- 解析辅助的单元边界 ---

func TestParseBatchDeleteUnit(t *testing.T) {
	ids, all, ok := parseBatchDelete([]byte(`{"ids":[3,1,3,2]}`))
	if !ok || all || len(ids) != 3 || ids[0] != 3 || ids[1] != 1 || ids[2] != 2 {
		t.Fatalf("ids [3,1,3,2] = %v %v %v, want [3 1 2] all=false", ids, all, ok)
	}
	if _, a, ok := parseBatchDelete([]byte(`{"all":true}`)); !ok || !a {
		t.Fatalf("all=true = %v %v, want all=true ok=true", a, ok)
	}
	for _, body := range []string{`{"ids":[0]}`, `{"ids":[]}`, `{"ids":["1"]}`, `{"all":1}`, `{}`, `{"ids":[1],"all":true}`, `{"ids":[1],"x":1}`} {
		if _, _, ok := parseBatchDelete([]byte(body)); ok {
			t.Fatalf("body %q must be rejected", body)
		}
	}
}

func TestParseSetReadUnit(t *testing.T) {
	for body, want := range map[string]bool{
		`{"read":true}`:  true,
		`{"read":1}`:     true,
		`{"read":false}`: false,
		`{"read":0}`:     false,
	} {
		read, ok := parseSetRead([]byte(body))
		if !ok || read != want {
			t.Fatalf("parseSetRead(%q) = %v %v, want %v true", body, read, ok, want)
		}
	}
	for _, body := range []string{`{"read":"1"}`, `{"read":2}`, `{"read":null}`, `{}`, `{"read":true,"x":1}`, `{"foo":true}`, `[true]`} {
		if _, ok := parseSetRead([]byte(body)); ok {
			t.Fatalf("body %q must be rejected", body)
		}
	}
}

// --- helpers ---

func mustMsgRows(s *spyMsgStore) []message.Notify {
	rows, _ := s.Snapshot()
	return rows
}
