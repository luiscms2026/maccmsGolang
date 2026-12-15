package images

import (
	"encoding/json"
	"reflect"
	"testing"
)

// ---- PicReplaceable -----------------------------------------------------

func TestPicReplaceable(t *testing.T) {
	tests := []struct {
		name   string
		newPic string
		oldPic string
		want   bool
	}{
		{"new empty never replaces", "", "", false},
		{"new empty with remote old", "", "http://a/b.jpg", false},
		{"new empty with localised old", "", "collect/1/202501/x.jpg", false},
		{"old empty and new remote", "http://a/b.jpg", "", true},
		{"old empty and new local-ish", "collect/1/202501/x.jpg", "", true},
		{"remote old differs", "http://a/c.jpg", "http://a/b.jpg", true},
		{"remote old equal", "http://a/b.jpg", "http://a/b.jpg", false},
		{"localised old not overwritten", "http://a/c.jpg", "collect/1/202501/x.jpg", false},
		{"localised old equal value", "collect/1/202501/x.jpg", "collect/1/202501/x.jpg", false},
		{"old with #err marker allows retry", "http://a/b.jpg", "http://a/b.jpg#err", true},
		{"old with #err marker and new differs", "http://a/c.jpg", "http://a/b.jpg#err", true},
		{"https prefix counts as remote", "https://a/c.jpg", "https://a/b.jpg", true},
		{"uppercase HTTP old is treated as localised (v11 str_starts_with is case-sensitive)", "http://a/c.jpg", "HTTP://a/b.jpg", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := PicReplaceable(tt.newPic, tt.oldPic); got != tt.want {
				t.Fatalf("PicReplaceable(%q, %q) = %v, want %v", tt.newPic, tt.oldPic, got, tt.want)
			}
		})
	}
}

// ---- SyncPolicy.Enabled -------------------------------------------------

// mapConfig is a synthetic collect-scope config backed by a map.
type mapConfig map[string]bool

func (m mapConfig) Bool(key string) bool { return m[key] }

func TestSyncPolicyEnabled(t *testing.T) {
	cfg := mapConfig{
		"sync_pic_vod":     true,
		"sync_pic_art":     false,
		"sync_pic_actor":   true,
		"sync_pic_website": false,
		// manga/role absent -> default false
	}
	p := NewSyncPolicy(cfg)

	tests := []struct {
		name       string
		syncPicOpt int
		mid        int
		want       bool
	}{
		{"opt 1 always on", 1, MIDVod, true},
		{"opt 1 on for unknown mid", 1, 999, true},
		{"opt 2 always off", 2, MIDVod, false},
		{"opt 2 off for known-on type", 2, MIDVod, false},
		{"opt 0 follows global on", 0, MIDVod, true},
		{"opt 0 follows global off", 0, MIDArt, false},
		{"opt 0 absent key defaults off", 0, MIDManga, false},
		{"opt 0 actor on", 0, MIDActor, true},
		{"opt 0 website off", 0, MIDWebsite, false},
		{"opt 0 role absent defaults off", 0, MIDRole, false},
		{"opt 0 unknown mid off", 0, 999, false},
		{"unexpected opt falls back to global", 3, MIDVod, true},
		{"unexpected opt falls back to global off", 3, MIDArt, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := p.Enabled(tt.syncPicOpt, tt.mid); got != tt.want {
				t.Fatalf("Enabled(%d, %d) = %v, want %v", tt.syncPicOpt, tt.mid, got, tt.want)
			}
		})
	}
}

func TestSyncPolicyNilConfigFollowGlobalIsOff(t *testing.T) {
	p := NewSyncPolicy(nil)
	if got := p.Enabled(0, MIDVod); got != false {
		t.Fatalf("Enabled(0, MIDVod) with nil config = %v, want false", got)
	}
	if got := p.Enabled(1, MIDVod); got != true {
		t.Fatalf("Enabled(1, MIDVod) with nil config = %v, want true", got)
	}
}

// ---- Dispatcher.Dispatch ------------------------------------------------

// recordingQueue records every PushImage payload for assertions.
type recordingQueue struct {
	pushes []ImageJobData
}

func (q *recordingQueue) PushImage(data ImageJobData) { q.pushes = append(q.pushes, data) }

func intPtr(v int) *int       { return &v }
func strPtr(v string) *string { return &v }

// TestImageJobDataJSONShapeMatchesV11QueuePayload guards the collect.image
// queue payload contract: v11 ImageJob::fire reads $data['mid'], $data['id'],
// $data['field'] and $data['url']. A JSON-encoding queue adapter must therefore
// marshal ImageJobData to exactly those lowercase keys (not the exported Go
// field names Mid/ID/Field/URL).
func TestImageJobDataJSONShapeMatchesV11QueuePayload(t *testing.T) {
	payload := ImageJobData{Mid: MIDVod, ID: 7, Field: "pic", URL: "http://a/b.jpg"}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	want := map[string]any{
		"mid":   float64(MIDVod),
		"id":    float64(7),
		"field": "pic",
		"url":   "http://a/b.jpg",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("marshalled payload = %v, want %v", got, want)
	}
}

func TestDispatcherDispatch(t *testing.T) {
	cfg := mapConfig{"sync_pic_vod": true, "sync_pic_art": false}
	policy := NewSyncPolicy(cfg)

	t.Run("dispatches remote http cover", func(t *testing.T) {
		q := &recordingQueue{}
		d := NewDispatcher(policy, q)
		if got := d.Dispatch(0, MIDVod, 7, "http://a/b.jpg"); got != true {
			t.Fatalf("Dispatch = %v, want true", got)
		}
		if len(q.pushes) != 1 {
			t.Fatalf("pushes = %d, want 1", len(q.pushes))
		}
		want := ImageJobData{Mid: MIDVod, ID: 7, Field: "pic", URL: "http://a/b.jpg"}
		if q.pushes[0] != want {
			t.Fatalf("push = %+v, want %+v", q.pushes[0], want)
		}
	})

	t.Run("https and uppercase schemes count as remote", func(t *testing.T) {
		for _, url := range []string{"https://a/b.jpg", "HTTP://a/b.jpg", "HtTpS://a/b.jpg"} {
			q := &recordingQueue{}
			d := NewDispatcher(policy, q)
			if got := d.Dispatch(0, MIDVod, 7, url); got != true {
				t.Fatalf("Dispatch(%q) = %v, want true", url, got)
			}
			if len(q.pushes) != 1 {
				t.Fatalf("Dispatch(%q) pushes = %d, want 1", url, len(q.pushes))
			}
		}
	})

	t.Run("non-http url not dispatched", func(t *testing.T) {
		for _, url := range []string{"ftp://a/b.jpg", "//a/b.jpg", "http", "", "javascript://alert(1)", "https:/a/b.jpg"} {
			q := &recordingQueue{}
			d := NewDispatcher(policy, q)
			if got := d.Dispatch(0, MIDVod, 7, url); got != false {
				t.Fatalf("Dispatch(%q) = %v, want false", url, got)
			}
			if len(q.pushes) != 0 {
				t.Fatalf("Dispatch(%q) pushed %d jobs, want 0", url, len(q.pushes))
			}
		}
	})

	t.Run("policy off not dispatched", func(t *testing.T) {
		q := &recordingQueue{}
		d := NewDispatcher(policy, q)
		if got := d.Dispatch(0, MIDArt, 7, "http://a/b.jpg"); got != false {
			t.Fatalf("Dispatch = %v, want false", got)
		}
		if got := d.Dispatch(2, MIDVod, 7, "http://a/b.jpg"); got != false {
			t.Fatalf("Dispatch(opt=2) = %v, want false", got)
		}
		if len(q.pushes) != 0 {
			t.Fatalf("pushes = %d, want 0", len(q.pushes))
		}
	})

	t.Run("non-positive id not dispatched", func(t *testing.T) {
		for _, id := range []int{0, -1} {
			q := &recordingQueue{}
			d := NewDispatcher(policy, q)
			if got := d.Dispatch(0, MIDVod, id, "http://a/b.jpg"); got != false {
				t.Fatalf("Dispatch(id=%d) = %v, want false", id, got)
			}
			if len(q.pushes) != 0 {
				t.Fatalf("Dispatch(id=%d) pushed %d jobs, want 0", id, len(q.pushes))
			}
		}
	})

	t.Run("nil queue short-circuits to false", func(t *testing.T) {
		d := NewDispatcher(policy, nil)
		if got := d.Dispatch(0, MIDVod, 7, "http://a/b.jpg"); got != false {
			t.Fatalf("Dispatch with nil queue = %v, want false", got)
		}
	})
}

func TestDispatcherDispatchIngestResult(t *testing.T) {
	cfg := mapConfig{"sync_pic_vod": true, "sync_pic_art": false}
	policy := NewSyncPolicy(cfg)

	mkResult := func(outcome string, id, mid *int, pic *string) IngestResult {
		return IngestResult{Outcome: outcome, ID: id, Mid: mid, PicURL: pic}
	}

	t.Run("inserted with all fields dispatches", func(t *testing.T) {
		q := &recordingQueue{}
		d := NewDispatcher(policy, q)
		res := mkResult(OutcomeInserted, intPtr(3), intPtr(MIDVod), strPtr("http://a/b.jpg"))
		if got := d.DispatchIngestResult(0, res); got != true {
			t.Fatalf("DispatchIngestResult = %v, want true", got)
		}
		if len(q.pushes) != 1 {
			t.Fatalf("pushes = %d, want 1", len(q.pushes))
		}
	})

	t.Run("updated with all fields dispatches", func(t *testing.T) {
		q := &recordingQueue{}
		d := NewDispatcher(policy, q)
		res := mkResult(OutcomeUpdated, intPtr(3), intPtr(MIDVod), strPtr("http://a/b.jpg"))
		if got := d.DispatchIngestResult(0, res); got != true {
			t.Fatalf("DispatchIngestResult = %v, want true", got)
		}
	})

	t.Run("non inserted/updated outcome not dispatched", func(t *testing.T) {
		for _, outcome := range []string{"skipped", "failed", ""} {
			q := &recordingQueue{}
			d := NewDispatcher(policy, q)
			res := mkResult(outcome, intPtr(3), intPtr(MIDVod), strPtr("http://a/b.jpg"))
			if got := d.DispatchIngestResult(0, res); got != false {
				t.Fatalf("DispatchIngestResult(%q) = %v, want false", outcome, got)
			}
			if len(q.pushes) != 0 {
				t.Fatalf("DispatchIngestResult(%q) pushed %d jobs, want 0", outcome, len(q.pushes))
			}
		}
	})

	t.Run("missing field blocks dispatch", func(t *testing.T) {
		cases := []struct {
			name string
			res  IngestResult
		}{
			{"missing pic_url", mkResult(OutcomeInserted, intPtr(3), intPtr(MIDVod), nil)},
			{"missing id", mkResult(OutcomeInserted, nil, intPtr(MIDVod), strPtr("http://a/b.jpg"))},
			{"missing mid", mkResult(OutcomeInserted, intPtr(3), nil, strPtr("http://a/b.jpg"))},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				q := &recordingQueue{}
				d := NewDispatcher(policy, q)
				if got := d.DispatchIngestResult(0, tc.res); got != false {
					t.Fatalf("DispatchIngestResult = %v, want false", got)
				}
				if len(q.pushes) != 0 {
					t.Fatalf("pushes = %d, want 0", len(q.pushes))
				}
			})
		}
	})

	t.Run("policy off blocks inserted dispatch", func(t *testing.T) {
		q := &recordingQueue{}
		d := NewDispatcher(policy, q)
		res := mkResult(OutcomeInserted, intPtr(3), intPtr(MIDArt), strPtr("http://a/b.jpg"))
		if got := d.DispatchIngestResult(0, res); got != false {
			t.Fatalf("DispatchIngestResult = %v, want false", got)
		}
		if len(q.pushes) != 0 {
			t.Fatalf("pushes = %d, want 0", len(q.pushes))
		}
	})

	t.Run("non-http pic_url blocks dispatch", func(t *testing.T) {
		q := &recordingQueue{}
		d := NewDispatcher(policy, q)
		res := mkResult(OutcomeInserted, intPtr(3), intPtr(MIDVod), strPtr("ftp://a/b.jpg"))
		if got := d.DispatchIngestResult(0, res); got != false {
			t.Fatalf("DispatchIngestResult = %v, want false", got)
		}
	})
}
