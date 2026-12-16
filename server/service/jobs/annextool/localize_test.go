package annextool

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// runLocalize drives trigger → claim → execute → markDone and returns the final
// task view.
func runLocalize(t *testing.T, svc *LocalizeService, mid int32, field, scope, mode string) LocalizeView {
	t.Helper()
	tv, err := svc.Trigger(testCtx(), mid, field, scope, "", mode, 1)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := svc.Claim(testCtx(), tv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if outcome != ClaimedFresh {
		t.Fatalf("claim = %v, want ClaimedFresh", outcome)
	}
	if err := svc.Execute(testCtx(), tv.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.MarkDone(testCtx(), tv.ID); err != nil {
		t.Fatal(err)
	}
	detail, err := svc.Detail(testCtx(), tv.ID)
	if err != nil {
		t.Fatal(err)
	}
	return detail
}

func TestLocalizePicSuccess(t *testing.T) {
	ledger, objects, _, fetcher, content, _, _, svc := newLocalizeFixture()

	url := "http://cdn.example.com/a.jpg"
	content.Seed("vod", 5, map[string]string{"pic": url}, "")
	fetcher.Set(url, FetchedImage{Data: []byte("imagedata"), MIME: "image/jpeg", Ext: "jpg"})

	detail := runLocalize(t, svc, annex.MidVod, "pic", "all", "all")
	if detail.Status != StatusDone {
		t.Fatalf("status = %v, want done", detail.Status)
	}
	if detail.Succeeded == nil || *detail.Succeeded != 1 {
		t.Fatalf("succeeded = %v, want 1", detail.Succeeded)
	}

	// The image was written into the annex ledger (object + row) with the
	// reference claimed (mid=vod, rid=5).
	if ledger.RowCount() != 1 {
		t.Fatalf("annex rows = %d, want 1", ledger.RowCount())
	}
	rec, err := ledger.FindByID(testCtx(), 1)
	if err != nil || rec == nil {
		t.Fatalf("annex row missing: %v", err)
	}
	if rec.MID != annex.MidVod || rec.RID != 5 || rec.Ext != "jpg" {
		t.Fatalf("annex row = %+v, want mid=vod rid=5 ext=jpg", rec)
	}
	if got, ok := objects.Bytes(rec.Path); !ok || string(got) != "imagedata" {
		t.Fatalf("object bytes = %q (present=%v), want imagedata", got, ok)
	}

	// The content field was switched to the annex path.
	rows, _ := content.Rows(testCtx(), "vod")
	if len(rows) != 1 || rows[0].Pics["pic"] != rec.Path {
		t.Fatalf("content pic = %+v, want switched to %q", rows, rec.Path)
	}
}

func TestLocalizePicFetchFailureNoPartial(t *testing.T) {
	ledger, objects, _, fetcher, content, _, _, svc := newLocalizeFixture()

	url := "http://cdn.example.com/bad.jpg"
	content.Seed("vod", 5, map[string]string{"pic": url}, "")
	fetcher.SetFail(url, errors.New("blocked"))

	detail := runLocalize(t, svc, annex.MidVod, "pic", "all", "all")
	if detail.Failed == nil || *detail.Failed != 1 {
		t.Fatalf("failed = %v, want 1", detail.Failed)
	}

	// No half write: no object, no ledger row, field unchanged.
	if ledger.RowCount() != 0 {
		t.Fatalf("annex rows = %d, want 0", ledger.RowCount())
	}
	if objects.Count() != 0 {
		t.Fatalf("objects = %d, want 0", objects.Count())
	}
	rows, _ := content.Rows(testCtx(), "vod")
	if len(rows) != 1 || rows[0].Pics["pic"] != url {
		t.Fatalf("content pic = %+v, want unchanged remote URL", rows)
	}
}

func TestLocalizeContentReplacesImgSrcs(t *testing.T) {
	ledger, objects, _, fetcher, content, _, _, svc := newLocalizeFixture()

	u1 := "http://cdn.example.com/a.jpg"
	u2 := "http://cdn.example.com/b.png"
	body := `<img src="` + u1 + `"> <img src="` + u2 + `">`
	content.Seed("vod", 7, nil, body)
	fetcher.Set(u1, FetchedImage{Data: []byte("aaa"), MIME: "image/jpeg", Ext: "jpg"})
	fetcher.Set(u2, FetchedImage{Data: []byte("bbb"), MIME: "image/png", Ext: "png"})

	detail := runLocalize(t, svc, annex.MidVod, "content", "all", "all")
	if detail.Succeeded == nil || *detail.Succeeded != 1 {
		t.Fatalf("succeeded = %v, want 1", detail.Succeeded)
	}

	if ledger.RowCount() != 2 {
		t.Fatalf("annex rows = %d, want 2", ledger.RowCount())
	}
	rows, _ := content.Rows(testCtx(), "vod")
	if len(rows) != 1 {
		t.Fatalf("content rows = %d, want 1", len(rows))
	}
	newBody := rows[0].Content
	if newBody == body || newBody == "" {
		t.Fatalf("content body not switched: %q", newBody)
	}
	if strings.Contains(newBody, u1) || strings.Contains(newBody, u2) {
		t.Fatalf("content body still has remote URLs: %q", newBody)
	}
	if objects.Count() != 2 {
		t.Fatalf("objects = %d, want 2", objects.Count())
	}
}

func TestLocalizeAlreadyRunning(t *testing.T) {
	_, _, _, _, _, store, _, svc := newLocalizeFixture()
	store.Seed(1, LocalizeView{Status: StatusRunning, MID: annex.MidVod, Field: "pic", Scope: "all", Mode: "all"})

	_, err := svc.Trigger(testCtx(), annex.MidVod, "pic", "all", "", "all", 1)
	if !errors.Is(err, ErrLocalizeAlreadyRunning) {
		t.Fatalf("Trigger err = %v, want ErrLocalizeAlreadyRunning", err)
	}
}

func TestLocalizeMidNotSupported(t *testing.T) {
	_, _, _, _, _, _, _, svc := newLocalizeFixture()
	// manga is known but not in the v10 localize whitelist.
	_, err := svc.Trigger(testCtx(), annex.MidManga, "pic", "all", "", "all", 1)
	if !errors.Is(err, ErrValidation) {
		t.Fatalf("Trigger err = %v, want ErrValidation", err)
	}
}

func TestLocalizeFieldSwitchConditional(t *testing.T) {
	ledger, objects, annexSvc, _, content, store, failures, _ := newLocalizeFixture()

	url := "http://cdn.example.com/a.jpg"
	content.Seed("vod", 5, map[string]string{"pic": url}, "")

	// A fetcher that mutates the field during download, simulating a
	// concurrent admin edit in the race window between candidate read and
	// conditional write-back.
	fetcher := &mutatingFetcher{content: content, data: []byte("imagedata"), mime: "image/jpeg", ext: "jpg"}
	svc := NewLocalizeService(fetcher, annexSvc, content, store, failures, WithLocalizeNow(fixedClock()))

	tv, err := svc.Trigger(testCtx(), annex.MidVod, "pic", "all", "", "all", 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Claim(testCtx(), tv.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.Execute(testCtx(), tv.ID); err != nil {
		t.Fatal(err)
	}

	detail, _ := svc.Detail(testCtx(), tv.ID)
	if detail.Failed == nil || *detail.Failed != 1 {
		t.Fatalf("failed = %v, want 1 (concurrent edit not overwritten)", detail.Failed)
	}
	rows, _ := content.Rows(testCtx(), "vod")
	if rows[0].Pics["pic"] != "http://other.test/manual.jpg" {
		t.Fatalf("pic = %q, want manual edit preserved", rows[0].Pics["pic"])
	}
	// The fetched image was still written into the annex ledger (object+row) —
	// traceable, never a half object.
	if objects.Count() == 0 || ledger.RowCount() == 0 {
		t.Fatal("fetched object/row missing")
	}
}

// TestLocalizeContentMixedSuccessFailure verifies the acceptance "抓取失败不落
// 半截" at the multi-image level: a successful image gets its annex object +
// ledger row and its URL is switched; the failed image is left remote and
// produces NO annex row/object (no half record), with the failure recorded.
func TestLocalizeContentMixedSuccessFailure(t *testing.T) {
	ledger, objects, _, fetcher, content, _, failures, svc := newLocalizeFixture()

	uOK := "http://cdn.example.com/ok.jpg"
	uBad := "http://cdn.example.com/bad.png"
	body := `<img src="` + uOK + `"><img src="` + uBad + `">`
	content.Seed("vod", 7, nil, body)
	fetcher.Set(uOK, FetchedImage{Data: []byte("okdata"), MIME: "image/jpeg", Ext: "jpg"})
	fetcher.SetFail(uBad, errors.New("blocked"))

	detail := runLocalize(t, svc, annex.MidVod, "content", "all", "all")
	if detail.Failed == nil || *detail.Failed != 1 {
		t.Fatalf("failed = %v, want 1 (the bad image)", detail.Failed)
	}

	// Exactly one annex row/object: only the successful image.
	if ledger.RowCount() != 1 {
		t.Fatalf("annex rows = %d, want 1 (only the successful image)", ledger.RowCount())
	}
	if objects.Count() != 1 {
		t.Fatalf("objects = %d, want 1 (no half object for the failed image)", objects.Count())
	}
	rec, err := ledger.FindByID(testCtx(), 1)
	if err != nil || rec == nil || rec.MID != annex.MidVod || rec.RID != 7 {
		t.Fatalf("annex row = %+v (%v), want mid=vod rid=7", rec, err)
	}

	rows, _ := content.Rows(testCtx(), "vod")
	if len(rows) != 1 {
		t.Fatalf("content rows = %d, want 1", len(rows))
	}
	newBody := rows[0].Content
	if strings.Contains(newBody, uOK) {
		t.Fatalf("successful URL still remote: %q", newBody)
	}
	if !strings.Contains(newBody, rec.Path) {
		t.Fatalf("successful URL not switched to annex path: %q", newBody)
	}
	if !strings.Contains(newBody, uBad) {
		t.Fatalf("failed URL should remain remote (never half-switched): %q", newBody)
	}

	// The failure is recorded for the bad image's content field.
	has, err := failures.Has(testCtx(), annex.MidVod, 7, "content")
	if err != nil || !has {
		t.Fatalf("failure not recorded (has=%v err=%v)", has, err)
	}
}

// mutatingFetcher simulates a concurrent admin edit during download.
type mutatingFetcher struct {
	content *MemoryContentStore
	data    []byte
	mime    string
	ext     string
}

func (m *mutatingFetcher) Fetch(ctx context.Context, url string) ([]byte, string, string, error) {
	_, _ = m.content.UpdateField(ctx, "vod", 5, "pic", url, "http://other.test/manual.jpg")
	return m.data, m.mime, m.ext, nil
}
