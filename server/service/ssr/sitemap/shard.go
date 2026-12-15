package sitemap

import (
	"context"
	"strings"
)

// Sink is the object-storage write boundary for shard files. The integrator
// implements it against the default disk (`s3`) so the buffer never touches
// the filesystem or credentials itself; tests use an in-memory implementation.
// A nil Sink is a programming error (Flush would panic) and is not guarded,
// matching v11's unconditional `Filesystem::disk('s3')->write()`.
type Sink interface {
	// Write stores data at key, creating or replacing the object.
	Write(ctx context.Context, key string, data []byte) error
}

// ShardBuffer accumulates one domain's sitemap URLs and flushes them into
// numbered shard files, enforcing the single-file url/byte ceilings. It is a
// stateful helper mirroring v11 SitemapShardBuffer: a shard is closed before
// an append that would push it over urlLimit entries or byteLimit bytes, and
// the buffered URLs are never flushed as an empty shard.
//
// The byte ceiling counts the rendered XML entry size (urlEntryXML), i.e. the
// UTF-8 byte length of `<url><loc>…</loc></url>` after XML escaping, exactly
// like v11's strlen() over the escaped entry — not the rune count, and not the
// full document (the urlset wrapper bytes are excluded, as in v11).
type ShardBuffer struct {
	domain    string
	urlLimit  int
	byteLimit int
	sink      Sink

	urls        []string
	bytes       int
	shardNumber int
	totalURLs   int
}

// NewShardBuffer returns a ShardBuffer for domain writing through sink.
func NewShardBuffer(domain string, urlLimit, byteLimit int, sink Sink) *ShardBuffer {
	return &ShardBuffer{domain: domain, urlLimit: urlLimit, byteLimit: byteLimit, sink: sink}
}

// Append records one URL, flushing the current shard first when it has already
// reached urlLimit entries or would exceed byteLimit bytes after adding this
// entry. The first entry is always kept in the (empty) buffer regardless of
// size, mirroring v11 (a pathological single entry may overshoot byteLimit; the
// ceilings are only checked on a non-empty buffer).
func (b *ShardBuffer) Append(ctx context.Context, loc string) error {
	entryBytes := entryByteSize(loc)
	if len(b.urls) != 0 && (len(b.urls) >= b.urlLimit || b.bytes+entryBytes > b.byteLimit) {
		if err := b.flush(ctx); err != nil {
			return err
		}
	}
	b.urls = append(b.urls, loc)
	b.bytes += entryBytes
	b.totalURLs++
	return nil
}

// Flush writes the buffered URLs as the next shard. An empty buffer is a no-op
// and never produces an empty shard file, matching v11.
func (b *ShardBuffer) Flush(ctx context.Context) error {
	return b.flush(ctx)
}

func (b *ShardBuffer) flush(ctx context.Context) error {
	if len(b.urls) == 0 {
		return nil
	}
	b.shardNumber++
	if err := b.sink.Write(ctx, ShardKey(b.domain, b.shardNumber), []byte(renderURLSet(b.urls))); err != nil {
		// shardNumber is already advanced and urls not cleared, mirroring v11's
		// ordering (increment then write): the error aborts the whole build, so
		// the partially-flushed state is never observed by a successful caller.
		return err
	}
	b.urls = nil
	b.bytes = 0
	return nil
}

// ShardNumber returns how many shards have been written so far.
func (b *ShardBuffer) ShardNumber() int { return b.shardNumber }

// TotalURLs returns how many URLs have been appended so far, across all shards.
func (b *ShardBuffer) TotalURLs() int { return b.totalURLs }

// ShardKeys returns the keys of the shards written so far, in ascending order.
func (b *ShardBuffer) ShardKeys() []string {
	keys := make([]string, 0, b.shardNumber)
	for i := 1; i <= b.shardNumber; i++ {
		keys = append(keys, ShardKey(b.domain, i))
	}
	return keys
}

// xmlEscaper mirrors PHP htmlspecialchars($s, ENT_XML1 | ENT_QUOTES, 'UTF-8'):
// & < > " ' are escaped to their XML named entities in a single pass.
var xmlEscaper = strings.NewReplacer(
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
	`"`, "&quot;",
	"'", "&apos;",
)

// urlEntryXML renders one `<url>` element, escaping loc the same way v11's
// SitemapShardBuffer::urlEntryXml() does.
func urlEntryXML(loc string) string {
	return "<url><loc>" + xmlEscaper.Replace(loc) + "</loc></url>"
}

// renderURLSet renders a urlset document from the given locs, byte-for-byte
// matching v11 SitemapShardBuffer::renderUrlset().
func renderURLSet(locs []string) string {
	var b strings.Builder
	b.Grow(len(locs)*40 + 100)
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">`)
	for _, loc := range locs {
		b.WriteString(urlEntryXML(loc))
	}
	b.WriteString(`</urlset>`)
	return b.String()
}

// entryByteSize is the rendered entry's UTF-8 byte length (v11 strlen).
func entryByteSize(loc string) int {
	return len(urlEntryXML(loc))
}
