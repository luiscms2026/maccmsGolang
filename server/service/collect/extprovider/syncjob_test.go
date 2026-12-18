package extprovider

import (
	"errors"
	"testing"
)

// NormalizeSyncJobParam：缺省 page=1，正例通过，反例（非正整/未知键）422。
func TestNormalizeSyncJobParam(t *testing.T) {
	t.Run("absent defaults to 1", func(t *testing.T) {
		p, err := NormalizeSyncJobParam(nil)
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if p.Page != 1 {
			t.Fatalf("Page = %d, want 1", p.Page)
		}
	})
	t.Run("empty object defaults to 1", func(t *testing.T) {
		p, err := NormalizeSyncJobParam(map[string]any{})
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if p.Page != 1 {
			t.Fatalf("Page = %d, want 1", p.Page)
		}
	})
	t.Run("explicit page", func(t *testing.T) {
		p, err := NormalizeSyncJobParam(map[string]any{"page": float64(3)})
		if err != nil {
			t.Fatalf("err = %v, want nil", err)
		}
		if p.Page != 3 {
			t.Fatalf("Page = %d, want 3", p.Page)
		}
	})
	for name, raw := range map[string]map[string]any{
		"zero page":       {"page": float64(0)},
		"negative page":   {"page": float64(-1)},
		"fraction page":   {"page": float64(1.5)},
		"string page":     {"page": "3"},
		"bool page":       {"page": true},
		"unknown key":     {"limit": float64(10)},
		"page plus extra": {"page": float64(1), "limit": float64(10)},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := NormalizeSyncJobParam(raw)
			if err == nil {
				t.Fatalf("err = nil, want ErrValidation for %v", raw)
			}
			if !errors.Is(err, ErrValidation) {
				t.Fatalf("err = %v, want ErrValidation", err)
			}
			if Code(err) != CodeValidation {
				t.Fatalf("Code = %q, want %q", Code(err), CodeValidation)
			}
		})
	}
}

// ValidateSyncJobType：非空、长度、控制字符。
func TestValidateSyncJobType(t *testing.T) {
	if got, err := ValidateSyncJobType("  feed_recent  "); err != nil || got != "feed_recent" {
		t.Fatalf("got %q err %v, want feed_recent", got, err)
	}
	for _, v := range []string{"", "   ", "bad\nname", "x\x00y"} {
		if _, err := ValidateSyncJobType(v); !errors.Is(err, ErrValidation) {
			t.Fatalf("ValidateSyncJobType(%q) err = %v, want ErrValidation", v, err)
		}
	}
	long := ""
	for i := 0; i < SyncJobTypeMaxLength+1; i++ {
		long += "a"
	}
	if _, err := ValidateSyncJobType(long); !errors.Is(err, ErrValidation) {
		t.Fatalf("long type err = %v, want ErrValidation", err)
	}
}

// ValidateSyncJobInterval：[60, 2592000] 边界。
func TestValidateSyncJobInterval(t *testing.T) {
	for _, v := range []int{60, 3600, 2592000} {
		if err := ValidateSyncJobInterval(v); err != nil {
			t.Fatalf("interval %d err = %v, want nil", v, err)
		}
	}
	for _, v := range []int{0, 59, 2592001, -1} {
		if err := ValidateSyncJobInterval(v); !errors.Is(err, ErrValidation) {
			t.Fatalf("interval %d err = %v, want ErrValidation", v, err)
		}
	}
}
