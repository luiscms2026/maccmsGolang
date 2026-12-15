// Package t29 is the wave6 cross-package verification of the read-only module
// server/service/live/channels (D13 「频道线路排序空档校验」). channels owns no
// rule of its own here; its only real cross-module dependency is the shared
// server/service/vod/sources engine — the gap-preserving allocator
// (AllocateSequence), the scheme guard (IsAllowedScheme) and the
// validation_failed error contract (CodeValidationFailed / ValidationError /
// ValidationCode). This package drives channels from OUTSIDE its own package
// and verifies those seams really hold, without re-asserting the field-level
// rules already covered by channels_test.go.
//
// It owns no glue logic of its own: every assertion is a real call into the
// existing packages with synthetic values. No database, cache, network or HTTP
// adapter is involved.
//
// Scope / 待联调 (pending wiring): persistence (writeUrls 先删后插,
// (live_id,sort) UK), HTTP 路由/权限/422 映射, GORM/MySQL 8.4 持久化 and the
// public read side ordering urls by sort ASC are not implemented yet and stay
// out of scope; those belong to the storage/HTTP adapters, not this slice.
package t29

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/live/channels"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/sources"
)

// normalize runs one raw urls field value through the channels slice.
func normalize(t *testing.T, raw string) ([]channels.URL, error) {
	t.Helper()
	return channels.NormalizeURLs(json.RawMessage(raw))
}

func sorts(urls []channels.URL) []int {
	out := make([]int, len(urls))
	for i, u := range urls {
		out[i] = u.Sort
	}
	return out
}

// TestChannelsSharesSourcesValidationContract pins the cross-package error
// contract: channels re-exports the exact sources error type and machine code,
// so an error produced by either package is decodable by both ValidationCode
// helpers with the same code. It also proves the real allocator error
// (fill overflow) flows back through channels unwrapped.
func TestChannelsSharesSourcesValidationContract(t *testing.T) {
	if channels.CodeValidationFailed != sources.CodeValidationFailed {
		t.Fatalf("channels.CodeValidationFailed = %q, want %q (shared machine code)",
			channels.CodeValidationFailed, sources.CodeValidationFailed)
	}

	// channels.ValidationError is a type alias of sources.ValidationError: a
	// channels-constructed error must be decodable by the shared helper and
	// carry the shared code.
	e := &channels.ValidationError{Code: channels.CodeValidationFailed}
	if got := sources.ValidationCode(e); got != sources.CodeValidationFailed {
		t.Fatalf("sources.ValidationCode(channels error) = %q, want %q", got, sources.CodeValidationFailed)
	}
	if got := channels.ValidationCode(e); got != channels.CodeValidationFailed {
		t.Fatalf("channels.ValidationCode(channels error) = %q, want %q", got, channels.CodeValidationFailed)
	}

	// The shared allocator returns *sources.ValidationError on fill overflow;
	// channels returns it verbatim, so both helpers decode it. This is the real
	// cross-package error object the HTTP adapter sees.
	_, err := normalize(t, `[
		{"sort":255,"quality":"q","protocol":"hls","url":"https://e/1"},
		{"quality":"q","protocol":"hls","url":"https://e/2"}]`)
	if err == nil {
		t.Fatal("NormalizeURLs(sort=255 + one missing) = nil, want validation_failed")
	}
	if got := channels.ValidationCode(err); got != channels.CodeValidationFailed {
		t.Fatalf("channels.ValidationCode(overflow) = %q, want %q", got, channels.CodeValidationFailed)
	}
	if got := sources.ValidationCode(err); got != sources.CodeValidationFailed {
		t.Fatalf("sources.ValidationCode(overflow) = %q, want %q (unwrapped shared error)", got, sources.CodeValidationFailed)
	}
}

// TestChannelsSortAllocationMatchesSharedAllocator pins the sort delegation
// seam: channels fills missing sorts with the shared sources.AllocateSequence
// using channels.MaxSort as the column cap, so its output is byte-for-byte the
// allocator's for the same given/max — and the gap at 2/4 is preserved while
// the two new lines fill after the batch maximum (10, 11), never renumbering.
func TestChannelsSortAllocationMatchesSharedAllocator(t *testing.T) {
	raw := `[
		{"sort":2,"quality":"标清","protocol":"hls","url":"https://e/2"},
		{"quality":"流畅","protocol":"hls","url":"https://e/a"},
		{"sort":5,"quality":"高清","protocol":"flv","url":"https://e/5"},
		{"quality":"超清","protocol":"hls","url":"https://e/b"},
		{"sort":9,"quality":"原画","protocol":"rtmp","url":"rtmp://e/9"}
	]`

	urls, err := normalize(t, raw)
	if err != nil {
		t.Fatalf("NormalizeURLs = %v, want nil", err)
	}

	got := sorts(urls)
	want := []int{2, 10, 5, 11, 9}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sorts = %v, want %v", got, want)
	}

	// Cross-check the real delegation: the same given/max through the shared
	// allocator must produce the identical sequence.
	shared, err := sources.AllocateSequence([]int{2, 0, 5, 0, 9}, channels.MaxSort)
	if err != nil {
		t.Fatalf("sources.AllocateSequence = %v, want nil", err)
	}
	if !reflect.DeepEqual(got, shared) {
		t.Fatalf("channels sorts %v != shared allocator %v", got, shared)
	}
}

// TestChannelsSchemeBoundaryDistinctFromPlayAndDown pins the scheme-whitelist
// boundary: channels configures the shared guard with the live whitelist
// {http,https,rtmp}, which is genuinely narrower than the play and download
// lists. A URL the shared guard accepts for play (rtmps/rtsp) or download
// (ftp/magnet/ed2k/thunder) must be REJECTED by channels; rtmp (shared by play
// and live) is accepted. This proves channels passed its own whitelist, not a
// borrowed one.
func TestChannelsSchemeBoundaryDistinctFromPlayAndDown(t *testing.T) {
	cases := []struct {
		name string
		url  string
		play bool // sources.IsAllowedScheme(url, sources.PlayURLSchemes)
		down bool // sources.IsAllowedScheme(url, sources.DownURLSchemes)
	}{
		{"rtmps play-only", "rtmps://e/live", true, false},
		{"rtsp play-only", "rtsp://e/live", true, false},
		{"rtmp play and live", "rtmp://e/live", true, false},
		{"ftp down-only", "ftp://e/live", false, true},
		{"magnet down-only", "magnet:?xt=urn:btih:abc", false, true},
		{"ed2k down-only", "ed2k://|file|x|1|abc|/", false, true},
		{"thunder down-only", "thunder://QUFodHRw", false, true},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := sources.IsAllowedScheme(c.url, sources.PlayURLSchemes); got != c.play {
				t.Fatalf("play guard = %v, want %v (precondition)", got, c.play)
			}
			if got := sources.IsAllowedScheme(c.url, sources.DownURLSchemes); got != c.down {
				t.Fatalf("down guard = %v, want %v (precondition)", got, c.down)
			}

			_, err := normalize(t, `[{"quality":"q","protocol":"hls","url":"`+c.url+`"}]`)
			// rtmp is in the live whitelist; everything else in this table is not.
			if c.name == "rtmp play and live" {
				if err != nil {
					t.Fatalf("NormalizeURLs(rtmp) = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("NormalizeURLs(%s) = nil, want validation_failed (live whitelist is {http,https,rtmp})", c.url)
			}
			if got := channels.ValidationCode(err); got != channels.CodeValidationFailed {
				t.Fatalf("NormalizeURLs(%s) code = %q, want %q", c.url, got, channels.CodeValidationFailed)
			}
		})
	}
}

// TestChannelsSchemeJudgementMatchesSharedGuard proves channels delegates the
// scheme decision to sources.IsAllowedScheme with channels.URLSchemes: for
// every synthetic URL, channels' accept/reject outcome equals the guard's
// verdict on the live whitelist (so a change to the guard's normalization —
// encoded schemes, full-width colons, etc. — flows through channels unchanged).
func TestChannelsSchemeJudgementMatchesSharedGuard(t *testing.T) {
	urls := []string{
		"http://e/1.m3u8",
		"https://e/1.m3u8",
		"rtmp://e/1",
		"//e/1.m3u8", // no scheme header: always allowed
		"1.m3u8",     // relative: always allowed
		"javascript:alert(1)",
		"javascript&#58;alert(1)",
		"javascript%3Aalert(1)",
		"javascript：alert(1)",
		"data:text/html,x",
	}

	for _, u := range urls {
		t.Run(u, func(t *testing.T) {
			wantAccept := sources.IsAllowedScheme(u, channels.URLSchemes)
			_, err := normalize(t, `[{"quality":"q","protocol":"hls","url":"`+u+`"}]`)
			gotAccept := err == nil
			if gotAccept != wantAccept {
				t.Fatalf("channels accept = %v, shared guard accept = %v (url %q)", gotAccept, wantAccept, u)
			}
			if !gotAccept && channels.ValidationCode(err) != channels.CodeValidationFailed {
				t.Fatalf("rejection code = %q, want %q", channels.ValidationCode(err), channels.CodeValidationFailed)
			}
		})
	}
}
