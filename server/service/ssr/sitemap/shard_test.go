package sitemap

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// memorySink is an in-memory Sink for tests. It records the write order so the
// shard sequence can be asserted without real object storage.
type memorySink struct {
	objects map[string][]byte
	order   []string
	err     error
}

func newMemorySink() *memorySink {
	return &memorySink{objects: map[string][]byte{}}
}

func (m *memorySink) Write(_ context.Context, key string, data []byte) error {
	if m.err != nil {
		return m.err
	}
	if _, ok := m.objects[key]; !ok {
		m.order = append(m.order, key)
	}
	m.objects[key] = append([]byte(nil), data...)
	return nil
}

// countURLs counts `<url>` elements in a shard document.
func countURLs(xml string) int {
	return strings.Count(xml, "<url>")
}

// TestShardBufferURLBoundary mirrors v11 SitemapBuildShardingTest's first case
// at the unit level: 12 URLs (1 home + 1 type + 10 vod) with url limit 5 must
// split into 3 shards, with no empty fourth shard and all 12 URLs preserved.
func TestShardBufferURLBoundary(t *testing.T) {
	sink := newMemorySink()
	b := NewShardBuffer("main.example", 5, DefaultChunkByteLimit, sink)

	for i := 1; i <= 12; i++ {
		if err := b.Append(context.Background(), fmt.Sprintf("https://main.example/vod/%d.html", i)); err != nil {
			t.Fatalf("Append(%d): %v", i, err)
		}
	}
	if err := b.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	if got := b.ShardNumber(); got != 3 {
		t.Fatalf("ShardNumber() = %d, want 3", got)
	}
	if got := b.TotalURLs(); got != 12 {
		t.Fatalf("TotalURLs() = %d, want 12", got)
	}

	keys := b.ShardKeys()
	if len(keys) != 3 {
		t.Fatalf("ShardKeys() = %v, want 3 keys", keys)
	}
	for i, key := range keys {
		if want := ShardKey("main.example", i+1); key != want {
			t.Fatalf("ShardKeys()[%d] = %q, want %q", i, key, want)
		}
	}

	// No stray 4th shard file was written.
	if _, ok := sink.objects[ShardKey("main.example", 4)]; ok {
		t.Fatalf("unexpected 4th shard file written")
	}

	// Distribution: [1..5], [6..10], [11,12].
	wantCounts := []int{5, 5, 2}
	total := 0
	for i, key := range keys {
		data, ok := sink.objects[key]
		if !ok {
			t.Fatalf("shard %q not written", key)
		}
		got := countURLs(string(data))
		if got != wantCounts[i] {
			t.Fatalf("shard %q has %d <url>, want %d", key, got, wantCounts[i])
		}
		total += got
	}
	if total != 12 {
		t.Fatalf("total <url> across shards = %d, want 12", total)
	}
}

// TestShardBufferByteBoundary mirrors v11 SitemapBuildShardingTest's second
// case: a huge url limit and a 1024-byte byte limit means only the byte branch
// can split, proving it fires independently of the url branch.
func TestShardBufferByteBoundary(t *testing.T) {
	sink := newMemorySink()
	b := NewShardBuffer("byte-limit.example", DefaultChunkURLLimit, 1024, sink)

	const n = 22
	for i := 1; i <= n; i++ {
		if err := b.Append(context.Background(), fmt.Sprintf("https://byte-limit.example/vod/%d.html", i)); err != nil {
			t.Fatalf("Append(%d): %v", i, err)
		}
	}
	if err := b.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	if got := b.ShardNumber(); got <= 1 {
		t.Fatalf("ShardNumber() = %d, want > 1 (byte boundary must split)", got)
	}
	if got := b.TotalURLs(); got != n {
		t.Fatalf("TotalURLs() = %d, want %d", got, n)
	}

	total := 0
	for _, key := range b.ShardKeys() {
		data, ok := sink.objects[key]
		if !ok {
			t.Fatalf("shard %q not written", key)
		}
		total += countURLs(string(data))
	}
	if total != n {
		t.Fatalf("total <url> across shards = %d, want %d", total, n)
	}
}

// TestShardBufferEmptyFlushIsNoop asserts Flush on an empty buffer writes no
// shard and leaves ShardNumber/TotalURLs untouched, matching v11.
func TestShardBufferEmptyFlushIsNoop(t *testing.T) {
	sink := newMemorySink()
	b := NewShardBuffer("empty.example", 5, DefaultChunkByteLimit, sink)

	if err := b.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}
	if got := b.ShardNumber(); got != 0 {
		t.Fatalf("ShardNumber() = %d, want 0", got)
	}
	if len(sink.objects) != 0 {
		t.Fatalf("empty buffer wrote %d object(s), want 0", len(sink.objects))
	}
}

// TestShardBufferFirstEntryNeverFlushed asserts a single entry larger than the
// byte limit is kept (the empty-buffer short-circuit in v11 append()).
func TestShardBufferFirstEntryNeverFlushed(t *testing.T) {
	sink := newMemorySink()
	b := NewShardBuffer("big.example", 5, 10, sink)

	big := "https://big.example/" + strings.Repeat("x", 200)
	if err := b.Append(context.Background(), big); err != nil {
		t.Fatalf("Append: %v", err)
	}
	if err := b.Flush(context.Background()); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	if got := b.ShardNumber(); got != 1 {
		t.Fatalf("ShardNumber() = %d, want 1", got)
	}
	if got := b.TotalURLs(); got != 1 {
		t.Fatalf("TotalURLs() = %d, want 1", got)
	}
}

// TestFlushErrorPropagates asserts a sink write error surfaces from Flush (and
// Append) instead of being swallowed, so the build aborts loudly.
func TestFlushErrorPropagates(t *testing.T) {
	sink := newMemorySink()
	sink.err = fmt.Errorf("s3 unavailable")
	b := NewShardBuffer("err.example", 2, DefaultChunkByteLimit, sink)

	if err := b.Append(context.Background(), "https://err.example/vod/1.html"); err != nil {
		t.Fatalf("first Append should not flush: %v", err)
	}
	if err := b.Append(context.Background(), "https://err.example/vod/2.html"); err != nil {
		t.Fatalf("second Append should not flush: %v", err)
	}
	if err := b.Append(context.Background(), "https://err.example/vod/3.html"); err == nil {
		t.Fatalf("expected error from Append-triggered flush")
	}
	if err := b.Flush(context.Background()); err == nil {
		t.Fatalf("expected error from Flush")
	}
}

// TestRenderURLSetExact asserts byte-for-byte urlset rendering including the
// XML declaration, namespace and escaping, mirroring v11 renderUrlset().
func TestRenderURLSetExact(t *testing.T) {
	got := renderURLSet([]string{"https://a.example/?x=1&y=2"})
	want := `<?xml version="1.0" encoding="UTF-8"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` +
		`<url><loc>https://a.example/?x=1&amp;y=2</loc></url></urlset>`
	if got != want {
		t.Fatalf("renderURLSet() = %q, want %q", got, want)
	}
}

// TestXMLEscaper asserts the exact v11 htmlspecialchars(ENT_XML1|ENT_QUOTES)
// mapping, including &apos; (not &#039;) for the single quote.
func TestXMLEscaper(t *testing.T) {
	got := xmlEscaper.Replace(`<>&"'`)
	want := "&lt;&gt;&amp;&quot;&apos;"
	if got != want {
		t.Fatalf("xmlEscaper = %q, want %q", got, want)
	}
}

// TestEntryByteSizeIsBytes asserts the byte ceiling counts UTF-8 bytes of the
// escaped entry, not runes (mirroring v11 strlen()): two CJK runes add 6 bytes.
func TestEntryByteSizeIsBytes(t *testing.T) {
	const loc = "https://d.example/中文"
	// loc has 20 runes but 24 UTF-8 bytes (18 ASCII + 2×3 CJK). The entry wraps
	// it in <url><loc> (10) + </loc></url> (12), so 10+24+12 = 46. v11 strlen()
	// counts bytes; a rune-counting implementation would return 10+20+12 = 42.
	if got := entryByteSize(loc); got != 46 {
		t.Fatalf("entryByteSize(%q) = %d, want 46 (bytes, not runes)", loc, got)
	}
}
