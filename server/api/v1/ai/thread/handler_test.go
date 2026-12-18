package thread

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	svcthread "github.com/flipped-aurora/gin-vue-admin/server/service/aichat/thread"
	"github.com/gin-gonic/gin"
)

// validUID matches svcthread.UIDPattern (thr_ + 24 lowercase hex).
const validUID = "thr_aaaaaaaaaaaaaaaaaaaaaaaa"

// --- test fakes ---

type fakeUsers struct {
	userID uint32
	ok     bool
}

func (f fakeUsers) ResolveUser(*gin.Context) (uint32, bool) { return f.userID, f.ok }

type fakeSwitch struct{ on bool }

func (f fakeSwitch) Enabled() bool { return f.on }

// --- helpers ---

func seedGuestThread(t *testing.T, store *svcthread.MemoryStore, clientID, uid string, status svcthread.Status, updatedAt string) int64 {
	t.Helper()
	return store.SeedThread(svcthread.Thread{
		UID:        uid,
		UserID:     0,
		ClientID:   clientID,
		Title:      "guest thread",
		SearchMode: "fast",
		Status:     status,
		CreatedAt:  "2026-01-15 12:00:00",
		UpdatedAt:  updatedAt,
	})
}

func seedMemberThread(t *testing.T, store *svcthread.MemoryStore, userID int64, uid string, status svcthread.Status) int64 {
	t.Helper()
	return store.SeedThread(svcthread.Thread{
		UID:        uid,
		UserID:     userID,
		ClientID:   "",
		Title:      "member thread",
		SearchMode: "thinking",
		Status:     status,
		CreatedAt:  "2026-01-15 12:00:00",
		UpdatedAt:  "2026-01-15 12:00:00",
	})
}

func newAPI(store *svcthread.MemoryStore, on bool, users UserResolver) *Api {
	return NewApi(svcthread.New(store), fakeSwitch{on: on}, users)
}

// do runs one request through a fresh router and returns the recorder.
func do(api *Api, method, path string, headers map[string]string) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitThreadRouter(r.Group("/api"), api)
	req := httptest.NewRequest(method, path, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// envelope is the v11 front-end success/failure envelope.
type envelope struct {
	Status  string          `json:"status"`
	Data    json.RawMessage `json:"data"`
	TraceID string          `json:"trace_id"`
	Error   string          `json:"error"`
	Message string          `json:"message"`
}

func decodeEnvelope(t *testing.T, w *httptest.ResponseRecorder) envelope {
	t.Helper()
	var e envelope
	if err := json.Unmarshal(w.Body.Bytes(), &e); err != nil {
		t.Fatalf("decode envelope: %v (body %q)", err, w.Body.String())
	}
	return e
}

func assertError(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status = %d, want %d (body %q)", w.Code, status, w.Body.String())
	}
	e := decodeEnvelope(t, w)
	if e.Status != "error" {
		t.Fatalf("status field = %q, want error", e.Status)
	}
	if e.Error != code {
		t.Fatalf("error = %q, want %q", e.Error, code)
	}
	if e.Message == "" {
		t.Fatalf("message empty, want localized text")
	}
	if e.TraceID == "" {
		t.Fatalf("trace_id empty")
	}
	if got := w.Header().Get("X-Trace-Id"); got == "" {
		t.Fatalf("X-Trace-Id empty")
	}
}

// threadWire is the decoded list/show thread view.
type threadWire struct {
	ID             string `json:"id"`
	Title          string `json:"title"`
	SearchMode     string `json:"search_mode"`
	Archived       bool   `json:"archived"`
	MessageCount   int    `json:"message_count"`
	LastResponseID string `json:"last_response_id"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
}

type messageWire struct {
	ID         int64           `json:"id"`
	ResponseID string          `json:"response_id"`
	Role       string          `json:"role"`
	Content    string          `json:"content"`
	Payload    json.RawMessage `json:"payload"`
	CreatedAt  string          `json:"created_at"`
}

type detailWire struct {
	threadWire
	Messages []messageWire `json:"messages"`
}

func decodeList(t *testing.T, w *httptest.ResponseRecorder) []threadWire {
	t.Helper()
	e := decodeEnvelope(t, w)
	if e.Status != "ok" {
		t.Fatalf("status field = %q, want ok (body %q)", e.Status, w.Body.String())
	}
	var data struct {
		Items []threadWire `json:"items"`
	}
	if err := json.Unmarshal(e.Data, &data); err != nil {
		t.Fatalf("decode list data: %v (data %q)", err, string(e.Data))
	}
	return data.Items
}

func decodeDetail(t *testing.T, w *httptest.ResponseRecorder) detailWire {
	t.Helper()
	e := decodeEnvelope(t, w)
	if e.Status != "ok" {
		t.Fatalf("status field = %q, want ok (body %q)", e.Status, w.Body.String())
	}
	var d detailWire
	if err := json.Unmarshal(e.Data, &d); err != nil {
		t.Fatalf("decode detail data: %v (data %q)", err, string(e.Data))
	}
	return d
}

// --- TestD14 (G05 session ownership half) ---

func TestD14(t *testing.T) {
	t.Run("G05", func(t *testing.T) {
		t.Run("guest_threads_scoped_to_client_id", testG05GuestScoped)
		t.Run("member_threads_scoped_to_user_id", testG05MemberScoped)
		t.Run("archive_then_delete_physical", testG05ArchiveDelete)
	})
}

func testG05GuestScoped(t *testing.T) {
	store := svcthread.NewMemoryStore()
	seedGuestThread(t, store, "client-aaaa", validUID, svcthread.StatusActive, "2026-01-15 12:00:00")
	api := newAPI(store, true, fakeUsers{userID: 0, ok: false})

	// Owner (guest with X-Client-Id client-aaaa) sees it in list and show.
	headers := map[string]string{"X-Client-Id": "client-aaaa"}
	items := decodeList(t, do(api, http.MethodGet, ThreadsPath, headers))
	if len(items) != 1 || items[0].ID != validUID {
		t.Fatalf("owner list = %+v, want its own thread", items)
	}
	if d := decodeDetail(t, do(api, http.MethodGet, "/api/ai/threads/"+validUID, headers)); d.ID != validUID {
		t.Fatalf("owner show = %+v", d)
	}

	// A different guest gets an empty list and 404 on show (no existence leak).
	other := map[string]string{"X-Client-Id": "client-bbbb"}
	if items := decodeList(t, do(api, http.MethodGet, ThreadsPath, other)); len(items) != 0 {
		t.Fatalf("other guest list = %+v, want empty", items)
	}
	assertError(t, do(api, http.MethodGet, "/api/ai/threads/"+validUID, other), http.StatusNotFound, "not_found")
}

func testG05MemberScoped(t *testing.T) {
	store := svcthread.NewMemoryStore()
	seedMemberThread(t, store, 7, validUID, svcthread.StatusActive)
	seedGuestThread(t, store, "client-aaaa", "thr_bbbbbbbbbbbbbbbbbbbbbbbb", svcthread.StatusActive, "2026-01-15 12:00:00")
	api := newAPI(store, true, fakeUsers{userID: 7, ok: true})

	// Member 7 sees only its own thread (not the guest's).
	items := decodeList(t, do(api, http.MethodGet, ThreadsPath, nil))
	if len(items) != 1 || items[0].ID != validUID {
		t.Fatalf("member list = %+v, want only its own", items)
	}
	// Member cannot see the guest's thread.
	assertError(t, do(api, http.MethodGet, "/api/ai/threads/thr_bbbbbbbbbbbbbbbbbbbbbbbb", nil), http.StatusNotFound, "not_found")
}

func testG05ArchiveDelete(t *testing.T) {
	store := svcthread.NewMemoryStore()
	tid := seedGuestThread(t, store, "client-aaaa", validUID, svcthread.StatusActive, "2026-01-15 12:00:00")
	api := newAPI(store, true, fakeUsers{userID: 0, ok: false})
	headers := map[string]string{"X-Client-Id": "client-aaaa"}

	// Archive → 204, thread moves to archived.
	w := do(api, http.MethodPost, "/api/ai/threads/"+validUID+"/archive", headers)
	if w.Code != http.StatusNoContent {
		t.Fatalf("archive status = %d, want 204 (body %q)", w.Code, w.Body.String())
	}
	if len(w.Body.Bytes()) != 0 {
		t.Fatalf("archive body = %q, want empty", w.Body.String())
	}
	if got := w.Header().Get("X-Trace-Id"); got == "" {
		t.Fatalf("archive X-Trace-Id empty")
	}
	if snap := store.Snapshot(tid); snap == nil || snap.Status != svcthread.StatusArchived {
		t.Fatalf("after archive status = %+v, want archived", snap)
	}

	// Delete → 204, thread physically removed.
	w = do(api, http.MethodDelete, "/api/ai/threads/"+validUID, headers)
	if w.Code != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204 (body %q)", w.Code, w.Body.String())
	}
	if snap := store.Snapshot(tid); snap != nil {
		t.Fatalf("thread must be physically removed: %+v", snap)
	}
}

// --- V24030: GET /api/ai/threads ---

func TestV24030List(t *testing.T) {
	t.Run("positive_recent_twenty_ordered", func(t *testing.T) {
		store := svcthread.NewMemoryStore()
		// 21 active threads for one guest → capped at 20, most-recent first.
		for i := 0; i < 21; i++ {
			seedGuestThread(t, store, "client-aaaa", fmt.Sprintf("thr_%024x", i), svcthread.StatusActive, fmt.Sprintf("2026-01-16 00:%02d:00", i))
		}
		api := newAPI(store, true, fakeUsers{userID: 0, ok: false})
		items := decodeList(t, do(api, http.MethodGet, ThreadsPath, map[string]string{"X-Client-Id": "client-aaaa"}))
		if len(items) != svcthread.ListLimit {
			t.Fatalf("list len = %d, want %d", len(items), svcthread.ListLimit)
		}
		// updated_at DESC → newest (i=20) first.
		if items[0].ID != fmt.Sprintf("thr_%024x", 20) {
			t.Fatalf("first item = %q, want newest", items[0].ID)
		}
	})

	t.Run("archived_filter", func(t *testing.T) {
		store := svcthread.NewMemoryStore()
		seedGuestThread(t, store, "client-aaaa", validUID, svcthread.StatusActive, "2026-01-15 12:00:00")
		seedGuestThread(t, store, "client-aaaa", "thr_bbbbbbbbbbbbbbbbbbbbbbbb", svcthread.StatusArchived, "2026-01-15 12:00:00")
		api := newAPI(store, true, fakeUsers{userID: 0, ok: false})
		headers := map[string]string{"X-Client-Id": "client-aaaa"}

		if items := decodeList(t, do(api, http.MethodGet, ThreadsPath+"?archived=0", headers)); len(items) != 1 || items[0].ID != validUID {
			t.Fatalf("archived=0 list = %+v", items)
		}
		if items := decodeList(t, do(api, http.MethodGet, ThreadsPath+"?archived=1", headers)); len(items) != 1 || items[0].ID != "thr_bbbbbbbbbbbbbbbbbbbbbbbb" || !items[0].Archived {
			t.Fatalf("archived=1 list = %+v", items)
		}
	})

	t.Run("anonymous_guest_empty_list", func(t *testing.T) {
		store := svcthread.NewMemoryStore()
		seedGuestThread(t, store, "client-aaaa", validUID, svcthread.StatusActive, "2026-01-15 12:00:00")
		api := newAPI(store, true, fakeUsers{userID: 0, ok: false})
		items := decodeList(t, do(api, http.MethodGet, ThreadsPath, nil))
		if len(items) != 0 {
			t.Fatalf("anonymous list = %+v, want empty", items)
		}
	})

	t.Run("negative_disabled_404", func(t *testing.T) {
		store := svcthread.NewMemoryStore()
		api := newAPI(store, false, fakeUsers{userID: 0, ok: false})
		assertError(t, do(api, http.MethodGet, ThreadsPath, nil), http.StatusNotFound, "not_found")
	})

	t.Run("negative_unknown_query_422", func(t *testing.T) {
		store := svcthread.NewMemoryStore()
		api := newAPI(store, true, fakeUsers{userID: 0, ok: false})
		assertError(t, do(api, http.MethodGet, ThreadsPath+"?foo=1", nil), http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("negative_bad_archived_422", func(t *testing.T) {
		store := svcthread.NewMemoryStore()
		api := newAPI(store, true, fakeUsers{userID: 0, ok: false})
		assertError(t, do(api, http.MethodGet, ThreadsPath+"?archived=2", nil), http.StatusUnprocessableEntity, "validation_failed")
		assertError(t, do(api, http.MethodGet, ThreadsPath+"?archived=true", nil), http.StatusUnprocessableEntity, "validation_failed")
	})

	t.Run("negative_malformed_client_id_422", func(t *testing.T) {
		store := svcthread.NewMemoryStore()
		api := newAPI(store, true, fakeUsers{userID: 0, ok: false})
		assertError(t, do(api, http.MethodGet, ThreadsPath, map[string]string{"X-Client-Id": "bad!"}), http.StatusUnprocessableEntity, "validation_failed")
	})
}

// --- V24068: GET /api/ai/threads/{id} ---

func TestV24068Show(t *testing.T) {
	t.Run("positive_detail_with_messages", func(t *testing.T) {
		store := svcthread.NewMemoryStore()
		tid := seedGuestThread(t, store, "client-aaaa", validUID, svcthread.StatusActive, "2026-01-15 12:00:00")
		payload := `{"images":[{"id":1}]}`
		store.SeedMessage(svcthread.Message{ThreadID: tid, ResponseID: "resp_1", Role: "user", Content: "找科幻片", CreatedAt: "2026-01-15 12:00:00"})
		store.SeedMessage(svcthread.Message{ThreadID: tid, ResponseID: "resp_1", Role: "assistant", Content: "推荐", Payload: &payload, CreatedAt: "2026-01-15 12:00:01"})
		api := newAPI(store, true, fakeUsers{userID: 0, ok: false})

		d := decodeDetail(t, do(api, http.MethodGet, "/api/ai/threads/"+validUID, map[string]string{"X-Client-Id": "client-aaaa"}))
		if d.ID != validUID || d.Archived {
			t.Fatalf("detail = %+v", d)
		}
		if len(d.Messages) != 2 {
			t.Fatalf("messages = %d, want 2", len(d.Messages))
		}
		if d.Messages[0].Role != "user" || d.Messages[1].Role != "assistant" {
			t.Fatalf("message order = %+v, want user then assistant", d.Messages)
		}
		if string(d.Messages[1].Payload) == "" || string(d.Messages[1].Payload) == "null" {
			t.Fatalf("payload = %q, want decoded object", string(d.Messages[1].Payload))
		}
	})

	t.Run("negative_non_owner_404", func(t *testing.T) {
		store := svcthread.NewMemoryStore()
		seedGuestThread(t, store, "client-aaaa", validUID, svcthread.StatusActive, "2026-01-15 12:00:00")
		api := newAPI(store, true, fakeUsers{userID: 0, ok: false})
		assertError(t, do(api, http.MethodGet, "/api/ai/threads/"+validUID, map[string]string{"X-Client-Id": "client-bbbb"}), http.StatusNotFound, "not_found")
	})

	t.Run("negative_malformed_uid_404", func(t *testing.T) {
		store := svcthread.NewMemoryStore()
		api := newAPI(store, true, fakeUsers{userID: 0, ok: false})
		assertError(t, do(api, http.MethodGet, "/api/ai/threads/thr_bad", map[string]string{"X-Client-Id": "client-aaaa"}), http.StatusNotFound, "not_found")
	})

	t.Run("negative_anonymous_404", func(t *testing.T) {
		store := svcthread.NewMemoryStore()
		seedGuestThread(t, store, "client-aaaa", validUID, svcthread.StatusActive, "2026-01-15 12:00:00")
		api := newAPI(store, true, fakeUsers{userID: 0, ok: false})
		assertError(t, do(api, http.MethodGet, "/api/ai/threads/"+validUID, nil), http.StatusNotFound, "not_found")
	})
}

// --- V24108: POST /api/ai/threads/{id}/archive ---

func TestV24108Archive(t *testing.T) {
	t.Run("positive_204_and_archived", func(t *testing.T) {
		store := svcthread.NewMemoryStore()
		tid := seedGuestThread(t, store, "client-aaaa", validUID, svcthread.StatusActive, "2026-01-15 12:00:00")
		api := newAPI(store, true, fakeUsers{userID: 0, ok: false})

		w := do(api, http.MethodPost, "/api/ai/threads/"+validUID+"/archive", map[string]string{"X-Client-Id": "client-aaaa"})
		if w.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body %q)", w.Code, w.Body.String())
		}
		if snap := store.Snapshot(tid); snap == nil || snap.Status != svcthread.StatusArchived {
			t.Fatalf("after archive status = %+v, want archived", snap)
		}
	})

	t.Run("negative_non_owner_404_no_change", func(t *testing.T) {
		store := svcthread.NewMemoryStore()
		tid := seedGuestThread(t, store, "client-aaaa", validUID, svcthread.StatusActive, "2026-01-15 12:00:00")
		api := newAPI(store, true, fakeUsers{userID: 0, ok: false})
		assertError(t, do(api, http.MethodPost, "/api/ai/threads/"+validUID+"/archive", map[string]string{"X-Client-Id": "client-bbbb"}), http.StatusNotFound, "not_found")
		if snap := store.Snapshot(tid); snap == nil || snap.Status != svcthread.StatusActive {
			t.Fatalf("non-owner archive must not change status: %+v", snap)
		}
	})

	t.Run("negative_disabled_404", func(t *testing.T) {
		store := svcthread.NewMemoryStore()
		api := newAPI(store, false, fakeUsers{userID: 0, ok: false})
		assertError(t, do(api, http.MethodPost, "/api/ai/threads/"+validUID+"/archive", map[string]string{"X-Client-Id": "client-aaaa"}), http.StatusNotFound, "not_found")
	})
}

// --- V24090: DELETE /api/ai/threads/{id} ---

func TestV24090Delete(t *testing.T) {
	t.Run("positive_204_physical_delete_with_messages", func(t *testing.T) {
		store := svcthread.NewMemoryStore()
		tid := seedGuestThread(t, store, "client-aaaa", validUID, svcthread.StatusActive, "2026-01-15 12:00:00")
		store.SeedMessage(svcthread.Message{ThreadID: tid, Role: "user", Content: "q"})
		api := newAPI(store, true, fakeUsers{userID: 0, ok: false})

		w := do(api, http.MethodDelete, "/api/ai/threads/"+validUID, map[string]string{"X-Client-Id": "client-aaaa"})
		if w.Code != http.StatusNoContent {
			t.Fatalf("status = %d, want 204 (body %q)", w.Code, w.Body.String())
		}
		if snap := store.Snapshot(tid); snap != nil {
			t.Fatalf("thread must be physically removed: %+v", snap)
		}
		if msgs := store.MessageSnapshot(tid); len(msgs) != 0 {
			t.Fatalf("messages must be physically removed: %+v", msgs)
		}
		// Second delete → 404 (gone).
		assertError(t, do(api, http.MethodDelete, "/api/ai/threads/"+validUID, map[string]string{"X-Client-Id": "client-aaaa"}), http.StatusNotFound, "not_found")
	})

	t.Run("negative_non_owner_404_no_change", func(t *testing.T) {
		store := svcthread.NewMemoryStore()
		tid := seedGuestThread(t, store, "client-aaaa", validUID, svcthread.StatusActive, "2026-01-15 12:00:00")
		store.SeedMessage(svcthread.Message{ThreadID: tid, Role: "user", Content: "q"})
		api := newAPI(store, true, fakeUsers{userID: 0, ok: false})
		assertError(t, do(api, http.MethodDelete, "/api/ai/threads/"+validUID, map[string]string{"X-Client-Id": "client-bbbb"}), http.StatusNotFound, "not_found")
		if snap := store.Snapshot(tid); snap == nil {
			t.Fatal("non-owner delete must not remove the thread")
		}
	})
}

// TestNilServiceFailsClosed verifies a nil service is a 500, never a guess.
func TestNilServiceFailsClosed(t *testing.T) {
	api := NewApi(nil, fakeSwitch{on: true}, fakeUsers{userID: 0, ok: false})
	assertError(t, do(api, http.MethodGet, ThreadsPath, nil), http.StatusInternalServerError, "internal_error")
}
