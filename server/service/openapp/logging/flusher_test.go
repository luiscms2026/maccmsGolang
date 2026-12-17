package logging

import (
	"context"
	"encoding/base64"
	"testing"
	"time"

	"gorm.io/gorm"
)

// TestFlusherExpandsCountIntoRows locks the append-only expansion: a member
// with count=2 becomes two rows; count=1 becomes one; created_at is the flush
// moment.
func TestFlusherExpandsCountIntoRows(t *testing.T) {
	db := openLogDB(t)
	f := NewOpenAppLogFlusher()
	now := time.Date(2026, 9, 22, 12, 0, 0, 0, time.UTC)
	f.now = func() time.Time { return now }

	flush(t, db, f, map[string]map[string]uint32{
		"7|deadbeef|GET|200|203.0.113.5|" + b64("/openapi/v1/content/vod"): {FieldCount: 2},
		"9|cafebabe|POST|429|2001:db8::1|" + b64("/openapi/v1/ingest/vod"): {FieldCount: 1},
	})

	var rows []openAppLogRow
	if err := db.Order("id").Find(&rows).Error; err != nil {
		t.Fatalf("find rows: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3 (2 + 1 expanded)", len(rows))
	}
	if rows[0].AppID != 7 || rows[0].AppKey != "deadbeef" || rows[0].Method != "GET" ||
		rows[0].Path != "/openapi/v1/content/vod" || rows[0].StatusCode != 200 ||
		rows[0].IP != "203.0.113.5" {
		t.Fatalf("rows[0] = %+v, want decoded dimensions", rows[0])
	}
	if rows[1].AppID != 7 || rows[1].Path != "/openapi/v1/content/vod" {
		t.Fatalf("rows[1] = %+v, want second expansion of the same member", rows[1])
	}
	if rows[2].AppID != 9 || rows[2].StatusCode != 429 {
		t.Fatalf("rows[2] = %+v, want the POST member", rows[2])
	}
	for _, r := range rows {
		if !r.CreatedAt.Equal(now) {
			t.Fatalf("created_at = %v, want flush time %v", r.CreatedAt, now)
		}
	}
}

// TestFlusherSkipsZeroAndMalformed locks the defensive drops: count=0 and a
// member not produced by member() are skipped without failing the chunk.
func TestFlusherSkipsZeroAndMalformed(t *testing.T) {
	db := openLogDB(t)
	f := NewOpenAppLogFlusher()

	flush(t, db, f, map[string]map[string]uint32{
		"1|k|GET|200|ip|aGk=":      {FieldCount: 1},
		"2|k|GET|200|ip|aGk=":      {FieldCount: 0}, // zero → skipped
		"malformed":                {FieldCount: 3}, // wrong shape → skipped
		"x|k|GET|200|ip|aGk=":      {FieldCount: 1}, // non-numeric app_id → skipped
		"1|k|GET|200|ip|!!!bad!!!": {FieldCount: 1}, // bad base64 → empty path (kept)
	})

	var rows []openAppLogRow
	if err := db.Order("id").Find(&rows).Error; err != nil {
		t.Fatalf("find rows: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2 (one valid + one empty-path)", len(rows))
	}
	paths := map[string]bool{}
	for _, r := range rows {
		if r.AppID != 1 {
			t.Fatalf("row.AppID = %d, want 1", r.AppID)
		}
		paths[r.Path] = true
	}
	if !paths["hi"] {
		t.Fatalf("paths = %v, want the valid base64 member decoded to 'hi'", paths)
	}
	if !paths[""] {
		t.Fatalf("paths = %v, want the bad-base64 member kept with empty path ('') ", paths)
	}
}

// TestFlusherTruncatesColumns locks the v11 mb_substr width clamps.
func TestFlusherTruncatesColumns(t *testing.T) {
	db := openLogDB(t)
	f := NewOpenAppLogFlusher()

	long := make([]rune, 300)
	for i := range long {
		long[i] = '界'
	}
	longPath := string(long)

	flush(t, db, f, map[string]map[string]uint32{
		"1|k|GET|200|ip|" + b64(longPath): {FieldCount: 1},
	})

	var row openAppLogRow
	if err := db.First(&row).Error; err != nil {
		t.Fatalf("first row: %v", err)
	}
	if got := len([]rune(row.Path)); got != maxPathLen {
		t.Fatalf("path rune len = %d, want %d (truncated)", got, maxPathLen)
	}
}

// TestFlusherEmptyChunk locks the no-op path.
func TestFlusherEmptyChunk(t *testing.T) {
	db := openLogDB(t)
	f := NewOpenAppLogFlusher()
	if err := f.UpsertChunk(context.Background(), db, nil); err != nil {
		t.Fatalf("UpsertChunk(nil) = %v, want nil", err)
	}
	if err := f.UpsertChunk(context.Background(), db, map[string]map[string]uint32{}); err != nil {
		t.Fatalf("UpsertChunk(empty) = %v, want nil", err)
	}
}

// TestEntryAndRegistry locks the buffer registry helpers the integrator merges.
func TestEntryAndRegistry(t *testing.T) {
	e := Entry()
	if e.Name != BufferName {
		t.Fatalf("Entry.Name = %q, want %q", e.Name, BufferName)
	}
	if len(e.Fields) != 1 || e.Fields[0] != FieldCount {
		t.Fatalf("Entry.Fields = %v, want [count]", e.Fields)
	}
	if e.Flusher.Name() != BufferName {
		t.Fatalf("Entry.Flusher.Name = %q, want %q", e.Flusher.Name(), BufferName)
	}
	reg := Registry()
	if got := reg.Names(); len(got) != 1 || got[0] != BufferName {
		t.Fatalf("Registry.Names = %v, want [open_app_log]", got)
	}
}

// flush drives one chunk through the Flusher against the given db (standing in
// for the D16 bufferflush.Service, which drains the same member=>count shape).
func flush(t *testing.T, db *gorm.DB, f *OpenAppLogFlusher, rows map[string]map[string]uint32) {
	t.Helper()
	if err := f.UpsertChunk(context.Background(), db, rows); err != nil {
		t.Fatalf("UpsertChunk: %v", err)
	}
}

// b64 returns the standard base64 encoding of s (v11 base64_encode).
func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }
