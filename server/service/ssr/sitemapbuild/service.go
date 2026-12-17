// Package sitemapbuild implements the D05 sitemap build orchestrator
// (docs/reference/domains/05-ssr.md A7/D/E, G06): per-domain sitemap shard
// generation + index + manifest, mirroring v11
// app/common/service/seo/SitemapBuildService.php.
//
// The build is the one place where every sitemap <loc> is produced: it reads
// the same url_rule config (UrlRuleService::build / resolveAlias), the same
// canonical-domain + scheme resolution (DomainResolver::canonicalDomain /
// canonicalScheme / bestEffortScheme / authorityFor), and the same content
// path builder as SeoMetaService, so a sitemap <loc> and the
// GET /api/seo/meta canonical for the same content are byte-identical (G06)
// — exactly the guarantee v11's UrlRuleAddressConsistencyHttpTest pins.
//
// Behavior mirrored from v11:
//
//   - targets are the enabled `domain` whitelist rows in stored order, with
//     bind_type=mobile excluded (取舍 7: mobile shares the main-site content;
//     separate indexing would create duplicate content);
//   - a bind_type=type/topic row whose bound row no longer exists (dangling
//     bind_id) is skipped for this run, not an error (14A 审核遗留第 1 条);
//   - when no bind_type=site row exists, the canonical main domain (site.url
//     host) is used as the single site-level target;
//   - a bind_type=site target whose scheme is untrusted (site.url unset, or
//     its host contradicts the domain-table site row) is skipped whole, keeping
//     the previous manifest untouched (独立审核第二轮 P1 返工);
//   - shards are bounded by sitemap_chunk_url_limit / sitemap_chunk_byte_limit
//     (50,000 / 50 MiB), via the sibling sitemap.ShardBuffer;
//   - manifest.json and sitemap-index.xml are written in the same build call;
//     shards beyond the previous run's count are physically deleted
//     (best-effort, warning-not-fatal), so a shrinking content set leaves no
//     stray files;
//   - nothing is ever written to the local filesystem: every artifact leaves
//     through the ObjectStore (the default `s3` disk), never file_put_contents.
//
// The package owns no database, cache, config or HTTP dependency. Persistence
// and content enumeration are expressed through the interfaces below, so the
// production GORM/Valkey/object-storage adapters are wired by the integrator;
// tests back them with synthetic in-memory fakes.
package sitemapbuild

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seometa"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sitemap"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
)

// URLRule is the url_rule boundary consumed by the builder. A *urlrule.Service
// satisfies it. Build renders a content path for one page kind; ResolveAlias
// computes the {en}/{type_en} value under the kind's id_mode, exactly like
// v11 SitemapBuildService::buildContentPath.
type URLRule interface {
	Build(ctx context.Context, kind urlrule.Kind, params urlrule.Params) (string, error)
	ResolveAlias(idModeKind urlrule.Kind, id int64, rawAlias string) (string, error)
}

// DomainProvider supplies the ordered enabled domain whitelist (in stored
// order — sort ASC, id ASC, the exact shape DomainResolver::loadWhitelist
// feeds allBoundDomains), the normalized site.url host (mainDomain) and the
// raw site.url (for scheme/authority resolution). It is the same boundary
// seometa.DomainProvider expresses.
type DomainProvider interface {
	Rows(ctx context.Context) ([]seo.DomainRow, error)
	MainDomain(ctx context.Context) (string, error)
	SiteURL(ctx context.Context) (string, error)
}

// TypeRow is one status=1 type row consumed for the site-domain sitemap.
type TypeRow struct {
	ID int64
	// EN is the bare type slug (en column); only consumed when type_id_mode
	// needs it (id_mode=1), otherwise ignored.
	EN string
}

// TopicRow is one topic row (id + en) consumed for a topic-bind target.
type TopicRow struct {
	ID int64
	EN string
}

// VodRow is one status=1, recycled_at IS NULL vod row. The disabled-category
// exclusion (issue #1707) is applied by the adapter before the row reaches the
// builder, mirroring v11 TypeVisibilityService::excludeDisabledFor('vod', …).
type VodRow struct {
	ID     int64
	TypeID int64
	EN     string
}

// ContentStore walks content tables by primary-key cursor (the production
// adapter implements the v11 walkTable batch loop — WHERE id > lastId ORDER BY
// id LIMIT batch — never a whole-table select) and resolves bind-target rows
// for the dangling-bind guard.
type ContentStore interface {
	// WalkTypes enumerates status=1 type rows in id order.
	WalkTypes(ctx context.Context, fn func(TypeRow) error) error
	// WalkVods enumerates status=1, recycled_at IS NULL vod rows in id order;
	// a non-nil typeID restricts to that type (the type-bind target).
	WalkVods(ctx context.Context, typeID *int64, fn func(VodRow) error) error
	// TypeRow returns the type row for a type-bind target. ok=false means the
	// row is missing (dangling bind) — no status filter, mirroring v11's
	// Db::name('type')->find() existence check.
	TypeRow(ctx context.Context, id int64) (TypeRow, bool, error)
	// TopicRow returns the topic row for a topic-bind target (same dangling
	// semantics as TypeRow).
	TopicRow(ctx context.Context, id int64) (TopicRow, bool, error)
}

// ObjectStore is the object-storage boundary for the build artifacts. It
// satisfies sitemap.Sink for shard writes and adds the manifest read (the
// stale-shard cleanup baseline) and the shard delete. The production adapter
// wraps the default `s3` disk; tests use an in-memory implementation.
type ObjectStore interface {
	sitemap.Sink
	// Read returns the object at key, or ErrNotFound when it does not exist.
	Read(ctx context.Context, key string) ([]byte, error)
	// Delete removes the object at key (best-effort for stale-shard cleanup).
	Delete(ctx context.Context, key string) error
}

// ErrNotFound is returned by ObjectStore.Read when the object does not exist.
// It is the Go counterpart of the v11 "read failed → treat as not generated"
// degradation (the readManifest catch-any branch).
var ErrNotFound = errors.New("sitemapbuild: object not found")

// Config carries the build-time ceilings and output affixes. The zero value is
// valid and resolves to the v11 factory defaults.
type Config struct {
	// URLLimit is sitemap_chunk_url_limit (default 50,000).
	URLLimit int
	// ByteLimit is sitemap_chunk_byte_limit (default 50 MiB).
	ByteLimit int
	// DiskURL is the object-storage public base URL (filesystem.disks.<default>.url);
	// trailing slashes are stripped when rendering the index <loc> (v11
	// SitemapObjectKeys::publicBaseUrl). Empty means "unconfigured" → index
	// <loc> degrades to a bare object key path.
	DiskURL string
	// InstallDir is the normalized install_dir prefix ("" / "/" = root). A
	// non-root value is prefixed onto every content path, mirroring v11
	// InstallDir::prefix (issue #600).
	InstallDir string
}

// Target is one domain participating in a build.
type Target struct {
	Domain   string
	BindType string
	BindID   *int64
}

// Summary is one domain's build result (v11 SitemapBuildService::build's
// return rows).
type Summary struct {
	Domain     string `json:"domain"`
	BindType   string `json:"bind_type"`
	ShardCount int    `json:"shard_count"`
	URLCount   int    `json:"url_count"`
}

// Item is one GET /admin/sitemaps row (v11 SitemapBuildService::adminList).
type Item struct {
	Domain      string   `json:"domain"`
	BindType    string   `json:"bind_type"`
	Generated   bool     `json:"generated"`
	GeneratedAt *string  `json:"generated_at"`
	URLCount    int      `json:"url_count"`
	ShardCount  int      `json:"shard_count"`
	Shards      []string `json:"shards"`
}

// Service implements SitemapBuildService::build() / adminList().
type Service struct {
	urlRule    URLRule
	domains    DomainProvider
	content    ContentStore
	store      ObjectStore
	urlLimit   int
	byteLimit  int
	diskURL    string
	installDir string
	now        func() time.Time
}

// New returns a Service. urlRule, domains, content and store are required (a
// nil dependency is a programming error, matching the sibling sitemap.Sink
// convention). cfg fields <= 0 fall back to the v11 factory defaults.
func New(urlRule URLRule, domains DomainProvider, content ContentStore, store ObjectStore, cfg Config) *Service {
	if cfg.URLLimit <= 0 {
		cfg.URLLimit = sitemap.DefaultChunkURLLimit
	}
	if cfg.ByteLimit <= 0 {
		cfg.ByteLimit = sitemap.DefaultChunkByteLimit
	}
	return &Service{
		urlRule:    urlRule,
		domains:    domains,
		content:    content,
		store:      store,
		urlLimit:   cfg.URLLimit,
		byteLimit:  cfg.ByteLimit,
		diskURL:    cfg.DiskURL,
		installDir: cfg.InstallDir,
		now:        time.Now,
	}
}

// Build generates sitemap shards + index + manifest for every participating
// domain and returns the per-domain summaries. Skipped domains (mobile,
// dangling type/topic binds, untrusted scheme) are absent from the result and
// produce no artifacts, mirroring v11's skip-and-continue semantics.
func (s *Service) Build(ctx context.Context) ([]Summary, error) {
	rows, err := s.domains.Rows(ctx)
	if err != nil {
		return nil, err
	}
	mainDomain, err := s.domains.MainDomain(ctx)
	if err != nil {
		return nil, err
	}
	siteURL, err := s.domains.SiteURL(ctx)
	if err != nil {
		return nil, err
	}

	targets, err := s.resolveTargets(ctx, rows, mainDomain)
	if err != nil {
		return nil, err
	}

	summaries := make([]Summary, 0, len(targets))
	for _, t := range targets {
		scheme := s.schemeFor(t, rows, mainDomain, siteURL)
		if scheme == "" {
			// Untrusted scheme: skip this domain for this run, keeping the
			// previous manifest untouched (never overwrite with a guessed URL).
			continue
		}
		summary, err := s.buildForTarget(ctx, t, scheme, mainDomain, siteURL)
		if err != nil {
			return nil, err
		}
		summaries = append(summaries, summary)
	}
	return summaries, nil
}

// AdminList lists every participating domain's manifest state (v11 adminList).
// A domain that has never generated a valid manifest reports Generated=false,
// not an error.
func (s *Service) AdminList(ctx context.Context) ([]Item, error) {
	rows, err := s.domains.Rows(ctx)
	if err != nil {
		return nil, err
	}
	mainDomain, err := s.domains.MainDomain(ctx)
	if err != nil {
		return nil, err
	}

	targets, err := s.resolveTargets(ctx, rows, mainDomain)
	if err != nil {
		return nil, err
	}

	items := make([]Item, 0, len(targets))
	for _, t := range targets {
		m, ok := s.readManifest(ctx, t.Domain)
		it := Item{
			Domain:    t.Domain,
			BindType:  t.BindType,
			Generated: ok,
			Shards:    []string{},
		}
		if ok {
			it.GeneratedAt = strPtr(m.GeneratedAt)
			it.URLCount = m.URLCount
			it.ShardCount = m.ShardCount
			if m.Shards != nil {
				it.Shards = m.Shards
			}
		}
		items = append(items, it)
	}
	return items, nil
}

// schemeFor resolves the target's scheme once per domain (v11 独立审核第二轮
// P1 返工: not per-URL). bind_type=site uses the trusted canonicalScheme()
// ("" = untrusted → skip); type/topic use bestEffortScheme() which never
// degrades to "".
func (s *Service) schemeFor(t Target, rows []seo.DomainRow, mainDomain, siteURL string) string {
	if t.BindType != seo.BindTypeSite {
		return seometa.BestEffortScheme(siteURL)
	}
	canonical := seo.CanonicalDomain(rows, mainDomain, nil)
	return seometa.CanonicalScheme(siteURL, mainDomain, canonical)
}

// resolveTargets mirrors v11 resolveTargets(): enabled whitelist rows in
// stored order, mobile excluded, dangling type/topic binds skipped, and the
// canonical main-domain fallback when no site row exists.
func (s *Service) resolveTargets(ctx context.Context, rows []seo.DomainRow, mainDomain string) ([]Target, error) {
	targets := make([]Target, 0, len(rows))
	hasSite := false

	for _, r := range rows {
		switch r.BindType {
		case seo.BindTypeMobile:
			continue
		case seo.BindTypeType:
			if r.BindID == nil {
				continue
			}
			if _, ok, err := s.content.TypeRow(ctx, *r.BindID); err != nil {
				return nil, err
			} else if !ok {
				continue // dangling type bind
			}
		case seo.BindTypeTopic:
			if r.BindID == nil {
				continue
			}
			if _, ok, err := s.content.TopicRow(ctx, *r.BindID); err != nil {
				return nil, err
			} else if !ok {
				continue // dangling topic bind
			}
		case seo.BindTypeSite:
			hasSite = true
		default:
			continue // unknown bind type: never participate
		}
		targets = append(targets, Target{Domain: r.Domain, BindType: r.BindType, BindID: r.BindID})
	}

	if !hasSite && mainDomain != "" {
		targets = append(targets, Target{Domain: mainDomain, BindType: seo.BindTypeSite})
	}
	return targets, nil
}

// buildForTarget mirrors v11 buildForTarget(): read the previous shard count,
// collect URLs through a fresh ShardBuffer, flush, write manifest + index, then
// delete stale shards beyond the new count.
func (s *Service) buildForTarget(ctx context.Context, t Target, scheme, mainDomain, siteURL string) (Summary, error) {
	domain := t.Domain
	previousShardCount := 0
	if prev, ok := s.readManifest(ctx, domain); ok {
		previousShardCount = prev.ShardCount
	}

	buffer := sitemap.NewShardBuffer(domain, s.urlLimit, s.byteLimit, s.store)
	authority := seometa.AuthorityFor(siteURL, mainDomain, domain)
	if err := s.collectUrls(ctx, t, scheme, authority, buffer); err != nil {
		return Summary{}, err
	}
	if err := buffer.Flush(ctx); err != nil {
		return Summary{}, err
	}

	shardKeys := buffer.ShardKeys()
	shardNumber := buffer.ShardNumber()
	totalURLs := buffer.TotalURLs()
	now := s.now()
	generatedAt := now.Format("2006-01-02 15:04:05")

	manifestBytes, err := json.Marshal(manifestJSON{
		Domain:      domain,
		GeneratedAt: generatedAt,
		URLCount:    totalURLs,
		ShardCount:  shardNumber,
		Shards:      shardKeys,
	})
	if err != nil {
		return Summary{}, fmt.Errorf("sitemapbuild: manifest marshal domain=%s: %w", domain, err)
	}

	if err := s.store.Write(ctx, sitemap.ManifestKey(domain), manifestBytes); err != nil {
		return Summary{}, err
	}
	if err := s.store.Write(ctx, sitemap.IndexKey(domain), []byte(s.renderSitemapIndex(shardKeys, now))); err != nil {
		return Summary{}, err
	}

	for i := shardNumber + 1; i <= previousShardCount; i++ {
		if err := s.store.Delete(ctx, sitemap.ShardKey(domain, i)); err != nil {
			// Best-effort cleanup: v11 logs a warning and continues.
			continue
		}
	}

	return Summary{
		Domain:     domain,
		BindType:   t.BindType,
		ShardCount: shardNumber,
		URLCount:   totalURLs,
	}, nil
}

// collectUrls mirrors v11 collectUrls(): site → home + all types + all vods;
// type → the bound type page + its vods; topic → the bound topic page.
func (s *Service) collectUrls(ctx context.Context, t Target, scheme, authority string, buffer *sitemap.ShardBuffer) error {
	switch t.BindType {
	case seo.BindTypeSite:
		if err := buffer.Append(ctx, s.pageURL(scheme, authority, "/")); err != nil {
			return err
		}
		if err := s.content.WalkTypes(ctx, func(r TypeRow) error {
			return s.appendContent(ctx, urlrule.KindType, r.ID, r.EN, scheme, authority, buffer)
		}); err != nil {
			return err
		}
		return s.content.WalkVods(ctx, nil, func(r VodRow) error {
			return s.appendContent(ctx, urlrule.KindVod, r.ID, r.EN, scheme, authority, buffer)
		})

	case seo.BindTypeType:
		if t.BindID == nil {
			return nil
		}
		tr, ok, err := s.content.TypeRow(ctx, *t.BindID)
		if err != nil {
			return err
		}
		if !ok {
			return nil // race window: type deleted mid-build → skip rest
		}
		if err := s.appendContent(ctx, urlrule.KindType, tr.ID, tr.EN, scheme, authority, buffer); err != nil {
			return err
		}
		return s.content.WalkVods(ctx, t.BindID, func(r VodRow) error {
			return s.appendContent(ctx, urlrule.KindVod, r.ID, r.EN, scheme, authority, buffer)
		})

	case seo.BindTypeTopic:
		if t.BindID == nil {
			return nil
		}
		tr, ok, err := s.content.TopicRow(ctx, *t.BindID)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
		return s.appendContent(ctx, urlrule.KindTopic, tr.ID, tr.EN, scheme, authority, buffer)
	}
	return nil
}

// appendContent builds one content path through url_rule and appends its
// absolute <loc> to the buffer.
func (s *Service) appendContent(ctx context.Context, kind urlrule.Kind, id int64, rawAlias, scheme, authority string, buffer *sitemap.ShardBuffer) error {
	path, err := s.buildContentPath(ctx, kind, id, rawAlias)
	if err != nil {
		return err
	}
	return buffer.Append(ctx, s.pageURL(scheme, authority, path))
}

// buildContentPath mirrors v11 buildContentPath(): the content path comes from
// UrlRuleService::build with the id and the id_mode-resolved {en} value — the
// same path SeoMetaService's canonical regenerates (G06).
func (s *Service) buildContentPath(ctx context.Context, kind urlrule.Kind, id int64, rawAlias string) (string, error) {
	alias, err := s.urlRule.ResolveAlias(kind, id, rawAlias)
	if err != nil {
		return "", err
	}
	return s.urlRule.Build(ctx, kind, urlrule.Params{"id": id, "en": alias})
}

// pageURL mirrors v11 pageUrl(): scheme://authorityFor(domain) + install_dir +
// path. The scheme is resolved once per domain by the caller.
func (s *Service) pageURL(scheme, authority, path string) string {
	return scheme + "://" + authority + s.withInstallDir(path)
}

// withInstallDir applies the install_dir prefix (v11 InstallDir::prefix).
func (s *Service) withInstallDir(path string) string {
	return prefixInstallDir(path, s.installDir)
}

// renderSitemapIndex mirrors v11 renderSitemapIndex(): one <sitemap> entry per
// shard, loc = publicBaseUrl + "/" + shardKey, lastmod = DATE_ATOM of the
// generated-at timestamp.
func (s *Service) renderSitemapIndex(shardKeys []string, generatedAt time.Time) string {
	lastmod := generatedAt.Format("2006-01-02T15:04:05-07:00")
	base := sitemap.PublicBaseURL(s.diskURL)

	var b strings.Builder
	for _, key := range shardKeys {
		b.WriteString("<sitemap><loc>")
		b.WriteString(xmlEscape(base + "/" + key))
		b.WriteString("</loc><lastmod>")
		b.WriteString(lastmod)
		b.WriteString("</lastmod></sitemap>")
	}
	return `<?xml version="1.0" encoding="UTF-8"?><sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` +
		b.String() + `</sitemapindex>`
}

// manifestJSON is the sitemaps/{domain}/manifest.json payload (v11
// json_encode with JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES — Go's
// default Marshal emits UTF-8 verbatim and never escapes '/', and none of these
// fields can contain the HTML-escaped runes).
type manifestJSON struct {
	Domain      string   `json:"domain"`
	GeneratedAt string   `json:"generated_at"`
	URLCount    int      `json:"url_count"`
	ShardCount  int      `json:"shard_count"`
	Shards      []string `json:"shards"`
}

// readManifest reads and decodes a domain's manifest. ok=false means "not
// generated": the object is missing/unreadable, invalid JSON, or a JSON scalar
// (v11's is_array($data) ? $data : null gate — a scalar or null is not a valid
// manifest). A JSON object or array decodes with per-field defaults.
func (s *Service) readManifest(ctx context.Context, domain string) (*manifestJSON, bool) {
	raw, err := s.store.Read(ctx, sitemap.ManifestKey(domain))
	if err != nil {
		return nil, false
	}

	var probe any
	if err := json.Unmarshal(raw, &probe); err != nil {
		return nil, false
	}
	switch probe.(type) {
	case map[string]any, []any:
		// composite value → valid manifest shape
	default:
		return nil, false // scalar / null → "not generated"
	}

	m := manifestJSON{}
	_ = json.Unmarshal(raw, &m) // tolerant: unknown/wrong-typed fields default
	return &m, true
}

// prefixInstallDir mirrors v11 InstallDir::prefix(path, dir): only a path with
// a single leading "/" is prefixed; "//" (protocol-relative), absolute,
// relative, or already-prefixed paths are returned unchanged. dir "" or "/"
// means root (no-op).
func prefixInstallDir(path, dir string) string {
	if dir == "" || dir == "/" || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") {
		return path
	}
	head := strings.TrimRight(dir, "/")
	if path == head || strings.HasPrefix(path, dir) || strings.HasPrefix(path, head+"?") || strings.HasPrefix(path, head+"#") {
		return path
	}
	return dir + strings.TrimLeft(path, "/")
}

// xmlEscaper mirrors PHP htmlspecialchars($s, ENT_XML1 | ENT_QUOTES, 'UTF-8'),
// the same escaping the sibling sitemap package applies to <loc> values.
var xmlEscaper = strings.NewReplacer(
	"&", "&amp;",
	"<", "&lt;",
	">", "&gt;",
	`"`, "&quot;",
	"'", "&apos;",
)

// xmlEscape escapes a string the way v11 htmlspecialchars(ENT_XML1|ENT_QUOTES)
// does (the index <loc> uses the same escaping as the shard <loc>).
func xmlEscape(s string) string { return xmlEscaper.Replace(s) }

// strPtr returns a pointer to s, or nil when s is empty (so a missing
// generated_at stays null in AdminList output, mirroring v11's ?? null).
func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
