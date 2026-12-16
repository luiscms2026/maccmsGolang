package thread

import (
	"context"
	"fmt"
	"testing"
)

// validUID is a uid matching UIDPattern (thr_ + 24 lowercase hex).
const validUID = "thr_aaaaaaaaaaaaaaaaaaaaaaaa"

func strPtr(s string) *string { return &s }

func mustGuest(t *testing.T, clientID string) ThreadOwner {
	t.Helper()
	o, err := GuestFromClientID(clientID)
	if err != nil {
		t.Fatalf("GuestFromClientID(%q): %v", clientID, err)
	}
	return o
}

func seedGuestThread(t *testing.T, store *MemoryStore, clientID, uid string, status Status, updatedAt string) int64 {
	t.Helper()
	return store.SeedThread(Thread{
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

func seedMemberThread(t *testing.T, store *MemoryStore, userID int64, uid string, status Status, updatedAt string) int64 {
	t.Helper()
	return store.SeedThread(Thread{
		UID:        uid,
		UserID:     userID,
		ClientID:   "",
		Title:      "member thread",
		SearchMode: "thinking",
		Status:     status,
		CreatedAt:  "2026-01-15 12:00:00",
		UpdatedAt:  updatedAt,
	})
}

func TestClientIDPattern(t *testing.T) {
	cases := []struct {
		in   string
		want bool
	}{
		{"aaaaaaaa", true}, // 8, lower
		{"ABCDEFGH", true}, // 8, upper
		{"12345678", true}, // 8, digits
		{"a1_b2-c3", true}, // mixed allowed chars
		{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", true}, // 64
		{"aaaaaaa", false},  // 7, too short
		{"aaaaaaaaa", true}, // 9
		{"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", false}, // 65, too long
		{"aaaaaaaa!", false},     // invalid char
		{"aaaa aaaa", false},     // space
		{"", false},              // empty
		{"AAAA-aaaa_1234", true}, // hyphen + underscore
	}
	for _, c := range cases {
		if got := ValidClientID(c.in); got != c.want {
			t.Errorf("ValidClientID(%q) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestGuestFromClientID(t *testing.T) {
	// empty → anonymous, no error
	o, err := GuestFromClientID("")
	if err != nil || !o.IsAnonymous() {
		t.Fatalf("empty: owner=%+v err=%v, want anonymous", o, err)
	}
	// valid → guest
	o, err = GuestFromClientID("client-0001")
	if err != nil || o.IsAnonymous() || o.IsMember() || o.ClientID != "client-0001" {
		t.Fatalf("valid: owner=%+v err=%v", o, err)
	}
	// non-empty invalid → 422 validation_failed
	if _, err = GuestFromClientID("bad!"); Code(err) != "validation_failed" {
		t.Fatalf("invalid err = %v, want validation_failed", err)
	}
	// too short non-empty → 422
	if _, err = GuestFromClientID("short"); Code(err) != "validation_failed" {
		t.Fatalf("short err = %v, want validation_failed", err)
	}
}

func TestListAnonymousEmpty(t *testing.T) {
	store := NewMemoryStore()
	svc := New(store)
	store.SeedThread(Thread{UID: validUID, UserID: 0, ClientID: "client-0001", Status: StatusActive})

	anon, err := GuestFromClientID("")
	if err != nil {
		t.Fatal(err)
	}
	got, err := svc.List(context.Background(), anon, false)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("anonymous list = %v, want empty", got)
	}
}

func TestListMemberAndGuestIsolation(t *testing.T) {
	store := NewMemoryStore()
	svc := New(store)

	// guest A and guest B each have an active thread; member 7 has one too.
	seedGuestThread(t, store, "client-aaaa", "thr_aaaaaaaaaaaaaaaaaaaaaaaa", StatusActive, "2026-01-15 12:00:00")
	seedGuestThread(t, store, "client-bbbb", "thr_bbbbbbbbbbbbbbbbbbbbbbbb", StatusActive, "2026-01-15 12:00:00")
	seedMemberThread(t, store, 7, "thr_cccccccccccccccccccccccc", StatusActive, "2026-01-15 12:00:00")

	guestA := mustGuest(t, "client-aaaa")
	got, err := svc.List(context.Background(), guestA, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "thr_aaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("guest A list = %+v, want only its own thread", got)
	}

	member := Member(7)
	got, err = svc.List(context.Background(), member, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ID != "thr_cccccccccccccccccccccccc" {
		t.Fatalf("member list = %+v, want only its own thread", got)
	}
}

func TestListArchiveFilterAndOrderAndLimit(t *testing.T) {
	store := NewMemoryStore()
	svc := New(store)

	// Three active + one archived, distinct updated_at for ordering.
	seedGuestThread(t, store, "client-aaaa", "thr_aaaaaaaaaaaaaaaaaaaaaaaa", StatusActive, "2026-01-15 12:00:01")
	seedGuestThread(t, store, "client-aaaa", "thr_bbbbbbbbbbbbbbbbbbbbbbbb", StatusActive, "2026-01-15 12:00:03")
	seedGuestThread(t, store, "client-aaaa", "thr_cccccccccccccccccccccccc", StatusArchived, "2026-01-15 12:00:02")

	guest := mustGuest(t, "client-aaaa")
	active, err := svc.List(context.Background(), guest, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 2 {
		t.Fatalf("active list len = %d, want 2", len(active))
	}
	// updated_at DESC: bbbb(03) then aaaa(01); archived excluded.
	if active[0].ID != "thr_bbbbbbbbbbbbbbbbbbbbbbbb" || active[1].ID != "thr_aaaaaaaaaaaaaaaaaaaaaaaa" {
		t.Fatalf("active order = %+v", active)
	}
	if active[0].Archived || active[1].Archived {
		t.Fatalf("active list must not include archived flag")
	}

	archived, err := svc.List(context.Background(), guest, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(archived) != 1 || archived[0].ID != "thr_cccccccccccccccccccccccc" || !archived[0].Archived {
		t.Fatalf("archived list = %+v, want only cccc with archived=true", archived)
	}

	// Limit: 21 active threads for the guest → capped at ListLimit (20).
	for i := 0; i < 21; i++ {
		uid := fmt.Sprintf("thr_%024x", i)
		seedGuestThread(t, store, "client-cccc", uid, StatusActive, "2026-01-16 00:00:00")
	}
	guestC := mustGuest(t, "client-cccc")
	all, err := svc.List(context.Background(), guestC, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != ListLimit {
		t.Fatalf("limited list len = %d, want %d", len(all), ListLimit)
	}
}

func TestShowOwnedWithMessages(t *testing.T) {
	store := NewMemoryStore()
	svc := New(store)

	tid := seedGuestThread(t, store, "client-aaaa", validUID, StatusActive, "2026-01-15 12:00:00")
	payload := `{"images":[{"id":1,"status":"queued"}]}`
	store.SeedMessage(Message{ThreadID: tid, ResponseID: "resp_1", Role: "user", Content: "找科幻片", CreatedAt: "2026-01-15 12:00:00"})
	store.SeedMessage(Message{ThreadID: tid, ResponseID: "resp_1", Role: "assistant", Content: "推荐《星际穿越》", Payload: strPtr(payload), Context: strPtr(`{"role":"assistant"}`), CreatedAt: "2026-01-15 12:00:01"})

	guest := mustGuest(t, "client-aaaa")
	detail, err := svc.Show(context.Background(), guest, validUID)
	if err != nil {
		t.Fatalf("Show: %v", err)
	}
	if detail.ID != validUID || detail.Archived {
		t.Fatalf("detail = %+v", detail.ThreadView)
	}
	if len(detail.Messages) != 2 {
		t.Fatalf("messages = %d, want 2", len(detail.Messages))
	}
	if detail.Messages[0].Role != "user" || detail.Messages[1].Role != "assistant" {
		t.Fatalf("message order = %+v, want user then assistant (id ASC)", detail.Messages)
	}
	// payload decoded: images is a non-nil slice with one entry.
	pm := detail.Messages[1].Payload
	m, ok := pm.(map[string]any)
	if !ok {
		t.Fatalf("payload = %T, want decoded map", pm)
	}
	if _, ok := m["images"]; !ok {
		t.Fatalf("payload map = %v, want images key", m)
	}
	// context is NOT exposed in the outward message view (v11 show mapping).
}

func TestShowNotFoundVariants(t *testing.T) {
	store := NewMemoryStore()
	svc := New(store)

	seedGuestThread(t, store, "client-aaaa", validUID, StatusActive, "2026-01-15 12:00:00")

	// Different guest (non-owner) → 404, even though the thread exists.
	guestB := mustGuest(t, "client-bbbb")
	if _, err := svc.Show(context.Background(), guestB, validUID); Code(err) != "not_found" {
		t.Fatalf("non-owner Show err = %v, want not_found", err)
	}
	// Member cannot see a guest thread.
	if _, err := svc.Show(context.Background(), Member(7), validUID); Code(err) != "not_found" {
		t.Fatalf("member-over-guest Show err = %v, want not_found", err)
	}
	// Anonymous → 404.
	anon, _ := GuestFromClientID("")
	if _, err := svc.Show(context.Background(), anon, validUID); Code(err) != "not_found" {
		t.Fatalf("anonymous Show err = %v, want not_found", err)
	}
	// Malformed uid → 404.
	guestA := mustGuest(t, "client-aaaa")
	if _, err := svc.Show(context.Background(), guestA, "thr_bad"); Code(err) != "not_found" {
		t.Fatalf("malformed uid Show err = %v, want not_found", err)
	}
	if _, err := svc.Show(context.Background(), guestA, "thr_AAAAAAAAAAAAAAAAAAAAAAAA"); Code(err) != "not_found" {
		t.Fatalf("uppercase uid Show err = %v, want not_found", err)
	}
	// Existing uid not owned by anyone → 404.
	if _, err := svc.Show(context.Background(), guestA, "thr_999999999999999999999999"); Code(err) != "not_found" {
		t.Fatalf("unknown uid Show err = %v, want not_found", err)
	}
}

func TestArchiveOwnedAndRejectNonOwner(t *testing.T) {
	store := NewMemoryStore()
	svc := New(store)

	tid := seedGuestThread(t, store, "client-aaaa", validUID, StatusActive, "2026-01-15 12:00:00")
	origUpdated := "2026-01-15 12:00:00"

	guestA := mustGuest(t, "client-aaaa")
	if err := svc.Archive(context.Background(), guestA, validUID); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	snap := store.Snapshot(tid)
	if snap == nil || snap.Status != StatusArchived {
		t.Fatalf("after archive status = %+v, want archived", snap)
	}
	// updated_at is not touched by archive.
	if snap.UpdatedAt != origUpdated {
		t.Fatalf("archive must not touch updated_at: got %q want %q", snap.UpdatedAt, origUpdated)
	}
	// Now visible only under archived=true.
	active, _ := svc.List(context.Background(), guestA, false)
	if len(active) != 0 {
		t.Fatalf("active list after archive = %v, want empty", active)
	}
	archived, _ := svc.List(context.Background(), guestA, true)
	if len(archived) != 1 || !archived[0].Archived {
		t.Fatalf("archived list = %+v", archived)
	}

	// Non-owner archive → 404, status unchanged.
	tidB := seedGuestThread(t, store, "client-bbbb", "thr_bbbbbbbbbbbbbbbbbbbbbbbb", StatusActive, "2026-01-15 12:00:00")
	guestA2 := mustGuest(t, "client-aaaa")
	if err := svc.Archive(context.Background(), guestA2, "thr_bbbbbbbbbbbbbbbbbbbbbbbb"); Code(err) != "not_found" {
		t.Fatalf("non-owner Archive err = %v, want not_found", err)
	}
	if snap := store.Snapshot(tidB); snap == nil || snap.Status != StatusActive {
		t.Fatalf("non-owner archive must not change status: %+v", snap)
	}

	// Anonymous → 404.
	anon, _ := GuestFromClientID("")
	if err := svc.Archive(context.Background(), anon, validUID); Code(err) != "not_found" {
		t.Fatalf("anonymous Archive err = %v, want not_found", err)
	}
}

func TestDeletePhysicalWithMessages(t *testing.T) {
	store := NewMemoryStore()
	svc := New(store)

	tid := seedGuestThread(t, store, "client-aaaa", validUID, StatusActive, "2026-01-15 12:00:00")
	store.SeedMessage(Message{ThreadID: tid, ResponseID: "resp_1", Role: "user", Content: "q"})
	store.SeedMessage(Message{ThreadID: tid, ResponseID: "resp_1", Role: "assistant", Content: "a"})

	guest := mustGuest(t, "client-aaaa")
	if err := svc.Delete(context.Background(), guest, validUID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if snap := store.Snapshot(tid); snap != nil {
		t.Fatalf("thread must be physically removed: %+v", snap)
	}
	if msgs := store.MessageSnapshot(tid); len(msgs) != 0 {
		t.Fatalf("messages must be physically removed: %+v", msgs)
	}
	// Delete again → 404 (gone).
	if err := svc.Delete(context.Background(), guest, validUID); Code(err) != "not_found" {
		t.Fatalf("second Delete err = %v, want not_found", err)
	}
}

func TestDeleteRejectsNonOwnerAndKeepsRows(t *testing.T) {
	store := NewMemoryStore()
	svc := New(store)

	tid := seedGuestThread(t, store, "client-aaaa", validUID, StatusActive, "2026-01-15 12:00:00")
	store.SeedMessage(Message{ThreadID: tid, ResponseID: "resp_1", Role: "user", Content: "q"})

	guestB := mustGuest(t, "client-bbbb")
	if err := svc.Delete(context.Background(), guestB, validUID); Code(err) != "not_found" {
		t.Fatalf("non-owner Delete err = %v, want not_found", err)
	}
	if snap := store.Snapshot(tid); snap == nil {
		t.Fatal("non-owner delete must not remove the thread")
	}
	if msgs := store.MessageSnapshot(tid); len(msgs) != 1 {
		t.Fatalf("non-owner delete must not remove messages: %+v", msgs)
	}

	// Member cannot delete a guest thread either.
	if err := svc.Delete(context.Background(), Member(7), validUID); Code(err) != "not_found" {
		t.Fatalf("member Delete err = %v, want not_found", err)
	}
}

func TestDeleteOnlyTargetThread(t *testing.T) {
	store := NewMemoryStore()
	svc := New(store)

	tidA := seedGuestThread(t, store, "client-aaaa", "thr_aaaaaaaaaaaaaaaaaaaaaaaa", StatusActive, "2026-01-15 12:00:00")
	tidB := seedGuestThread(t, store, "client-aaaa", "thr_bbbbbbbbbbbbbbbbbbbbbbbb", StatusActive, "2026-01-15 12:00:00")
	store.SeedMessage(Message{ThreadID: tidA, Role: "user", Content: "A"})
	store.SeedMessage(Message{ThreadID: tidB, Role: "user", Content: "B"})

	guest := mustGuest(t, "client-aaaa")
	if err := svc.Delete(context.Background(), guest, "thr_aaaaaaaaaaaaaaaaaaaaaaaa"); err != nil {
		t.Fatal(err)
	}
	if snap := store.Snapshot(tidB); snap == nil {
		t.Fatal("deleting thread A must not remove thread B")
	}
	if msgs := store.MessageSnapshot(tidB); len(msgs) != 1 {
		t.Fatalf("deleting thread A must not remove B's messages: %+v", msgs)
	}
}

func TestMessageLimitConstantAndHelper(t *testing.T) {
	if MaxMessages != 40 {
		t.Fatalf("MaxMessages = %d, want 40", MaxMessages)
	}
	if Code(ErrMessageLimit) != "ai_thread_message_limit" {
		t.Fatalf("ErrMessageLimit code = %q", Code(ErrMessageLimit))
	}
	// 38 + 2 = 40 → not exceeded (40 is allowed).
	if ExceedsLimit(38, 2) {
		t.Fatal("38+2 must not exceed 40")
	}
	// 39 + 2 = 41 → exceeded.
	if !ExceedsLimit(39, 2) {
		t.Fatal("39+2 must exceed 40")
	}
	// 40 + 2 → exceeded.
	if !ExceedsLimit(40, 2) {
		t.Fatal("40+2 must exceed 40")
	}
}

// TestGuestOwnershipHalf pins the TestD14/G05 会话归属半边: a guest's threads
// are scoped to its X-Client-Id, a different client id (or a member) gets 404
// on show/archive/delete without leaking existence, and archive is per-thread.
func TestGuestOwnershipHalf(t *testing.T) {
	store := NewMemoryStore()
	svc := New(store)

	tid := seedGuestThread(t, store, "client-aaaa", validUID, StatusActive, "2026-01-15 12:00:00")
	store.SeedMessage(Message{ThreadID: tid, Role: "user", Content: "hello"})

	owner := mustGuest(t, "client-aaaa")
	other := mustGuest(t, "client-bbbb")

	// owner sees it in list and show.
	lst, err := svc.List(context.Background(), owner, false)
	if err != nil || len(lst) != 1 {
		t.Fatalf("owner list = %v err=%v", lst, err)
	}
	if _, err := svc.Show(context.Background(), owner, validUID); err != nil {
		t.Fatalf("owner Show: %v", err)
	}

	// other guest: list empty, show/archive/delete all 404 (no existence leak).
	otherLst, _ := svc.List(context.Background(), other, false)
	if len(otherLst) != 0 {
		t.Fatalf("other guest list = %v, want empty", otherLst)
	}
	if _, err := svc.Show(context.Background(), other, validUID); Code(err) != "not_found" {
		t.Fatalf("other Show err=%v", err)
	}
	if err := svc.Archive(context.Background(), other, validUID); Code(err) != "not_found" {
		t.Fatalf("other Archive err=%v", err)
	}
	if err := svc.Delete(context.Background(), other, validUID); Code(err) != "not_found" {
		t.Fatalf("other Delete err=%v", err)
	}
	// owner still sees the untouched thread.
	if snap := store.Snapshot(tid); snap == nil || snap.Status != StatusActive {
		t.Fatalf("thread altered by non-owner: %+v", snap)
	}
}
