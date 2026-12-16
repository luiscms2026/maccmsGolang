package annextool

import (
	"context"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

var fixedNow = time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)

func testCtx() context.Context { return context.Background() }

func fixedClock() func() time.Time { return func() time.Time { return fixedNow } }

// seedAnnex inserts a row into the ledger and returns it with its assigned id.
func seedAnnex(ledger *MemoryLedger, r annex.Record) *annex.Record {
	got, err := ledger.Create(testCtx(), &r)
	if err != nil {
		panic(err)
	}
	return got
}

// newToolFixture builds an AnnexToolService over in-memory dependencies with a
// fixed clock, default disk s3, and no disk public prefix.
func newToolFixture() (*MemoryLedger, *annex.MemoryObjectStore, *MemoryProbe, *MemoryContentStore, *MemoryToolStore, *AnnexToolService) {
	ledger := NewMemoryLedger()
	objects := annex.NewMemoryObjectStore()
	probe := NewMemoryProbe()
	content := NewMemoryContentStore()
	store := NewMemoryToolStore()
	svc := NewToolService(ledger, objects, probe, content, store,
		WithToolNow(fixedClock()),
		WithDefaultDisk("s3"),
		WithToolDiskBaseURL(func(string) string { return "" }),
	)
	return ledger, objects, probe, content, store, svc
}

// newLocalizeFixture builds a LocalizeService over in-memory dependencies with
// a fixed clock.
func newLocalizeFixture() (*MemoryLedger, *annex.MemoryObjectStore, *annex.Service, *MemoryImageFetcher, *MemoryContentStore, *MemoryLocalizeStore, *MemoryFailures, *LocalizeService) {
	ledger := NewMemoryLedger()
	objects := annex.NewMemoryObjectStore()
	annexSvc := annex.New(ledger, objects, annex.WithNow(fixedClock()))
	fetcher := NewMemoryImageFetcher()
	content := NewMemoryContentStore()
	store := NewMemoryLocalizeStore()
	failures := NewMemoryFailures()
	svc := NewLocalizeService(fetcher, annexSvc, content, store, failures, WithLocalizeNow(fixedClock()))
	return ledger, objects, annexSvc, fetcher, content, store, failures, svc
}
