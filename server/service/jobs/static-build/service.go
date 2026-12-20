// Package staticbuild implements the D05 `static:build` command (v11
// app/common/command/StaticBuild.php + app/common/service/seo/
// StaticBuildService.php): the real command handler that generates optional
// static artifacts — SEO data snapshots as JSON, the same payload
// GET /api/seo/meta returns — for the site's canonical main domain and writes
// them to object storage. It is fail-closed: when config.static.enabled is
// false the command refuses to run (non-zero exit); it never fakes success.
//
// What an artifact is (v11's key design decision, reproduced): v11 is a
// front-end/back-end split with no server-side HTML renderer, so "static build"
// is NOT "render pages to HTML files". Each artifact is the pre-computed
// title/description/keywords/canonical/alternate/og snapshot for one concrete
// page path (plus the path and the content id), written as one self-contained
// JSON object to object storage, so the operator can batch pre-generate the SEO
// <head> data that would otherwise be fetched one-by-one from
// GET /api/seo/meta. Every artifact is a single complete Write — there are no
// half-written files by construction.
//
// Behavior mirrored from v11:
//
//   - scope ∈ {home, type, vod}; anything else is a visible error (never a
//     silent no-op);
//   - limit must be >= 1 (validated independently by the command layer and by
//     this service, the v11 two-layer defense);
//   - config.static.enabled=false rejects the run before any query or write;
//   - the artifact domain is only the canonical main domain
//     (DomainResolver::canonicalDomain), never the request Host, never a
//     mobile/type/topic-bound domain — static:build does not do sitemap-style
//     multi-domain fanout;
//   - type rows are fetched with status=1 only; vod rows with status=1 AND
//     recycled_at IS NULL AND type_id not in the disabled-category set (issue
//     #1707) — the visibility red line: once written to object storage an
//     artifact is served directly without any later visibility check, so
//     pending/off-shelf/recycled content must never be pre-generated;
//   - the walk is a primary-key cursor batch (WHERE id > lastId ORDER BY id
//     LIMIT n, never a whole-table select), capped at the remaining budget;
//   - interruption (shouldStop) is checked once per artifact BEFORE writing it;
//     an interrupted run skips the manifest write entirely, so the published
//     artifact set is always the last COMPLETE run;
//   - the manifest and stale-artifact cleanup happen only on a complete run;
//     stale keys (in the previous manifest but not the new one) are deleted
//     best-effort.
//
// The package owns no database, config-store, cache, object-storage or HTTP
// dependency. Persistence, config, domain and metadata are expressed through
// the interfaces below; the production adapters (GORM content/config stores,
// the object-storage `s3` sink, the seometa.Service) are wired by the
// integrator. The command's schedule/CLI dispatch registration is the
// integrator's serial wiring too. Tests back the package with synthetic
// in-memory fakes and a temp-file SQLite schema — no network, no real storage.
package staticbuild

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seometa"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
)

// Scopes mirror v11 StaticBuildService::VALID_SCOPES.
const (
	ScopeHome = "home"
	ScopeType = "type"
	ScopeVod  = "vod"
)

// validScopes is the accepted scope whitelist, in declaration order.
var validScopes = []string{ScopeHome, ScopeType, ScopeVod}

// IsValidScope reports whether scope is one of home/type/vod (v11
// StaticBuildService::isValidScope).
func IsValidScope(scope string) bool {
	for _, s := range validScopes {
		if s == scope {
			return true
		}
	}
	return false
}

// dbBatchSize is v11 StaticBuildService::DB_BATCH_SIZE — the cursor page size,
// always further clipped to the remaining budget so a tiny --limit never scans
// a full 1000-row page.
const dbBatchSize = 1000

// timeLayout is v11 date('Y-m-d H:i:s'), the generated_at format in both the
// artifact payload and the manifest.
const timeLayout = "2006-01-02 15:04:05"

// Sentinel errors. The command layer maps a non-nil error to a non-zero exit
// code; the two validation errors are deliberately distinct from the command
// layer's (--scope/--limit-prefixed) messages so the two v11 defense layers can
// be told apart in logs.
var (
	// ErrInvalidScope is the service-layer scope error (v11
	// StaticBuildService::build's InvalidArgumentException).
	ErrInvalidScope = errors.New("static:build: unsupported scope")

	// ErrInvalidLimit is the service-layer limit error (v11
	// StaticBuildService::build's "limit 必须是正整数").
	ErrInvalidLimit = errors.New("limit 必须是正整数")

	// ErrDisabled is returned when config.static.enabled is not true (v11
	// RuntimeException: 静态产物功能当前处于关闭状态).
	ErrDisabled = errors.New("静态产物功能当前处于关闭状态（config.static.enabled=false）")

	// ErrNotWired is returned when a required dependency is nil. The real
	// handler must never execute (or panic) against an absent persistence
	// boundary, and must never report success.
	ErrNotWired = errors.New("static:build: dependency not wired (missing dependency)")

	// ErrNotFound is returned by ObjectStore.Read when the object does not
	// exist (v11's "read failed → treat as not generated" degradation).
	ErrNotFound = errors.New("static:build: object not found")
)

// invalidScopeErr renders the v11 service-layer scope message, carrying the
// offending value.
func invalidScopeErr(scope string) error {
	return fmt.Errorf("unsupported scope: %s（合法值：%s）", scope, strings.Join(validScopes, "/"))
}

// URLRule is the url_rule boundary consumed by the builder. A *urlrule.Service
// satisfies it. Build renders a content path for one page kind; ResolveAlias
// computes the {en} value under the kind's id_mode, exactly like v11
// SitemapBuildService::buildContentPath / StaticBuildService::writeArtifact.
type URLRule interface {
	Build(ctx context.Context, kind urlrule.Kind, params urlrule.Params) (string, error)
	ResolveAlias(idModeKind urlrule.Kind, id int64, rawAlias string) (string, error)
}

// DomainProvider supplies the ordered enabled domain whitelist (for
// seo.CanonicalDomain) and the normalized site.url host (mainDomain), the two
// inputs v11 DomainResolver::canonicalDomain consumes. It is the same boundary
// the sibling sitemapbuild package expresses, minus the SiteURL only the
// metadata renderer needs.
type DomainProvider interface {
	Rows(ctx context.Context) ([]seo.DomainRow, error)
	MainDomain(ctx context.Context) (string, error)
}

// TypeRow is one status=1 type row consumed for scope=type.
type TypeRow struct {
	ID int64
	// EN is the bare type slug (en column); only consumed when type_id_mode
	// needs it (id_mode=1), otherwise ignored.
	EN string
}

// VodRow is one status=1, recycled_at IS NULL, non-disabled-category vod row
// consumed for scope=vod.
type VodRow struct {
	ID int64
	// EN is the bare vod alias (en column); only consumed when vod_id_mode
	// needs it (id_mode=1), otherwise ignored.
	EN string
}

// ContentStore walks content tables by primary-key cursor (v11
// StaticBuildService::fetchBatch — WHERE id > afterID ORDER BY id LIMIT limit,
// never a whole-table select). The visibility filters (type status=1; vod
// status=1 AND recycled_at IS NULL AND type_id not in the disabled-category
// set) are applied by the adapter before a row reaches the builder, mirroring
// the v11 fetchBatch where-clauses.
type ContentStore interface {
	// FetchTypes returns up to limit status=1 type rows with id > afterID,
	// ascending by id.
	FetchTypes(ctx context.Context, afterID int64, limit int) ([]TypeRow, error)
	// FetchVods returns up to limit status=1, recycled_at IS NULL, non-disabled
	// vod rows with id > afterID, ascending by id.
	FetchVods(ctx context.Context, afterID int64, limit int) ([]VodRow, error)
}

// ObjectStore is the object-storage boundary for artifacts and manifests. The
// production adapter wraps the default `s3` disk; tests use an in-memory
// implementation. It satisfies the same read/write/delete surface the sibling
// sitemapbuild package uses for its stale-shard cleanup.
type ObjectStore interface {
	// Write stores data at key, creating or replacing the object.
	Write(ctx context.Context, key string, data []byte) error
	// Read returns the object at key, or ErrNotFound when it does not exist.
	Read(ctx context.Context, key string) ([]byte, error)
	// Delete removes the object at key (best-effort for stale-artifact cleanup).
	Delete(ctx context.Context, key string) error
}

// MetaProvider renders one page's SEO metadata snapshot (the GET /api/seo/meta
// payload). A *seometa.Service satisfies it; the canonical/alternate URL
// protocol trust judgment lives entirely inside that service (v11 delegates the
// scheme decision to SeoMetaService, never re-implementing it here).
type MetaProvider interface {
	Meta(ctx context.Context, path string, siteID *int64) (seometa.Meta, error)
}

// StaticConfig is the config.static scope subset the command and service need
// (v11 ConfigService::SCOPES['static']): the on/off switch, the object_prefix
// (normalized by normalizePrefix) and the two per-scope default limits used when
// --limit is omitted.
type StaticConfig struct {
	Enabled          bool
	ObjectPrefix     string
	DefaultLimitType int
	DefaultLimitVod  int
}

// Config resolves the config.static scope. The production adapter reads the
// `config` table (scope=static); tests inject a fixed value.
type Config interface {
	StaticConfig(ctx context.Context) (StaticConfig, error)
}

// Result is one build's outcome (v11 StaticBuildService::build's return array).
type Result struct {
	Scope       string
	Domain      string
	Generated   int
	Limit       int
	Interrupted bool
	// SkippedReason is non-empty when the build produced nothing for a
	// non-error reason (currently only "no_domain": no canonical main domain).
	SkippedReason string
}

// Service implements StaticBuildService::build().
type Service struct {
	urlRule URLRule
	domains DomainProvider
	content ContentStore
	meta    MetaProvider
	store   ObjectStore
	config  Config
	now     func() time.Time
}

// New returns a Service over the given dependencies. All are required; a nil
// dependency fails closed at Build time (ErrNotWired), never by panicking.
func New(urlRule URLRule, domains DomainProvider, content ContentStore, meta MetaProvider, store ObjectStore, config Config) *Service {
	return &Service{
		urlRule: urlRule,
		domains: domains,
		content: content,
		meta:    meta,
		store:   store,
		config:  config,
		now:     time.Now,
	}
}

// validateDeps reports the first nil dependency. It is the fail-closed guard:
// a build must never run (and never report success) against an absent
// persistence boundary.
func (s *Service) validateDeps() error {
	switch {
	case s == nil:
		return ErrNotWired
	case s.urlRule == nil:
		return fmt.Errorf("%w: urlRule", ErrNotWired)
	case s.domains == nil:
		return fmt.Errorf("%w: domains", ErrNotWired)
	case s.content == nil:
		return fmt.Errorf("%w: content", ErrNotWired)
	case s.meta == nil:
		return fmt.Errorf("%w: meta", ErrNotWired)
	case s.store == nil:
		return fmt.Errorf("%w: store", ErrNotWired)
	case s.config == nil:
		return fmt.Errorf("%w: config", ErrNotWired)
	default:
		return nil
	}
}

// clock returns the injected wall clock (tests override via s.now).
func (s *Service) clock() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

// Build runs one static:build pass (v11 StaticBuildService::build). It
// validates scope and limit again (the service is a first-class service and
// must guard its own invariants, independent of the command layer), rejects a
// disabled feature, resolves the canonical main domain, then generates the
// artifacts. shouldStop is optional; a nil callback never stops. A non-nil
// error is a fail-closed failure (the command maps it to a non-zero exit).
func (s *Service) Build(ctx context.Context, scope string, limit int, shouldStop func() bool) (Result, error) {
	if !IsValidScope(scope) {
		return Result{}, invalidScopeErr(scope)
	}
	if limit < 1 {
		return Result{}, ErrInvalidLimit
	}
	if err := s.validateDeps(); err != nil {
		return Result{}, err
	}

	cfg, err := s.config.StaticConfig(ctx)
	if err != nil {
		return Result{}, fmt.Errorf("static:build: read static config: %w", err)
	}
	if !cfg.Enabled {
		return Result{}, ErrDisabled
	}

	domain, err := s.canonicalDomain(ctx)
	if err != nil {
		return Result{}, err
	}
	if domain == "" {
		// v11: no main domain configured → skip (exit 0), never error.
		return Result{Scope: scope, Domain: "", Generated: 0, Limit: limit, SkippedReason: "no_domain"}, nil
	}

	prefix := normalizePrefix(cfg.ObjectPrefix)
	if shouldStop == nil {
		shouldStop = func() bool { return false }
	}

	var generated int
	var interrupted bool
	if scope == ScopeHome {
		generated, err = s.buildHome(ctx, domain, prefix)
	} else {
		generated, interrupted, err = s.buildList(ctx, domain, prefix, scope, limit, shouldStop)
	}
	if err != nil {
		return Result{}, err
	}

	return Result{
		Scope:       scope,
		Domain:      domain,
		Generated:   generated,
		Limit:       limit,
		Interrupted: interrupted,
	}, nil
}

// canonicalDomain mirrors v11 DomainResolver::canonicalDomain() (no siteId):
// the first bind_type=site whitelist row, falling back to the normalized
// site.url host; "" when neither exists (the "no_domain" skip).
func (s *Service) canonicalDomain(ctx context.Context) (string, error) {
	rows, err := s.domains.Rows(ctx)
	if err != nil {
		return "", err
	}
	mainDomain, err := s.domains.MainDomain(ctx)
	if err != nil {
		return "", err
	}
	return seo.CanonicalDomain(rows, mainDomain, nil), nil
}

// buildHome mirrors v11 buildHome: a single artifact for the bare root path,
// then the manifest (always complete — a single write cannot be interrupted).
func (s *Service) buildHome(ctx context.Context, domain, prefix string) (int, error) {
	path := "/"
	meta, err := s.meta.Meta(ctx, path, nil)
	if err != nil {
		return 0, err
	}
	key := artifactKey(prefix, domain, ScopeHome, "index")
	payload := homeArtifact{
		Domain:      domain,
		Scope:       ScopeHome,
		Path:        path,
		Meta:        metaJSONFrom(meta),
		GeneratedAt: s.clock().Format(timeLayout),
	}
	if err := s.writePayload(ctx, key, payload); err != nil {
		return 0, err
	}
	if err := s.writeManifest(ctx, prefix, domain, ScopeHome, []string{key}, true); err != nil {
		return 0, err
	}
	return 1, nil
}

// contentRow is the folded type/vod row shape the list loop consumes.
type contentRow struct {
	id int64
	en string
}

// buildList mirrors v11 buildList: the type/vod shared batch loop with the
// cursor, the remaining-budget clip, the per-artifact interruption check and
// the complete-only manifest write.
func (s *Service) buildList(ctx context.Context, domain, prefix, scope string, limit int, shouldStop func() bool) (generated int, interrupted bool, err error) {
	keys := make([]string, 0, limit)
	lastID := int64(0)

	fetch := func(afterID int64, n int) ([]contentRow, error) {
		if scope == ScopeType {
			rows, err := s.content.FetchTypes(ctx, afterID, n)
			if err != nil {
				return nil, err
			}
			out := make([]contentRow, len(rows))
			for i, r := range rows {
				out[i] = contentRow{id: r.ID, en: r.EN}
			}
			return out, nil
		}
		rows, err := s.content.FetchVods(ctx, afterID, n)
		if err != nil {
			return nil, err
		}
		out := make([]contentRow, len(rows))
		for i, r := range rows {
			out[i] = contentRow{id: r.ID, en: r.EN}
		}
		return out, nil
	}

	for len(keys) < limit {
		remaining := limit - len(keys)
		batch := dbBatchSize
		if remaining < batch {
			batch = remaining
		}

		rows, err := fetch(lastID, batch)
		if err != nil {
			return 0, false, err
		}
		if len(rows) == 0 {
			break
		}

		stop := false
		for _, r := range rows {
			if shouldStop() {
				interrupted = true
				stop = true
				break
			}
			key, err := s.writeArtifact(ctx, domain, prefix, scope, r.id, r.en)
			if err != nil {
				return 0, false, err
			}
			keys = append(keys, key)
			if len(keys) >= limit {
				stop = true
				break
			}
		}
		if stop {
			break
		}
		lastID = rows[len(rows)-1].id
	}

	if err := s.writeManifest(ctx, prefix, domain, scope, keys, !interrupted); err != nil {
		return 0, false, err
	}
	return len(keys), interrupted, nil
}

// writeArtifact builds one artifact's path through url_rule, renders its meta,
// writes the JSON object and returns the key. The path is built with the same
// UrlRuleService::build / resolveAlias combination the sitemap builder uses, so
// the artifact's top-level path field and its meta.canonical can never disagree
// (v11 阶段 19 批次四验收返工).
func (s *Service) writeArtifact(ctx context.Context, domain, prefix, scope string, id int64, rawAlias string) (string, error) {
	var path, key string
	var payload any

	if scope == ScopeType {
		alias, err := s.urlRule.ResolveAlias(urlrule.KindType, id, rawAlias)
		if err != nil {
			return "", err
		}
		path, err = s.urlRule.Build(ctx, urlrule.KindType, urlrule.Params{"id": id, "en": alias})
		if err != nil {
			return "", err
		}
		meta, err := s.meta.Meta(ctx, path, nil)
		if err != nil {
			return "", err
		}
		payload = typeArtifact{
			Domain:      domain,
			Scope:       ScopeType,
			TypeID:      id,
			EN:          rawAlias,
			Path:        path,
			Meta:        metaJSONFrom(meta),
			GeneratedAt: s.clock().Format(timeLayout),
		}
		key = artifactKey(prefix, domain, ScopeType, strconv.FormatInt(id, 10))
	} else {
		alias, err := s.urlRule.ResolveAlias(urlrule.KindVod, id, rawAlias)
		if err != nil {
			return "", err
		}
		path, err = s.urlRule.Build(ctx, urlrule.KindVod, urlrule.Params{"id": id, "en": alias})
		if err != nil {
			return "", err
		}
		meta, err := s.meta.Meta(ctx, path, nil)
		if err != nil {
			return "", err
		}
		payload = vodArtifact{
			Domain:      domain,
			Scope:       ScopeVod,
			ID:          id,
			Path:        path,
			Meta:        metaJSONFrom(meta),
			GeneratedAt: s.clock().Format(timeLayout),
		}
		key = artifactKey(prefix, domain, ScopeVod, strconv.FormatInt(id, 10))
	}

	return key, s.writePayload(ctx, key, payload)
}

// writePayload marshals and writes one artifact. json.Marshal emits UTF-8
// verbatim and never escapes '/', matching v11 json_encode with
// JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES.
func (s *Service) writePayload(ctx context.Context, key string, payload any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("static:build 产物序列化失败 key=%s: %w", key, err)
	}
	return s.store.Write(ctx, key, b)
}

// writeManifest writes the manifest and cleans up stale artifacts, but only
// when complete is true — an interrupted run leaves the previous manifest (and
// therefore the previous published artifact set) untouched (v11's
// `$complete` gate).
func (s *Service) writeManifest(ctx context.Context, prefix, domain, scope string, keys []string, complete bool) error {
	if !complete {
		return nil
	}
	mkey := manifestKey(prefix, domain, scope)
	previousKeys := s.readManifestKeys(ctx, mkey)

	manifest := manifestJSON{
		Domain:      domain,
		Scope:       scope,
		GeneratedAt: s.clock().Format(timeLayout),
		Count:       len(keys),
		Keys:        keys,
	}
	if err := s.writePayload(ctx, mkey, manifest); err != nil {
		return err
	}

	for _, stale := range diffKeys(previousKeys, keys) {
		if err := s.store.Delete(ctx, stale); err != nil {
			// v11: stale cleanup is best-effort; a failed delete is a warning,
			// not a build failure.
			continue
		}
	}
	return nil
}

// readManifestKeys reads a previous manifest's key list; a missing/unreadable/
// non-object manifest degrades to no previous keys (v11 readManifest's
// catch-any + is_array gate).
func (s *Service) readManifestKeys(ctx context.Context, mkey string) []string {
	raw, err := s.store.Read(ctx, mkey)
	if err != nil {
		return nil
	}
	var m manifestJSON
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil
	}
	return m.Keys
}

// diffKeys returns the keys in previous that are absent from current (v11
// array_diff($previousKeys, $keys)) — the stale artifacts to delete.
func diffKeys(previous, current []string) []string {
	cur := make(map[string]bool, len(current))
	for _, k := range current {
		cur[k] = true
	}
	out := make([]string, 0, len(previous))
	for _, k := range previous {
		if !cur[k] {
			out = append(out, k)
		}
	}
	return out
}

// ——— JSON payload shapes (field order mirrors v11 json_encode insertion
// order, so the artifact/manifest keys are stable for consumers) ———

// homeArtifact is the scope=home payload (v11 buildHome).
type homeArtifact struct {
	Domain      string   `json:"domain"`
	Scope       string   `json:"scope"`
	Path        string   `json:"path"`
	Meta        metaJSON `json:"meta"`
	GeneratedAt string   `json:"generated_at"`
}

// typeArtifact is the scope=type payload (v11 writeArtifact's type branch).
type typeArtifact struct {
	Domain      string   `json:"domain"`
	Scope       string   `json:"scope"`
	TypeID      int64    `json:"type_id"`
	EN          string   `json:"en"`
	Path        string   `json:"path"`
	Meta        metaJSON `json:"meta"`
	GeneratedAt string   `json:"generated_at"`
}

// vodArtifact is the scope=vod payload (v11 writeArtifact's vod branch).
type vodArtifact struct {
	Domain      string   `json:"domain"`
	Scope       string   `json:"scope"`
	ID          int64    `json:"id"`
	Path        string   `json:"path"`
	Meta        metaJSON `json:"meta"`
	GeneratedAt string   `json:"generated_at"`
}

// manifestJSON is the {prefix}/{domain}/{scope}/manifest.json payload (v11
// writeManifest).
type manifestJSON struct {
	Domain      string   `json:"domain"`
	Scope       string   `json:"scope"`
	GeneratedAt string   `json:"generated_at"`
	Count       int      `json:"count"`
	Keys        []string `json:"keys"`
}

// metaJSON is the GET /api/seo/meta payload shape as embedded in an artifact.
// Canonical and OG.URL are pointers so an untrusted/missing canonical is
// emitted as JSON null, exactly like v11's `'canonical' => $canonical` when
// $canonical is null; the alternate/hreflang slices are always non-nil so an
// empty set is emitted as `[]` (v11 initializes them to empty arrays).
type metaJSON struct {
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Keywords    string          `json:"keywords"`
	Canonical   *string         `json:"canonical"`
	Alternate   []alternateJSON `json:"alternate"`
	Hreflang    []hreflangJSON  `json:"hreflang"`
	OG          ogJSON          `json:"og"`
}

type alternateJSON struct {
	Domain string `json:"domain"`
	Href   string `json:"href"`
	Media  string `json:"media"`
}

type hreflangJSON struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

type ogJSON struct {
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Type        string  `json:"type"`
	URL         *string `json:"url"`
}

// metaJSONFrom converts a seometa.Meta into the artifact's JSON shape. An empty
// canonical/og.url becomes null; an empty alternate/hreflang set becomes [].
func metaJSONFrom(m seometa.Meta) metaJSON {
	out := metaJSON{
		Title:       m.Title,
		Description: m.Description,
		Keywords:    m.Keywords,
		Alternate:   []alternateJSON{},
		Hreflang:    []hreflangJSON{},
	}
	if m.Canonical != "" {
		c := m.Canonical
		out.Canonical = &c
	}
	for _, a := range m.Alternate {
		out.Alternate = append(out.Alternate, alternateJSON{Domain: a.Domain, Href: a.Href, Media: a.Media})
	}
	for _, h := range m.Hreflang {
		out.Hreflang = append(out.Hreflang, hreflangJSON{Lang: h.Lang, Href: h.Href})
	}
	out.OG = ogJSON{Title: m.OG.Title, Description: m.OG.Description, Type: m.OG.Type}
	if m.OG.URL != "" {
		u := m.OG.URL
		out.OG.URL = &u
	}
	return out
}
