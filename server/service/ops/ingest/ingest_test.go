package ingest

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"
)

// newTestService wires a MemoryStore as both limiter and buffer.
func newTestService(cfg Config) (*Service, *MemoryStore) {
	store := NewMemoryStore()
	return New(cfg, store, store), store
}

// mustSessionID returns a freshly generated, valid session id.
func mustSessionID(t *testing.T) string {
	t.Helper()
	s := GenerateSessionID()
	if !IsValidSessionID(s) {
		t.Fatalf("GenerateSessionID() = %q, want valid session id", s)
	}
	return s
}

// decodePV fails the test unless raw decodes cleanly.
func decodePV(t *testing.T, raw string) PVRequest {
	t.Helper()
	req, err := DecodePV(json.RawMessage(raw))
	if err != nil {
		t.Fatalf("DecodePV(%s) = %v, want nil", raw, err)
	}
	return req
}

func TestD15(t *testing.T) {
	t.Run("G01", func(t *testing.T) {
		// Whitelist-out key -> 422 validation_failed (v11 array_diff_key).
		_, err := DecodePV(json.RawMessage(`{"foo":"x"}`))
		if !errors.Is(err, ErrUnknownKey) {
			t.Fatalf("DecodePV(extra key) error = %v, want ErrUnknownKey", err)
		}
		if got := Code(err); got != CodeValidationFailed {
			t.Fatalf("Code(extra key) = %q, want %q", got, CodeValidationFailed)
		}

		// Illegal session_id -> 422 validation_failed (regex reject).
		_, err = DecodePV(json.RawMessage(`{"session_id":"bad!","route":"/"}`))
		if !errors.Is(err, ErrSessionIDFormat) {
			t.Fatalf("DecodePV(bad session_id) error = %v, want ErrSessionIDFormat", err)
		}
		if got := Code(err); got != CodeValidationFailed {
			t.Fatalf("Code(bad session_id) = %q, want %q", got, CodeValidationFailed)
		}

		// Legal -> 200 (nil error) and the returned session_id echoes the claim.
		svc, store := newTestService(DefaultConfig())
		sid := mustSessionID(t)
		res, err := svc.RecordPV(context.Background(), "203.0.113.7", "Mozilla/5.0",
			decodePV(t, `{"session_id":"`+sid+`","route":"/"}`))
		if err != nil {
			t.Fatalf("RecordPV(legal) = %v, want nil (200)", err)
		}
		if res.SessionID != sid {
			t.Fatalf("RecordPV(legal) session_id = %q, want %q", res.SessionID, sid)
		}
		// And it recorded exactly one pageview + one session touch.
		if got := store.PageviewCount(); got != 1 {
			t.Fatalf("pageview buffer = %d, want 1", got)
		}
		if got := store.SessionCount(); got != 1 {
			t.Fatalf("session buffer = %d, want 1", got)
		}
	})

	t.Run("G02", func(t *testing.T) {
		// Crawler UA -> 200 returning session_id, but no pageview/session is
		// buffered, so stat_pv will not gain a row (the flush only consumes
		// the buffer; BufferFlushService is out of scope here).
		svc, store := newTestService(DefaultConfig())
		sid := mustSessionID(t)
		ua := "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)"
		res, err := svc.RecordPV(context.Background(), "203.0.113.7", ua,
			decodePV(t, `{"session_id":"`+sid+`","route":"/"}`))
		if err != nil {
			t.Fatalf("RecordPV(Googlebot) = %v, want nil (200)", err)
		}
		if res.SessionID != sid {
			t.Fatalf("RecordPV(Googlebot) session_id = %q, want %q", res.SessionID, sid)
		}
		if got := store.PageviewCount(); got != 0 {
			t.Fatalf("pageview buffer = %d, want 0 (bot not recorded)", got)
		}
		if got := store.SessionCount(); got != 0 {
			t.Fatalf("session buffer = %d, want 0 (bot not recorded)", got)
		}
	})

	t.Run("heartbeat_whitelist", func(t *testing.T) {
		// Heartbeat allows only {session_id, route}; content_ref is rejected.
		if _, err := DecodeHeartbeat(json.RawMessage(`{"session_id":"0123456789abcdef0123456789abcdef","route":"/","content_ref":"x"}`)); !errors.Is(err, ErrUnknownKey) {
			t.Fatalf("DecodeHeartbeat(extra key) error = %v, want ErrUnknownKey", err)
		}
		// A legal heartbeat writes one pageview (ordinary stat_pv path).
		svc, store := newTestService(DefaultConfig())
		sid := mustSessionID(t)
		res, err := svc.RecordHeartbeat(context.Background(), "203.0.113.7", "Mozilla/5.0",
			decodeHeartbeat(t, `{"session_id":"`+sid+`","route":"/"}`))
		if err != nil {
			t.Fatalf("RecordHeartbeat = %v, want nil", err)
		}
		if res.SessionID != sid {
			t.Fatalf("RecordHeartbeat session_id = %q, want %q", res.SessionID, sid)
		}
		if got := store.PageviewCount(); got != 1 {
			t.Fatalf("pageview buffer = %d, want 1", got)
		}
	})

	t.Run("ip_truncation", func(t *testing.T) {
		if got := Truncate("203.0.113.7"); got != "203.0.113.0" {
			t.Fatalf("Truncate(IPv4) = %q, want %q", got, "203.0.113.0")
		}
		if got := Truncate("2001:db8:85a3::1"); got != "2001:db8:85a3::" {
			t.Fatalf("Truncate(IPv6) = %q, want %q", got, "2001:db8:85a3::")
		}
		if got := Truncate("not-an-ip"); got != "" {
			t.Fatalf("Truncate(invalid) = %q, want empty", got)
		}

		// The buffered session carries the truncated IP, never the raw IP.
		svc, store := newTestService(DefaultConfig())
		sid := mustSessionID(t)
		if _, err := svc.RecordPV(context.Background(), "203.0.113.7", "Mozilla/5.0",
			decodePV(t, `{"session_id":"`+sid+`","route":"/"}`)); err != nil {
			t.Fatalf("RecordPV = %v, want nil", err)
		}
		sessions := store.Sessions()
		if len(sessions) != 1 {
			t.Fatalf("session buffer len = %d, want 1", len(sessions))
		}
		if sessions[0].IPTruncated != "203.0.113.0" {
			t.Fatalf("buffered ip_truncated = %q, want %q", sessions[0].IPTruncated, "203.0.113.0")
		}
	})

	t.Run("rate_limit_double_bucket", func(t *testing.T) {
		ctx := context.Background()

		// IP bucket: same source IP, fresh session ids, limit 2 -> 3rd is 429.
		cfg := DefaultConfig()
		cfg.RateLimitIP = 2
		cfg.RateLimitVisitor = 1000000
		svc, _ := newTestService(cfg)
		for i := 0; i < 2; i++ {
			if _, err := svc.RecordPV(ctx, "203.0.113.7", "Mozilla/5.0",
				decodePV(t, `{"session_id":"`+mustSessionID(t)+`","route":"/"}`)); err != nil {
				t.Fatalf("RecordPV IP bucket request %d = %v, want nil", i, err)
			}
		}
		_, err := svc.RecordPV(ctx, "203.0.113.7", "Mozilla/5.0",
			decodePV(t, `{"session_id":"`+mustSessionID(t)+`","route":"/"}`))
		if !errors.Is(err, ErrTooManyRequests) {
			t.Fatalf("RecordPV 3rd IP request error = %v, want ErrTooManyRequests", err)
		}
		if got := Code(err); got != CodeTooManyRequests {
			t.Fatalf("Code = %q, want %q", got, CodeTooManyRequests)
		}

		// Visitor bucket: same session_id, fresh IPs, limit 2 -> 3rd is 429.
		cfg2 := DefaultConfig()
		cfg2.RateLimitIP = 1000000
		cfg2.RateLimitVisitor = 2
		svc2, _ := newTestService(cfg2)
		sid := mustSessionID(t)
		for i := 0; i < 2; i++ {
			ip := "203.0.113." + strconv.Itoa(i+1)
			if _, err := svc2.RecordPV(ctx, ip, "Mozilla/5.0",
				decodePV(t, `{"session_id":"`+sid+`","route":"/"}`)); err != nil {
				t.Fatalf("RecordPV visitor bucket request %d = %v, want nil", i, err)
			}
		}
		_, err = svc2.RecordPV(ctx, "203.0.113.9", "Mozilla/5.0",
			decodePV(t, `{"session_id":"`+sid+`","route":"/"}`))
		if !errors.Is(err, ErrTooManyRequests) {
			t.Fatalf("RecordPV 3rd visitor request error = %v, want ErrTooManyRequests", err)
		}

		// IPv6 /64 aggregation: two addresses in the same /64 share one bucket.
		if got := RateLimitBucket("2001:db8:1:1::1"); got != "20010db800010001::/64" {
			t.Fatalf("RateLimitBucket(v6a) = %q, want %q", got, "20010db800010001::/64")
		}
		if got := RateLimitBucket("2001:db8:1:1::2"); got != "20010db800010001::/64" {
			t.Fatalf("RateLimitBucket(v6b) = %q, want %q", got, "20010db800010001::/64")
		}
		if got := RateLimitBucket("203.0.113.7"); got != "203.0.113.7" {
			t.Fatalf("RateLimitBucket(IPv4) = %q, want %q", got, "203.0.113.7")
		}

		cfg3 := DefaultConfig()
		cfg3.RateLimitIP = 1
		cfg3.RateLimitVisitor = 1000000
		svc3, _ := newTestService(cfg3)
		if _, err := svc3.RecordPV(ctx, "2001:db8:1:1::1", "Mozilla/5.0",
			decodePV(t, `{"session_id":"`+mustSessionID(t)+`","route":"/"}`)); err != nil {
			t.Fatalf("RecordPV first v6 = %v, want nil", err)
		}
		if _, err := svc3.RecordPV(ctx, "2001:db8:1:1::2", "Mozilla/5.0",
			decodePV(t, `{"session_id":"`+mustSessionID(t)+`","route":"/"}`)); !errors.Is(err, ErrTooManyRequests) {
			t.Fatalf("RecordPV second v6 same /64 error = %v, want ErrTooManyRequests", err)
		}
	})

	t.Run("events", func(t *testing.T) {
		// Unknown top-level key rejected.
		if _, err := DecodeEvents(json.RawMessage(`{"session_id":"0123456789abcdef0123456789abcdef","events":[{"name":"x"}],"foo":1}`)); !errors.Is(err, ErrUnknownKey) {
			t.Fatalf("DecodeEvents(extra key) error = %v, want ErrUnknownKey", err)
		}
		// Empty events array rejected.
		if _, err := DecodeEvents(json.RawMessage(`{"session_id":"0123456789abcdef0123456789abcdef","events":[]}`)); !errors.Is(err, ErrEventsRequired) {
			t.Fatalf("DecodeEvents(empty) error = %v, want ErrEventsRequired", err)
		}
		// Legal batch (whitelist off -> v10 regex) writes one event and touches
		// the session.
		svc, store := newTestService(DefaultConfig())
		sid := mustSessionID(t)
		res, err := svc.RecordEvents(context.Background(), "203.0.113.7", "Mozilla/5.0",
			decodeEvents(t, `{"session_id":"`+sid+`","events":[{"name":"page_leave","properties":{"path":"/x"}}]}`))
		if err != nil {
			t.Fatalf("RecordEvents = %v, want nil", err)
		}
		if res.SessionID != sid || res.Accepted != 1 {
			t.Fatalf("RecordEvents = {%q,%d}, want {%q,1}", res.SessionID, res.Accepted, sid)
		}
		if got := len(store.Events()); got != 1 {
			t.Fatalf("event buffer = %d, want 1", got)
		}
		if got := store.SessionCount(); got != 1 {
			t.Fatalf("session buffer = %d, want 1", got)
		}

		// Whitelist on: an unknown property key rejects the whole batch.
		cfg := DefaultConfig()
		cfg.EventsWhitelist = true
		svc2, _ := newTestService(cfg)
		_, err = svc2.RecordEvents(context.Background(), "203.0.113.7", "Mozilla/5.0",
			decodeEvents(t, `{"session_id":"`+sid+`","events":[{"name":"ad_click","properties":{"bogus":1}}]}`))
		if !errors.Is(err, ErrEventProps) {
			t.Fatalf("RecordEvents(unknown prop key) error = %v, want ErrEventProps", err)
		}
		if got := Code(err); got != CodeValidationFailed {
			t.Fatalf("Code(unknown prop key) = %q, want %q", got, CodeValidationFailed)
		}
	})

	// Server-side pageview de-dup (recordServerPv / consumeServerMark) and the
	// mac_ana_pend pending-browse cookie — the two slices the first delivery
	// declared out of scope. Each sub-case delegates to a named test in
	// serverpv_test.go.
	t.Run("server_pv_dedup", TestRecordServerPvDedup)
	t.Run("server_pv_route_specific", TestRecordServerPvDedupRouteSpecific)
	t.Run("server_pv_one_mark_offsets_once", TestRecordServerPvOneMarkOffsetsOnce)
	t.Run("server_pv_mark_write_failure_overcounts", TestRecordServerPvMarkWriteFailureOvercounts)
	t.Run("server_pv_del_failure_overcounts", TestConsumeServerMarkDelFailureOvercounts)
	t.Run("server_pv_mark_ttl_expiry", TestRecordServerPvMarkTTLExpiry)
	t.Run("server_pv_bot_not_recorded", TestRecordServerPvBotNotRecorded)
	t.Run("server_pv_generates_session", TestRecordServerPvGeneratesSession)
	t.Run("server_pv_server_track_off_no_dedup", TestServerTrackOffNoDedup)
	t.Run("pending_cookie_sign_and_confirm", TestPendingCookieSignAndConfirm)
	t.Run("pending_cookie_tamper_rejected", TestPendingCookieTamperRejected)
	t.Run("pending_cookie_session_mismatch", TestPendingCookieSessionMismatch)
	t.Run("pending_cookie_empty_secret_disabled", TestPendingCookieEmptySecretDisabled)
	t.Run("pending_cookie_field_validation", TestPendingCookieFieldValidation)
	t.Run("pending_cookie_confirm_before_rate_limit", TestPendingConfirmBeforeRateLimit)
	t.Run("server_mark_key_format", TestServerMarkKeyFormat)
}

// decodeHeartbeat fails the test unless raw decodes cleanly.
func decodeHeartbeat(t *testing.T, raw string) HeartbeatRequest {
	t.Helper()
	req, err := DecodeHeartbeat(json.RawMessage(raw))
	if err != nil {
		t.Fatalf("DecodeHeartbeat(%s) = %v, want nil", raw, err)
	}
	return req
}

// decodeEvents fails the test unless raw decodes cleanly.
func decodeEvents(t *testing.T, raw string) EventsRequest {
	t.Helper()
	req, err := DecodeEvents(json.RawMessage(raw))
	if err != nil {
		t.Fatalf("DecodeEvents(%s) = %v, want nil", raw, err)
	}
	return req
}
