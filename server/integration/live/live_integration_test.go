// Package live_test 提供 D13「直播聚合及代理播放」的服务+Store 契约级集成测试。
//
// 它把已交付的 live 域服务切片在共享的 livegorm 存储（隔离 SQLite + 合成数据）上
// 串成一条链路，验证各切片之间的契约衔接语义，不做 HTTP/SSR 接线：
//
//   - category（server/service/live/category）：分类 CRUD + 删分类时频道迁移
//     cate_id=0，走 livegorm.CategoryStore。
//   - channelwrite（server/service/live/channelwrite）：频道写 Create/Update/
//     Delete/Batch，走 livegorm.ChannelWriteStore（Save 全量替换 urls、i18n
//     keep-if-absent、删除物理级联 live_url/live_i18n）。
//   - public（server/service/live/public）：公开只读 List/Detail，走
//     livegorm.PublicStore。
//   - counter（server/service/live/counter）：点击计数 Hit/Flush，接
//     visibility.Service（livegorm.VisibilityStore）+ hits.Service
//     （livegorm.HitsStore）+ MemoryBuffer + MemoryCache + SQLFlusher。
//   - playback（server/service/live/playback）：D5 受控源代理 Playback/Stream，
//     接 visibility.Service 复用同一个单条件 404；其 Store.ResolveSource 由
//     本包一个只读 live_url 适配器接上 livegorm 存储（livegorm 包暂无该适配器，
//     不新增服务包文件）。
//
// 这里只做服务层契约级集成（无 HTTP 接线）：用隔离 SQLite + 合成数据，不改任何
// 服务、公共文件、注册表或依赖。G01(401/403) 与 G06(SSR 同源) 分别依赖 HTTP 路由
// 与 SSR 页面接线，不在本任务（见 issues.md D13 与 wave9 复核「待联调」清单）。
package live_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/category"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/channelwrite"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/counter"
	livegorm "github.com/flipped-aurora/gin-vue-admin/server/service/live/gorm"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/hits"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/playback"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/public"
	"github.com/flipped-aurora/gin-vue-admin/server/service/live/visibility"
	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fixture 聚合 live 域服务与共享的隔离 SQLite（livegorm 四表），供各 G 用例
// 串联被测服务。全部数据合成，文件在 t.TempDir 内自动回收。
type fixture struct {
	db      *gorm.DB
	now     func() time.Time
	vis     *visibility.Service
	cat     *category.Service
	write   *channelwrite.Service
	pub     *public.Service
	counter *counter.Service
	buffer  *counter.MemoryBuffer
}

// newFixture 打开临时文件 SQLite，AutoMigrate 出 live 四表（与整合人的
// ensure_tables 同一条 Migrate 路径），并把各服务接上 livegorm 适配器。
// slug/purify/lang 注入 nil（en 兜底空、content 原样、任意语言通过），本任务
// 不覆盖拼音转写/内容消毒/多语言门闸。
func newFixture(t *testing.T) *fixture {
	t.Helper()
	now := time.Date(2024, time.June, 5, 12, 0, 0, 0, time.UTC)
	nowFn := func() time.Time { return now }

	dsn := filepath.Join(t.TempDir(), "live.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB(): %v", err)
	}
	sqlDB.SetMaxOpenConns(4)
	if err := livegorm.Migrate(db); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}

	vis := visibility.New(livegorm.NewVisibilityStore(db))
	hitsSvc := hits.New(livegorm.NewHitsStore(db))
	buffer := counter.NewMemoryBuffer()
	cache := counter.NewMemoryCache(nowFn)
	flusher := counter.NewSQLFlusher(db, nowFn)
	counterSvc := counter.New(vis, hitsSvc, buffer, cache, flusher, counter.WithClock(nowFn))

	return &fixture{
		db:      db,
		now:     nowFn,
		vis:     vis,
		cat:     category.New(livegorm.NewCategoryStore(db), nil),
		write:   channelwrite.New(livegorm.NewChannelWriteStore(db), nil, nil, nil),
		pub:     public.New(livegorm.NewPublicStore(db)),
		counter: counterSvc,
		buffer:  buffer,
	}
}

// newPlayback 把 playback 服务接上共享的 visibility 门禁与本包只读 live_url
// 适配器，opts 用于按用例覆盖超时/并发上限（默认 fetcher 由 playback 内建）。
func (f *fixture) newPlayback(opts ...playback.Option) *playback.Service {
	return playback.New(f.vis, &playbackStore{db: f.db}, opts...)
}

// playbackStore 是 playback.Store 的只读 live_url 适配器（livegorm 包尚未提供
// store_playback，这里在集成测试内接上 live_url 表，不新增服务包文件）。
type playbackStore struct{ db *gorm.DB }

func (s *playbackStore) ResolveSource(ctx context.Context, liveID uint32, sort int) (*playback.Source, error) {
	var row struct {
		Sort     uint16 `gorm:"column:sort"`
		Quality  string `gorm:"column:quality"`
		Protocol string `gorm:"column:protocol"`
		URL      string `gorm:"column:url"`
	}
	err := s.db.WithContext(ctx).Table("live_url").
		Select("sort", "quality", "protocol", "url").
		Where("live_id = ? AND sort = ?", liveID, sort).
		Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &playback.Source{Sort: int(row.Sort), Quality: row.Quality, Protocol: row.Protocol, URL: row.URL}, nil
}

// seedCategory 直接插入一个 live_category 行（显式 id，供频道写 cate_id 引用）。
func (f *fixture) seedCategory(t *testing.T, id uint32, name string) {
	t.Helper()
	if err := f.db.Exec(`INSERT INTO live_category (id, name, en, sort, status) VALUES (?, ?, '', 0, 1)`, id, name).Error; err != nil {
		t.Fatalf("seed category %d: %v", id, err)
	}
}

// seedLive 直接插入一个 live 行，用于计数用例的精确 hits/hits_at 塑形。
func (f *fixture) seedLive(t *testing.T, id uint32, status uint8, h, d, w, m uint32, at *time.Time) {
	t.Helper()
	if err := f.db.Exec(
		`INSERT INTO live (id, cate_id, name, status, hits, hits_day, hits_week, hits_month, hits_at)
		 VALUES (?, 0, 'ch', ?, ?, ?, ?, ?, ?)`,
		id, status, h, d, w, m, at,
	).Error; err != nil {
		t.Fatalf("seed live %d: %v", id, err)
	}
}

// create 解码原始 JSON 写入载荷并走 channelwrite 写服务。
func (f *fixture) create(t *testing.T, raw string) (*channelwrite.Detail, error) {
	t.Helper()
	p, err := channelwrite.Decode(json.RawMessage(raw))
	if err != nil {
		return nil, err
	}
	return f.write.Create(context.Background(), p)
}

// update 解码原始 JSON 载荷并走 channelwrite 更新服务。
func (f *fixture) update(t *testing.T, id uint32, raw string) (*channelwrite.Detail, error) {
	t.Helper()
	p, err := channelwrite.Decode(json.RawMessage(raw))
	if err != nil {
		return nil, err
	}
	return f.write.Update(context.Background(), id, p)
}

// wantValidationFailed 断言 err 携带 validation_failed 机器码（HTTP 422）。
func wantValidationFailed(t *testing.T, err error) {
	t.Helper()
	if got := channelwrite.Code(err); got != channelwrite.CodeValidationFailed {
		t.Fatalf("code = %q, want %q (err = %v)", got, channelwrite.CodeValidationFailed, err)
	}
}

// counters 读取 live 四列计数（用于 G04 flush 断言）。
func (f *fixture) counters(t *testing.T, id uint32) (h, d, w, m uint32) {
	t.Helper()
	var row struct {
		Hits      uint32 `gorm:"column:hits"`
		HitsDay   uint32 `gorm:"column:hits_day"`
		HitsWeek  uint32 `gorm:"column:hits_week"`
		HitsMonth uint32 `gorm:"column:hits_month"`
	}
	if err := f.db.Table("live").
		Select("hits", "hits_day", "hits_week", "hits_month").
		Where("id = ?", id).Take(&row).Error; err != nil {
		t.Fatalf("read counters %d: %v", id, err)
	}
	return row.Hits, row.HitsDay, row.HitsWeek, row.HitsMonth
}

// TestD13 是 D13 域的服务+Store 契约级集成交接入口，分组 G02–G05/G07。
// G01(401/403) 与 G06(SSR 同源) 依赖 HTTP/SSR 接线，不在本任务。
func TestD13(t *testing.T) {
	t.Run("G02", func(t *testing.T) {
		t.Run("validation_rejections_and_default_sort", TestG02ValidationRejectionsAndDefaultSort)
	})
	t.Run("G03", func(t *testing.T) {
		t.Run("preserve_gap_and_clear_urls", TestG03PreserveGapAndClearURLs)
	})
	t.Run("G04", func(t *testing.T) {
		t.Run("hit_30_flush_adds_30", TestG04Hit30FlushAdds30)
		t.Run("flush_non_rolling_40_day_old", TestG04FlushNonRolling40DayOld)
		t.Run("hit_disabled_or_missing_404", TestG04HitDisabledOrMissing404)
	})
	t.Run("G05", func(t *testing.T) {
		t.Run("delete_cascade_and_category_migration", TestG05DeleteCascadeAndCategoryMigration)
	})
	t.Run("G07", func(t *testing.T) {
		t.Run("select_second_line_streams_bytes_without_source_leak", TestG07SelectSecondLineStreamsBytesWithoutSourceLeak)
		t.Run("disabled_404", TestG07DisabledNotFound)
		t.Run("upstream_timeout_controlled", TestG07UpstreamTimeoutControlled)
		t.Run("client_cancel_releases", TestG07ClientCancelReleases)
	})
}

// TestG02ValidationRejectionsAndDefaultSort 覆盖 G02：写校验反例一律
// validation_failed（422），并验证 urls 三条全缺省 sort 时分配 [1,2,3]。
func TestG02ValidationRejectionsAndDefaultSort(t *testing.T) {
	f := newFixture(t)
	f.seedCategory(t, 1, "央视")

	// 反例：cate_id=999999（分类不存在）。
	if _, err := f.create(t, `{"cate_id":999999,"name":"CCTV-1"}`); err == nil {
		t.Fatal("cate_id=999999 err = nil, want validation_failed")
	} else {
		wantValidationFailed(t, err)
	}

	// 反例：缺 cate_id（新建必填）。
	if _, err := f.create(t, `{"name":"CCTV-1"}`); err == nil {
		t.Fatal("缺 cate_id err = nil, want validation_failed")
	} else {
		wantValidationFailed(t, err)
	}

	// 反例：name 空白。
	if _, err := f.create(t, `{"cate_id":1,"name":"  "}`); err == nil {
		t.Fatal("name 空白 err = nil, want validation_failed")
	} else {
		wantValidationFailed(t, err)
	}

	// 反例：urls 含 protocol=dash。
	if _, err := f.create(t, `{"cate_id":1,"name":"CCTV-1","urls":[{"quality":"高清","protocol":"dash","url":"https://x/a.m3u8"}]}`); err == nil {
		t.Fatal("protocol=dash err = nil, want validation_failed")
	} else {
		wantValidationFailed(t, err)
	}

	// 反例：urls 含 url=javascript:1（非白名单 scheme）。
	if _, err := f.create(t, `{"cate_id":1,"name":"CCTV-1","urls":[{"quality":"高清","protocol":"hls","url":"javascript:1"}]}`); err == nil {
		t.Fatal("url=javascript:1 err = nil, want validation_failed")
	} else {
		wantValidationFailed(t, err)
	}

	// 反例：sort 重复。
	if _, err := f.create(t, `{"cate_id":1,"name":"CCTV-1","urls":[{"sort":1,"quality":"高清","protocol":"hls","url":"https://x/a.m3u8"},{"sort":1,"quality":"标清","protocol":"flv","url":"https://x/b.flv"}]}`); err == nil {
		t.Fatal("sort 重复 err = nil, want validation_failed")
	} else {
		wantValidationFailed(t, err)
	}

	// 反例：sort=0。
	if _, err := f.create(t, `{"cate_id":1,"name":"CCTV-1","urls":[{"sort":0,"quality":"高清","protocol":"hls","url":"https://x/a.m3u8"}]}`); err == nil {
		t.Fatal("sort=0 err = nil, want validation_failed")
	} else {
		wantValidationFailed(t, err)
	}

	// 反例：sort=256（上限 255）。
	if _, err := f.create(t, `{"cate_id":1,"name":"CCTV-1","urls":[{"sort":256,"quality":"高清","protocol":"hls","url":"https://x/a.m3u8"}]}`); err == nil {
		t.Fatal("sort=256 err = nil, want validation_failed")
	} else {
		wantValidationFailed(t, err)
	}

	// 正例：urls 三条全缺省 sort → 分配 [1,2,3]。
	d, err := f.create(t, `{"cate_id":1,"name":"CCTV-1","urls":[
		{"quality":"高清","protocol":"hls","url":"https://x/a.m3u8"},
		{"quality":"标清","protocol":"flv","url":"https://x/b.flv"},
		{"quality":"流畅","protocol":"rtmp","url":"rtmp://x/c"}
	]}`)
	if err != nil {
		t.Fatalf("三条缺省 sort create err = %v, want nil", err)
	}
	if len(d.URLs) != 3 || d.URLs[0].Sort != 1 || d.URLs[1].Sort != 2 || d.URLs[2].Sort != 3 {
		t.Fatalf("缺省 sort 分配 = %+v, want sorts [1 2 3]", d.URLs)
	}
}

// TestG03PreserveGapAndClearURLs 覆盖 G03：预置 (1,3,7) 空档，读详情后原样 PUT
// 逐行不变；PUT 不带 urls 键 → 清空。
func TestG03PreserveGapAndClearURLs(t *testing.T) {
	f := newFixture(t)
	f.seedCategory(t, 1, "央视")
	ctx := context.Background()

	createRaw := `{"cate_id":1,"name":"CCTV-1","urls":[
		{"sort":1,"quality":"高清","protocol":"hls","url":"https://x/a.m3u8"},
		{"sort":3,"quality":"标清","protocol":"flv","url":"https://x/b.flv"},
		{"sort":7,"quality":"流畅","protocol":"rtmp","url":"rtmp://x/c"}
	]}`
	d, err := f.create(t, createRaw)
	if err != nil {
		t.Fatalf("create (1,3,7): %v", err)
	}
	id := d.Channel.ID

	// 读详情（公开读路径），urls 按 sort ASC 原样返回，空档不压缩。
	pd, err := f.pub.Detail(ctx, id)
	if err != nil {
		t.Fatalf("public Detail: %v", err)
	}
	if len(pd.URLs) != 3 || pd.URLs[0].Sort != 1 || pd.URLs[1].Sort != 3 || pd.URLs[2].Sort != 7 {
		t.Fatalf("detail urls = %+v, want sorts [1 3 7]", pd.URLs)
	}

	// 原样 PUT：把读回的 urls（显式 sort 1,3,7）重新写回，逐行不变。
	putRaw := `{"cate_id":1,"name":"CCTV-1","urls":[
		{"sort":1,"quality":"高清","protocol":"hls","url":"https://x/a.m3u8"},
		{"sort":3,"quality":"标清","protocol":"flv","url":"https://x/b.flv"},
		{"sort":7,"quality":"流畅","protocol":"rtmp","url":"rtmp://x/c"}
	]}`
	d2, err := f.update(t, id, putRaw)
	if err != nil {
		t.Fatalf("原样 PUT: %v", err)
	}
	if len(d2.URLs) != 3 || d2.URLs[0].Sort != 1 || d2.URLs[1].Sort != 3 || d2.URLs[2].Sort != 7 {
		t.Fatalf("PUT 后 urls = %+v, want sorts [1 3 7]（保号）", d2.URLs)
	}
	for i, want := range []struct{ q, p, u string }{
		{"高清", "hls", "https://x/a.m3u8"},
		{"标清", "flv", "https://x/b.flv"},
		{"流畅", "rtmp", "rtmp://x/c"},
	} {
		if d2.URLs[i].Quality != want.q || d2.URLs[i].Protocol != want.p || d2.URLs[i].URL != want.u {
			t.Fatalf("PUT 后 urls[%d] = %+v, want %+v", i, d2.URLs[i], want)
		}
	}

	// PUT 不带 urls 键 → 清空（v11 数组缺省视为清空）。
	d3, err := f.update(t, id, `{"cate_id":1,"name":"CCTV-1"}`)
	if err != nil {
		t.Fatalf("PUT 不带 urls: %v", err)
	}
	if len(d3.URLs) != 0 {
		t.Fatalf("PUT 不带 urls 后 detail urls = %+v, want empty", d3.URLs)
	}
	var n int64
	if err := f.db.Table("live_url").Where("live_id = ?", id).Count(&n).Error; err != nil {
		t.Fatalf("count live_url: %v", err)
	}
	if n != 0 {
		t.Fatalf("live_url rows after clear = %d, want 0", n)
	}
}

// TestG04Hit30FlushAdds30 覆盖 G04 前半：status=1 频道 hit 30 次后 flush，DB
// hits 精确 +30。
func TestG04Hit30FlushAdds30(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.seedLive(t, 1, 1, 0, 0, 0, 0, nil)

	for i := 0; i < 30; i++ {
		if _, err := f.counter.Hit(ctx, 1); err != nil {
			t.Fatalf("hit %d: %v", i, err)
		}
	}
	if err := f.counter.Flush(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}
	h, _, _, _ := f.counters(t, 1)
	if h != 30 {
		t.Fatalf("hits after flush = %d, want 30", h)
	}
}

// TestG04FlushNonRolling40DayOld 覆盖 G04 后半：40 天前 [100,5,6,7] hit 4 次后
// flush 四列 [104,9,10,11]，日/周/月不归零（rolling=false）。
func TestG04FlushNonRolling40DayOld(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	old := f.now().AddDate(0, 0, -40)
	f.seedLive(t, 1, 1, 100, 5, 6, 7, &old)

	for i := 0; i < 4; i++ {
		if _, err := f.counter.Hit(ctx, 1); err != nil {
			t.Fatalf("hit %d: %v", i, err)
		}
	}
	if err := f.counter.Flush(ctx); err != nil {
		t.Fatalf("flush: %v", err)
	}
	h, d, w, m := f.counters(t, 1)
	if [4]uint32{h, d, w, m} != [4]uint32{104, 9, 10, 11} {
		t.Fatalf("counters after flush = [%d,%d,%d,%d], want [104,9,10,11]", h, d, w, m)
	}
}

// TestG04HitDisabledOrMissing404 覆盖 G04 反例：停用/不存在频道 hit 一律 404
// （visibility.ErrNotFound，不可区分）。
func TestG04HitDisabledOrMissing404(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.seedLive(t, 1, 0, 0, 0, 0, 0, nil) // status=0

	if _, err := f.counter.Hit(ctx, 1); !errors.Is(err, counter.ErrNotFound) {
		t.Fatalf("Hit(disabled) err = %v, want ErrNotFound", err)
	}
	if _, err := f.counter.Hit(ctx, 999999); !errors.Is(err, counter.ErrNotFound) {
		t.Fatalf("Hit(missing) err = %v, want ErrNotFound", err)
	}
	if got := counter.Code(counter.ErrNotFound); got != visibility.CodeNotFound {
		t.Fatalf("Code(ErrNotFound) = %q, want %q", got, visibility.CodeNotFound)
	}
}

// TestG05DeleteCascadeAndCategoryMigration 覆盖 G05：删除频道级联清 live_url/
// live_i18n（deleted=1、缺失 id 忽略）；删分类把其频道 cate_id 置 0 并返回 moved。
func TestG05DeleteCascadeAndCategoryMigration(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	f.seedCategory(t, 10, "央视")

	// 建频道（含 urls + i18n），用于删除级联。
	d, err := f.create(t, `{"cate_id":10,"name":"CCTV-1","urls":[
		{"sort":1,"quality":"高清","protocol":"hls","url":"https://x/a.m3u8"}
	],"i18n":{"en":{"name":"CCTV-1 EN","sub":"s","blurb":"b","content":"<p>en</p>"}}}`)
	if err != nil {
		t.Fatalf("create channel: %v", err)
	}
	id := d.Channel.ID
	if n := rowCount(t, f.db, "live_url", id); n != 1 {
		t.Fatalf("live_url rows after create = %d, want 1", n)
	}
	if n := i18nCount(t, f.db, id); n != 1 {
		t.Fatalf("live_i18n rows after create = %d, want 1", n)
	}

	// DELETE ids=[id, 999999] → deleted=1，live_url/live_i18n 归零。
	deleted, err := f.write.Delete(ctx, []uint32{id, 999999})
	if err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if deleted != 1 {
		t.Fatalf("deleted = %d, want 1", deleted)
	}
	for _, table := range []string{"live", "live_url", "live_i18n"} {
		if n := tableCount(t, f.db, table); n != 0 {
			t.Fatalf("%s rows after cascade = %d, want 0", table, n)
		}
	}

	// 分类删除迁移：建两个频道挂 cate_id=10，删分类 → moved=2 且 cate_id=0。
	f.seedCategory(t, 11, "卫视")
	ch1, err := f.create(t, `{"cate_id":11,"name":"WS-1"}`)
	if err != nil {
		t.Fatalf("create WS-1: %v", err)
	}
	ch2, err := f.create(t, `{"cate_id":11,"name":"WS-2"}`)
	if err != nil {
		t.Fatalf("create WS-2: %v", err)
	}

	moved, err := f.cat.Delete(ctx, 11)
	if err != nil {
		t.Fatalf("category Delete: %v", err)
	}
	if moved != 2 {
		t.Fatalf("moved = %d, want 2", moved)
	}
	for _, cid := range []uint32{ch1.Channel.ID, ch2.Channel.ID} {
		var cateID uint32
		if err := f.db.Table("live").Select("cate_id").Where("id = ?", cid).Take(&cateID).Error; err != nil {
			t.Fatalf("read cate_id %d: %v", cid, err)
		}
		if cateID != 0 {
			t.Fatalf("channel %d cate_id after category delete = %d, want 0", cid, cateID)
		}
	}
	// 分类已被物理删除。
	if n := tableCount(t, f.db, "live_category"); n != 1 {
		t.Fatalf("live_category rows after delete = %d, want 1", n)
	}
}

// TestG07SelectSecondLineStreamsBytesWithoutSourceLeak 覆盖 G07 主正例：两路同频道
// 选第 2 路 → 站内地址取得第 2 路媒体字节且与样本一致，不向播放器泄漏源站地址。
func TestG07SelectSecondLineStreamsBytesWithoutSourceLeak(t *testing.T) {
	const (
		lineA = "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\n/seg-a.ts\n"
		lineB = "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=2\n/seg-b.ts\n"
	)
	srvA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		_, _ = io.WriteString(w, lineA)
	}))
	t.Cleanup(srvA.Close)
	srvB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		_, _ = io.WriteString(w, lineB)
	}))
	t.Cleanup(srvB.Close)

	f := newFixture(t)
	f.seedCategory(t, 1, "央视")
	d, err := f.create(t, `{"cate_id":1,"name":"CCTV-1","urls":[
		{"sort":1,"quality":"高清","protocol":"hls","url":"`+srvA.URL+`/l1.m3u8"},
		{"sort":2,"quality":"标清","protocol":"hls","url":"`+srvB.URL+`/l2.m3u8"}
	]}`)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	id := d.Channel.ID

	svc := f.newPlayback(playback.WithTimeout(2 * time.Second))
	ctx := context.Background()

	src, err := svc.Playback(ctx, id, 2)
	if err != nil {
		t.Fatalf("Playback(%d,2) err = %v, want nil", id, err)
	}
	if src.Sort != 2 || src.Quality != "标清" || src.Protocol != "hls" {
		t.Fatalf("Playback = %+v, want sort=2 quality=标清 protocol=hls", src)
	}
	if src.SitePath != "/api/lives/"+strconv.Itoa(int(id))+"/play/2" {
		t.Fatalf("SitePath = %q, want /api/lives/%d/play/2", src.SitePath, id)
	}
	// 站内描述符不得携带源站地址。
	for _, leak := range []string{srvA.URL, srvB.URL, "l2.m3u8", "l1.m3u8"} {
		if strings.Contains(src.SitePath, leak) {
			t.Fatalf("SitePath %q leaks %q", src.SitePath, leak)
		}
	}

	media, err := svc.Stream(ctx, src)
	if err != nil {
		t.Fatalf("Stream err = %v, want nil", err)
	}
	body, err := io.ReadAll(media.Body)
	_ = media.Body.Close()
	if err != nil {
		t.Fatalf("read media body: %v", err)
	}
	if string(body) != lineB {
		t.Fatalf("streamed body = %q, want second line %q", body, lineB)
	}
	// 媒体字节与响应均不泄漏源站地址。
	if strings.Contains(string(body), srvB.URL) || strings.Contains(string(body), srvA.URL) {
		t.Fatalf("streamed body leaks source address")
	}
}

// TestG07DisabledNotFound 覆盖 G07 反例：停用后新请求 Playback → 单一 404。
func TestG07DisabledNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "#EXTM3U\n")
	}))
	t.Cleanup(srv.Close)

	f := newFixture(t)
	f.seedCategory(t, 1, "央视")
	d, err := f.create(t, `{"cate_id":1,"name":"CCTV-1","urls":[
		{"sort":1,"quality":"高清","protocol":"hls","url":"`+srv.URL+`/l1.m3u8"}
	]}`)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	id := d.Channel.ID

	svc := f.newPlayback(playback.WithTimeout(2 * time.Second))
	ctx := context.Background()

	// 停用频道（status=0）。
	if err := f.db.Exec(`UPDATE live SET status = 0 WHERE id = ?`, id).Error; err != nil {
		t.Fatalf("disable: %v", err)
	}
	if _, err := svc.Playback(ctx, id, 1); !errors.Is(err, playback.ErrNotFound) {
		t.Fatalf("Playback(disabled) err = %v, want ErrNotFound", err)
	}
	// 不存在的频道同样 404。
	if _, err := svc.Playback(ctx, 999999, 1); !errors.Is(err, playback.ErrNotFound) {
		t.Fatalf("Playback(missing) err = %v, want ErrNotFound", err)
	}
}

// TestG07UpstreamTimeoutControlled 覆盖 G07 反例：上游超时返回受控错误
// upstream_timeout，不泄漏上游细节、不挂起。
func TestG07UpstreamTimeoutControlled(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
	}))
	t.Cleanup(slow.Close)

	f := newFixture(t)
	f.seedCategory(t, 1, "央视")
	d, err := f.create(t, `{"cate_id":1,"name":"CCTV-1","urls":[
		{"sort":1,"quality":"高清","protocol":"hls","url":"`+slow.URL+`/l1.m3u8"}
	]}`)
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	id := d.Channel.ID

	svc := f.newPlayback(playback.WithTimeout(50 * time.Millisecond))
	ctx := context.Background()

	src, err := svc.Playback(ctx, id, 1)
	if err != nil {
		t.Fatalf("Playback err = %v, want nil", err)
	}
	if _, err := svc.Stream(ctx, src); !errors.Is(err, playback.ErrUpstreamTimeout) {
		t.Fatalf("Stream err = %v, want ErrUpstreamTimeout", err)
	}
	if got := playback.Code(playback.ErrUpstreamTimeout); got != playback.CodeUpstreamTimeout {
		t.Fatalf("Code = %q, want %q", got, playback.CodeUpstreamTimeout)
	}
}

// TestG07ClientCancelReleases 覆盖 G07 反例：客户端取消后 Stream 返回
// context.Canceled 并释放并发槽，后续流可继续。
func TestG07ClientCancelReleases(t *testing.T) {
	started := make(chan struct{})
	blocking := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	t.Cleanup(blocking.Close)
	fast := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(fast.Close)

	f := newFixture(t)
	f.seedCategory(t, 1, "央视")
	d1, err := f.create(t, `{"cate_id":1,"name":"BLOCK","urls":[
		{"sort":1,"quality":"高清","protocol":"hls","url":"`+blocking.URL+`/b.m3u8"}
	]}`)
	if err != nil {
		t.Fatalf("create BLOCK: %v", err)
	}
	d2, err := f.create(t, `{"cate_id":1,"name":"FAST","urls":[
		{"sort":1,"quality":"高清","protocol":"hls","url":"`+fast.URL+`/f.m3u8"}
	]}`)
	if err != nil {
		t.Fatalf("create FAST: %v", err)
	}

	svc := f.newPlayback(playback.WithMaxConcurrent(1), playback.WithTimeout(5*time.Second))

	ctx, cancel := context.WithCancel(context.Background())
	src, err := svc.Playback(ctx, d1.Channel.ID, 1)
	if err != nil {
		t.Fatalf("Playback(BLOCK) err = %v, want nil", err)
	}
	errCh := make(chan error, 1)
	go func() {
		_, e := svc.Stream(ctx, src)
		errCh <- e
	}()

	<-started
	cancel()
	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Stream after cancel err = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Stream did not return after client cancellation")
	}

	// 槽已释放：对快上游的第二路流成功。
	src2, err := svc.Playback(context.Background(), d2.Channel.ID, 1)
	if err != nil {
		t.Fatalf("Playback(FAST) err = %v, want nil", err)
	}
	media, err := svc.Stream(context.Background(), src2)
	if err != nil {
		t.Fatalf("Stream(FAST) err = %v, want nil (slot not released)", err)
	}
	body, _ := io.ReadAll(media.Body)
	_ = media.Body.Close()
	if string(body) != "ok" {
		t.Fatalf("post-cancel stream body = %q, want ok", body)
	}
}

// rowCount 统计某 live_id 在给定表中的子行数（live_url / live_i18n）。
func rowCount(t *testing.T, db *gorm.DB, table string, liveID uint32) int64 {
	t.Helper()
	var n int64
	if err := db.Table(table).Where("live_id = ?", liveID).Count(&n).Error; err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func i18nCount(t *testing.T, db *gorm.DB, liveID uint32) int64 {
	t.Helper()
	return rowCount(t, db, "live_i18n", liveID)
}

func tableCount(t *testing.T, db *gorm.DB, table string) int64 {
	t.Helper()
	var n int64
	if err := db.Table(table).Count(&n).Error; err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}
