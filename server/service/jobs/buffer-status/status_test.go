package bufferstatus

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/buffer"
	"github.com/redis/go-redis/v9"
)

// fakeStatusClient is an in-memory statusClient. A key absent from strings is a
// missing Valkey key (get returns redis.Nil); a hash absent from hashes is an
// empty hash (hlen returns 0); a pattern absent from scanned returns no keys.
// The *Err maps inject a single-shot failure per key/pattern to exercise the
// fail-closed paths.
type fakeStatusClient struct {
	strings map[string]string
	hashes  map[string]map[string]string
	scanned map[string][]string
	getErr  map[string]error
	hlenErr map[string]error
	scanErr map[string]error
}

func newFakeStatusClient() *fakeStatusClient {
	return &fakeStatusClient{
		strings: map[string]string{},
		hashes:  map[string]map[string]string{},
		scanned: map[string][]string{},
		getErr:  map[string]error{},
		hlenErr: map[string]error{},
		scanErr: map[string]error{},
	}
}

func (f *fakeStatusClient) get(_ context.Context, key string) (string, error) {
	if err, ok := f.getErr[key]; ok {
		return "", err
	}
	v, ok := f.strings[key]
	if !ok {
		return "", redis.Nil
	}
	return v, nil
}

func (f *fakeStatusClient) hlen(_ context.Context, key string) (int64, error) {
	if err, ok := f.hlenErr[key]; ok {
		return 0, err
	}
	return int64(len(f.hashes[key])), nil
}

func (f *fakeStatusClient) scanMatch(_ context.Context, pattern string) ([]string, error) {
	if err, ok := f.scanErr[pattern]; ok {
		return nil, err
	}
	return f.scanned[pattern], nil
}

func testRegistry() *buffer.Registry {
	return buffer.NewRegistry([]buffer.Entry{
		{Name: "vod_hits", Fields: []string{"hits"}},
		{Name: "vod_digg", Fields: []string{"up", "down"}},
	})
}

func TestRunReportsFullFieldSet(t *testing.T) {
	f := newFakeStatusClient()
	f.strings["buffer:pending:vod_hits"] = "7"
	f.hashes["buffer:counter:vod_hits:hits"] = map[string]string{"1": "5", "2": "2"}
	f.strings["buffer:last_flush:vod_hits"] = "1700000000"
	f.strings["buffer:pending:vod_digg"] = "0"
	f.hashes["buffer:counter:vod_digg:up"] = map[string]string{"9": "1"}
	f.hashes["buffer:counter:vod_digg:down"] = map[string]string{}

	cmd := newCommand(testRegistry(), f, "", 60, func() time.Time { return time.Unix(1700000005, 0) }, nil)
	rep, err := cmd.Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v, want nil", err)
	}
	if len(rep.Entries) != 2 {
		t.Fatalf("Run() entries = %d, want 2", len(rep.Entries))
	}

	vod := rep.Entries[0]
	if vod.Pending != 7 {
		t.Fatalf("vod_hits pending = %d, want 7", vod.Pending)
	}
	if len(vod.Fields) != 1 || vod.Fields[0].Field != "hits" || vod.Fields[0].Length != 2 {
		t.Fatalf("vod_hits fields = %+v, want hits=2", vod.Fields)
	}
	if vod.LastFlush == nil {
		t.Fatalf("vod_hits LastFlush = nil, want set")
	}

	digg := rep.Entries[1]
	if len(digg.Fields) != 2 || digg.Fields[0].Field != "up" || digg.Fields[0].Length != 1 || digg.Fields[1].Field != "down" || digg.Fields[1].Length != 0 {
		t.Fatalf("vod_digg fields = %+v, want up=1 down=0 in order", digg.Fields)
	}

	s := rep.Summary()
	for _, want := range []string{
		"vod_hits", "vod_digg",
		"pending(近似)",
		"hash[hits]",
		"hash[up]", "hash[down]",
		"遗留 flushing key",
		"最近刷写时间",
	} {
		if !strings.Contains(s, want) {
			t.Fatalf("Summary() missing %q:\n%s", want, s)
		}
	}
}

func TestRunNeverFlushedNoWarning(t *testing.T) {
	f := newFakeStatusClient()
	f.hashes["buffer:counter:vod_hits:hits"] = map[string]string{"1": "5"}

	cmd := newCommand(testRegistry(), f, "", 60, func() time.Time { return time.Unix(1700000000, 0) }, nil)
	rep, err := cmd.Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v, want nil", err)
	}
	s := rep.Summary()
	if !strings.Contains(s, "从未刷写") {
		t.Fatalf("Summary() missing 从未刷写:\n%s", s)
	}
	if strings.Contains(s, "警告") {
		t.Fatalf("Summary() should not contain 警告 for never-flushed buffer:\n%s", s)
	}
}

func TestRunStaleWarningAndErrorLog(t *testing.T) {
	f := newFakeStatusClient()
	f.strings["buffer:last_flush:vod_hits"] = "100" // epoch 100, now 200 → age 100
	// interval = 1 → threshold 10; age 100 > 10 → stale.

	var logged []string
	cmd := newCommand(testRegistry(), f, "", 1, func() time.Time { return time.Unix(200, 0) }, func(format string, args ...any) {
		logged = append(logged, format)
	})
	rep, err := cmd.Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v, want nil", err)
	}
	s := rep.Summary()
	if !strings.Contains(s, "警告") {
		t.Fatalf("Summary() missing 警告 for stale buffer:\n%s", s)
	}
	if !strings.Contains(s, "超过 interval×10（10 秒）") {
		t.Fatalf("Summary() missing threshold text:\n%s", s)
	}
	if len(logged) != 1 {
		t.Fatalf("error logger calls = %d, want 1", len(logged))
	}
}

func TestRunFreshWithinThresholdNoWarning(t *testing.T) {
	f := newFakeStatusClient()
	f.strings["buffer:last_flush:vod_hits"] = "195" // now 200, interval 60 → age 5 <= 600

	cmd := newCommand(testRegistry(), f, "", 60, func() time.Time { return time.Unix(200, 0) }, nil)
	rep, err := cmd.Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v, want nil", err)
	}
	if strings.Contains(rep.Summary(), "警告") {
		t.Fatalf("Summary() should not contain 警告 within threshold:\n%s", rep.Summary())
	}
}

func TestRunLeftoverFlushingKeyReported(t *testing.T) {
	f := newFakeStatusClient()
	f.scanned["buffer:counter:vod_hits:hits:flushing:*"] = []string{"buffer:counter:vod_hits:hits:flushing:1234"}

	cmd := newCommand(testRegistry(), f, "", 60, func() time.Time { return time.Unix(1700000000, 0) }, nil)
	rep, err := cmd.Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v, want nil", err)
	}
	if !rep.Entries[0].HasLeftover {
		t.Fatalf("vod_hits HasLeftover = false, want true")
	}
	if !strings.Contains(rep.Summary(), "遗留 flushing key: 是") {
		t.Fatalf("Summary() missing leftover=是:\n%s", rep.Summary())
	}
}

func TestRunFailClosed(t *testing.T) {
	t.Run("nil_registry", func(t *testing.T) {
		cmd := newCommand(nil, newFakeStatusClient(), "", 60, time.Now, nil)
		if _, err := cmd.Run(context.Background()); err == nil {
			t.Fatalf("Run() with nil registry = nil error, want fail-closed error")
		}
	})

	t.Run("nil_rdb", func(t *testing.T) {
		cmd := newCommand(testRegistry(), nil, "", 60, time.Now, nil)
		if _, err := cmd.Run(context.Background()); err == nil {
			t.Fatalf("Run() with nil rdb = nil error, want fail-closed error")
		}
	})

	t.Run("get_pending_error", func(t *testing.T) {
		f := newFakeStatusClient()
		f.getErr["buffer:pending:vod_hits"] = errors.New("boom")
		cmd := newCommand(testRegistry(), f, "", 60, time.Now, nil)
		if _, err := cmd.Run(context.Background()); err == nil {
			t.Fatalf("Run() with pending read error = nil, want error")
		}
	})

	t.Run("get_last_flush_error", func(t *testing.T) {
		f := newFakeStatusClient()
		f.getErr["buffer:last_flush:vod_hits"] = errors.New("boom")
		cmd := newCommand(testRegistry(), f, "", 60, time.Now, nil)
		if _, err := cmd.Run(context.Background()); err == nil {
			t.Fatalf("Run() with last-flush read error = nil, want error")
		}
	})

	t.Run("hlen_error", func(t *testing.T) {
		f := newFakeStatusClient()
		f.hlenErr["buffer:counter:vod_hits:hits"] = errors.New("boom")
		cmd := newCommand(testRegistry(), f, "", 60, time.Now, nil)
		if _, err := cmd.Run(context.Background()); err == nil {
			t.Fatalf("Run() with hlen error = nil, want error")
		}
	})

	t.Run("scan_error", func(t *testing.T) {
		f := newFakeStatusClient()
		f.scanErr["buffer:counter:vod_hits:hits:flushing:*"] = errors.New("boom")
		cmd := newCommand(testRegistry(), f, "", 60, time.Now, nil)
		if _, err := cmd.Run(context.Background()); err == nil {
			t.Fatalf("Run() with scan error = nil, want error")
		}
	})
}

func TestRunMalformedValuesCoercedToZero(t *testing.T) {
	f := newFakeStatusClient()
	f.strings["buffer:pending:vod_hits"] = "not-a-number"

	cmd := newCommand(testRegistry(), f, "", 60, func() time.Time { return time.Unix(1700000000, 0) }, nil)
	rep, err := cmd.Run(context.Background())
	if err != nil {
		t.Fatalf("Run() error = %v, want nil", err)
	}
	if rep.Entries[0].Pending != 0 {
		t.Fatalf("malformed pending = %d, want 0", rep.Entries[0].Pending)
	}
}

func TestDefaultIntervalFallback(t *testing.T) {
	cmd := New(testRegistry(), nil, "", 0)
	if cmd.interval != DefaultInterval {
		t.Fatalf("New(interval=0).interval = %d, want %d", cmd.interval, DefaultInterval)
	}
	cmd = New(testRegistry(), nil, "", -5)
	if cmd.interval != DefaultInterval {
		t.Fatalf("New(interval=-5).interval = %d, want %d", cmd.interval, DefaultInterval)
	}
}
