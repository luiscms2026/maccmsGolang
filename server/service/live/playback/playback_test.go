package playback

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/visibility"
)

// newLineUpstream serves two synthetic HLS lines (sort 1 / sort 2) plus a
// synthetic FLV line. It is the only "upstream" the tests talk to — no real
// third party is contacted.
func newLineUpstream(t *testing.T) (*httptest.Server, string, string, string) {
	t.Helper()
	const (
		line1   = "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\n/seg1.ts\n"
		line2   = "#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=2\n/seg2.ts\n"
		flvBody = "FLV\x01\x01\x00\x00\x00\x09\x00\x00\x00\x00"
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/l1.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = io.WriteString(w, line1)
		case "/l2.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			_, _ = io.WriteString(w, line2)
		case "/l.flv":
			w.Header().Set("Content-Type", "video/x-flv")
			_, _ = io.WriteString(w, flvBody)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, line1, line2, flvBody
}

// newService wires a playback Service against the given store, using a real
// HTTP client (so httptest servers are reached) and the provided options.
func newService(mem *MemoryStore, opts ...Option) *Service {
	vis := visibility.New(mem)
	return New(vis, mem, opts...)
}

func enabledSeed(liveID uint32, urls ...Source) Seed {
	return Seed{LiveID: liveID, Status: visibility.StatusEnabled, URLs: urls}
}

// TestPlaybackSelectsSecondLineAndStreamsBytesWithoutSourceLeak is the D5
// positive case: sort=2 resolves the second line, Stream returns exactly that
// line's bytes, and neither the descriptor nor the streamed response leaks the
// upstream source address.
func TestPlaybackSelectsSecondLineAndStreamsBytesWithoutSourceLeak(t *testing.T) {
	srv, _, line2, _ := newLineUpstream(t)

	mem := NewMemoryStore([]Seed{
		enabledSeed(1,
			Source{Sort: 1, Quality: "hd", Protocol: "hls", URL: srv.URL + "/l1.m3u8"},
			Source{Sort: 2, Quality: "sd", Protocol: "hls", URL: srv.URL + "/l2.m3u8"},
		),
	})
	svc := newService(mem, WithTimeout(2*time.Second))
	ctx := context.Background()

	src, err := svc.Playback(ctx, 1, 2)
	if err != nil {
		t.Fatalf("Playback(1,2) err = %v, want nil", err)
	}
	if src.Sort != 2 || src.Quality != "sd" || src.Protocol != "hls" {
		t.Fatalf("Playback(1,2) = %+v, want sort=2 quality=sd protocol=hls", src)
	}
	if src.SitePath != "/api/lives/1/play/2" {
		t.Fatalf("SitePath = %q, want /api/lives/1/play/2", src.SitePath)
	}
	// The descriptor must never carry the upstream address.
	if strings.Contains(src.SitePath, srv.URL) || strings.Contains(src.SitePath, "l2.m3u8") {
		t.Fatalf("SitePath %q leaks the upstream address", src.SitePath)
	}

	media, err := svc.Stream(ctx, src)
	if err != nil {
		t.Fatalf("Stream err = %v, want nil", err)
	}
	body, err := io.ReadAll(media.Body)
	_ = media.Body.Close()
	if err != nil {
		t.Fatalf("read media body err = %v, want nil", err)
	}
	if string(body) != line2 {
		t.Fatalf("streamed body = %q, want second line %q", body, line2)
	}
	if media.ContentType != "application/vnd.apple.mpegurl" {
		t.Fatalf("ContentType = %q, want application/vnd.apple.mpegurl", media.ContentType)
	}
	// The streamed response must not leak the source address.
	if strings.Contains(string(body), srv.URL) {
		t.Fatalf("streamed body leaks the upstream address %q", srv.URL)
	}
}

// TestPlaybackNotFoundFoldsOffShelfMissingAndMissingSort locks the single 404
// contract (G7): off-shelf, non-existent channel and non-existent sort are all
// one indistinguishable ErrNotFound.
func TestPlaybackNotFoundFoldsOffShelfMissingAndMissingSort(t *testing.T) {
	srv, _, _, _ := newLineUpstream(t)

	mem := NewMemoryStore([]Seed{
		enabledSeed(1, Source{Sort: 1, Quality: "hd", Protocol: "hls", URL: srv.URL + "/l1.m3u8"}),
		{LiveID: 2, Status: visibility.StatusDisabled, URLs: []Source{
			{Sort: 1, Quality: "hd", Protocol: "hls", URL: srv.URL + "/l1.m3u8"},
		}},
	})
	svc := newService(mem)
	ctx := context.Background()

	for _, tc := range []struct {
		name   string
		liveID uint32
		sort   uint8
	}{
		{"off-shelf channel", 2, 1},
		{"missing channel", 999999, 1},
		{"missing sort", 1, 3},
	} {
		if _, err := svc.Playback(ctx, tc.liveID, tc.sort); !errors.Is(err, ErrNotFound) {
			t.Errorf("%s: Playback(%d,%d) err = %v, want ErrNotFound", tc.name, tc.liveID, tc.sort, err)
		}
	}
}

// TestPlaybackUnsupportedProtocol locks the D5 rule that an unproxyable line is
// explicitly unavailable — never transcoded, never silently direct-connected.
func TestPlaybackUnsupportedProtocol(t *testing.T) {
	mem := NewMemoryStore([]Seed{
		enabledSeed(1,
			Source{Sort: 1, Quality: "hd", Protocol: "rtmp", URL: "rtmp://upstream.example/live/stream"},
			Source{Sort: 2, Quality: "hd", Protocol: "hls", URL: "rtmp://upstream.example/live/stream2"},
		),
	})
	svc := newService(mem)
	ctx := context.Background()

	for _, sort := range []uint8{1, 2} {
		if _, err := svc.Playback(ctx, 1, sort); !errors.Is(err, ErrUnsupportedProtocol) {
			t.Errorf("Playback(1,%d) err = %v, want ErrUnsupportedProtocol", sort, err)
		}
	}
	if Code(ErrUnsupportedProtocol) != CodeUnsupportedProtocol {
		t.Errorf("Code(ErrUnsupportedProtocol) = %q, want %q", Code(ErrUnsupportedProtocol), CodeUnsupportedProtocol)
	}
}

// TestStreamUpstreamTimeout locks the controlled upstream-timeout path: a slow
// upstream yields ErrUpstreamTimeout, not a raw deadline or a hang.
func TestStreamUpstreamTimeout(t *testing.T) {
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(500 * time.Millisecond)
	}))
	t.Cleanup(slow.Close)

	mem := NewMemoryStore([]Seed{
		enabledSeed(1, Source{Sort: 1, Quality: "hd", Protocol: "hls", URL: slow.URL + "/l1.m3u8"}),
	})
	svc := newService(mem, WithTimeout(50*time.Millisecond))
	ctx := context.Background()

	src, err := svc.Playback(ctx, 1, 1)
	if err != nil {
		t.Fatalf("Playback err = %v, want nil", err)
	}
	_, err = svc.Stream(ctx, src)
	if !errors.Is(err, ErrUpstreamTimeout) {
		t.Fatalf("Stream err = %v, want ErrUpstreamTimeout", err)
	}
	if Code(err) != CodeUpstreamTimeout {
		t.Fatalf("Code(err) = %q, want %q", Code(err), CodeUpstreamTimeout)
	}
}

// TestStreamNon2xxUpstreamUnavailable locks the controlled non-2xx upstream
// path: the upstream body is closed and the error carries no upstream detail.
func TestStreamNon2xxUpstreamUnavailable(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	t.Cleanup(bad.Close)

	mem := NewMemoryStore([]Seed{
		enabledSeed(1, Source{Sort: 1, Quality: "hd", Protocol: "hls", URL: bad.URL + "/l1.m3u8"}),
	})
	svc := newService(mem)
	ctx := context.Background()

	src, err := svc.Playback(ctx, 1, 1)
	if err != nil {
		t.Fatalf("Playback err = %v, want nil", err)
	}
	_, err = svc.Stream(ctx, src)
	if !errors.Is(err, ErrUpstreamUnavailable) {
		t.Fatalf("Stream err = %v, want ErrUpstreamUnavailable", err)
	}
}

// TestStreamConcurrencyCapRejectsWhenSaturated locks the bounded concurrency
// cap: with one slot, a second concurrent stream is rejected with a controlled
// error, and the slot is recovered once the first stream's body is closed.
func TestStreamConcurrencyCapRejectsWhenSaturated(t *testing.T) {
	block := make(chan struct{})
	started := make(chan struct{}, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-block // hold the stream until the test releases it
		_, _ = io.WriteString(w, "done")
	}))
	t.Cleanup(upstream.Close)

	mem := NewMemoryStore([]Seed{
		enabledSeed(1, Source{Sort: 1, Quality: "hd", Protocol: "hls", URL: upstream.URL + "/l1.m3u8"}),
	})
	svc := newService(mem, WithMaxConcurrent(1), WithTimeout(5*time.Second))
	ctx := context.Background()

	src, err := svc.Playback(ctx, 1, 1)
	if err != nil {
		t.Fatalf("Playback err = %v, want nil", err)
	}

	firstBodyCh := make(chan *Media, 1)
	firstErrCh := make(chan error, 1)
	go func() {
		m, e := svc.Stream(ctx, src)
		firstBodyCh <- m
		firstErrCh <- e
	}()
	<-started // first stream holds the single slot

	// Second stream must be rejected before touching the upstream.
	if _, err := svc.Stream(ctx, src); !errors.Is(err, ErrTooManyStreams) {
		t.Fatalf("second Stream err = %v, want ErrTooManyStreams", err)
	}

	// Release the first stream: the handler returns, the body closes, the slot
	// frees.
	close(block)
	first := <-firstBodyCh
	if firstErr := <-firstErrCh; firstErr != nil {
		t.Fatalf("first Stream err = %v, want nil", firstErr)
	}
	_, _ = io.ReadAll(first.Body)
	_ = first.Body.Close()

	// The slot is recovered: a third stream now succeeds.
	okUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(okUpstream.Close)
	mem.Seed(enabledSeed(2, Source{Sort: 1, Quality: "hd", Protocol: "hls", URL: okUpstream.URL + "/l1.m3u8"}))
	src2, err := svc.Playback(ctx, 2, 1)
	if err != nil {
		t.Fatalf("Playback(2,1) err = %v, want nil", err)
	}
	m, err := svc.Stream(ctx, src2)
	if err != nil {
		t.Fatalf("third Stream err = %v, want nil (slot not released)", err)
	}
	body, _ := io.ReadAll(m.Body)
	_ = m.Body.Close()
	if string(body) != "ok" {
		t.Fatalf("third stream body = %q, want ok", body)
	}
}

// TestStreamClientCancelReleasesSlot is the G7 resource-release case: a client
// cancellation aborts the upstream fetch and frees the concurrency slot, so a
// follow-up stream can proceed.
func TestStreamClientCancelReleasesSlot(t *testing.T) {
	started := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done() // block until the client disconnects
	}))
	t.Cleanup(upstream.Close)

	mem := NewMemoryStore([]Seed{
		enabledSeed(1, Source{Sort: 1, Quality: "hd", Protocol: "hls", URL: upstream.URL + "/l1.m3u8"}),
	})
	svc := newService(mem, WithMaxConcurrent(1), WithTimeout(5*time.Second))

	ctx, cancel := context.WithCancel(context.Background())
	src, err := svc.Playback(ctx, 1, 1)
	if err != nil {
		t.Fatalf("Playback err = %v, want nil", err)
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
		t.Fatalf("Stream did not return after client cancellation")
	}

	// The slot must be released: a stream to a fast upstream now succeeds.
	okUpstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(okUpstream.Close)
	mem.Seed(enabledSeed(2, Source{Sort: 1, Quality: "hd", Protocol: "hls", URL: okUpstream.URL + "/l1.m3u8"}))
	src2, err := svc.Playback(context.Background(), 2, 1)
	if err != nil {
		t.Fatalf("Playback(2,1) err = %v, want nil", err)
	}
	m, err := svc.Stream(context.Background(), src2)
	if err != nil {
		t.Fatalf("Stream after cancel err = %v, want nil (slot not released)", err)
	}
	body, _ := io.ReadAll(m.Body)
	_ = m.Body.Close()
	if string(body) != "ok" {
		t.Fatalf("post-cancel stream body = %q, want ok", body)
	}
}

// TestStreamBodyNotTruncatedByHeaderTimeout locks the header-phase timeout
// semantics: the timeout bounds the upstream response-header wait, but never
// truncates a long-running media body once the headers have arrived.
func TestStreamBodyNotTruncatedByHeaderTimeout(t *testing.T) {
	streaming := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/x-flv")
		flusher, ok := w.(http.Flusher)
		if !ok {
			t.Error("handler does not support flushing")
			return
		}
		_, _ = io.WriteString(w, "part1-")
		flusher.Flush()
		time.Sleep(150 * time.Millisecond) // longer than the header timeout
		_, _ = io.WriteString(w, "part2")
	}))
	t.Cleanup(streaming.Close)

	mem := NewMemoryStore([]Seed{
		enabledSeed(1, Source{Sort: 1, Quality: "hd", Protocol: "flv", URL: streaming.URL + "/l.flv"}),
	})
	// Header timeout is far shorter than the body streaming time.
	svc := newService(mem, WithTimeout(50*time.Millisecond))
	ctx := context.Background()

	src, err := svc.Playback(ctx, 1, 1)
	if err != nil {
		t.Fatalf("Playback err = %v, want nil", err)
	}
	media, err := svc.Stream(ctx, src)
	if err != nil {
		t.Fatalf("Stream err = %v, want nil", err)
	}
	body, err := io.ReadAll(media.Body)
	_ = media.Body.Close()
	if err != nil {
		t.Fatalf("read media body err = %v, want nil (body must not be truncated by header timeout)", err)
	}
	if string(body) != "part1-part2" {
		t.Fatalf("streamed body = %q, want part1-part2", body)
	}
}

// TestCodeAndStreamNilGuard covers the Code mapping and the nil-source guard.
func TestCodeAndStreamNilGuard(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{ErrNotFound, CodeNotFound},
		{ErrUnsupportedProtocol, CodeUnsupportedProtocol},
		{ErrUpstreamTimeout, CodeUpstreamTimeout},
		{ErrUpstreamUnavailable, CodeUpstreamUnavailable},
		{ErrTooManyStreams, CodeTooManyStreams},
		{errors.New("other"), ""},
	}
	for _, c := range cases {
		if got := Code(c.err); got != c.want {
			t.Errorf("Code(%v) = %q, want %q", c.err, got, c.want)
		}
	}

	mem := NewMemoryStore(nil)
	svc := newService(mem)
	if _, err := svc.Stream(context.Background(), nil); !errors.Is(err, ErrNotFound) {
		t.Errorf("Stream(nil) err = %v, want ErrNotFound", err)
	}
}
