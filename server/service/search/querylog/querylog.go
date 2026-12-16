// Package querylog implements the D04 search query log slice: the async
// accumulation of validated searches into the search_query_log buffer, the
// (user_id, mid, wd) dedupe via a Valkey SET NX EX slot, and the hot-words
// refresh that drains the buffer into the table and invalidates the hot cache.
//
// It mirrors v11 SearchService::logFromParam / refreshHotWords
// (app/common/service/SearchService.php:559-631) and
// app/common/buffer/flusher/SearchQueryLogFlusher.php.
//
// The write side (Recorder) accumulates one query into the D16 CounterBuffer
// under buffer name "search_query_log" with a single field "count": the member
// encodes every dimension as "<user_id>|<mid>|<lang>|<keyword>" (keyword placed
// last so any '|' inside it survives the 4-segment decode), and "count" records
// how many times that exact combination appeared within the flush window. The
// read side (Flusher) decodes each member and expands "count" into that many
// INSERT rows — search_query_log is an append-only log, not a merged counter.
//
// The package is self-contained: persistence and Valkey are expressed through
// narrow interfaces (Buffer / SetNXer / FlushService / HotCache) so the
// integrator wires the real CounterBuffer, the Valkey client, the D16
// bufferflush.Service and the CacheKey bumpDomain without editing this package;
// tests run against in-memory fakes. No database, cache or real data is
// touched here.
//
// Out of scope here and left to the integrator: registering the flusher into
// the shared buffer registry (bufferflush.DefaultRegistry), calling Record
// from SearchService.search after validation passes (never from suggest), and
// wiring RefreshHotWords into the admin refresh-hot endpoint / search:hot-refresh
// command.
package querylog

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	// BufferName is the CounterBuffer name (v11 config/buffer.php
	// search_query_log). The write and flush halves must agree on it.
	BufferName = "search_query_log"

	// FieldCount is the single accumulation field: how many times a member
	// (one exact dimension combination) appeared in the flush window.
	FieldCount = "count"

	// MidAll is the mid value for module=all (v11 SearchService::MID_ALL): a
	// cross-module search is recorded as one row, not one row per module, so it
	// is not triple-weighted in the hot-words aggregation.
	MidAll = 0

	// DefaultDedupeSec is the dedupe window fallback when
	// config.search.query_log_dedupe_sec is absent (v11 `?? 120`).
	DefaultDedupeSec = 120

	// MinDedupeSec is the dedupe window lower bound (v11 `max(30, ...)`): the
	// operator cannot shrink the window below 30 seconds.
	MinDedupeSec = 30

	// maxKeywordRunes is the search_query_log.keyword column width (128); the
	// flusher defensively truncates here even though SearchService already
	// limits wd to 50 runes.
	maxKeywordRunes = 128
)

// moduleMid mirrors v11 SearchService::MID_MAP (1=vod 2=art 3=topic 8=actor
// 9=role 11=website 12=manga), consistent with the search_query_log.mid
// comment and MeiliMid.
var moduleMid = map[string]int{
	"vod": 1, "art": 2, "topic": 3, "actor": 8, "role": 9, "website": 11, "manga": 12,
}

// Mid returns the search_query_log.mid value for a content module name and
// whether the module is known. It is the single owner of the module→mid mapping
// (v11 SearchService::MID_MAP), shared by the Recorder and any caller that
// needs the authoritative mid.
func Mid(module string) (int, bool) {
	m, ok := moduleMid[module]
	return m, ok
}

// DedupeKey returns the Valkey dedupe slot key for one (user_id, mid, wd)
// tuple (v11 `search-log-dedupe:{userId}:{mid}:{md5(wd)}`). The md5 hash keeps
// arbitrary user keywords (including ':' and very long strings) out of the key
// name space while preserving exact-match dedupe. It is a fixed runtime signal
// key, not a domain-cache key: the caller applies the project/environment key
// prefix before sending.
func DedupeKey(userID int64, mid int, wd string) string {
	return "search-log-dedupe:" + strconv.FormatInt(userID, 10) + ":" + strconv.Itoa(mid) + ":" + md5Hex(wd)
}

// member encodes one query's dimensions for the CounterBuffer hash (v11
// SearchQueryLogFlusher member encoding): user_id and mid are pure integers,
// lang is one of the fixed LangCode enum, and keyword is placed last so the
// flusher's 4-segment split keeps any '|' inside it intact.
func member(userID int64, mid int, lang, wd string) string {
	return fmt.Sprintf("%d|%d|%s|%s", userID, mid, lang, wd)
}

// md5Hex returns the lowercase hex MD5 of s (v11 md5()).
func md5Hex(s string) string {
	sum := md5.Sum([]byte(s))
	return hex.EncodeToString(sum[:])
}

// Input is one validated search to (optionally) record. The caller only invokes
// Record after search() validation has passed (never for suggest), exactly as
// v11 logFromParam is called after assertNoUnknownKeys/assertKeyword/
// assertEnabled/assertVerified.
type Input struct {
	// Wd is the trimmed, length-limited search keyword.
	Wd string
	// Modules is the resolved module list (query.NormalizeList output): a
	// single-element list for a concrete module, or the full module list for
	// module=all.
	Modules []string
	// Lang is the resolved search language prefix ("" means no logging).
	Lang string
	// UserID is the resolved member id; 0 for guests/invalid tokens.
	UserID int64

	// Enabled is config.search.query_log. false short-circuits: no Valkey
	// write at all (v11 isQueryLogEnabled).
	Enabled bool
	// DedupeSec is config.search.query_log_dedupe_sec; values <= 0 fall back
	// to DefaultDedupeSec (v11 `?? 120` for an absent config), values below
	// MinDedupeSec are clamped up (v11 max(30, ...)).
	DedupeSec int
}

// Buffer is the async write-side boundary for the query log: it accumulates one
// query into the CounterBuffer counter hash (v11
// CounterBuffer::incr('search_query_log', member, 'count', 1)). The integrator
// adapts the D16 jobs/buffer CounterBuffer; tests use an in-memory fake.
type Buffer interface {
	// Incr adds by to the pending count for member.
	Incr(ctx context.Context, member string, by uint32) error
}

// SetNXer is the Valkey dedupe boundary (v11 `SET key 1 NX EX seconds`): it
// sets key only when it does not exist and reports whether it did. The
// integrator adapts a go-redis client; tests use an in-memory fake.
type SetNXer interface {
	SetNX(ctx context.Context, key, value string, ttl time.Duration) (bool, error)
}

// Recorder records validated searches into the async query-log buffer with the
// (user_id, mid, wd) dedupe window. It owns no Valkey key directly: keys are
// built by DedupeKey and passed to the SetNXer, and members are accumulated by
// the Buffer (which owns the CounterBuffer key scheme).
type Recorder struct {
	buf    Buffer
	dedupe SetNXer
}

// NewRecorder returns a Recorder backed by buf (accumulation) and dedupe (the
// SET NX EX slot). dedupe may be nil to disable the dedupe slot and always
// record; a nil buf is a programming error that Record rejects.
func NewRecorder(buf Buffer, dedupe SetNXer) *Recorder {
	return &Recorder{buf: buf, dedupe: dedupe}
}

// Record logs one validated search if enabled, mirroring v11 logFromParam:
//
//   - Enabled=false or Lang=="" returns nil with no Valkey write.
//   - mid = MidAll (0) unless Modules is exactly one concrete module, in which
//     case mid = Mid(Modules[0]). A single unknown module (unreachable after
//     query validation) is skipped.
//   - The dedupe slot (user_id, mid, wd) is claimed with SET NX EX for
//     max(MinDedupeSec, DedupeSec) seconds (DedupeSec<=0 → DefaultDedupeSec,
//     v11 `?? 120`); an already-held slot means this
//     exact search was recorded within the window, so it is skipped. A Valkey
//     failure claims the slot optimistically and still records (v11 catches
//     RedisException and returns true; v10 Cache::get failure also records).
//   - The member "<user_id>|<mid>|<lang>|<wd>" is accumulated with +1.
//
// Record returns the accumulation error (a real Buffer failure). The v11
// logFromParam is fire-and-forget and never fails the search; the caller keeps
// that contract by treating a non-nil error as non-fatal (log/skip), never by
// turning the search into a failure.
func (r *Recorder) Record(ctx context.Context, in Input) error {
	if !in.Enabled || in.Lang == "" {
		return nil
	}
	if r.buf == nil {
		return fmt.Errorf("querylog: Recorder.buf is nil")
	}

	mid := MidAll
	if len(in.Modules) == 1 {
		m, ok := Mid(in.Modules[0])
		if !ok {
			// Unreachable: Modules is pre-validated by the query slice. Never
			// record a bogus mid.
			return nil
		}
		mid = m
	}

	sec := in.DedupeSec
	if sec <= 0 {
		sec = DefaultDedupeSec
	}
	if sec < MinDedupeSec {
		sec = MinDedupeSec
	}
	ttl := time.Duration(sec) * time.Second

	if r.dedupe != nil {
		claimed, err := r.dedupe.SetNX(ctx, DedupeKey(in.UserID, mid, in.Wd), "1", ttl)
		if err == nil && !claimed {
			return nil // dedupe window: already recorded this exact search
		}
		// err != nil: Valkey down — record anyway (v11 optimistic claim).
	}

	return r.buf.Incr(ctx, member(in.UserID, mid, in.Lang, in.Wd), 1)
}

// truncateRunes truncates s to at most n Unicode code points (v11 mb_substr's
// character counting), used by the flusher's defensive keyword width clamp.
func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// splitMember decodes one member into its four dimensions. It returns ok=false
// for a member not in the "<user_id>|<mid>|<lang>|<keyword>" shape (only the
// flusher itself produces members, so this is a defensive drop, never a hard
// error). keyword keeps any '|' it contains because the split is capped at 4.
func splitMember(m string) (userID int64, mid int, lang, keyword string, ok bool) {
	parts := strings.SplitN(m, "|", 4)
	if len(parts) != 4 {
		return 0, 0, "", "", false
	}
	uid, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, 0, "", "", false
	}
	mi, err := strconv.ParseInt(parts[1], 10, 8)
	if err != nil {
		return 0, 0, "", "", false
	}
	return uid, int(mi), parts[2], parts[3], true
}
