package message

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func testCtx() context.Context { return context.Background() }

func fixedClock(start time.Time) func() time.Time {
	now := start
	return func() time.Time { return now }
}

func newSvc(store Store, limit RateLimiter) *Service { return New(store, limit) }

func TestCodeHelper(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{ErrValidationFailed, CodeValidationFailed},
		{ErrNotifyTypeInvalid, CodeNotifyTypeInvalid},
		{ErrTooManyRequests, CodeTooManyRequests},
		{nil, ""},
		{errors.New("boom"), ""},
	}
	for _, c := range cases {
		if got := Code(c.err); got != c.want {
			t.Errorf("Code(%v) = %q, want %q", c.err, got, c.want)
		}
	}
}

// --- G01: 广播不写人头副本 ---

func TestG01BroadcastSingleRowNotPerUser(t *testing.T) {
	store := NewMemoryStore(fixedClock(time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)))
	svc := newSvc(store, NewFixedWindowLimiter(time.Now))

	// 造 50 会员：广播对会员数是 O(1) 的，绝不按人头展开成 50 份正文。
	const memberCount = 50
	for i := int64(1); i <= memberCount; i++ {
		store.AddMember(i)
	}
	if store.MemberCount() != memberCount {
		t.Fatalf("seed members = %d, want %d", store.MemberCount(), memberCount)
	}

	id, err := svc.Broadcast(testCtx(), 1, "announce", "系统公告", "全体会员请注意", "/news/1", false)
	if err != nil {
		t.Fatalf("Broadcast: %v", err)
	}
	if id <= 0 {
		t.Fatalf("Broadcast id = %d, want > 0", id)
	}

	rows, _ := store.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("%d 会员发 1 广播后 notify 行数 = %d, want 1（不是 %d 份正文）", memberCount, len(rows), memberCount)
	}
	if rows[0].UserID != 0 {
		t.Fatalf("broadcast user_id = %d, want 0", rows[0].UserID)
	}
	if rows[0].Type != "system.broadcast" {
		t.Fatalf("broadcast type = %q, want system.broadcast", rows[0].Type)
	}
	if rows[0].IsRead {
		t.Fatalf("fresh broadcast is_read = true, want false")
	}
}

// --- G02: 反例·类型注册 ---

func TestG02UnregisteredTypeNoWrite(t *testing.T) {
	// 广播：只认 announce/activity 短名。
	t.Run("broadcast", func(t *testing.T) {
		store := NewMemoryStore(time.Now)
		svc := newSvc(store, NewFixedWindowLimiter(time.Now))

		for _, typ := range []string{"system.broadcast", "comment.reply", "vip", "unknown", ""} {
			_, err := svc.Broadcast(testCtx(), 1, typ, "标题", "内容", "", false)
			if Code(err) != CodeNotifyTypeInvalid {
				t.Errorf("Broadcast(%q) code = %q, want notify_type_invalid (err=%v)", typ, Code(err), err)
			}
		}
		if rows, _ := store.Snapshot(); len(rows) != 0 {
			t.Fatalf("notify 表行数 = %d, want 0（校验先于落库）", len(rows))
		}
	})

	// 定向：必须是登记类型（全名），未登记一律拒绝。
	t.Run("targeted", func(t *testing.T) {
		store := NewMemoryStore(time.Now)
		svc := newSvc(store, NewFixedWindowLimiter(time.Now))

		for _, typ := range []string{"announce", "activity", "system", "unknown.type", ""} {
			_, err := svc.Send(testCtx(), 1, 10, typ, "标题", "内容", "", false)
			if Code(err) != CodeNotifyTypeInvalid {
				t.Errorf("Send(%q) code = %q, want notify_type_invalid (err=%v)", typ, Code(err), err)
			}
		}
		if rows, _ := store.Snapshot(); len(rows) != 0 {
			t.Fatalf("notify 表行数 = %d, want 0（校验先于落库）", len(rows))
		}
	})
}

func TestRegisteredTypesWrite(t *testing.T) {
	store := NewMemoryStore(time.Now)
	svc := newSvc(store, NewFixedWindowLimiter(time.Now))

	// 定向：登记类型可写。
	id, err := svc.Send(testCtx(), 1, 10, "comment.reply", "回复", "内容", "", false)
	if err != nil {
		t.Fatalf("Send(comment.reply): %v", err)
	}
	if id <= 0 {
		t.Fatalf("Send id = %d, want > 0", id)
	}
	rows, _ := store.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	if rows[0].UserID != 10 || rows[0].Type != "comment.reply" {
		t.Fatalf("row = %+v, want user_id=10 type=comment.reply", rows[0])
	}

	// 广播：activity 短名映射到 system.activity。
	if _, err := svc.Broadcast(testCtx(), 1, "activity", "活动", "内容", "", false); err != nil {
		t.Fatalf("Broadcast(activity): %v", err)
	}
	rows, _ = store.Snapshot()
	if len(rows) != 2 {
		t.Fatalf("rows = %d, want 2", len(rows))
	}
	if rows[1].UserID != 0 || rows[1].Type != "system.activity" {
		t.Fatalf("row = %+v, want user_id=0 type=system.activity", rows[1])
	}
}

// --- 广播限频 ---

func TestBroadcastRateLimit(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now } // captures the mutable `now` variable
	store := NewMemoryStore(clock)
	limit := NewFixedWindowLimiter(clock)
	svc := newSvc(store, limit)

	for i := 0; i < DefaultBroadcastRateMax; i++ {
		if _, err := svc.Broadcast(testCtx(), 1, "announce", "标题", "内容", "", false); err != nil {
			t.Fatalf("broadcast %d: %v", i+1, err)
		}
	}
	if rows, _ := store.Snapshot(); len(rows) != DefaultBroadcastRateMax {
		t.Fatalf("after %d broadcasts: rows = %d, want %d", DefaultBroadcastRateMax, len(rows), DefaultBroadcastRateMax)
	}

	// 第 4 次在同一窗口内 → 429，且不落库。
	_, err := svc.Broadcast(testCtx(), 1, "announce", "标题", "内容", "", false)
	if Code(err) != CodeTooManyRequests {
		t.Fatalf("4th broadcast code = %q, want too_many_requests (err=%v)", Code(err), err)
	}
	if rows, _ := store.Snapshot(); len(rows) != DefaultBroadcastRateMax {
		t.Fatalf("rate-limited write landed: rows = %d, want %d", len(rows), DefaultBroadcastRateMax)
	}

	// 窗口滑过后恢复放行。
	now = now.Add(61 * time.Second)
	if _, err := svc.Broadcast(testCtx(), 1, "announce", "标题", "内容", "", false); err != nil {
		t.Fatalf("broadcast after window: %v", err)
	}
	if rows, _ := store.Snapshot(); len(rows) != DefaultBroadcastRateMax+1 {
		t.Fatalf("rows after window = %d, want %d", len(rows), DefaultBroadcastRateMax+1)
	}
}

func TestBroadcastRateLimitIsPerAdmin(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	clock := fixedClock(now)
	store := NewMemoryStore(clock)
	svc := newSvc(store, NewFixedWindowLimiter(clock))

	// admin 1 用满额度。
	for i := 0; i < DefaultBroadcastRateMax; i++ {
		if _, err := svc.Broadcast(testCtx(), 1, "announce", "标题", "内容", "", false); err != nil {
			t.Fatalf("admin1 broadcast %d: %v", i+1, err)
		}
	}
	// admin 2 不受 admin 1 影响（身份隔离）。
	if _, err := svc.Broadcast(testCtx(), 2, "announce", "标题", "内容", "", false); err != nil {
		t.Fatalf("admin2 broadcast should be independent: %v", err)
	}
}

func TestBroadcastRateLimitDisabledWhenZero(t *testing.T) {
	store := NewMemoryStore(time.Now)
	svc := newSvc(store, NewFixedWindowLimiter(time.Now))
	svc.broadcastRateMax = 0 // 配置关闭限流

	for i := 0; i < 10; i++ {
		if _, err := svc.Broadcast(testCtx(), 1, "announce", "标题", "内容", "", false); err != nil {
			t.Fatalf("broadcast %d with limit disabled: %v", i+1, err)
		}
	}
	if rows, _ := store.Snapshot(); len(rows) != 10 {
		t.Fatalf("rows = %d, want 10", len(rows))
	}
}

// --- link 白名单 ---

func TestLinkWhitelist(t *testing.T) {
	allowed := map[string]string{
		"":                          "",
		"  ":                        "",
		"/":                         "/",
		"/news/1":                   "/news/1",
		"/news/1?page=2":            "/news/1?page=2",
		"http://example.com":        "http://example.com",
		"https://example.com/x?a=1": "https://example.com/x?a=1",
		"HTTPS://Example.COM/path":  "HTTPS://Example.COM/path",
		"  /spaced  ":               "/spaced",
	}
	rejected := []string{
		"//evil.com",
		"/\\evil.com",
		"/foo\nbar",
		"/foo\tbar",
		"javascript:alert(1)",
		"data:text/html,x",
		"ftp://example.com",
		"\\evil.com",
		"example.com/foo",
	}

	store := NewMemoryStore(time.Now)
	svc := newSvc(store, NewFixedWindowLimiter(time.Now))
	// 每个链接用不同的 admin id，避免限频（3/60s）干扰白名单断言。
	admin := int64(1)
	for raw, want := range allowed {
		if _, err := svc.Broadcast(testCtx(), admin, "announce", "标题", "内容", raw, false); err != nil {
			t.Errorf("Broadcast(link=%q) unexpected error: %v", raw, err)
			continue
		}
		rows, _ := store.Snapshot()
		last := rows[len(rows)-1]
		if last.Link != want {
			t.Errorf("Broadcast(link=%q) stored link = %q, want %q", raw, last.Link, want)
		}
		admin++
	}
	for _, raw := range rejected {
		before, _ := store.Snapshot()
		_, err := svc.Broadcast(testCtx(), 1, "announce", "标题", "内容", raw, false)
		if Code(err) != CodeValidationFailed {
			t.Errorf("Broadcast(link=%q) code = %q, want validation_failed (err=%v)", raw, Code(err), err)
		}
		after, _ := store.Snapshot()
		if len(after) != len(before) {
			t.Errorf("Broadcast(link=%q) wrote a row, want none", raw)
		}
	}
}

// --- title/content trim + XSS 转义 + 列宽 ---

func TestTitleContentEscaping(t *testing.T) {
	store := NewMemoryStore(time.Now)
	svc := newSvc(store, NewFixedWindowLimiter(time.Now))

	if _, err := svc.Broadcast(testCtx(), 1, "announce", "  <b>bold</b>  ", "Tom & Jerry", "", false); err != nil {
		t.Fatalf("Broadcast: %v", err)
	}
	rows, _ := store.Snapshot()
	r := rows[0]
	if r.Title != "bold" {
		t.Errorf("title = %q, want %q (trim + strip tags)", r.Title, "bold")
	}
	if r.Content != "Tom &amp; Jerry" {
		t.Errorf("content = %q, want %q (escaped)", r.Content, "Tom &amp; Jerry")
	}
}

func TestTitleContentEmptyRejected(t *testing.T) {
	store := NewMemoryStore(time.Now)
	svc := newSvc(store, NewFixedWindowLimiter(time.Now))

	cases := []struct{ title, content string }{
		{"", "内容"},
		{"   ", "内容"},
		{"标题", ""},
		{"标题", "   "},
		{"<script>alert(1)</script>", "内容"}, // strip_tags 连脚本体一起去掉 → 空
	}
	for _, c := range cases {
		before, _ := store.Snapshot()
		_, err := svc.Broadcast(testCtx(), 1, "announce", c.title, c.content, "", false)
		if Code(err) != CodeValidationFailed {
			t.Errorf("Broadcast(title=%q, content=%q) code = %q, want validation_failed", c.title, c.content, Code(err))
		}
		after, _ := store.Snapshot()
		if len(after) != len(before) {
			t.Errorf("Broadcast(title=%q, content=%q) wrote a row, want none", c.title, c.content)
		}
	}
}

func TestTitleOver255EscapedRejected(t *testing.T) {
	store := NewMemoryStore(time.Now)
	svc := newSvc(store, NewFixedWindowLimiter(time.Now))

	// 转义会变长：253 个 'a' + 一个 '<' → 转义后 '&lt;'，总长 257 > 255。
	over := strings.Repeat("a", 253) + "<"
	if _, err := svc.Broadcast(testCtx(), 1, "announce", over, "内容", "", false); Code(err) != CodeValidationFailed {
		t.Fatalf("over-long escaped title code = %q, want validation_failed", Code(err))
	}
	if rows, _ := store.Snapshot(); len(rows) != 0 {
		t.Fatalf("rows = %d, want 0", len(rows))
	}

	// 恰好 255 字（转义后）放行。
	exact := strings.Repeat("a", TitleMaxLen)
	if _, err := svc.Broadcast(testCtx(), 1, "announce", exact, "内容", "", false); err != nil {
		t.Fatalf("255-char title: %v", err)
	}
	if rows, _ := store.Snapshot(); len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
}

// --- also_push ---

func TestAlsoPushTargetedRejected(t *testing.T) {
	store := NewMemoryStore(time.Now)
	svc := newSvc(store, NewFixedWindowLimiter(time.Now))

	_, err := svc.Send(testCtx(), 1, 10, "comment.reply", "标题", "内容", "", true)
	if Code(err) != CodeValidationFailed {
		t.Fatalf("Send(alsoPush=true) code = %q, want validation_failed", Code(err))
	}
	rows, pushes := store.Snapshot()
	if len(rows) != 0 || len(pushes) != 0 {
		t.Fatalf("also_push targeted wrote rows=%d pushes=%d, want 0/0", len(rows), len(pushes))
	}
}

func TestBroadcastAlsoPushEnqueues(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	store := NewMemoryStore(fixedClock(now))
	svc := newSvc(store, NewFixedWindowLimiter(time.Now))

	content := strings.Repeat("这是一段很长的正文，", 20) // > 120 runes
	if _, err := svc.Broadcast(testCtx(), 1, "announce", "推送标题", content, "/news/1", true); err != nil {
		t.Fatalf("Broadcast(alsoPush=true): %v", err)
	}

	rows, pushes := store.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("notify rows = %d, want 1", len(rows))
	}
	if len(pushes) != 1 {
		t.Fatalf("push_queue rows = %d, want 1", len(pushes))
	}
	p := pushes[0]
	if p.Status != 0 {
		t.Fatalf("push status = %d, want 0 (pending)", p.Status)
	}
	if p.Sent != 0 || p.Failed != 0 || p.LastID != 0 {
		t.Fatalf("push counters = sent:%d failed:%d last:%d, want 0/0/0", p.Sent, p.Failed, p.LastID)
	}
	if p.Title != "推送标题" {
		t.Errorf("push title = %q, want %q", p.Title, "推送标题")
	}
	if p.URL != "/news/1" {
		t.Errorf("push url = %q, want %q", p.URL, "/news/1")
	}
	if !strings.HasSuffix(p.Body, "...") {
		t.Errorf("push body = %q, want truncated with '...'", p.Body)
	}
	if got := len([]rune(p.Body)); got != pushBodyTruncate+3 {
		t.Errorf("push body rune length = %d, want %d", got, pushBodyTruncate+3)
	}
}

func TestBroadcastAlsoPushNoNetworkEnqueueFailureSwallowed(t *testing.T) {
	// 入队失败不能使已落库的广播失败（v11 enqueueBroadcastPush 吞异常）。
	store := &failStore{MemoryStore: NewMemoryStore(time.Now), failEnqueue: errors.New("push infra down")}
	svc := newSvc(store, NewFixedWindowLimiter(time.Now))

	id, err := svc.Broadcast(testCtx(), 1, "announce", "标题", "内容", "", true)
	if err != nil {
		t.Fatalf("Broadcast with failing push infra: %v", err)
	}
	if id <= 0 {
		t.Fatalf("id = %d, want > 0", id)
	}
	rows, _ := store.Snapshot()
	if len(rows) != 1 {
		t.Fatalf("notify rows = %d, want 1 (broadcast survived push failure)", len(rows))
	}
}

// --- 定向入参边界 ---

func TestSendRequiresPositiveUserID(t *testing.T) {
	store := NewMemoryStore(time.Now)
	svc := newSvc(store, NewFixedWindowLimiter(time.Now))

	for _, uid := range []int64{0, -1} {
		if _, err := svc.Send(testCtx(), 1, uid, "comment.reply", "标题", "内容", "", false); Code(err) != CodeValidationFailed {
			t.Errorf("Send(user_id=%d) code = %q, want validation_failed", uid, Code(err))
		}
	}
	if rows, _ := store.Snapshot(); len(rows) != 0 {
		t.Fatalf("rows = %d, want 0", len(rows))
	}
}

// --- 存储失败传播 ---

type failStore struct {
	*MemoryStore
	failInsert  error
	failEnqueue error
}

func (f *failStore) InsertNotify(ctx context.Context, n Notify) (int64, error) {
	if f.failInsert != nil {
		return 0, f.failInsert
	}
	return f.MemoryStore.InsertNotify(ctx, n)
}

func (f *failStore) EnqueuePush(ctx context.Context, q PushQueueRow) error {
	if f.failEnqueue != nil {
		return f.failEnqueue
	}
	return f.MemoryStore.EnqueuePush(ctx, q)
}

func TestStoreErrorsPropagate(t *testing.T) {
	sentinel := errors.New("message: synthetic store failure")

	t.Run("InsertNotify", func(t *testing.T) {
		f := &failStore{MemoryStore: NewMemoryStore(time.Now), failInsert: sentinel}
		_, err := newSvc(f, NewFixedWindowLimiter(time.Now)).Broadcast(testCtx(), 1, "announce", "标题", "内容", "", false)
		if !errors.Is(err, sentinel) {
			t.Fatalf("Broadcast error = %v, want sentinel", err)
		}
	})

	t.Run("InsertNotify targeted", func(t *testing.T) {
		f := &failStore{MemoryStore: NewMemoryStore(time.Now), failInsert: sentinel}
		_, err := newSvc(f, NewFixedWindowLimiter(time.Now)).Send(testCtx(), 1, 10, "comment.reply", "标题", "内容", "", false)
		if !errors.Is(err, sentinel) {
			t.Fatalf("Send error = %v, want sentinel", err)
		}
	})
}

// --- 单元：注册表与链接辅助 ---

func TestResolveBroadcastType(t *testing.T) {
	if full, ok := resolveBroadcastType("announce"); !ok || full != "system.broadcast" {
		t.Fatalf("resolveBroadcastType(announce) = %q, %v", full, ok)
	}
	if full, ok := resolveBroadcastType("activity"); !ok || full != "system.activity" {
		t.Fatalf("resolveBroadcastType(activity) = %q, %v", full, ok)
	}
	if _, ok := resolveBroadcastType("system.broadcast"); ok {
		t.Fatal("resolveBroadcastType must reject full registered names (only short names)")
	}
}

func TestIsRegisteredType(t *testing.T) {
	for _, typ := range []string{"comment.reply", "comment.approved", "pm.new", "follow.new",
		"system.broadcast", "user.vip_expiring", "system.activity", "trade.vip",
		"trade.order", "gbook.reply", "points.register"} {
		if !isRegisteredType(typ) {
			t.Errorf("isRegisteredType(%q) = false, want true", typ)
		}
	}
	for _, typ := range []string{"announce", "activity", "unknown", "", "system"} {
		if isRegisteredType(typ) {
			t.Errorf("isRegisteredType(%q) = true, want false", typ)
		}
	}
}

func TestTruncateRunesAndBytes(t *testing.T) {
	if got := truncateRunes("你好世界", 2); got != "你好" {
		t.Fatalf("truncateRunes = %q, want %q", got, "你好")
	}
	if got := truncateRunes("abc", 5); got != "abc" {
		t.Fatalf("truncateRunes(short) = %q, want abc", got)
	}
	if got := truncateBytes("你好世界", 3); got != "你" {
		// "你" is 3 bytes; cutting at 3 keeps the first rune.
		t.Fatalf("truncateBytes = %q, want %q", got, "你")
	}
	if got := truncateBytes("abcd", 10); got != "abcd" {
		t.Fatalf("truncateBytes(short) = %q, want abcd", got)
	}
}
