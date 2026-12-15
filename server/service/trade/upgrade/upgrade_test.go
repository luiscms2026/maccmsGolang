package upgrade

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestDurationDays(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want int
	}{
		{"日卡", DurationDay, 1},
		{"周卡", DurationWeek, 7},
		{"月卡", DurationMonth, 30},
		{"年卡", DurationYear, 365},
		{"未知档位", "foo", 0},
		{"空串", "", 0},
		{"大小写敏感", "DAY", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := DurationDays(c.in); got != c.want {
				t.Fatalf("DurationDays(%q) = %d, want %d", c.in, got, c.want)
			}
		})
	}
}

func TestDurationDisplayLabel(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{DurationDay, "日卡"},
		{DurationWeek, "周卡"},
		{DurationMonth, "月卡"},
		{DurationYear, "年卡"},
		{"foo", "foo"},
	}
	for _, c := range cases {
		if got := DurationDisplayLabel(c.in); got != c.want {
			t.Fatalf("DurationDisplayLabel(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestLedgerRemark(t *testing.T) {
	if got := LedgerRemark(DurationMonth, false); got != "会员组升级：月卡" {
		t.Fatalf("LedgerRemark(month, false) = %q, want 会员组升级：月卡", got)
	}
	if got := LedgerRemark(DurationYear, true); got != "会员组升级（现金订单支付后）：年卡" {
		t.Fatalf("LedgerRemark(year, true) = %q, want 会员组升级（现金订单支付后）：年卡", got)
	}
}

func TestResolvePrice(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	purchasable := func() Group {
		return Group{
			ID: 3, Status: StatusEnabled, PointsFree: PointsFreeNo,
			PointsDay: 100, PointsWeek: 600, PointsMonth: 2000, PointsYear: 20000,
			ActivityPoints:  map[string]int64{},
			ActivityStartAt: map[string]string{},
			ActivityEndAt:   map[string]string{},
		}
	}

	t.Run("免费组恒为0", func(t *testing.T) {
		g := purchasable()
		g.PointsFree = PointsFreeYes
		g.PointsDay = 500
		if got := ResolvePrice(g, DurationDay, now); got != 0 {
			t.Fatalf("free group ResolvePrice = %d, want 0", got)
		}
	})

	t.Run("无促销按原价", func(t *testing.T) {
		if got := ResolvePrice(purchasable(), DurationDay, now); got != 100 {
			t.Fatalf("base day price = %d, want 100", got)
		}
		if got := ResolvePrice(purchasable(), DurationYear, now); got != 20000 {
			t.Fatalf("base year price = %d, want 20000", got)
		}
	})

	t.Run("促销价窗口内生效", func(t *testing.T) {
		g := purchasable()
		g.ActivityPoints = map[string]int64{DurationMonth: 1500}
		g.ActivityStartAt = map[string]string{DurationMonth: "2026-12-01 00:00:00"}
		g.ActivityEndAt = map[string]string{DurationMonth: "2026-12-31 23:59:59"}
		if got := ResolvePrice(g, DurationMonth, now); got != 1500 {
			t.Fatalf("in-window activity price = %d, want 1500", got)
		}
		// 其它档位无促销，仍按原价。
		if got := ResolvePrice(g, DurationDay, now); got != 100 {
			t.Fatalf("day price outside activity tier = %d, want 100", got)
		}
	})

	t.Run("促销价窗口开始前按原价", func(t *testing.T) {
		g := purchasable()
		g.ActivityPoints = map[string]int64{DurationDay: 50}
		g.ActivityStartAt = map[string]string{DurationDay: "2026-12-16 00:00:00"}
		g.ActivityEndAt = map[string]string{DurationDay: "2026-12-20 00:00:00"}
		if got := ResolvePrice(g, DurationDay, now); got != 100 {
			t.Fatalf("before-window price = %d, want 100", got)
		}
	})

	t.Run("促销价窗口结束后按原价", func(t *testing.T) {
		g := purchasable()
		g.ActivityPoints = map[string]int64{DurationDay: 50}
		g.ActivityStartAt = map[string]string{DurationDay: "2026-12-01 00:00:00"}
		g.ActivityEndAt = map[string]string{DurationDay: "2026-12-14 23:59:59"}
		if got := ResolvePrice(g, DurationDay, now); got != 100 {
			t.Fatalf("after-window price = %d, want 100", got)
		}
	})

	t.Run("缺少开始时间视为无促销", func(t *testing.T) {
		g := purchasable()
		g.ActivityPoints = map[string]int64{DurationDay: 50}
		g.ActivityEndAt = map[string]string{DurationDay: "2026-12-20 00:00:00"}
		if got := ResolvePrice(g, DurationDay, now); got != 100 {
			t.Fatalf("missing start price = %d, want 100", got)
		}
	})

	t.Run("缺少结束时间视为无促销", func(t *testing.T) {
		g := purchasable()
		g.ActivityPoints = map[string]int64{DurationDay: 50}
		g.ActivityStartAt = map[string]string{DurationDay: "2026-12-01 00:00:00"}
		if got := ResolvePrice(g, DurationDay, now); got != 100 {
			t.Fatalf("missing end price = %d, want 100", got)
		}
	})

	t.Run("促销价非正视为无促销", func(t *testing.T) {
		g := purchasable()
		g.ActivityPoints = map[string]int64{DurationDay: 0}
		g.ActivityStartAt = map[string]string{DurationDay: "2026-12-01 00:00:00"}
		g.ActivityEndAt = map[string]string{DurationDay: "2026-12-20 00:00:00"}
		if got := ResolvePrice(g, DurationDay, now); got != 100 {
			t.Fatalf("zero activity price = %d, want 100", got)
		}
	})

	t.Run("未知档位原价0", func(t *testing.T) {
		if got := ResolvePrice(purchasable(), "foo", now); got != 0 {
			t.Fatalf("unknown tier price = %d, want 0", got)
		}
	})

	t.Run("边界窗口闭合含两端", func(t *testing.T) {
		g := purchasable()
		g.ActivityPoints = map[string]int64{DurationDay: 50}
		g.ActivityStartAt = map[string]string{DurationDay: "2026-12-15 12:00:00"}
		g.ActivityEndAt = map[string]string{DurationDay: "2026-12-15 12:00:00"}
		if got := ResolvePrice(g, DurationDay, now); got != 50 {
			t.Fatalf("inclusive boundary price = %d, want 50", got)
		}
	})
}

func TestQuote(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	valid := Group{
		ID: 3, Status: StatusEnabled, PointsFree: PointsFreeNo,
		PointsDay: 100, PointsWeek: 600, PointsMonth: 2000, PointsYear: 20000,
		ActivityPoints:  map[string]int64{},
		ActivityStartAt: map[string]string{},
		ActivityEndAt:   map[string]string{},
	}

	t.Run("合法报价", func(t *testing.T) {
		got, err := Quote(valid, DurationDay, now)
		if err != nil {
			t.Fatalf("Quote = %v, want nil", err)
		}
		if got.Points != 100 || got.Group.ID != 3 {
			t.Fatalf("Quote = %+v, want points 100 group 3", got)
		}
	})

	t.Run("未知档位", func(t *testing.T) {
		if _, err := Quote(valid, "foo", now); !errors.Is(err, ErrGroupUpgradeInvalid) {
			t.Fatalf("Quote(unknown duration) err = %v, want ErrGroupUpgradeInvalid", err)
		}
	})

	t.Run("不可购买组id过小", func(t *testing.T) {
		g := valid
		g.ID = 2
		if _, err := Quote(g, DurationDay, now); !errors.Is(err, ErrGroupUpgradeInvalid) {
			t.Fatalf("Quote(id<3) err = %v, want ErrGroupUpgradeInvalid", err)
		}
	})

	t.Run("停用组", func(t *testing.T) {
		g := valid
		g.Status = StatusDisabled
		if _, err := Quote(g, DurationDay, now); !errors.Is(err, ErrGroupUpgradeInvalid) {
			t.Fatalf("Quote(disabled) err = %v, want ErrGroupUpgradeInvalid", err)
		}
	})

	t.Run("免费组报价拒绝", func(t *testing.T) {
		g := valid
		g.PointsFree = PointsFreeYes
		if _, err := Quote(g, DurationDay, now); !errors.Is(err, ErrGroupUpgradeInvalid) {
			t.Fatalf("Quote(free) err = %v, want ErrGroupUpgradeInvalid", err)
		}
	})

	t.Run("该档未定价报价拒绝", func(t *testing.T) {
		g := valid
		g.PointsDay = 0
		if _, err := Quote(g, DurationDay, now); !errors.Is(err, ErrGroupUpgradeInvalid) {
			t.Fatalf("Quote(unpriced) err = %v, want ErrGroupUpgradeInvalid", err)
		}
	})
}

// memLoader is an in-memory GroupLoader for tests.
type memLoader struct {
	group  *Group
	called int
	err    error
}

func (m *memLoader) FindPurchasable(_ context.Context, groupID int) (*Group, error) {
	m.called++
	if m.err != nil {
		return nil, m.err
	}
	if m.group == nil || m.group.ID != groupID {
		return nil, nil
	}
	g := *m.group
	return &g, nil
}

func TestServiceQuotePrice(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	group := &Group{
		ID: 3, Status: StatusEnabled, PointsFree: PointsFreeNo,
		PointsDay: 100, PointsWeek: 600, PointsMonth: 2000, PointsYear: 20000,
	}

	t.Run("合法报价", func(t *testing.T) {
		l := &memLoader{group: group}
		svc := New(l)
		got, err := svc.QuotePrice(context.Background(), 3, DurationDay, now)
		if err != nil {
			t.Fatalf("QuotePrice = %v, want nil", err)
		}
		if got.Points != 100 || l.called != 1 {
			t.Fatalf("QuotePrice = %+v, loader called %d, want points 100 called 1", got, l.called)
		}
	})

	t.Run("id过小不查库", func(t *testing.T) {
		l := &memLoader{group: group}
		svc := New(l)
		if _, err := svc.QuotePrice(context.Background(), 2, DurationDay, now); !errors.Is(err, ErrGroupUpgradeInvalid) {
			t.Fatalf("QuotePrice(id<3) err = %v, want ErrGroupUpgradeInvalid", err)
		}
		if l.called != 0 {
			t.Fatalf("loader called %d times for invalid id, want 0", l.called)
		}
	})

	t.Run("未知档位不查库", func(t *testing.T) {
		l := &memLoader{group: group}
		svc := New(l)
		if _, err := svc.QuotePrice(context.Background(), 3, "foo", now); !errors.Is(err, ErrGroupUpgradeInvalid) {
			t.Fatalf("QuotePrice(unknown duration) err = %v, want ErrGroupUpgradeInvalid", err)
		}
		if l.called != 0 {
			t.Fatalf("loader called %d times for invalid duration, want 0", l.called)
		}
	})

	t.Run("组不存在", func(t *testing.T) {
		l := &memLoader{group: nil}
		svc := New(l)
		if _, err := svc.QuotePrice(context.Background(), 9, DurationDay, now); !errors.Is(err, ErrGroupUpgradeInvalid) {
			t.Fatalf("QuotePrice(missing) err = %v, want ErrGroupUpgradeInvalid", err)
		}
	})

	t.Run("加载器错误透传", func(t *testing.T) {
		want := errors.New("db down")
		l := &memLoader{group: group, err: want}
		svc := New(l)
		if _, err := svc.QuotePrice(context.Background(), 3, DurationDay, now); !errors.Is(err, want) {
			t.Fatalf("QuotePrice loader error = %v, want %v", err, want)
		}
	})
}

func TestExtendVipEndAt(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

	t.Run("无当前到期从now起算", func(t *testing.T) {
		got := ExtendVipEndAt(nil, 30, now)
		want := time.Date(2027, 1, 14, 12, 0, 0, 0, time.UTC)
		if !got.Equal(want) {
			t.Fatalf("ExtendVipEndAt(nil, 30) = %v, want %v", got, want)
		}
	})

	t.Run("未来到期顺延", func(t *testing.T) {
		cur := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
		got := ExtendVipEndAt(&cur, 7, now)
		want := time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC)
		if !got.Equal(want) {
			t.Fatalf("ExtendVipEndAt(future, 7) = %v, want %v", got, want)
		}
	})

	t.Run("过期到期从now起算", func(t *testing.T) {
		cur := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
		got := ExtendVipEndAt(&cur, 1, now)
		want := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
		if !got.Equal(want) {
			t.Fatalf("ExtendVipEndAt(past, 1) = %v, want %v", got, want)
		}
	})

	t.Run("当前到期等于now仍从now起算", func(t *testing.T) {
		cur := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
		got := ExtendVipEndAt(&cur, 30, now)
		want := time.Date(2027, 1, 14, 12, 0, 0, 0, time.UTC)
		if !got.Equal(want) {
			t.Fatalf("ExtendVipEndAt(equal, 30) = %v, want %v", got, want)
		}
	})

	t.Run("结果截断到秒", func(t *testing.T) {
		nowFrac := time.Date(2026, 12, 15, 12, 0, 0, 900000000, time.UTC)
		got := ExtendVipEndAt(nil, 0, nowFrac)
		want := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
		if !got.Equal(want) {
			t.Fatalf("ExtendVipEndAt(frac now, 0) = %v, want %v", got, want)
		}
	})
}

func TestCodeAndHTTPStatus(t *testing.T) {
	if got := Code(ErrGroupUpgradeInvalid); got != CodeGroupUpgradeInvalid {
		t.Fatalf("Code(ErrGroupUpgradeInvalid) = %q, want %q", got, CodeGroupUpgradeInvalid)
	}
	if got := Code(errors.New("other")); got != "" {
		t.Fatalf("Code(other) = %q, want empty", got)
	}
	if got := HTTPStatus(ErrGroupUpgradeInvalid); got != 422 {
		t.Fatalf("HTTPStatus(ErrGroupUpgradeInvalid) = %d, want 422", got)
	}
	if got := HTTPStatus(errors.New("other")); got != 0 {
		t.Fatalf("HTTPStatus(other) = %d, want 0", got)
	}
}
