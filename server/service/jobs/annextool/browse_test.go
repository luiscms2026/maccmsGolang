package annextool

import (
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

func TestBrowseRoots(t *testing.T) {
	lister := NewMemoryLister()
	lister.PutFile("upload/vod/a.jpg", 3, nil)
	lister.PutFile("uploads/b.png", 4, nil)

	res, err := NewBrowseService(lister, NewMemoryLedger()).List(testCtx(), "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Parent != nil {
		t.Fatalf("parent = %v, want nil", res.Parent)
	}
	paths := map[string]bool{}
	for _, d := range res.Dirs {
		paths[d.Path] = true
	}
	if !paths["upload/"] || !paths["uploads/"] {
		t.Fatalf("dirs = %+v, want both roots", res.Dirs)
	}
	if res.Stats.DirCount != 2 {
		t.Fatalf("dir_count = %d, want 2", res.Stats.DirCount)
	}
}

func TestBrowseListsDirsFiles(t *testing.T) {
	lister := NewMemoryLister()
	ledger := NewMemoryLedger()
	dir := "upload/vod/i834/"
	mod := fixedNow
	lister.PutFile(dir+"a.jpg", 3, &mod)
	lister.PutFile(dir+"b.png", 5, nil)
	lister.PutFile(dir+"index.htm", 7, nil)
	lister.PutFile(dir+"sub1/c.jpg", 1, nil)
	lister.PutFile(dir+"sub2/x/d.jpg", 1, nil)

	aID := seedAnnex(ledger, annex.Record{
		Disk: "s3", Path: dir + "a.jpg", Hash: "h", Size: 3, MIME: "image/jpeg", Ext: "jpg", CreatedAt: fixedNow,
	})

	res, err := NewBrowseService(lister, ledger).List(testCtx(), dir)
	if err != nil {
		t.Fatal(err)
	}
	if res.Path != dir {
		t.Fatalf("path = %q, want %q", res.Path, dir)
	}
	if res.Parent == nil || *res.Parent != "upload/vod/" {
		t.Fatalf("parent = %v, want upload/vod/", res.Parent)
	}
	if len(res.Dirs) != 2 || res.Dirs[0].Path != dir+"sub1/" || res.Dirs[1].Path != dir+"sub2/" {
		t.Fatalf("dirs = %+v, want sub1 and sub2", res.Dirs)
	}
	if len(res.Files) != 2 {
		t.Fatalf("files = %+v, want 2 (.htm hidden)", res.Files)
	}
	if res.Files[0].Name != "a.jpg" || res.Files[0].Size != 3 || res.Files[0].AnnexID == nil || *res.Files[0].AnnexID != aID.ID {
		t.Fatalf("files[0] = %+v, want a.jpg with annex id %d", res.Files[0], aID.ID)
	}
	if res.Files[1].Name != "b.png" || res.Files[1].AnnexID != nil {
		t.Fatalf("files[1] = %+v, want b.png with no annex id", res.Files[1])
	}
	if res.Stats != (BrowseStats{DirCount: 2, FileCount: 2, TotalSize: 8}) {
		t.Fatalf("stats = %+v, want dirs=2 files=2 size=8", res.Stats)
	}
	if res.Truncated {
		t.Fatal("truncated = true, want false")
	}
}

func TestBrowseTruncates(t *testing.T) {
	lister := NewMemoryLister()
	for _, n := range []string{"a", "b", "c"} {
		lister.PutFile("upload/vod/"+n+".jpg", 1, nil)
	}
	svc := NewBrowseServiceWithLimit(lister, NewMemoryLedger(), 2)
	res, err := svc.List(testCtx(), "upload/vod/")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Truncated {
		t.Fatal("truncated = false, want true")
	}
	if len(res.Files) != 2 {
		t.Fatalf("files = %d, want 2 (capped)", len(res.Files))
	}
}

func TestBrowseInvalidPath(t *testing.T) {
	svc := NewBrowseService(NewMemoryLister(), NewMemoryLedger())
	cases := []string{
		"backup/",
		"upload/../backup/",
		"upload/./vod/",
		"upload//vod/",
		"upload/vod",
		"upload\\vod/",
		"upload/v\nod/",
	}
	for _, p := range cases {
		if _, err := svc.List(testCtx(), p); !errors.Is(err, ErrValidation) {
			t.Fatalf("List(%q) err = %v, want ErrValidation", p, err)
		}
	}
}

func TestValidBrowsePath(t *testing.T) {
	valid := []string{"upload/", "uploads/", "upload/vod/", "uploads/2026/a/"}
	for _, p := range valid {
		if !ValidBrowsePath(p) {
			t.Fatalf("ValidBrowsePath(%q) = false, want true", p)
		}
	}
	invalid := []string{"", "backup/", "upload", "upload/vod", "upload//vod/", "upload/../x/", "upload/a\\b/"}
	for _, p := range invalid {
		if ValidBrowsePath(p) {
			t.Fatalf("ValidBrowsePath(%q) = true, want false", p)
		}
	}
}
