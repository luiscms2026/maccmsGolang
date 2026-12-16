// Package playback implements the D13 live controlled-source proxy playback
// slice (D5 必做差异, 13-live.md section D5 and G7): Playback(ctx, id, sort)
// resolves an authorized synthetic live_url line for a channel and turns it
// into a proxy-safe site-internal descriptor, and Stream forwards the
// proxyable media request through the Go service without ever handing the
// upstream source address or business credentials to the player.
//
// v11 has NO server-side proxy for live playback (see 13-live.log key finding
// 1): live_url.url is stored and returned as-is for the browser DPlayer to
// connect directly. This slice is the Go-side D5 difference: the player only
// ever receives a site-internal address (PlaybackSource.SitePath), while the
// upstream fetch happens here, server-side, under a timeout, a cancellation
// contract and a concurrency cap.
//
// The package owns exactly the rules named in the task and nothing else:
//
//   - the (live_id, sort) line selection, reusing the visibility slice for the
//     single 404 (missing ≡ off-shelf, visibility.Resolve), and returning the
//     same 404 when no line exists for the requested sort;
//   - the proxyability gate: only hls/flv over http/https can be forwarded.
//     rtmp (protocol or rtmp:// scheme) is explicitly unavailable — no
//     transcoding, no silent direct connection;
//   - a per-request timeout and a bounded concurrency cap (non-blocking
//     acquire: over the cap the request is rejected with a controlled error),
//     both released on every path, including client cancellation (G7);
//   - the forwarding fetch itself, which returns the media body as-is. The
//     upstream URL never appears in the returned descriptor, headers or body.
//
// The package is self-contained: persistence is expressed through the Store
// interface (a GORM adapter plugs live/live_url later) and the upstream HTTP
// call through the Fetcher interface (an *http.Client adapter for production,
// httptest servers for tests). No database, cache or network is touched at
// import time; no real third party is contacted.
//
// Out of scope for this slice and left to the integrator: the HTTP route
// mounting for the site-internal proxy path (server/api/v1/live, wave11 N134),
// the player/SSR page that renders PlaybackSource, and any CDN/cache in front
// of the proxy.
package playback

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/visibility"
)

// CodeNotFound is the v11 machine code for the 404 raised when the channel is
// missing or off-shelf, or when no line exists for the requested sort. It is
// aliased from the visibility slice so the whole live domain shares one code.
const CodeNotFound = visibility.CodeNotFound

// ErrNotFound mirrors v11 ErrorCode::NotFound (404). It is aliased from the
// visibility slice: "channel does not exist", "channel is off-shelf" and "no
// line for this sort" are deliberately one indistinguishable 404.
var ErrNotFound = visibility.ErrNotFound

// Machine codes for the proxy-specific failures. These are new D5 codes with
// no v11 counterpart (v11 has no server-side proxy); they are the controlled
// errors an HTTP adapter maps to 502/429/422.
const (
	// CodeUnsupportedProtocol marks a line whose protocol/scheme cannot be
	// proxied (rtmp, or any non-http(s) scheme). Explicitly unavailable — never
	// a silent direct connection, never transcoded.
	CodeUnsupportedProtocol = "unsupported_protocol"
	// CodeUpstreamTimeout marks an upstream that did not respond within the
	// per-request timeout (controlled, not a raw deadline panic).
	CodeUpstreamTimeout = "upstream_timeout"
	// CodeUpstreamUnavailable marks any other upstream failure (connection
	// refused, DNS, non-2xx status) without leaking the upstream detail.
	CodeUpstreamUnavailable = "upstream_unavailable"
	// CodeTooManyStreams marks a request rejected because the concurrency cap
	// is saturated.
	CodeTooManyStreams = "too_many_streams"
)

// Sentinel errors for the proxy-specific failures.
var (
	ErrUnsupportedProtocol = errors.New("live_playback: unsupported_protocol")
	ErrUpstreamTimeout     = errors.New("live_playback: upstream_timeout")
	ErrUpstreamUnavailable = errors.New("live_playback: upstream_unavailable")
	ErrTooManyStreams      = errors.New("live_playback: too_many_streams")
)

// Code returns the v11/D5 machine code for err, or "" when err is not one of
// this package's known errors. context.Canceled and context.DeadlineExceeded
// are not mapped to a code (they are client-side termination signals, not
// business codes).
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	case errors.Is(err, ErrUnsupportedProtocol):
		return CodeUnsupportedProtocol
	case errors.Is(err, ErrUpstreamTimeout):
		return CodeUpstreamTimeout
	case errors.Is(err, ErrUpstreamUnavailable):
		return CodeUpstreamUnavailable
	case errors.Is(err, ErrTooManyStreams):
		return CodeTooManyStreams
	default:
		return ""
	}
}

// Defaults for the timeout and concurrency cap, applied when the matching
// option is not set. They are conservative and hold the server-side proxy
// bounded even when the integrator forgets to configure them.
const (
	// DefaultTimeout bounds the upstream response-header wait (not the whole
	// media stream). The player's long-lived segment fetches each carry their
	// own request and thus their own deadline.
	DefaultTimeout = 10 * time.Second
	// DefaultMaxConcurrent bounds the number of in-flight/streaming upstream
	// fetches this Service will hold at once. Over the cap the request is
	// rejected with ErrTooManyStreams.
	DefaultMaxConcurrent = 64
)

// proxyableProtocols are the live_url.protocol values the Go service can
// forward over HTTP(S). rtmp is deliberately absent: it is a dedicated
// streaming transport the service cannot proxy, and v11's rule "不转码、不悄悄
// 直连" means an unproxyable line is explicitly unavailable, never silently
// handed to the player for a direct connection.
var proxyableProtocols = map[string]struct{}{
	"hls": {},
	"flv": {},
}

// proxyableURLSchemes are the live_url.url schemes the service can forward.
var proxyableURLSchemes = map[string]struct{}{
	"http":  {},
	"https": {},
}

// proxyable reports whether a line can be proxied: protocol ∈ {hls, flv} AND
// the URL scheme ∈ {http, https}. A malformed URL is not proxyable.
func proxyable(protocol, rawURL string) bool {
	if _, ok := proxyableProtocols[protocol]; !ok {
		return false
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	_, ok := proxyableURLSchemes[u.Scheme]
	return ok
}

// PlaybackSource is the proxy-safe result handed to the player's renderer:
// everything the player needs to build a site-internal play request. It
// deliberately carries no upstream URL and no business credentials — only the
// channel identity, the selected line's display metadata and a site-internal
// path.
type PlaybackSource struct {
	LiveID   uint32
	Sort     int
	Quality  string
	Protocol string
	// SitePath is the site-internal proxy path the player requests. It is the
	// only address the player sees; it never contains the upstream URL.
	SitePath string
}

// Media is one streamed upstream response. Body is owned by the caller (the
// HTTP adapter streams it to the player and must Close it); closing it also
// releases the concurrency slot held by this stream.
type Media struct {
	Body          io.ReadCloser
	ContentType   string
	ContentLength int64
}

// SitePath returns the site-internal proxy path for a channel line. The actual
// route mounting is the integrator's job (server/api/v1/live); this keeps one
// canonical, upstream-free address for both the player and the route.
func SitePath(liveID uint32, sort int) string {
	return fmt.Sprintf("/api/lives/%d/play/%d", liveID, sort)
}

// Resolver resolves a channel's visibility. visibility.Service satisfies it;
// it is injected so the 404 gate is the single reused condition, never
// re-implemented here.
type Resolver interface {
	Resolve(ctx context.Context, id uint32) (visibility.Status, error)
}

// Store is the persistence boundary for the playback slice: it resolves one
// live_url line by (liveID, sort). A GORM adapter implements it against live /
// live_url in production; MemoryStore backs tests and local dev. Visibility is
// NOT applied here — it is the injected Resolver's single reused rule.
type Store interface {
	// ResolveSource returns the live_url line for (liveID, sort), or (nil, nil)
	// when no such line exists. It does NOT apply visibility and does NOT
	// contact the upstream.
	ResolveSource(ctx context.Context, liveID uint32, sort int) (*Source, error)
}

// Fetcher performs the upstream media request. HTTPFetcher (an *http.Client
// adapter) is the production implementation; tests use httptest servers or a
// fake for fault injection.
type Fetcher interface {
	Get(ctx context.Context, rawURL string) (*http.Response, error)
}

// HTTPFetcher is the production Fetcher: it forwards a GET to the upstream URL
// using the given *http.Client. The request carries ctx so a client cancellation
// aborts the upstream connection. A nil client falls back to http.DefaultClient.
//
// The upstream timeout is applied as the transport's ResponseHeaderTimeout
// (see NewHTTPFetcher): it bounds how long the proxy waits for the upstream
// response headers, NOT the length of the streamed media body — a media stream
// must never be truncated by the header-phase timeout.
type HTTPFetcher struct {
	Client *http.Client
}

// NewHTTPFetcher builds the production fetcher whose transport bounds the
// upstream header wait by timeout (http.Transport.ResponseHeaderTimeout). A
// non-positive timeout leaves the header wait unbounded. The streamed body is
// deliberately NOT bounded here: cancellation of the caller's context (client
// disconnect) is what ends a long-running stream.
func NewHTTPFetcher(timeout time.Duration) HTTPFetcher {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if timeout > 0 {
		tr.ResponseHeaderTimeout = timeout
	}
	return HTTPFetcher{Client: &http.Client{Transport: tr}}
}

// Get implements Fetcher.
func (f HTTPFetcher) Get(ctx context.Context, rawURL string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	c := f.Client
	if c == nil {
		c = http.DefaultClient
	}
	return c.Do(req)
}

// Service implements the D13 live controlled-source proxy playback slice.
type Service struct {
	resolver Resolver
	store    Store
	fetcher  Fetcher

	timeout       time.Duration
	maxConcurrent int
	sem           chan struct{}
}

// Option configures a Service.
type Option func(*Service)

// WithTimeout overrides the upstream header wait (DefaultTimeout when unset or
// non-positive). It is applied as the default fetcher's
// http.Transport.ResponseHeaderTimeout; a caller-supplied Fetcher owns its own
// timeout behavior.
func WithTimeout(d time.Duration) Option {
	return func(s *Service) { s.timeout = d }
}

// WithMaxConcurrent overrides the concurrency cap (DefaultMaxConcurrent when
// unset or non-positive).
func WithMaxConcurrent(n int) Option {
	return func(s *Service) { s.maxConcurrent = n }
}

// WithFetcher overrides the upstream fetcher (HTTPFetcher when unset).
func WithFetcher(f Fetcher) Option {
	return func(s *Service) { s.fetcher = f }
}

// New returns a Service wired with the given dependencies. resolver is the
// visibility gate (visibility.Service), store resolves the line, and the
// options tune timeout/concurrency/fetcher. When no fetcher is supplied it
// defaults to a NewHTTPFetcher built with the (possibly overridden) timeout.
func New(resolver Resolver, store Store, opts ...Option) *Service {
	s := &Service{
		resolver:      resolver,
		store:         store,
		timeout:       DefaultTimeout,
		maxConcurrent: DefaultMaxConcurrent,
	}
	for _, o := range opts {
		o(s)
	}
	if s.timeout <= 0 {
		s.timeout = DefaultTimeout
	}
	if s.maxConcurrent <= 0 {
		s.maxConcurrent = DefaultMaxConcurrent
	}
	s.sem = make(chan struct{}, s.maxConcurrent)
	if s.fetcher == nil {
		s.fetcher = NewHTTPFetcher(s.timeout)
	}
	return s
}

// Playback resolves the channel and its line (liveID, sort) and returns a
// proxy-safe site-internal descriptor for the player. It never contacts the
// upstream and never leaks the source address.
//
// Failure contract (G7):
//   - missing or off-shelf channel → ErrNotFound (single 404, via Resolver);
//   - no line for sort → ErrNotFound;
//   - unproxyable protocol/scheme → ErrUnsupportedProtocol.
func (s *Service) Playback(ctx context.Context, liveID uint32, sort uint8) (*PlaybackSource, error) {
	src, err := s.resolve(ctx, liveID, int(sort))
	if err != nil {
		return nil, err
	}
	return &PlaybackSource{
		LiveID:   liveID,
		Sort:     src.Sort,
		Quality:  src.Quality,
		Protocol: src.Protocol,
		SitePath: SitePath(liveID, src.Sort),
	}, nil
}

// Stream forwards the upstream media for a resolved PlaybackSource and returns
// the streamed body. It re-resolves visibility and the line (so an off-shelf
// change or a line deletion between Playback and Stream still 404s), acquires a
// concurrency slot and performs the fetch. The upstream timeout is applied by
// the fetcher as a header-phase bound (see NewHTTPFetcher), not as a truncation
// of the streamed body.
//
// The concurrency slot is held until the returned Media.Body is closed (or,
// on any error path, released before returning). A client cancellation aborts
// the upstream fetch and releases the slot — nothing is leaked (G7).
func (s *Service) Stream(ctx context.Context, src *PlaybackSource) (*Media, error) {
	if src == nil {
		return nil, ErrNotFound
	}
	upstream, err := s.resolve(ctx, src.LiveID, src.Sort)
	if err != nil {
		return nil, err
	}

	if !s.tryAcquire() {
		return nil, ErrTooManyStreams
	}
	releaseOnce := &sync.Once{}
	release := func() { releaseOnce.Do(s.releaseSlot) }

	resp, err := s.fetcher.Get(ctx, upstream.URL)
	if err != nil {
		release()
		return nil, classifyFetchError(err)
	}
	if resp == nil {
		release()
		return nil, ErrUpstreamUnavailable
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		_ = resp.Body.Close()
		release()
		return nil, ErrUpstreamUnavailable
	}

	return &Media{
		Body:          &slotBody{ReadCloser: resp.Body, release: release},
		ContentType:   resp.Header.Get("Content-Type"),
		ContentLength: resp.ContentLength,
	}, nil
}

// resolve applies the shared gate: visibility first (single 404), then line
// selection, then the proxyability gate. It returns the server-side Source
// (with the upstream URL) — this is never returned to the player.
func (s *Service) resolve(ctx context.Context, liveID uint32, sort int) (*Source, error) {
	if _, err := s.resolver.Resolve(ctx, liveID); err != nil {
		return nil, err
	}
	src, err := s.store.ResolveSource(ctx, liveID, sort)
	if err != nil {
		return nil, err
	}
	if src == nil {
		return nil, ErrNotFound
	}
	if !proxyable(src.Protocol, src.URL) {
		return nil, ErrUnsupportedProtocol
	}
	return src, nil
}

func (s *Service) tryAcquire() bool {
	select {
	case s.sem <- struct{}{}:
		return true
	default:
		return false
	}
}

func (s *Service) releaseSlot() {
	<-s.sem
}

// classifyFetchError maps a fetch failure to a controlled error: client
// cancellation passes through as context.Canceled, any timeout (the fetcher's
// header-phase timeout, or the caller context's own deadline) maps to
// ErrUpstreamTimeout, anything else to ErrUpstreamUnavailable. No upstream
// detail is leaked.
func classifyFetchError(err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	if isTimeout(err) {
		return ErrUpstreamTimeout
	}
	return ErrUpstreamUnavailable
}

// isTimeout reports whether err is a net timeout: http.Transport's
// ResponseHeaderTimeout error ("timeout awaiting response headers") and
// context.DeadlineExceeded both implement net.Error with Timeout()==true.
func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

// slotBody releases the concurrency slot exactly once when the caller closes
// the media body, and forwards every read to the underlying upstream body.
type slotBody struct {
	io.ReadCloser
	release func()
	once    sync.Once
}

// Close implements io.Closer: it closes the upstream body and releases the
// concurrency slot exactly once, on every path (including a caller abandoning
// the stream after a client cancellation).
func (b *slotBody) Close() error {
	err := b.ReadCloser.Close()
	b.once.Do(b.release)
	return err
}

// Compile-time assertion that the delivered visibility service satisfies the
// injected Resolver contract, so the integrator can pass *visibility.Service
// directly.
var _ Resolver = (*visibility.Service)(nil)
