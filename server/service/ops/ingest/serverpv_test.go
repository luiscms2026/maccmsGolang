package ingest

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"testing"
	"time"
)

// newServerPVService wires one MemoryStore as limiter, buffer and server-mark
// boundary, with the given signing secret. It is the test constructor for the
// server-side de-dup and pending-cookie slices.
func newServerPVService(cfg Config, secret string) (*Service, *MemoryStore) {
	store := NewMemoryStore()
	return New(cfg, store, store, WithServerMark(store), WithSecret(secret)), store
}

func TestRecordServerPvDedup(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ServerTrack = true
	svc, store := newServerPVService(cfg, "test-secret")
	sid := mustSessionID(t)

	got := svc.RecordServerPV(context.Background(), ServerPVRequest{
		IP: "203.0.113.7", UserAgent: "Mozilla/5.0",
		SessionID: sid, Route: "/vod/detail?id=1",
	})
	if got != sid {
		t.Fatalf("RecordServerPV session = %q, want %q", got, sid)
	}
	if store.PageviewCount() != 1 {
		t.Fatalf("after RecordServerPV pageview = %d, want 1", store.PageviewCount())
	}

	// Same session+route via /api/pv → mark consumed, no second pageview.
	res, err := svc.RecordPV(context.Background(), "203.0.113.7", "Mozilla/5.0",
		decodePV(t, `{"session_id":"`+sid+`","route":"/vod/detail?id=1"}`))
	if err != nil {
		t.Fatalf("RecordPV = %v, want nil", err)
	}
	if res.SessionID != sid {
		t.Fatalf("RecordPV session = %q, want %q", res.SessionID, sid)
	}
	if got := store.PageviewCount(); got != 1 {
		t.Fatalf("pageview = %d, want 1 (SSR + browser counted once)", got)
	}
}

func TestRecordServerPvDedupRouteSpecific(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ServerTrack = true
	svc, store := newServerPVService(cfg, "test-secret")
	sid := mustSessionID(t)

	svc.RecordServerPV(context.Background(), ServerPVRequest{
		IP: "203.0.113.7", UserAgent: "Mozilla/5.0",
		SessionID: sid, Route: "/a",
	})
	// Different route → mark does not match → the browser report writes again.
	if _, err := svc.RecordPV(context.Background(), "203.0.113.7", "Mozilla/5.0",
		decodePV(t, `{"session_id":"`+sid+`","route":"/b"}`)); err != nil {
		t.Fatalf("RecordPV = %v, want nil", err)
	}
	if got := store.PageviewCount(); got != 2 {
		t.Fatalf("pageview = %d, want 2 (different route not de-duped)", got)
	}
}

func TestRecordServerPvOneMarkOffsetsOnce(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ServerTrack = true
	svc, store := newServerPVService(cfg, "test-secret")
	sid := mustSessionID(t)

	svc.RecordServerPV(context.Background(), ServerPVRequest{
		IP: "203.0.113.7", UserAgent: "Mozilla/5.0",
		SessionID: sid, Route: "/",
	})
	// First report consumes the mark; the second has no mark → writes.
	svc.RecordPV(context.Background(), "203.0.113.7", "Mozilla/5.0",
		decodePV(t, `{"session_id":"`+sid+`","route":"/"}`))
	svc.RecordPV(context.Background(), "203.0.113.7", "Mozilla/5.0",
		decodePV(t, `{"session_id":"`+sid+`","route":"/"}`))
	if got := store.PageviewCount(); got != 2 {
		t.Fatalf("pageview = %d, want 2 (one mark offsets exactly one report)", got)
	}
}

func TestRecordServerPvMarkWriteFailureOvercounts(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ServerTrack = true
	svc, store := newServerPVService(cfg, "test-secret")
	sid := mustSessionID(t)

	store.SetServerMarkError(errors.New("valkey down"))
	got := svc.RecordServerPV(context.Background(), ServerPVRequest{
		IP: "203.0.113.7", UserAgent: "Mozilla/5.0",
		SessionID: sid, Route: "/",
	})
	if got != sid {
		t.Fatalf("RecordServerPV session = %q, want %q (never fails on mark write error)", got, sid)
	}
	if store.PageviewCount() != 1 {
		t.Fatalf("after RecordServerPV pageview = %d, want 1 (pageview written despite mark failure)", store.PageviewCount())
	}
	store.SetServerMarkError(nil)
	// No mark was written → the browser report records again (宁可多记).
	if _, err := svc.RecordPV(context.Background(), "203.0.113.7", "Mozilla/5.0",
		decodePV(t, `{"session_id":"`+sid+`","route":"/"}`)); err != nil {
		t.Fatalf("RecordPV = %v, want nil", err)
	}
	if got := store.PageviewCount(); got != 2 {
		t.Fatalf("pageview = %d, want 2 (mark write failure → over-count, not lose)", got)
	}
}

func TestConsumeServerMarkDelFailureOvercounts(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ServerTrack = true
	svc, store := newServerPVService(cfg, "test-secret")
	sid := mustSessionID(t)

	svc.RecordServerPV(context.Background(), ServerPVRequest{
		IP: "203.0.113.7", UserAgent: "Mozilla/5.0",
		SessionID: sid, Route: "/",
	})
	store.SetServerMarkError(errors.New("valkey down"))
	// Del fails → treated as unmarked → the browser report writes (宁可多记).
	if _, err := svc.RecordPV(context.Background(), "203.0.113.7", "Mozilla/5.0",
		decodePV(t, `{"session_id":"`+sid+`","route":"/"}`)); err != nil {
		t.Fatalf("RecordPV = %v, want nil", err)
	}
	if got := store.PageviewCount(); got != 2 {
		t.Fatalf("pageview = %d, want 2 (mark read failure → over-count)", got)
	}
}

func TestRecordServerPvMarkTTLExpiry(t *testing.T) {
	cfg := DefaultConfig()
	cfg.ServerTrack = true
	svc, store := newServerPVService(cfg, "test-secret")
	sid := mustSessionID(t)

	base := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	store.now = func() time.Time { return base }
	svc.RecordServerPV(context.Background(), ServerPVRequest{
		IP: "203.0.113.7", UserAgent: "Mozilla/5.0",
		SessionID: sid, Route: "/",
	})
	// Advance past ServerMarkTTL → mark expired → the browser report writes.
	store.now = func() time.Time { return base.Add(ServerMarkTTL + time.Second) }
	if _, err := svc.RecordPV(context.Background(), "203.0.113.7", "Mozilla/5.0",
		decodePV(t, `{"session_id":"`+sid+`","route":"/"}`)); err != nil {
		t.Fatalf("RecordPV = %v, want nil", err)
	}
	if got := store.PageviewCount(); got != 2 {
		t.Fatalf("pageview = %d, want 2 (expired mark not de-duped)", got)
	}
}

func TestRecordServerPvBotNotRecorded(t *testing.T) {
	cfg := DefaultConfig()
	svc, store := newServerPVService(cfg, "test-secret")
	sid := mustSessionID(t)

	svc.RecordServerPV(context.Background(), ServerPVRequest{
		IP: "203.0.113.7", UserAgent: "Mozilla/5.0 (compatible; Googlebot/2.1)",
		SessionID: sid, Route: "/",
	})
	if got := store.PageviewCount(); got != 0 {
		t.Fatalf("pageview = %d, want 0 (bot not recorded)", got)
	}
}

func TestRecordServerPvGeneratesSession(t *testing.T) {
	cfg := DefaultConfig()
	svc, store := newServerPVService(cfg, "test-secret")

	got := svc.RecordServerPV(context.Background(), ServerPVRequest{
		IP: "203.0.113.7", UserAgent: "Mozilla/5.0",
		SessionID: "bad!", Route: "/",
	})
	if !IsValidSessionID(got) {
		t.Fatalf("RecordServerPV invalid session = %q, want a generated valid id", got)
	}
	if got := store.PageviewCount(); got != 1 {
		t.Fatalf("pageview = %d, want 1", got)
	}
}

func TestServerTrackOffNoDedup(t *testing.T) {
	cfg := DefaultConfig() // ServerTrack == false
	svc, store := newServerPVService(cfg, "test-secret")
	sid := mustSessionID(t)

	svc.RecordServerPV(context.Background(), ServerPVRequest{
		IP: "203.0.113.7", UserAgent: "Mozilla/5.0",
		SessionID: sid, Route: "/",
	})
	// server_track off → the browser report is NOT de-duped (v10 behavior).
	if _, err := svc.RecordPV(context.Background(), "203.0.113.7", "Mozilla/5.0",
		decodePV(t, `{"session_id":"`+sid+`","route":"/"}`)); err != nil {
		t.Fatalf("RecordPV = %v, want nil", err)
	}
	if got := store.PageviewCount(); got != 2 {
		t.Fatalf("pageview = %d, want 2 (server_track off → no dedup)", got)
	}
}

func TestPendingCookieSignAndConfirm(t *testing.T) {
	cfg := DefaultConfig()
	svc, store := newServerPVService(cfg, "test-secret")
	sid := mustSessionID(t)

	cookie := svc.PendingServerPV(sid, "/vod/detail?id=9", PageDim{
		ContentRef: "vod/9", TypeID: 2, RefererHost: "example.com", RequestHost: "example.com",
	}, "utm_campaign")
	if cookie == "" {
		t.Fatalf("PendingServerPV = \"\", want non-empty")
	}

	if !svc.ConfirmPendingServerPV(context.Background(), cookie, "203.0.113.7", "Mozilla/5.0", sid) {
		t.Fatalf("ConfirmPendingServerPV = false, want true")
	}
	if got := store.PageviewCount(); got != 1 {
		t.Fatalf("after confirm pageview = %d, want 1", got)
	}

	// Same cookie again → already confirmed → no second write (SET NX).
	if !svc.ConfirmPendingServerPV(context.Background(), cookie, "203.0.113.7", "Mozilla/5.0", sid) {
		t.Fatalf("ConfirmPendingServerPV(2nd) = false, want true (already confirmed)")
	}
	if got := store.PageviewCount(); got != 1 {
		t.Fatalf("after 2nd confirm pageview = %d, want 1 (SET NX dedups)", got)
	}
}

func TestPendingCookieTamperRejected(t *testing.T) {
	cfg := DefaultConfig()
	svc, store := newServerPVService(cfg, "test-secret")
	sid := mustSessionID(t)

	cookie := svc.PendingServerPV(sid, "/", PageDim{}, "")
	last := cookie[len(cookie)-1]
	if last == 'A' {
		last = 'B'
	} else {
		last = 'A'
	}
	tampered := cookie[:len(cookie)-1] + string(last)

	if svc.ConfirmPendingServerPV(context.Background(), tampered, "203.0.113.7", "Mozilla/5.0", sid) {
		t.Fatalf("ConfirmPendingServerPV(tampered) = true, want false")
	}
	if got := store.PageviewCount(); got != 0 {
		t.Fatalf("after tampered confirm pageview = %d, want 0", got)
	}
}

func TestPendingCookieSessionMismatch(t *testing.T) {
	cfg := DefaultConfig()
	svc, store := newServerPVService(cfg, "test-secret")
	sid := mustSessionID(t)

	cookie := svc.PendingServerPV(sid, "/", PageDim{}, "")
	if svc.ConfirmPendingServerPV(context.Background(), cookie, "203.0.113.7", "Mozilla/5.0", mustSessionID(t)) {
		t.Fatalf("ConfirmPendingServerPV(session mismatch) = true, want false")
	}
	if got := store.PageviewCount(); got != 0 {
		t.Fatalf("after mismatch confirm pageview = %d, want 0", got)
	}
}

func TestPendingCookieEmptySecretDisabled(t *testing.T) {
	cfg := DefaultConfig()
	svc, _ := newServerPVService(cfg, "") // no secret
	sid := mustSessionID(t)

	if got := svc.PendingServerPV(sid, "/", PageDim{}, ""); got != "" {
		t.Fatalf("PendingServerPV(empty secret) = %q, want \"\"", got)
	}
	// A cookie signed under a different secret must not verify.
	other := New(cfg, NewMemoryStore(), NewMemoryStore(), WithSecret("other"))
	cookie := other.PendingServerPV(sid, "/", PageDim{}, "")
	if svc.ConfirmPendingServerPV(context.Background(), cookie, "203.0.113.7", "Mozilla/5.0", sid) {
		t.Fatalf("ConfirmPendingServerPV(wrong secret) = true, want false")
	}
}

func TestPendingCookieFieldValidation(t *testing.T) {
	// A correctly-signed payload whose route does not start with '/' must still
	// be rejected: decode re-validates every field after the signature passes.
	body := base64urlJSON(pendingPayload{
		SessionID: "0123456789abcdef0123456789abcdef",
		Route:     "no-leading-slash",
		TypeID:    0,
	})
	cookie := body + "." + pendingSignature("test-secret", body)
	if decodePendingCookie(cookie, "test-secret") != nil {
		t.Fatalf("decodePendingCookie(route without leading /) != nil, want nil")
	}
}

func TestPendingConfirmBeforeRateLimit(t *testing.T) {
	// The pending confirm runs before guardRate in v11 recordPv, so a confirmed
	// pending browse never consumes a rate-limit slot.
	cfg := DefaultConfig()
	cfg.RateLimitIP = 1
	cfg.RateLimitVisitor = 1
	svc, store := newServerPVService(cfg, "test-secret")
	sid := mustSessionID(t)

	cookie := svc.PendingServerPV(sid, "/", PageDim{}, "")
	res, err := svc.RecordPVWithPending(context.Background(), "203.0.113.7", "Mozilla/5.0",
		decodePV(t, `{"session_id":"`+sid+`","route":"/"}`), cookie)
	if err != nil {
		t.Fatalf("RecordPVWithPending = %v, want nil (confirm before rate limit)", err)
	}
	if res.SessionID != sid {
		t.Fatalf("session = %q, want %q", res.SessionID, sid)
	}
	if got := store.PageviewCount(); got != 1 {
		t.Fatalf("pageview = %d, want 1", got)
	}
}

func TestServerMarkKeyFormat(t *testing.T) {
	sid := "0123456789abcdef0123456789abcdef"
	route := "/vod/detail?id=7"
	sum := md5.Sum([]byte(route))
	want := "analytics:ss:" + sid + ":" + hex.EncodeToString(sum[:])
	if got := serverMarkKey(sid, route); got != want {
		t.Fatalf("serverMarkKey = %q, want %q", got, want)
	}
}
