package cachegate

import (
	"context"
	"fmt"
)

// HomeTag is the page-cache invalidation tag of the home/listing pages,
// mirroring v11 PageCacheInvalidator::HOME_TAG ('home'). It is the same value
// the sibling mappage package exposes (mappage.HomeTag): every content
// save/delete that invalidates the home/listing also invalidates /map.
const HomeTag = "home"

// TagInvalidator is the invalidation boundary: it deletes every page-cache key
// registered under a tag and returns the number deleted. *cachestore.Service
// satisfies it (InvalidateTag); unlike Get/Put, its failure is an explicit
// error (cache.md §5/§8: invalidateTag must surface, not silently drop).
type TagInvalidator interface {
	InvalidateTag(ctx context.Context, tag string) (int, error)
}

// Invalidator is the page-cache tag invalidation entry point, mirroring v11
// app/common/service/PageCacheInvalidator.php. It owns the tag-name grammar
// (cache.md §5) and the semantic invalidation methods the content-domain
// services call after a successful save/delete. The actual key deletion is
// delegated to the store's InvalidateTag, so invalidation stays event-driven
// rather than TTL-driven.
type Invalidator struct {
	store TagInvalidator
}

// NewInvalidator returns an Invalidator over the given tag-invalidation
// boundary (in production, a *cachestore.Service). A nil store makes every
// invalidation a no-op returning zero and a nil error — a safe construction
// default, but the integrator must wire the real adapter for invalidation to
// take effect.
func NewInvalidator(store TagInvalidator) *Invalidator {
	return &Invalidator{store: store}
}

// The tag-name grammar (cache.md §5), mirroring v11 PageCacheInvalidator's
// static tag builders. They are plain functions so content-domain services can
// build the same names without importing the service wiring.

// ContentTag builds a single content detail tag (content:{domain}:{id}).
func ContentTag(domain string, id int) string {
	return fmt.Sprintf("content:%s:%d", domain, id)
}

// CategoryTag builds a category list tag (category:{domain}:{categoryId}).
func CategoryTag(domain string, categoryID int) string {
	return fmt.Sprintf("category:%s:%d", domain, categoryID)
}

// SitemapShardTag builds a sitemap shard tag (sitemap:shard:{n}).
func SitemapShardTag(shard int) string {
	return fmt.Sprintf("sitemap:shard:%d", shard)
}

// TypeTag builds a category metadata page tag (type:{typeId}).
func TypeTag(typeID int) string {
	return fmt.Sprintf("type:%d", typeID)
}

// DomainTag builds the whole-domain tag (domain:{domain}).
func DomainTag(domain string) string {
	return fmt.Sprintf("domain:%s", domain)
}

// InvalidateContent invalidates a single content item's detail page, its
// category list page (when categoryID is non-nil) and the home tag, mirroring
// v11 invalidateContent() (content:{domain}:{id}, category:{domain}:{categoryId},
// home). A failure is returned as an explicit error, mirroring v11's
// invalidateTag throwing rather than silently dropping; earlier successful
// tag deletions in the sequence are already committed (the same partial-
// invalidation semantics as v11's sequential calls).
func (i *Invalidator) InvalidateContent(ctx context.Context, domain string, id int, categoryID *int) error {
	if err := i.invalidate(ctx, ContentTag(domain, id)); err != nil {
		return err
	}
	if categoryID != nil {
		if err := i.invalidate(ctx, CategoryTag(domain, *categoryID)); err != nil {
			return err
		}
	}
	return i.invalidate(ctx, HomeTag)
}

// InvalidateHome invalidates the home tag (home).
func (i *Invalidator) InvalidateHome(ctx context.Context) error {
	return i.invalidate(ctx, HomeTag)
}

// InvalidateType invalidates a category metadata page (type:{typeId}).
func (i *Invalidator) InvalidateType(ctx context.Context, typeID int) error {
	return i.invalidate(ctx, TypeTag(typeID))
}

// InvalidateDomain invalidates every cached page under a DNS domain
// (domain:{domain}) and returns the number of keys deleted. A zero count with
// a nil error is a normal case (the domain currently has no cached entries),
// not a failure — mirroring v11 invalidateDomain.
func (i *Invalidator) InvalidateDomain(ctx context.Context, domain string) (int, error) {
	if i.store == nil {
		return 0, nil
	}
	return i.store.InvalidateTag(ctx, DomainTag(domain))
}

// InvalidateSitemapShard invalidates a sitemap shard (sitemap:shard:{n}).
func (i *Invalidator) InvalidateSitemapShard(ctx context.Context, shard int) error {
	return i.invalidate(ctx, SitemapShardTag(shard))
}

// invalidate maps a tag name to the store's InvalidateTag and drops the
// deleted-key count (the v11 void methods do not report it).
func (i *Invalidator) invalidate(ctx context.Context, tag string) error {
	if i.store == nil {
		return nil
	}
	_, err := i.store.InvalidateTag(ctx, tag)
	return err
}
