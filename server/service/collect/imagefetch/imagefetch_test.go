package imagefetch

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/images"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/source"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// synthetic image payloads with the correct magic bytes for detection.
var (
	jpegBytes = []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 'i', 'm', 'g'}
	pngBytes  = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n', 0x00, 0x00, 0x00, 0x0D}
	gifBytes  = []byte("GIF89a" + "synthetic")
	webpBytes = []byte("RIFF" + "\x00\x00\x00\x00" + "WEBP" + "VP8 ")
	textBytes = []byte("this is not an image at all")
)

// fixedNow is the clock used for deterministic annex storage keys.
var fixedNow = time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)

// fakeGetter returns a scripted response or error for one URL.
type fakeGetter struct {
	fn func(url string, maxBytes int) (*source.Response, error)
}

func (f *fakeGetter) Get(_ context.Context, url string, maxBytes int) (*source.Response, error) {
	return f.fn(url, maxBytes)
}

func okResponse(body []byte) *source.Response {
	return &source.Response{Status: 200, Header: map[string]string{"content-type": "image/jpeg"}, Body: string(body)}
}

// newFixture builds a RemoteImageFetcher + ImageJob over real annex.Service
// (memory stores) plus the in-memory content and failure stores.
func newFixture(fn func(url string, maxBytes int) (*source.Response, error)) (*annex.MemoryStore, *annex.MemoryObjectStore, *RemoteImageFetcher, *ImageJob, *MemoryContentStore, *MemoryFailureStore) {
	ledger := annex.NewMemoryStore()
	objects := annex.NewMemoryObjectStore()
	annexSvc := annex.New(ledger, objects, annex.WithNow(func() time.Time { return fixedNow }))

	fetcher := NewRemoteImageFetcher(&fakeGetter{fn: fn}, annexSvc)
	failures := NewMemoryFailureStore()
	recorder := NewImageSyncFailureRecorder(failures)
	content := NewMemoryContentStore()
	job := NewImageJob(fetcher, recorder, content)
	return ledger, objects, fetcher, job, content, failures
}

func ctx() context.Context { return context.Background() }

// ---- RemoteImageFetcher --------------------------------------------------

func TestRemoteImageFetcherDetectsAndLands(t *testing.T) {
	cases := []struct {
		name string
		body []byte
		ext  string
		mime string
	}{
		{"jpeg", jpegBytes, "jpg", "image/jpeg"},
		{"png", pngBytes, "png", "image/png"},
		{"gif", gifBytes, "gif", "image/gif"},
		{"webp", webpBytes, "webp", "image/webp"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ledger, objects, fetcher, _, _, _ := newFixture(func(url string, maxBytes int) (*source.Response, error) {
				if maxBytes != maxImageBytes {
					t.Fatalf("maxBytes = %d, want %d", maxBytes, maxImageBytes)
				}
				return okResponse(tc.body), nil
			})

			path, err := fetcher.Fetch(ctx(), "http://cdn.example.com/a."+tc.ext, images.MIDVod, 7)
			if err != nil {
				t.Fatalf("Fetch err = %v, want nil", err)
			}
			if path == "" {
				t.Fatal("Fetch path = empty, want an object key")
			}

			// Object landed in the bucket, bytes intact.
			if got, ok := objects.Bytes(path); !ok || string(got) != string(tc.body) {
				t.Fatalf("object bytes = %q (present=%v), want the fetched bytes", got, ok)
			}
			// Annex ledger reference created with the content mid/rid.
			if ledger.RowCount() != 1 {
				t.Fatalf("annex rows = %d, want 1", ledger.RowCount())
			}
			rec, err := ledger.FindByID(ctx(), 1)
			if err != nil || rec == nil {
				t.Fatalf("annex row missing: %v", err)
			}
			if rec.MID != images.MIDVod || rec.RID != 7 || rec.Ext != tc.ext || rec.MIME != tc.mime {
				t.Fatalf("annex row = %+v, want mid=vod rid=7 ext=%s mime=%s", rec, tc.ext, tc.mime)
			}
		})
	}
}

func TestRemoteImageFetcherInvalidImageWritesNothing(t *testing.T) {
	_, objects, fetcher, _, _, _ := newFixture(func(url string, maxBytes int) (*source.Response, error) {
		return okResponse(textBytes), nil
	})

	_, err := fetcher.Fetch(ctx(), "http://cdn.example.com/a.txt", images.MIDVod, 7)
	if !errors.Is(err, ErrInvalidImage) {
		t.Fatalf("Fetch err = %v, want ErrInvalidImage", err)
	}
	if objects.Count() != 0 {
		t.Fatalf("object store count = %d, want 0 (non-image writes no object)", objects.Count())
	}
}

func TestRemoteImageFetcherPropagatesGetError(t *testing.T) {
	_, objects, fetcher, _, _, _ := newFixture(func(url string, maxBytes int) (*source.Response, error) {
		return nil, ErrBlocked
	})

	_, err := fetcher.Fetch(ctx(), "http://cdn.example.com/a.jpg", images.MIDVod, 7)
	if !errors.Is(err, ErrBlocked) {
		t.Fatalf("Fetch err = %v, want ErrBlocked", err)
	}
	if objects.Count() != 0 {
		t.Fatalf("object store count = %d, want 0", objects.Count())
	}
}

func TestRemoteImageFetcherObjectWriteFailurePropagates(t *testing.T) {
	ledger := annex.NewMemoryStore()
	objects := annex.NewMemoryObjectStore()
	objects.SetFailPut(errors.New("bucket down"))
	annexSvc := annex.New(ledger, objects, annex.WithNow(func() time.Time { return fixedNow }))

	fetcher := NewRemoteImageFetcher(&fakeGetter{fn: func(url string, maxBytes int) (*source.Response, error) {
		return okResponse(jpegBytes), nil
	}}, annexSvc)

	_, err := fetcher.Fetch(ctx(), "http://cdn.example.com/a.jpg", images.MIDVod, 7)
	if err == nil {
		t.Fatal("Fetch err = nil, want object-write failure to propagate")
	}
	if ledger.RowCount() != 0 {
		t.Fatalf("annex rows = %d, want 0 (failed write creates no ledger row)", ledger.RowCount())
	}
}

// ---- detectImageExt ------------------------------------------------------

func TestDetectImageExt(t *testing.T) {
	if got, err := detectImageExt(jpegBytes); err != nil || got != "jpg" {
		t.Fatalf("jpeg = %q/%v, want jpg/nil", got, err)
	}
	if got, err := detectImageExt(pngBytes); err != nil || got != "png" {
		t.Fatalf("png = %q/%v, want png/nil", got, err)
	}
	if got, err := detectImageExt(gifBytes); err != nil || got != "gif" {
		t.Fatalf("gif = %q/%v, want gif/nil", got, err)
	}
	if got, err := detectImageExt(webpBytes); err != nil || got != "webp" {
		t.Fatalf("webp = %q/%v, want webp/nil", got, err)
	}
	if _, err := detectImageExt(textBytes); !errors.Is(err, ErrInvalidImage) {
		t.Fatalf("text err = %v, want ErrInvalidImage", err)
	}
	if _, err := detectImageExt(nil); !errors.Is(err, ErrInvalidImage) {
		t.Fatalf("empty err = %v, want ErrInvalidImage", err)
	}
}

// ---- ImageJob ------------------------------------------------------------

func TestImageJobSuccessSwitchesPicAndClearsFailure(t *testing.T) {
	url := "http://cdn.example.com/a.jpg"
	_, _, _, job, content, failures := newFixture(func(u string, maxBytes int) (*source.Response, error) {
		return okResponse(jpegBytes), nil
	})
	content.Seed("vod", 7, url)
	// A stale failure from a previous attempt.
	failures.Record(ctx(), images.MIDVod, 7, "pic", url, ReasonNetwork)

	if handled := job.Run(ctx(), images.ImageJobData{Mid: images.MIDVod, ID: 7, Field: "pic", URL: url}); !handled {
		t.Fatal("Run handled = false, want true")
	}

	pic, ok := content.Pic("vod", 7)
	if !ok {
		t.Fatal("content pic missing")
	}
	if pic == url || pic == "" {
		t.Fatalf("pic = %q, want switched to the object key", pic)
	}
	// Failure ledger cleared on success.
	if has, _ := failures.Has(ctx(), images.MIDVod, 7, "pic"); has {
		t.Fatal("failure still recorded after success, want cleared")
	}
}

func TestImageJobFetchFailureRecordsLedgerAndKeepsPic(t *testing.T) {
	url := "http://cdn.example.com/a.jpg"
	_, objects, _, job, content, failures := newFixture(func(u string, maxBytes int) (*source.Response, error) {
		return nil, ErrNetwork
	})
	content.Seed("vod", 7, url)

	if handled := job.Run(ctx(), images.ImageJobData{Mid: images.MIDVod, ID: 7, Field: "pic", URL: url}); !handled {
		t.Fatal("Run handled = false, want true")
	}

	// pic unchanged, no object written.
	if pic, _ := content.Pic("vod", 7); pic != url {
		t.Fatalf("pic = %q, want unchanged remote URL", pic)
	}
	if objects.Count() != 0 {
		t.Fatalf("object store count = %d, want 0", objects.Count())
	}
	// Failure ledger records the classified reason.
	row, ok := failures.Get(images.MIDVod, 7, "pic")
	if !ok {
		t.Fatal("failure not recorded")
	}
	if row.Reason != ReasonNetwork || row.URL != url || row.Attempts != 1 {
		t.Fatalf("failure row = %+v, want reason=network url=%s attempts=1", row, url)
	}
}

func TestImageJobTooLargeRecordsTooLargeReason(t *testing.T) {
	url := "http://cdn.example.com/big.jpg"
	_, _, _, job, content, failures := newFixture(func(u string, maxBytes int) (*source.Response, error) {
		return nil, ErrTooLarge
	})
	content.Seed("vod", 7, url)

	job.Run(ctx(), images.ImageJobData{Mid: images.MIDVod, ID: 7, Field: "pic", URL: url})

	row, ok := failures.Get(images.MIDVod, 7, "pic")
	if !ok || row.Reason != ReasonTooLarge {
		t.Fatalf("failure row = %+v (present=%v), want reason=too_large", row, ok)
	}
	if pic, _ := content.Pic("vod", 7); pic != url {
		t.Fatalf("pic = %q, want unchanged", pic)
	}
}

func TestImageJobAlreadyLocalisedNotOverwritten(t *testing.T) {
	url := "http://cdn.example.com/a.jpg"
	local := "collect/1/202501/x.jpg"
	_, _, _, job, content, _ := newFixture(func(u string, maxBytes int) (*source.Response, error) {
		return okResponse(jpegBytes), nil
	})
	// The pic was already localised (e.g. by an admin) after the job was queued.
	content.Seed("vod", 7, local)

	job.Run(ctx(), images.ImageJobData{Mid: images.MIDVod, ID: 7, Field: "pic", URL: url})

	if pic, _ := content.Pic("vod", 7); pic != local {
		t.Fatalf("pic = %q, want the localised cover preserved", pic)
	}
}

func TestImageJobConcurrentEditNotOverwritten(t *testing.T) {
	url := "http://cdn.example.com/a.jpg"
	manual := "http://other.test/manual.jpg"
	var content *MemoryContentStore
	_, _, _, job, c, _ := newFixture(func(u string, maxBytes int) (*source.Response, error) {
		// Simulate a concurrent admin edit during the fetch window.
		content.Seed("vod", 7, manual)
		return okResponse(jpegBytes), nil
	})
	content = c
	content.Seed("vod", 7, url)

	job.Run(ctx(), images.ImageJobData{Mid: images.MIDVod, ID: 7, Field: "pic", URL: url})

	if pic, _ := content.Pic("vod", 7); pic != manual {
		t.Fatalf("pic = %q, want the concurrent edit preserved", pic)
	}
}

func TestImageJobUnknownMidIsNoOp(t *testing.T) {
	_, objects, _, job, content, failures := newFixture(func(u string, maxBytes int) (*source.Response, error) {
		return okResponse(jpegBytes), nil
	})

	if handled := job.Run(ctx(), images.ImageJobData{Mid: 999, ID: 7, Field: "pic", URL: "http://cdn.example.com/a.jpg"}); handled {
		t.Fatal("Run handled = true, want false for unknown mid")
	}
	if objects.Count() != 0 || failures.Len() != 0 {
		t.Fatalf("objects=%d failures=%d, want 0/0 (unknown mid has no side effect)", objects.Count(), failures.Len())
	}
	if _, ok := content.Pic("vod", 7); ok {
		t.Fatal("content pic unexpectedly present")
	}
}

func TestImageJobFailureAccumulatesAttempts(t *testing.T) {
	url := "http://cdn.example.com/a.jpg"
	_, _, _, job, content, failures := newFixture(func(u string, maxBytes int) (*source.Response, error) {
		return nil, ErrNetwork
	})
	content.Seed("vod", 7, url)

	job.Run(ctx(), images.ImageJobData{Mid: images.MIDVod, ID: 7, Field: "pic", URL: url})
	job.Run(ctx(), images.ImageJobData{Mid: images.MIDVod, ID: 7, Field: "pic", URL: url})

	row, ok := failures.Get(images.MIDVod, 7, "pic")
	if !ok || row.Attempts != 2 {
		t.Fatalf("failure row = %+v (present=%v), want attempts=2", row, ok)
	}
}

// ---- ImageSyncFailureRecorder --------------------------------------------

func TestImageSyncFailureRecorder(t *testing.T) {
	store := NewMemoryFailureStore()
	rec := NewImageSyncFailureRecorder(store)

	if has, _ := rec.HasFailure(ctx(), images.MIDVod, 7, "pic"); has {
		t.Fatal("HasFailure = true, want false on empty")
	}
	if err := rec.RecordFailure(ctx(), images.MIDVod, 7, "pic", "http://a/b.jpg", ReasonNetwork); err != nil {
		t.Fatalf("RecordFailure err = %v", err)
	}
	if has, _ := rec.HasFailure(ctx(), images.MIDArt, 7, "pic"); has {
		t.Fatal("HasFailure = true for a different mid, want false")
	}
	if err := rec.ClearFailure(ctx(), images.MIDVod, 7, "pic"); err != nil {
		t.Fatalf("ClearFailure err = %v", err)
	}
	if has, _ := rec.HasFailure(ctx(), images.MIDVod, 7, "pic"); has {
		t.Fatal("HasFailure = true after clear, want false")
	}
}

func TestImageSyncFailureRecorderNilStoreIsNoOp(t *testing.T) {
	rec := NewImageSyncFailureRecorder(nil)
	if err := rec.RecordFailure(ctx(), images.MIDVod, 7, "pic", "http://a/b.jpg", ReasonNetwork); err != nil {
		t.Fatalf("RecordFailure(nil store) err = %v", err)
	}
	if has, _ := rec.HasFailure(ctx(), images.MIDVod, 7, "pic"); has {
		t.Fatal("HasFailure(nil store) = true, want false")
	}
}

// ---- classifyReason / classifySourceErr -----------------------------------

func TestClassifyReason(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{ErrBlocked, ReasonBlocked},
		{ErrNetwork, ReasonNetwork},
		{ErrTooLarge, ReasonTooLarge},
		{ErrInvalidImage, ReasonInvalidImage},
		{errors.New("anything else"), ReasonUnknown},
		{nil, ReasonUnknown},
	}
	for _, tc := range cases {
		if got := classifyReason(tc.err); got != tc.want {
			t.Fatalf("classifyReason(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

// TestClassifySourceErrRealClient locks the coupling to the source package's
// unexported SSRF-guard sentinels by exercising a real SafeHTTPClient.
func TestClassifySourceErrRealClient(t *testing.T) {
	// Blocked: literal loopback IP.
	blocked := source.NewSafeHTTPClient(&recordingTransport{}, publicResolver())
	_, err := blocked.Get(ctx(), "http://127.0.0.1/x", 100)
	if !errors.Is(classifySourceErr(err), ErrBlocked) {
		t.Fatalf("blocked classified as %v, want ErrBlocked", classifySourceErr(err))
	}

	// Over-size: response body exceeds the cap.
	over := source.NewSafeHTTPClient(&recordingTransport{fn: func(url string, maxBytes int) (*source.Response, error) {
		return &source.Response{Status: 200, Body: string(make([]byte, 200))}, nil
	}}, publicResolver())
	_, err = over.Get(ctx(), "https://img.example.com/x", 100)
	if !errors.Is(classifySourceErr(err), ErrTooLarge) {
		t.Fatalf("over-size classified as %v, want ErrTooLarge", classifySourceErr(err))
	}

	// Network: 404 response.
	net := source.NewSafeHTTPClient(&recordingTransport{fn: func(url string, maxBytes int) (*source.Response, error) {
		return &source.Response{Status: 404, Body: "not found"}, nil
	}}, publicResolver())
	_, err = net.Get(ctx(), "https://img.example.com/x", 100)
	if !errors.Is(classifySourceErr(err), ErrNetwork) {
		t.Fatalf("network classified as %v, want ErrNetwork", classifySourceErr(err))
	}
}

// recordingTransport records every GET and returns a scripted response.
type recordingTransport struct {
	calls int
	fn    func(url string, maxBytes int) (*source.Response, error)
}

func (t *recordingTransport) Get(_ context.Context, url string, maxBytes int) (*source.Response, error) {
	t.calls++
	if t.fn != nil {
		return t.fn(url, maxBytes)
	}
	return &source.Response{Status: 200, Header: map[string]string{}, Body: ""}, nil
}

// fixedResolver returns a fixed host -> IPs mapping.
type fixedResolver struct{ ips []string }

func (r *fixedResolver) LookupHost(_ context.Context, _ string) ([]string, error) {
	return r.ips, nil
}

// publicResolver resolves any host to a public IP.
func publicResolver() *fixedResolver { return &fixedResolver{ips: []string{"93.184.216.34"}} }
