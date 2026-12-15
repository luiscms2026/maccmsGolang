package hot

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestAggregate(t *testing.T) {
	t.Run("count desc then keyword asc", func(t *testing.T) {
		rows := []LogRow{
			{Keyword: "alpha", CreatedAt: time.Unix(100, 0)},
			{Keyword: "beta", CreatedAt: time.Unix(101, 0)},
			{Keyword: "alpha", CreatedAt: time.Unix(102, 0)},
			{Keyword: "gamma", CreatedAt: time.Unix(103, 0)},
			{Keyword: "beta", CreatedAt: time.Unix(104, 0)},
			{Keyword: "alpha", CreatedAt: time.Unix(105, 0)},
		}
		got := Aggregate(rows, 10)
		want := []HotWord{
			{Keyword: "alpha", Count: 3},
			{Keyword: "beta", Count: 2},
			{Keyword: "gamma", Count: 1},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Aggregate() = %#v, want %#v", got, want)
		}
	})

	t.Run("equal count tiebreak is lexical", func(t *testing.T) {
		rows := []LogRow{
			{Keyword: "zzz", CreatedAt: time.Unix(1, 0)},
			{Keyword: "aaa", CreatedAt: time.Unix(2, 0)},
			{Keyword: "mmm", CreatedAt: time.Unix(3, 0)},
		}
		got := Aggregate(rows, 10)
		want := []HotWord{
			{Keyword: "aaa", Count: 1},
			{Keyword: "mmm", Count: 1},
			{Keyword: "zzz", Count: 1},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Aggregate() = %#v, want %#v", got, want)
		}
	})

	t.Run("empty keyword dropped", func(t *testing.T) {
		rows := []LogRow{
			{Keyword: "", CreatedAt: time.Unix(1, 0)},
			{Keyword: "only", CreatedAt: time.Unix(2, 0)},
		}
		got := Aggregate(rows, 10)
		want := []HotWord{{Keyword: "only", Count: 1}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Aggregate() = %#v, want %#v", got, want)
		}
	})

	t.Run("limit truncates", func(t *testing.T) {
		rows := []LogRow{
			{Keyword: "a", CreatedAt: time.Unix(1, 0)},
			{Keyword: "b", CreatedAt: time.Unix(2, 0)},
			{Keyword: "c", CreatedAt: time.Unix(3, 0)},
		}
		got := Aggregate(rows, 2)
		if len(got) != 2 {
			t.Fatalf("Aggregate() len = %d, want 2", len(got))
		}
		want := []HotWord{{Keyword: "a", Count: 1}, {Keyword: "b", Count: 1}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Aggregate() = %#v, want %#v", got, want)
		}
	})

	t.Run("limit below one yields empty", func(t *testing.T) {
		rows := []LogRow{{Keyword: "a", CreatedAt: time.Unix(1, 0)}}
		if got := Aggregate(rows, 0); len(got) != 0 {
			t.Fatalf("Aggregate(rows, 0) = %#v, want empty", got)
		}
	})

	t.Run("empty input", func(t *testing.T) {
		if got := Aggregate(nil, 10); len(got) != 0 {
			t.Fatalf("Aggregate(nil) = %#v, want empty", got)
		}
	})
}

func TestSince(t *testing.T) {
	now := time.Date(2026, 2, 15, 12, 0, 0, 0, time.UTC)

	if got, want := Since(now, 1), time.Date(2026, 2, 14, 12, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("Since(now, 1) = %v, want %v", got, want)
	}
	if got, want := Since(now, 30), time.Date(2026, 1, 16, 12, 0, 0, 0, time.UTC); !got.Equal(want) {
		t.Fatalf("Since(now, 30) = %v, want %v", got, want)
	}
}

func TestParseConfigWords(t *testing.T) {
	t.Run("full-width comma folded and split", func(t *testing.T) {
		items := []string{"动作片，喜剧", "科幻,悬疑"}
		got := ParseConfigWords(items, nil)
		want := []string{"动作片", "喜剧", "科幻", "悬疑"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseConfigWords() = %#v, want %#v", got, want)
		}
	})

	t.Run("trim and drop empty, preserve order and duplicates", func(t *testing.T) {
		items := []string{" a ,,b， ", "a", ""}
		got := ParseConfigWords(items, nil)
		want := []string{"a", "b", "a"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseConfigWords() = %#v, want %#v", got, want)
		}
	})

	t.Run("clean hook applied before trim", func(t *testing.T) {
		items := []string{" <b>hot</b> "}
		clean := func(s string) string {
			if s == " <b>hot</b> " {
				return "<b>hot</b>"
			}
			return s
		}
		got := ParseConfigWords(items, clean)
		// clean returns a value that TrimSpace leaves unchanged; it must not
		// trim the interior spaces, only surrounding ones.
		want := []string{"<b>hot</b>"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("ParseConfigWords() = %#v, want %#v", got, want)
		}
	})

	t.Run("empty input", func(t *testing.T) {
		if got := ParseConfigWords(nil, nil); len(got) != 0 {
			t.Fatalf("ParseConfigWords(nil) = %#v, want empty", got)
		}
	})
}

// memRepo is an in-memory Repository for tests with synthetic values only.
type memRepo struct {
	rows  []LogRow
	items []string

	gotSince *time.Time // records the since the service passed to LogRows
}

func (m *memRepo) LogRows(_ context.Context, since time.Time) ([]LogRow, error) {
	if m.gotSince != nil {
		*m.gotSince = since
	}
	return append([]LogRow(nil), m.rows...), nil
}

func (m *memRepo) ConfigHotWords(context.Context) ([]string, error) {
	return append([]string(nil), m.items...), nil
}

func TestServiceHotWords(t *testing.T) {
	now := time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)
	var gotSince time.Time
	repo := &memRepo{
		rows: []LogRow{
			{Keyword: "x", CreatedAt: now.Add(-time.Hour)},
			{Keyword: "x", CreatedAt: now.Add(-2 * time.Hour)},
			{Keyword: "y", CreatedAt: now.Add(-3 * time.Hour)},
		},
		gotSince: &gotSince,
	}
	svc := New(repo)
	svc.now = func() time.Time { return now }

	got, err := svc.HotWords(context.Background(), 15, 7)
	if err != nil {
		t.Fatalf("HotWords() error = %v", err)
	}
	want := []HotWord{{Keyword: "x", Count: 2}, {Keyword: "y", Count: 1}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("HotWords() = %#v, want %#v", got, want)
	}
	if wantSince := now.Add(-7 * 24 * time.Hour); !gotSince.Equal(wantSince) {
		t.Fatalf("LogRows since = %v, want %v", gotSince, wantSince)
	}
}

func TestServiceHotWordsClamps(t *testing.T) {
	now := time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)
	var gotSince time.Time
	repo := &memRepo{
		rows:     []LogRow{{Keyword: "x", CreatedAt: now}},
		gotSince: &gotSince,
	}
	svc := New(repo)
	svc.now = func() time.Time { return now }

	got, err := svc.HotWords(context.Background(), 0, -5)
	if err != nil {
		t.Fatalf("HotWords() error = %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("HotWords() = %#v, want 1 item", got)
	}
	// days=-5 clamps to MinDays=1.
	if wantSince := now.Add(-24 * time.Hour); !gotSince.Equal(wantSince) {
		t.Fatalf("LogRows since = %v, want %v", gotSince, wantSince)
	}
}

func TestNewWithCleanWiresConfigCleaner(t *testing.T) {
	repo := &memRepo{items: []string{" <b>hot</b> , clean "}}
	svc := NewWithClean(repo, func(s string) string {
		return strings.NewReplacer("<b>", "", "</b>", "").Replace(s)
	})
	got, err := svc.Hot(context.Background(), 15, 30)
	if err != nil {
		t.Fatalf("Hot() error = %v", err)
	}
	want := []HotWord{{Keyword: "hot", Count: 0}, {Keyword: "clean", Count: 0}}
	if !reflect.DeepEqual(got.ConfigItems, want) {
		t.Fatalf("Hot().ConfigItems = %#v, want %#v", got.ConfigItems, want)
	}
}

func TestServiceHot(t *testing.T) {
	now := time.Date(2026, 3, 1, 8, 0, 0, 0, time.UTC)
	repo := &memRepo{
		rows:  []LogRow{{Keyword: "logged", CreatedAt: now}},
		items: []string{"站长词，另一个词"},
	}
	svc := New(repo)
	svc.now = func() time.Time { return now }

	got, err := svc.Hot(context.Background(), 15, 30)
	if err != nil {
		t.Fatalf("Hot() error = %v", err)
	}

	wantItems := []HotWord{{Keyword: "logged", Count: 1}}
	if !reflect.DeepEqual(got.Items, wantItems) {
		t.Fatalf("Hot().Items = %#v, want %#v", got.Items, wantItems)
	}
	wantConfig := []HotWord{{Keyword: "站长词", Count: 0}, {Keyword: "另一个词", Count: 0}}
	if !reflect.DeepEqual(got.ConfigItems, wantConfig) {
		t.Fatalf("Hot().ConfigItems = %#v, want %#v", got.ConfigItems, wantConfig)
	}
}
