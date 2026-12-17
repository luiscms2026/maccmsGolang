// Package configpublish implements the D01 config-publish side-effect
// orchestration (01-admin.md E/G06): after a settings.Service.Update commits a
// scope write, it advances the `config` domain version and fans out the
// scope-conditional invalidation that v11 performs in
// ConfigService.php:3993-4009 and Config.php:104-125.
//
// The package is pure orchestration: it owns no persistence, no HTTP and no
// domain resolution. It consumes one narrow Cache boundary that is the union of
// the two cache contracts already established elsewhere in the module:
//
//   - themedisplay.Cache's per-domain version counter (BumpSeq / BumpDomain),
//     which drives the `config` and `type` cache domains;
//   - cachestore.Service's tag-based page-cache invalidation (InvalidateTag),
//     which drives the default-site page-cache invalidation through the
//     `domain:<domain>` tag (v11 PageCacheInvalidator::domainTag).
//
// The interface is structural: it imports neither package, so a production
// wiring layer can adapt a themedisplay cache plus a cachestore service (or any
// other implementation) without this package knowing about them. The settings
// package calls AfterWrite from Service.Update after the store write has
// committed; wiring that call (and resolving the default site's domains) is the
// integrator's job — this package only defines the contract and the
// orchestration.
package configpublish

import (
	"context"
	"errors"
	"fmt"
)

// Cache domains advanced by a config publish (v11 CacheKey domains).
const (
	// DomainConfig is the config cache domain; every config write bumps it so
	// all nodes re-read on the next access (v11 ConfigService.php:3993).
	DomainConfig = "config"
	// DomainType is the type cache domain; a lang.default change bumps it so
	// the cached public type tree / category pages drop their stale
	// default-language rendering (v11 ConfigService.php:4004-4009). Note: v11
	// bumps `type` on any lang-scope write; this slice narrows the trigger to
	// `default` per the task card's acceptance (改 default → type 失效).
	DomainType = "type"
)

// langDefaultKey is the `lang` scope field whose change carries the type-domain
// bump (v11 ConfigService.php:4004-4009).
const langDefaultKey = "default"

// templatePageCacheKeys are the `template` scope fields whose change alters
// every default-site page's rendering, requiring whole-domain page-cache
// invalidation (v11 Config.php:104-117: active/mobile_active/html_dir).
// v11's controller also fans out ads_dir / global mobile fallback on other
// keys; those are out of this slice's scope, which the task card narrows to
// exactly these three keys.
var templatePageCacheKeys = map[string]struct{}{
	"active":        {},
	"mobile_active": {},
	"html_dir":      {},
}

// defaultSiteInvalidationScopes are the scopes whose write invalidates the
// default site's page cache regardless of which key changed: comment/gbook
// toggle the detail-page comments section, so a stale cached page would keep
// rendering the old on/off state (v11 Config.php:120-124).
var defaultSiteInvalidationScopes = map[string]struct{}{
	"comment": {},
	"gbook":   {},
}

// ErrNilCache is returned by AfterWrite when the cache boundary is nil.
var ErrNilCache = errors.New("configpublish: nil cache")

// DomainTag returns the v11 PageCacheInvalidator::domainTag for a DNS domain:
// the page-cache tag under which every cached page of that domain is indexed.
// InvalidateTag(DomainTag(d)) invalidates all of d's cached pages.
func DomainTag(domain string) string { return "domain:" + domain }

// Cache is the invalidation boundary a config publish drives. It is the union
// of themedisplay.Cache (BumpSeq/BumpDomain) and cachestore.Service
// (InvalidateTag). MemoryCache in this package is a synthetic double for tests
// and local development; in production the wiring layer composes a
// themedisplay cache with a cachestore service into a type satisfying this
// interface.
type Cache interface {
	// BumpSeq returns the current version of domain without changing it
	// (themedisplay.Cache.BumpSeq).
	BumpSeq(ctx context.Context, domain string) (int64, error)
	// BumpDomain advances domain's version by one and drops its cached payload
	// (themedisplay.Cache.BumpDomain).
	BumpDomain(ctx context.Context, domain string) error
	// InvalidateTag deletes every page-cache key registered under tag and
	// returns the number deleted (cachestore.Service.InvalidateTag).
	InvalidateTag(ctx context.Context, tag string) (int, error)
}

// Event describes one committed settings write. The settings package builds it
// from the scope it just persisted and the normalized patch (the keys actually
// written).
type Event struct {
	// Scope is the config scope written (template/lang/comment/gbook/...).
	Scope string
	// ChangedKeys is the set of keys actually persisted. Order is irrelevant;
	// for a masked-out secret it must not appear (nothing was written).
	ChangedKeys []string
	// DefaultSiteDomains is the canonical and mobile DNS domains of the default
	// site (site_id=null), resolved by the caller through the domain resolver.
	// When default-site page-cache invalidation is required, each entry's
	// domain:<domain> tag is invalidated.
	DefaultSiteDomains []string
}

// AfterWrite applies the side effects of one committed settings write. It is
// called by settings.Service.Update after the store write has committed (the
// v11 ConfigService::update bumpDomain + Config::update controller
// orchestration, moved here so the settings slice stays unaware of page-cache
// concepts).
//
// Side effects:
//
//  1. Always bumpDomain('config') — the whole config domain version advances by
//     one, so every node re-reads on the next access.
//  2. template scope with active/mobile_active/html_dir among the changed keys,
//     or comment/gbook scope: invalidate the default site's page cache (each
//     DefaultSiteDomains entry's domain:<domain> tag).
//  3. lang scope with `default` among the changed keys: bumpDomain('type').
//
// Failure contract (mirrors themedisplay.Service.Update and cachestore's
// admin-triggered-writes rule): side-effect failures are collected and returned
// joined, so the caller knows the invalidation did not fully take effect and can
// surface it. A replay of the same write is safe: the store upsert is idempotent
// (the caller's concern), bumpDomain only advances a monotonic counter, and
// InvalidateTag of an already-empty tag set deletes zero keys with a nil error.
func AfterWrite(ctx context.Context, c Cache, evt Event) error {
	if c == nil {
		return ErrNilCache
	}

	var errs []error
	if err := c.BumpDomain(ctx, DomainConfig); err != nil {
		errs = append(errs, fmt.Errorf("configpublish: bump domain %q: %w", DomainConfig, err))
	}

	if evt.needsDefaultSiteInvalidation() {
		for _, d := range evt.DefaultSiteDomains {
			if _, err := c.InvalidateTag(ctx, DomainTag(d)); err != nil {
				errs = append(errs, fmt.Errorf("configpublish: invalidate default site domain %q: %w", d, err))
			}
		}
	}

	if evt.Scope == "lang" && hasKey(evt.ChangedKeys, langDefaultKey) {
		if err := c.BumpDomain(ctx, DomainType); err != nil {
			errs = append(errs, fmt.Errorf("configpublish: bump domain %q: %w", DomainType, err))
		}
	}

	return errors.Join(errs...)
}

// needsDefaultSiteInvalidation reports whether the event requires whole-domain
// page-cache invalidation for the default site.
func (e Event) needsDefaultSiteInvalidation() bool {
	if _, ok := defaultSiteInvalidationScopes[e.Scope]; ok {
		return true
	}
	if e.Scope == "template" {
		for _, k := range e.ChangedKeys {
			if _, ok := templatePageCacheKeys[k]; ok {
				return true
			}
		}
	}
	return false
}

// hasKey reports whether keys contains key.
func hasKey(keys []string, key string) bool {
	for _, k := range keys {
		if k == key {
			return true
		}
	}
	return false
}
