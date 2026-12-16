package adclick

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// TestD06 is the domain-06 builder entry for this slice. It groups the G05
// acceptance cases under stable sub-test names so `go test -run '^TestD06$'`
// selects every case below instead of silently matching zero tests.
func TestD06(t *testing.T) {
	t.Run("G05", func(t *testing.T) {
		t.Run("invalid_token_redirects_home_zero_events", testG05InvalidToken)
		t.Run("valid_token_replay_two_events_consistent", testG05ValidReplay)
		t.Run("link_not_found_redirects_home_zero_events", testG05LinkNotFound)
		t.Run("stat_event_failure_still_redirects", testG05StatEventFailure)
		t.Run("target_only_from_database_no_open_redirect", testG05NoOpenRedirect)
	})
}

// memLinks is the in-memory LinkResolver double: it answers from a
// slot\0id -> link map and can be forced to fail.
type memLinks struct {
	links map[string]string
	err   error
}

func newMemLinks() *memLinks { return &memLinks{links: map[string]string{}} }

func (m *memLinks) set(slot string, id int64, link string) {
	m.links[slot+"\x00"+strconv.FormatInt(id, 10)] = link
}

func (m *memLinks) AdRowLink(_ context.Context, slot string, id int64) (string, error) {
	if m.err != nil {
		return "", m.err
	}
	return m.links[slot+"\x00"+strconv.FormatInt(id, 10)], nil
}

// memEvents is the in-memory StatEventWriter double: it records every call and
// can be forced to fail.
type memEvents struct {
	records []EventRecord
	err     error
}

func (m *memEvents) RecordAdClick(_ context.Context, rec EventRecord) error {
	if m.err != nil {
		return m.err
	}
	m.records = append(m.records, rec)
	return nil
}

// newTestService wires a Service over the doubles with a warn-level observer so
// tests can assert "failures are only logged".
func newTestService(links LinkResolver, events StatEventWriter) (*Service, *observer.ObservedLogs) {
	core, logs := observer.New(zap.WarnLevel)
	s := New(testSecret, links, events, WithLogger(zap.New(core)))
	return s, logs
}

// testG05InvalidToken verifies the counter-example: every invalid token returns
// "/" and records zero stat_event writes (v11 parse-failure → FALLBACK before
// any event write).
func testG05InvalidToken(t *testing.T) {
	tokens := []string{
		"",
		"not-a-token",
		Prefix,
		Prefix + "!!!not-base64!!!",
	}
	// A structurally-valid but wrong-secret ciphertext.
	wrongSecret, err := Encrypt("a-different-secret", Payload{ID: 7, Slot: "type_carousel", TS: 1700000000})
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	tokens = append(tokens, wrongSecret)

	for i, token := range tokens {
		t.Run("case_"+strconv.Itoa(i), func(t *testing.T) {
			links := newMemLinks()
			events := &memEvents{}
			svc, _ := newTestService(links, events)

			got := svc.Handle(context.Background(), token, "1.2.3.4", "ua", nil, nil, 0)
			if got != Fallback {
				t.Fatalf("Handle(%q) = %q, want %q", token, got, Fallback)
			}
			if len(events.records) != 0 {
				t.Fatalf("stat_event records = %d, want 0", len(events.records))
			}
		})
	}
}

// testG05ValidReplay verifies the core G05 acceptance: a valid token replayed
// twice produces two ad_click events, both carrying the same link_ts/row_id
// (the token's ts/id), and both redirect to the resolved link.
func testG05ValidReplay(t *testing.T) {
	links := newMemLinks()
	const (
		slot = "home_grid_h"
		id   = int64(42)
		ts   = int64(1750000020)
		link = "https://promo.example.com/landing"
	)
	links.set(slot, id, link)

	tok, err := Encrypt(testSecret, Payload{ID: id, Slot: slot, TS: ts})
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	events := &memEvents{}
	svc, _ := newTestService(links, events)
	ctx := context.Background()
	sid := "deadbeefdeadbeefdeadbeefdeadbeef"
	vid := "visitor-1"
	var uid int64 = 9

	for i := 0; i < 2; i++ {
		got := svc.Handle(ctx, tok, "1.2.3.4", "test-agent", &sid, &vid, uid)
		if got != link {
			t.Fatalf("Handle replay %d = %q, want %q", i+1, got, link)
		}
	}

	if len(events.records) != 2 {
		t.Fatalf("stat_event records = %d, want 2", len(events.records))
	}
	for i, rec := range events.records {
		if rec.Event.Slot != slot {
			t.Errorf("record %d slot = %q, want %q", i, rec.Event.Slot, slot)
		}
		if rec.Event.LinkTS != ts {
			t.Errorf("record %d link_ts = %d, want %d (token ts must be stable)", i, rec.Event.LinkTS, ts)
		}
		if rec.Event.RowID != id {
			t.Errorf("record %d row_id = %d, want %d", i, rec.Event.RowID, id)
		}
		// The request context must be forwarded for the 15-ops event ext.
		if rec.SessionID == nil || *rec.SessionID != sid {
			t.Errorf("record %d session_id = %v, want %q", i, rec.SessionID, sid)
		}
		if rec.VisitorID == nil || *rec.VisitorID != vid {
			t.Errorf("record %d visitor_id = %v, want %q", i, rec.VisitorID, vid)
		}
		if rec.UserID != uid {
			t.Errorf("record %d user_id = %d, want %d", i, rec.UserID, uid)
		}
		if rec.IP != "1.2.3.4" || rec.UserAgent != "test-agent" {
			t.Errorf("record %d ip/ua = %q/%q, want forwarded request context", i, rec.IP, rec.UserAgent)
		}
	}
}

// testG05LinkNotFound verifies that a valid token whose link cannot be resolved
// (unknown slot or empty link) returns "/" and records zero events (v11
// adRowLink "" → FALLBACK, before any event write).
func testG05LinkNotFound(t *testing.T) {
	t.Run("empty_link", func(t *testing.T) {
		links := newMemLinks()
		links.set("home_grid_h", 42, "") // row exists, no link
		tok, err := Encrypt(testSecret, Payload{ID: 42, Slot: "home_grid_h", TS: 1750000020})
		if err != nil {
			t.Fatalf("Encrypt: %v", err)
		}
		events := &memEvents{}
		svc, _ := newTestService(links, events)

		if got := svc.Handle(context.Background(), tok, "", "", nil, nil, 0); got != Fallback {
			t.Fatalf("Handle = %q, want %q", got, Fallback)
		}
		if len(events.records) != 0 {
			t.Fatalf("stat_event records = %d, want 0", len(events.records))
		}
	})

	t.Run("unknown_slot", func(t *testing.T) {
		links := newMemLinks()
		tok, err := Encrypt(testSecret, Payload{ID: 42, Slot: "unknown_slot", TS: 1750000020})
		if err != nil {
			t.Fatalf("Encrypt: %v", err)
		}
		events := &memEvents{}
		svc, _ := newTestService(links, events)

		if got := svc.Handle(context.Background(), tok, "", "", nil, nil, 0); got != Fallback {
			t.Fatalf("Handle = %q, want %q", got, Fallback)
		}
		if len(events.records) != 0 {
			t.Fatalf("stat_event records = %d, want 0", len(events.records))
		}
	})

	t.Run("link_lookup_error", func(t *testing.T) {
		links := newMemLinks()
		links.err = errors.New("injected config-store failure")
		tok, err := Encrypt(testSecret, Payload{ID: 42, Slot: "home_grid_h", TS: 1750000020})
		if err != nil {
			t.Fatalf("Encrypt: %v", err)
		}
		events := &memEvents{}
		svc, logs := newTestService(links, events)

		if got := svc.Handle(context.Background(), tok, "", "", nil, nil, 0); got != Fallback {
			t.Fatalf("Handle = %q, want %q", got, Fallback)
		}
		if len(events.records) != 0 {
			t.Fatalf("stat_event records = %d, want 0", len(events.records))
		}
		if logs.Len() == 0 {
			t.Fatal("expected a warning log for the link-lookup failure")
		}
	})
}

// testG05StatEventFailure is the G05 fault injection: when the 15-ops
// stat_event write fails, the redirect target is still returned (only a warning
// is logged) — the click must never fail because analytics is down.
func testG05StatEventFailure(t *testing.T) {
	links := newMemLinks()
	const link = "https://promo.example.com/landing"
	links.set("home_grid_h", 42, link)
	tok, err := Encrypt(testSecret, Payload{ID: 42, Slot: "home_grid_h", TS: 1750000020})
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}

	events := &memEvents{err: errors.New("injected stat_event write failure")}
	svc, logs := newTestService(links, events)

	if got := svc.Handle(context.Background(), tok, "", "", nil, nil, 0); got != link {
		t.Fatalf("Handle = %q, want %q (stat_event failure must not change the redirect)", got, link)
	}
	if logs.Len() == 0 {
		t.Fatal("expected a warning log for the stat_event write failure")
	}
}

// testG05NoOpenRedirect verifies the target comes only from the database
// (LinkResolver) and never from the request: Handle must return either the
// resolved link or "/", never the raw token or any user-controlled value.
func testG05NoOpenRedirect(t *testing.T) {
	links := newMemLinks()
	links.set("home_grid_h", 42, "https://db.example.com/dest")

	cases := []struct {
		name  string
		token string
		want  string
	}{
		{"valid", mustToken(t, Payload{ID: 42, Slot: "home_grid_h", TS: 1750000020}), "https://db.example.com/dest"},
		{"invalid", "https://evil.example.com", Fallback},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			events := &memEvents{}
			svc, _ := newTestService(links, events)
			got := svc.Handle(context.Background(), tc.token, "", "", nil, nil, 0)
			if got != tc.want {
				t.Fatalf("Handle = %q, want %q", got, tc.want)
			}
			if strings.HasPrefix(got, "http") && !strings.HasPrefix(got, "https://db.example.com") {
				t.Fatalf("Handle leaked an out-of-band target %q", got)
			}
		})
	}
}

func mustToken(t *testing.T, p Payload) string {
	t.Helper()
	tok, err := Encrypt(testSecret, p)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	return tok
}
