// Package resourcehub implements the D10 资源中心编排（ResourceHubService）slice:
// the v11 resource-center orchestration that glues the cloud catalog, the
// ext_provider custom sites and the collect rows into the admin resource-center
// view, and enforces the "known URL" gate behind
// POST /admin/resource-center/check and the five one-click actions
// (quick-collect / auto-config / auto-player / sync-types / add-timing).
//
// The gate mirrors v11 ResourceHubService::resolveKnownUrl
// (app/common/service/resourcehub/ResourceHubService.php:96): a URL is only
// eligible when it appears in the cloud catalog ∪ ext_provider ∪ collect sets.
// The pure matching logic lives in the sibling sourcecheck package
// (sourcecheck.Resolve); this package materializes the three source sets from
// its injected Store/CatalogFetcher, then delegates the match to
// sourcecheck.Resolve and returns its ErrUnknownURL verbatim (machine code
// resource_hub_unknown_url, HTTP 422). An ineligible URL is therefore never
// handed to the outbound source client — the endpoint cannot degrade into an
// arbitrary address scanner (plan §2.2 / domain G5).
//
// The one-click actions mirror v11 ResourceHubActionService / ResourceHubPlayerService
// (issue #775 / #257): each first runs the known-URL determination (check and
// auto-player resolve the context directly; sync-types / auto-config /
// quick-collect / add-timing first ensure a collect row via ensureCollect,
// which reuses the same three sets), then reuses the existing services —
// collectcfg (collect row creation), synctypes (category sync / auto-bind),
// extprovider (provider list), source (outbound probe) and playerconfig
// (D02 player dictionary creation) — through injected interfaces. No real
// source, database or network is touched: persistence and transport are
// expressed as interfaces so tests run against synthetic values only.
//
// Out of scope (kept for the integrator): the HTTP handlers and route
// registration for V28988–V29670, the Casbin permission points
// (ext.read/ext.create/player.create/collect.update/custom_schedule_task.create),
// the GORM adapters, the cloud catalog HTTP client + AES decryption + cache
// fallback (the CatalogFetcher is injected), and the custom schedule task
// persistence (the TaskCreator is injected).
package resourcehub

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/collectcfg"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/extprovider"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/sitecheck"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/source"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/sourcecheck"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/synctypes"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/playerconfig"
)

// Machine codes carried by this package's errors. They match the v11 error
// strings so the HTTP adapter can map them 1:1 to 422/502 responses. The
// unknown-URL code is aliased from sourcecheck (the package that owns the
// eligibility match); the remaining three are introduced here.
const (
	CodeUnknownURL        = sourcecheck.CodeUnknownURL // "resource_hub_unknown_url"
	CodeNoPlayerFound     = "resource_hub_no_player_found"
	CodeValidation        = "validation_failed"
	CodeTaskNameDuplicate = "custom_schedule_task_name_duplicate"
)

// Sentinel errors introduced by this package.
var (
	ErrNoPlayerFound     = errors.New("resourcehub: resource_hub_no_player_found")
	ErrValidation        = errors.New("resourcehub: validation_failed")
	ErrTaskNameDuplicate = errors.New("resourcehub: custom_schedule_task_name_duplicate")
)

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors or one carried by a reused package. It fans out to the
// reused packages' Code functions after checking this package's own sentinels,
// so an HTTP adapter needs only this single mapping hook.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrNoPlayerFound):
		return CodeNoPlayerFound
	case errors.Is(err, ErrValidation):
		return CodeValidation
	case errors.Is(err, ErrTaskNameDuplicate):
		return CodeTaskNameDuplicate
	}
	if c := sourcecheck.Code(err); c != "" {
		return c
	}
	if c := source.Code(err); c != "" {
		return c
	}
	if c := sitecheck.Code(err); c != "" {
		return c
	}
	if c := collectcfg.Code(err); c != "" {
		return c
	}
	if c := synctypes.Code(err); c != "" {
		return c
	}
	if c := playerconfig.Code(err); c != "" {
		return c
	}
	if c := extprovider.Code(err); c != "" {
		return c
	}
	return ""
}

// urlMaxLength mirrors v11 ResourceCenter::check/urlParam (mb_strlen($url) > 255).
const urlMaxLength = 255

// Site is one resource-hub site (cloud catalog or ext_provider custom site),
// unified to the v11 collect-type numbering (Type: 1=JSON, 2=XML).
type Site struct {
	Name      string
	URL       string
	Type      int    // v11 collect type: 1=JSON, 2=XML
	Mid       int    // custom only; 0 for cloud (resolveMid infers from category)
	Category  string // cloud category, or "custom"
	Recommend int
	Verified  int
	Remark    string
	AppID     string // custom only
	AppKey    string // custom only
	Param     string // custom only
}

// Health is the latest resource_site_check result for a URL (v11 enrich health
// shape). The zero value is the "never checked" default (status 0, nil
// checked_at/latency, empty error).
type Health struct {
	Status    int
	CheckedAt *string
	LatencyMs *int
	Error     string
}

// CatalogItem is an enriched catalog site (v11 ResourceHubService::enrich).
type CatalogItem struct {
	Name      string
	URL       string
	Type      int
	Category  string
	Recommend int
	Verified  int
	Remark    string
	Health    Health
	CollectID *int64 // nil when the URL is not yet in collect
}

// CatalogGroup is one category of the merged catalog.
type CatalogGroup struct {
	Category string
	Sites    []CatalogItem
}

// Catalog is the Catalog() return shape.
type Catalog struct {
	Groups           []CatalogGroup
	CloudUnavailable bool
}

// CheckResult is the Check return shape (v11 ResourceCenter::check).
type CheckResult struct {
	URL         string
	CheckStatus int // sitecheck.StatusOk (1)
	CheckedAt   string
	LatencyMs   int
	Total       int
}

// EnsureResult is the ensureCollect return shape (collect_id + collect_created).
type EnsureResult struct {
	CollectID      int64
	CollectCreated bool
}

// PlayerResult is the autoAdd return shape (players + added).
type PlayerResult struct {
	Players []string
	Added   int
}

// SyncTypesResult is the SyncTypes return shape.
type SyncTypesResult struct {
	CollectID      int64
	CollectCreated bool
	Added          int
	Skipped        int
	Message        string
}

// AutoConfigResult is the AutoConfig return shape.
type AutoConfigResult struct {
	CollectID      int64
	CollectCreated bool
	Bound          int
	Total          int
	Players        []string
	PlayersAdded   int
}

// TimingResult is the AddTiming return shape.
type TimingResult struct {
	CollectID      int64
	CollectCreated bool
	Task           map[string]any
}

// CatalogFetcher fetches the cloud catalog sites (v11
// ResourceHubCatalogService::fetchSites). It returns the already-translated
// sites (v11 type numbering) and cloudUnavailable=true when the cloud is
// unreachable and no backup cache exists (the catalog degrades to empty, never
// an error). err is a real store/transport failure that must surface.
type CatalogFetcher interface {
	Fetch(ctx context.Context) (sites []Site, cloudUnavailable bool, err error)
}

// Service orchestrates the resource-center endpoints.
type Service struct {
	store     Store
	collect   *collectcfg.Service
	types     *synctypes.Service
	players   *playerconfig.Service
	providers *extprovider.Service
	client    *source.CollectSourceClient
	getter    source.Getter
	checks    *sitecheck.Service
	catalog   CatalogFetcher
	tasks     TaskCreator
	now       func() time.Time
}

// Config carries the injected dependencies for a Service.
type Config struct {
	// Store materializes the collect/custom source sets and the catalog
	// enrichment lookups (collect ids by URL, health by URL).
	Store Store
	// Collect is the reused collectcfg service (collect row creation).
	Collect *collectcfg.Service
	// Types is the reused synctypes service (category sync / auto-bind).
	Types *synctypes.Service
	// Players is the reused playerconfig service (D02 player dictionary).
	Players *playerconfig.Service
	// Providers is the reused extprovider service (read-only provider list).
	Providers *extprovider.Service
	// Getter is the outbound transport (source.Getter). The source
	// CollectSourceClient is derived from it via source.New.
	Getter source.Getter
	// Checks is the reused sitecheck service (health recording).
	Checks *sitecheck.Service
	// Catalog fetches the cloud catalog sites.
	Catalog CatalogFetcher
	// Tasks creates the custom schedule task (add-timing).
	Tasks TaskCreator
	// Now supplies wall-clock time for latency measurement (nil → time.Now).
	Now func() time.Time
}

// New returns a Service over the given dependencies.
func New(c Config) *Service {
	now := c.Now
	if now == nil {
		now = time.Now
	}
	return &Service{
		store:     c.Store,
		collect:   c.Collect,
		types:     c.Types,
		players:   c.Players,
		providers: c.Providers,
		client:    source.New(c.Getter),
		getter:    c.Getter,
		checks:    c.Checks,
		catalog:   c.Catalog,
		tasks:     c.Tasks,
		now:       now,
	}
}

// validateURL mirrors v11 ResourceCenter::urlParam/check: non-empty, <=255 runes.
func validateURL(u string) error {
	if u == "" || utf8.RuneCountInString(u) > urlMaxLength {
		return ErrValidation
	}
	return nil
}

// validateType mirrors v11 ResourceCenter::typeParam/check: type in {1,2}.
func validateType(t int) error {
	if t != source.TypeJSON && t != source.TypeXML {
		return ErrValidation
	}
	return nil
}

// resolve materializes the three source sets and delegates the eligibility
// match to sourcecheck.Resolve, returning its context or its ErrUnknownURL
// verbatim.
func (s *Service) resolve(ctx context.Context, rawURL string, requestedType int) (sourcecheck.Context, error) {
	collect, err := s.store.Collects(ctx)
	if err != nil {
		return sourcecheck.Context{}, err
	}
	customs, err := s.store.Customs(ctx)
	if err != nil {
		return sourcecheck.Context{}, err
	}
	cloudSites, _, err := s.catalog.Fetch(ctx)
	if err != nil {
		return sourcecheck.Context{}, err
	}

	customEntries := make([]sourcecheck.Entry, 0, len(customs))
	for _, site := range customs {
		customEntries = append(customEntries, sourcecheck.Entry{
			URL: site.URL, Type: site.Type, AppID: site.AppID, AppKey: site.AppKey, Param: site.Param,
		})
	}
	cloudEntries := make([]sourcecheck.Entry, 0, len(cloudSites))
	for _, site := range cloudSites {
		cloudEntries = append(cloudEntries, sourcecheck.Entry{URL: site.URL, Type: site.Type})
	}

	return sourcecheck.Resolve(rawURL, requestedType, collect, customEntries, cloudEntries)
}

// Check mirrors v11 ResourceCenter::check: validate, resolve the known-URL
// gate, probe ac=list through the source client, and record the health result.
// An ineligible URL returns sourcecheck.ErrUnknownURL (422) before any outbound
// probe is issued.
func (s *Service) Check(ctx context.Context, rawURL string, requestedType int) (*CheckResult, error) {
	if err := validateURL(rawURL); err != nil {
		return nil, err
	}
	if err := validateType(requestedType); err != nil {
		return nil, err
	}

	ctx2, err := s.resolve(ctx, rawURL, requestedType)
	if err != nil {
		return nil, err
	}

	site := source.Collect{
		URL:    rawURL,
		Type:   ctx2.Type,
		AppID:  ctx2.AppID,
		AppKey: ctx2.AppKey,
		Param:  ctx2.Param,
		Mid:    source.MidVod,
	}

	startedAt := s.now()
	page, err := s.client.FetchPage(ctx, site, source.PageParams{AC: source.ACList}, 1)
	if err != nil {
		kind := classifySourceError(err)
		if _, recErr := s.checks.RecordCheckResult(ctx, rawURL, sitecheck.StatusFailed, nil, &kind); recErr != nil {
			return nil, recErr
		}
		return nil, source.ErrUnreachable
	}

	latencyMs := int(s.now().Sub(startedAt).Milliseconds())
	checkedAt, err := s.checks.RecordCheckResult(ctx, rawURL, sitecheck.StatusOk, &latencyMs, nil)
	if err != nil {
		return nil, err
	}
	return &CheckResult{
		URL:         rawURL,
		CheckStatus: int(sitecheck.StatusOk),
		CheckedAt:   checkedAt,
		LatencyMs:   latencyMs,
		Total:       page.Total,
	}, nil
}

// classifySourceError maps a source-package failure onto the sitecheck health
// word. The source package collapses blocked/network/too-large onto the single
// ErrUnreachable sentinel and only retains the parse cause via ParseError, so
// this classifies ParseError as "parse" and every other unreachable cause as
// "network" (documented divergence: v11 also distinguishes blocked/too_large).
func classifySourceError(err error) sitecheck.CheckError {
	var pe *source.ParseError
	if errors.As(err, &pe) {
		return sitecheck.Parse
	}
	return sitecheck.Network
}

// Catalog mirrors v11 ResourceHubService::catalog: group the cloud sites by the
// fixed category order (unknown categories appended in first-appearance order),
// append the custom (ext_provider) sites as a trailing "custom" group, and
// enrich every site with its collect id and latest health.
func (s *Service) Catalog(ctx context.Context) (*Catalog, error) {
	sites, cloudUnavailable, err := s.catalog.Fetch(ctx)
	if err != nil {
		return nil, err
	}
	groups := groupSites(sites)

	customs, err := s.store.Customs(ctx)
	if err != nil {
		return nil, err
	}

	urls := make([]string, 0, len(customs))
	for _, site := range customs {
		urls = append(urls, site.URL)
	}
	for _, g := range groups {
		for _, site := range g.sites {
			urls = append(urls, site.URL)
		}
	}
	urls = uniqueNonEmpty(urls)

	collectIDs, err := s.store.CollectIDsByURL(ctx, urls)
	if err != nil {
		return nil, err
	}
	healthByURL, err := s.store.HealthByURL(ctx, urls)
	if err != nil {
		return nil, err
	}

	out := &Catalog{CloudUnavailable: cloudUnavailable, Groups: make([]CatalogGroup, 0, len(groups)+1)}
	for _, g := range groups {
		items := make([]CatalogItem, 0, len(g.sites))
		for _, site := range g.sites {
			items = append(items, enrich(site, collectIDs, healthByURL))
		}
		out.Groups = append(out.Groups, CatalogGroup{Category: g.category, Sites: items})
	}
	customItems := make([]CatalogItem, 0, len(customs))
	for _, site := range customs {
		customItems = append(customItems, enrich(site, collectIDs, healthByURL))
	}
	out.Groups = append(out.Groups, CatalogGroup{Category: "custom", Sites: customItems})
	return out, nil
}

// ProviderItem is the v11 read-only provider-list projection of an ext_provider
// row (ResourceCenterService::listProviders minus last_sync).
type ProviderItem struct {
	ID      int64
	Code    string
	Name    string
	Enabled int
	Type    string
}

// ProvidersPage is the paginated provider list.
type ProvidersPage struct {
	Items []ProviderItem
	Total int64
}

// Providers mirrors v11 ResourceCenterService::listProviders (read-only): it
// reuses extprovider.Service.List and projects each row to the admin-facing
// shape (id/code/name/enabled/type). The last_sync enrichment (ext_sync_log
// latest row) is not yet wired — the ext_sync_log store lives outside this
// package and is the integrator's concern.
func (s *Service) Providers(ctx context.Context, page, perPage int) (*ProvidersPage, error) {
	p, err := s.providers.List(ctx, page, perPage)
	if err != nil {
		return nil, err
	}
	items := make([]ProviderItem, 0, len(p.Items))
	for _, it := range p.Items {
		items = append(items, ProviderItem{ID: it.ID, Code: it.Code, Name: it.Name, Enabled: it.Enabled, Type: it.Type})
	}
	return &ProvidersPage{Items: items, Total: p.Total}, nil
}

// findCatalogEntry mirrors v11 ResourceHubService::findCatalogEntry: search the
// custom (ext_provider) sites first, then the cloud catalog sites, for an exact
// URL match.
func (s *Service) findCatalogEntry(ctx context.Context, rawURL string) (Site, bool, error) {
	customs, err := s.store.Customs(ctx)
	if err != nil {
		return Site{}, false, err
	}
	for _, site := range customs {
		if site.URL == rawURL {
			return site, true, nil
		}
	}
	cloudSites, _, err := s.catalog.Fetch(ctx)
	if err != nil {
		return Site{}, false, err
	}
	for _, site := range cloudSites {
		if site.URL == rawURL {
			return site, true, nil
		}
	}
	return Site{}, false, nil
}

// addToCollect mirrors v11 ResourceHubService::addToCollect: the URL must
// appear in the cloud catalog ∪ ext_provider (else sourcecheck.ErrUnknownURL);
// an existing collect row with the same URL is returned as created=false;
// otherwise a collect row is created via collectcfg with name/url/type/mid only
// (v11 does not copy appid/appkey/param here — the probe reads those from the
// source set).
func (s *Service) addToCollect(ctx context.Context, rawURL string) (*EnsureResult, error) {
	entry, ok, err := s.findCatalogEntry(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, sourcecheck.ErrUnknownURL
	}

	row, err := s.store.FindCollectByURL(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	if row != nil {
		return &EnsureResult{CollectID: row.ID, CollectCreated: false}, nil
	}

	mid := resolveMid(entry)
	typ := entry.Type
	if typ == 0 {
		typ = source.TypeJSON
	}
	name := entry.Name
	item, err := s.collect.Create(ctx, collectcfg.Write{
		Name: &name,
		URL:  &rawURL,
		Type: &typ,
		Mid:  &mid,
	})
	if err != nil {
		return nil, err
	}
	return &EnsureResult{CollectID: item.ID, CollectCreated: true}, nil
}

// ensureCollect mirrors v11 ResourceHubService::ensureCollect: reuse an
// existing collect row with the same URL (even when the URL is absent from the
// catalog), otherwise addToCollect it.
func (s *Service) ensureCollect(ctx context.Context, rawURL string) (*EnsureResult, error) {
	row, err := s.store.FindCollectByURL(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	if row != nil {
		return &EnsureResult{CollectID: row.ID, CollectCreated: false}, nil
	}
	return s.addToCollect(ctx, rawURL)
}
