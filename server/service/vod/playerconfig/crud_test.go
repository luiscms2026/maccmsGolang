package playerconfig

import (
	"context"
	"testing"
)

// TestPlayerCrud covers the player CRUD + batch + export/batch-delete slice
// (V10494, V10559, V10635, V10702, V10748, V10823, V10874, V10965, V11006).
func TestPlayerCrud(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService()

	// V10559 create with full field set.
	created, err := svc.Create(ctx, KindPlayer, map[string]any{
		"code": "dplayer", "name": "DPlayer", "show_name": "D 播放器",
		"status": 1, "sort": 10, "target": 1, "parse_url": "https://example.com/parse",
		"is_parse": 1, "tip": "提示",
		"options": map[string]any{"description": "desc", "js": "console.log(1)", "i18n": map[string]any{"en": map[string]any{"show_name": "DPlayer EN"}}},
	})
	if err != nil {
		t.Fatalf("create err = %v", err)
	}
	if created["code"] != "dplayer" || created["target"] != 1 || created["is_parse"] != 1 {
		t.Fatalf("created = %v", created)
	}
	opts := created["options"].(map[string]any)
	if opts["js"] != "console.log(1)" {
		t.Fatalf("options.js = %v", opts["js"])
	}
	i18n := opts["i18n"].(I18n)
	if i18n["en"]["show_name"] != "DPlayer EN" {
		t.Fatalf("i18n.en = %v", i18n)
	}

	// V10559 unknown key → 422.
	if _, err := svc.Create(ctx, KindPlayer, map[string]any{"code": "x", "bogus": 1}); Code(err) != CodeValidationFailed {
		t.Fatalf("unknown key err = %v, want validation_failed", err)
	}

	// V10702 show.
	got, err := svc.Show(ctx, KindPlayer, "dplayer")
	if err != nil || got["name"] != "DPlayer" {
		t.Fatalf("show = %v, %v", got, err)
	}
	// V10702 non-conforming path code → 404.
	if _, err := svc.Show(ctx, KindPlayer, "a.b"); Code(err) != CodeNotFound {
		t.Fatalf("show(a.b) err = %v, want not_found", err)
	}

	// V10748 update only submitted keys.
	upd, err := svc.Update(ctx, KindPlayer, "dplayer", map[string]any{"status": 0})
	if err != nil {
		t.Fatal(err)
	}
	if upd["status"] != 0 || upd["sort"] != 10 || upd["tip"] != "提示" {
		t.Fatalf("partial update = %v", upd)
	}
	// code is primary-key semantics: a differing submitted code → 422.
	if _, err := svc.Update(ctx, KindPlayer, "dplayer", map[string]any{"code": "other"}); Code(err) != CodeValidationFailed {
		t.Fatalf("code-change update err = %v, want validation_failed", err)
	}

	// V10823 batch status.
	if n, err := svc.Batch(ctx, KindPlayer, []string{"dplayer"}, map[string]any{"codes": []string{"dplayer"}, "status": 1}); err != nil || n != 1 {
		t.Fatalf("batch status = %d, %v", n, err)
	}
	// V10823 batch must have exactly one field.
	if _, err := svc.Batch(ctx, KindPlayer, []string{"dplayer"}, map[string]any{"codes": []string{"dplayer"}, "status": 1, "sort": 2}); Code(err) != CodeValidationFailed {
		t.Fatalf("batch two fields err = %v, want validation_failed", err)
	}
	// V10823 player batch is_parse updates the top-level column (not options).
	if n, err := svc.Batch(ctx, KindPlayer, []string{"dplayer"}, map[string]any{"codes": []string{"dplayer"}, "is_parse": 0}); err != nil || n != 1 {
		t.Fatalf("batch is_parse = %d, %v", n, err)
	}
	got, _ = svc.Show(ctx, KindPlayer, "dplayer")
	if got["is_parse"] != 0 {
		t.Fatalf("player is_parse after batch = %v, want 0 (top-level column)", got["is_parse"])
	}

	// V11006 import (upsert: existing code updates, new code creates).
	imp, err := svc.Import(ctx, KindPlayer, map[string]any{"code": "dplayer", "sort": 50})
	if err != nil {
		t.Fatal(err)
	}
	if imp["sort"] != 50 {
		t.Fatalf("import update sort = %v", imp)
	}
	imp2, err := svc.Import(ctx, KindPlayer, map[string]any{"code": "newp"})
	if err != nil || imp2["code"] != "newp" {
		t.Fatalf("import create = %v, %v", imp2, err)
	}

	// V10874 export v11 (same shape as show).
	if _, err := svc.Export(ctx, KindPlayer, "dplayer"); err != nil {
		t.Fatalf("export err = %v", err)
	}

	// V10965 batch-delete skips missing and in-use, deletes the rest.
	svc2, store2 := newService(
		SeededRow{KindPlayer, Row{ID: 1, Code: "a", Name: "a", Status: 1}},
		SeededRow{KindPlayer, Row{ID: 2, Code: "b", Name: "b", Status: 1}},
	)
	store2.Reference(KindPlayer, "vod_play_source", "flag", "a")
	res, err := svc2.BatchDelete(ctx, KindPlayer, []string{"a", "b", "gone"})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Deleted) != 1 || res.Deleted[0] != "b" {
		t.Fatalf("batch-delete deleted = %v, want [b]", res.Deleted)
	}
	if len(res.Skipped) != 2 {
		t.Fatalf("batch-delete skipped = %v, want 2", res.Skipped)
	}
}

// TestPlayServerCrud covers the play_server-specific behaviour: name-only i18n,
// and delete rejected by either vod_play_source.server or vod_down_source.server
// (V11062–V11512).
func TestPlayServerCrud(t *testing.T) {
	ctx := context.Background()

	svc, store := newService()
	if _, err := svc.Create(ctx, KindPlayServer, map[string]any{
		"code": "srv1", "name": "Server 1",
		"options": map[string]any{"description": "d", "tip": "t", "i18n": map[string]any{"en": map[string]any{"name": "Server One"}}},
	}); err != nil {
		t.Fatalf("create err = %v", err)
	}
	// top-level tip is not a play_server column → 422.
	if _, err := svc.Create(ctx, KindPlayServer, map[string]any{"code": "srv2", "tip": "x"}); Code(err) != CodeValidationFailed {
		t.Fatalf("tip on play_server err = %v, want validation_failed", err)
	}

	// V11119 duplicate.
	if _, err := svc.Create(ctx, KindPlayServer, map[string]any{"code": "srv1"}); Code(err) != CodePlayServerCodeDuplicate {
		t.Fatalf("dup play_server err = %v, want play_server_code_duplicate", err)
	}

	// V11177 in-use: referenced via vod_play_source.server.
	store.Reference(KindPlayServer, "vod_play_source", "server", "srv1")
	if err := svc.Delete(ctx, KindPlayServer, []string{"srv1"}); Code(err) != CodePlayServerInUse {
		t.Fatalf("delete referenced play_server err = %v, want play_server_in_use", err)
	}
	// also via vod_down_source.server.
	store.Unreference(KindPlayServer, "vod_play_source", "server", "srv1")
	store.Reference(KindPlayServer, "vod_down_source", "server", "srv1")
	if err := svc.Delete(ctx, KindPlayServer, []string{"srv1"}); Code(err) != CodePlayServerInUse {
		t.Fatalf("delete down-referenced play_server err = %v, want play_server_in_use", err)
	}
	store.Unreference(KindPlayServer, "vod_down_source", "server", "srv1")
	if err := svc.Delete(ctx, KindPlayServer, []string{"srv1"}); err != nil {
		t.Fatalf("delete play_server err = %v", err)
	}
}

// TestDownloaderCrud covers the downloader-specific behaviour: tip/target/
// is_parse/parse_url live inside options, and batch is_parse rewrites
// options.is_parse (V11561–V12012).
func TestDownloaderCrud(t *testing.T) {
	ctx := context.Background()
	svc, store := newService()

	if _, err := svc.Create(ctx, KindDownloader, map[string]any{
		"code": "d1", "name": "Down 1", "show_name": "下载器",
		"options": map[string]any{"tip": "t", "target": 1, "is_parse": 0, "parse_url": "https://e.com/p"},
	}); err != nil {
		t.Fatalf("create err = %v", err)
	}

	// top-level target/is_parse/tip are not downloader columns → 422.
	if _, err := svc.Create(ctx, KindDownloader, map[string]any{"code": "d2", "target": 1}); Code(err) != CodeValidationFailed {
		t.Fatalf("target on downloader err = %v, want validation_failed", err)
	}

	// V11619 duplicate.
	if _, err := svc.Create(ctx, KindDownloader, map[string]any{"code": "d1"}); Code(err) != CodeDownloaderCodeDuplicate {
		t.Fatalf("dup downloader err = %v, want downloader_code_duplicate", err)
	}

	// V11677 in-use via vod_down_source.flag.
	store.Reference(KindDownloader, "vod_down_source", "flag", "d1")
	if err := svc.Delete(ctx, KindDownloader, []string{"d1"}); Code(err) != CodeDownloaderInUse {
		t.Fatalf("delete referenced downloader err = %v, want downloader_in_use", err)
	}
	store.Unreference(KindDownloader, "vod_down_source", "flag", "d1")

	// V11831 batch is_parse → options.is_parse.
	n, err := svc.Batch(ctx, KindDownloader, []string{"d1"}, map[string]any{"codes": []string{"d1"}, "is_parse": 1})
	if err != nil || n != 1 {
		t.Fatalf("batch is_parse = %d, %v", n, err)
	}
	got, _ := svc.Show(ctx, KindDownloader, "d1")
	if got["options"].(map[string]any)["is_parse"] != 1 {
		t.Fatalf("options.is_parse after batch = %v", got["options"])
	}

	// batch with a non-downloader field (parse_url) → 422.
	if _, err := svc.Batch(ctx, KindDownloader, []string{"d1"}, map[string]any{"codes": []string{"d1"}, "parse_url": "https://x"}); Code(err) != CodeValidationFailed {
		t.Fatalf("batch parse_url err = %v, want validation_failed", err)
	}
}

// TestListPaginationAndOrder covers V10494/V11062/V11561 list ordering + bounds.
func TestListPaginationAndOrder(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService(
		SeededRow{KindPlayer, Row{ID: 1, Code: "a", Name: "a", Sort: 20}},
		SeededRow{KindPlayer, Row{ID: 2, Code: "b", Name: "b", Sort: 10}},
		SeededRow{KindPlayer, Row{ID: 3, Code: "c", Name: "c", Sort: 10}},
	)
	res, err := svc.List(ctx, KindPlayer, 1, 2)
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 3 {
		t.Fatalf("total = %d, want 3", res.Total)
	}
	// sort ASC then id ASC: b(10,id2), c(10,id3), a(20,id1).
	if len(res.Items) != 2 || res.Items[0]["code"] != "b" || res.Items[1]["code"] != "c" {
		t.Fatalf("page1 items = %v, want [b c]", res.Items)
	}
	res2, _ := svc.List(ctx, KindPlayer, 2, 2)
	if len(res2.Items) != 1 || res2.Items[0]["code"] != "a" {
		t.Fatalf("page2 items = %v, want [a]", res2.Items)
	}
	// bounds.
	if _, err := svc.List(ctx, KindPlayer, 0, 20); Code(err) != CodeValidationFailed {
		t.Fatalf("page=0 err = %v, want validation_failed", err)
	}
	if _, err := svc.List(ctx, KindPlayer, 1, 101); Code(err) != CodeValidationFailed {
		t.Fatalf("per_page=101 err = %v, want validation_failed", err)
	}
}
