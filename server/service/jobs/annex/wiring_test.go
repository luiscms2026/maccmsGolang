package annex

import (
	"context"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/adminloginbg"
	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsplugin/lifecycle"
)

// Compile-time proof that the D16 annex service satisfies the D07 adminloginbg
// AnnexResolver contract point (adminloginbg/query.go:34-44). If the method
// signature ever drifts, this fails to build.
var _ adminloginbg.AnnexResolver = (*Service)(nil)

// imageRepo is a synthetic adminloginbg.ImageRepo returning one enabled row.
type imageRepo struct {
	rows []adminloginbg.ImageRow
}

func (r *imageRepo) ListEnabled(context.Context) ([]adminloginbg.ImageRow, error) {
	return r.rows, nil
}

// TestAnnexResolverWiringToAdminLoginBg verifies the cross-domain contract that
// the task names as the unwired contract point: the annex service's ResolveURL
// is a drop-in adminloginbg.AnnexResolver, and adminloginbg's dangling-reference
// skip path (query.go found=false branch) works end-to-end — a missing annex row
// is skipped and the whole response is not an error.
func TestAnnexResolverWiringToAdminLoginBg(t *testing.T) {
	store := NewMemoryStore()
	objects := NewMemoryObjectStore()
	annexSvc := New(store, objects, WithNow(func() time.Time { return fixedNow }), WithDiskBaseURL(fixedURL))

	// One background-image row whose annex_id (999) has no ledger row.
	repo := &imageRepo{rows: []adminloginbg.ImageRow{{ID: 1, AnnexID: 999, Sort: 1, Status: 1, Copyright: "dangling"}}}
	svc := adminloginbg.New(
		func() (lifecycle.Status, error) { return lifecycle.StatusEnabled, nil },
		adminloginbg.DefaultConfig,
		repo,
		annexSvc,
	)

	res, err := svc.Present(context.Background())
	if err != nil {
		t.Fatalf("Present err = %v, want nil (missing annex skipped, not an error)", err)
	}
	if res.Images == nil || len(res.Images) != 0 {
		t.Fatalf("Images = %#v, want non-nil empty slice (dangling annex skipped)", res.Images)
	}

	// Now back the same row with a real ledger row: the URL is resolved through
	// the annex service and flows into the response.
	rec := seedRecord(store, Record{
		Disk: "s3", Path: "uploads/2026/bg.jpg", Hash: "h", Size: 1,
		MIME: "image/jpeg", Ext: "jpg", CreatedAt: fixedNow,
	})
	if err := objects.Put(context.Background(), rec.Path, []byte("bg"), ""); err != nil {
		t.Fatal(err)
	}
	repo.rows[0].AnnexID = rec.ID

	res, err = svc.Present(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Images) != 1 {
		t.Fatalf("Images = %#v, want one resolved image", res.Images)
	}
	if res.Images[0].URL != "https://cdn.example.com/uploads/2026/bg.jpg" {
		t.Fatalf("URL = %q, want the annex-resolved public URL", res.Images[0].URL)
	}
	if res.Images[0].Copyright != "dangling" {
		t.Fatalf("Copyright = %q, want dangling", res.Images[0].Copyright)
	}
}
