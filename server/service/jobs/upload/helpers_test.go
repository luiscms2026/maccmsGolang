package upload

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/source"
	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// fixedNow is the clock used for deterministic storage keys in tests.
var fixedNow = time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC)

// makeJPEG returns a small synthetic JPEG (4x4, no metadata).
func makeJPEG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x*40 + y*10), G: 0, B: 0, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatalf("jpeg encode: %v", err)
	}
	return buf.Bytes()
}

// makePNG returns a small synthetic PNG.
func makePNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png encode: %v", err)
	}
	return buf.Bytes()
}

// newAnnexFixture builds a real annex.Service over in-memory stores, satisfying
// the annexWriter boundary so the upload services exercise the genuine
// object-write + ledger-create path.
func newAnnexFixture() (*annex.MemoryStore, *annex.MemoryObjectStore, annexWriter) {
	store := annex.NewMemoryStore()
	objects := annex.NewMemoryObjectStore()
	svc := annex.New(store, objects, annex.WithNow(func() time.Time { return fixedNow }))
	return store, objects, svc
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
type fixedResolver struct {
	ips []string
	err error
}

func (r *fixedResolver) LookupHost(_ context.Context, _ string) ([]string, error) {
	if r.err != nil {
		return nil, r.err
	}
	return r.ips, nil
}

// publicResolver resolves any host to a public IP.
func publicResolver() *fixedResolver {
	return &fixedResolver{ips: []string{"93.184.216.34"}}
}
