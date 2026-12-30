// Package rsspage is the RSS01 entry point: a thin wrapper over the existing
// D05 RSS feed service (server/service/ssr/rssfeed). RSS01 is served by
// rssfeed.Service.Feed, which already implements the v11 RssFeedService::feed
// rejection order (variant -> map site -> site existence -> canonical domain/
// scheme trust) and the per-variant feed render.
//
// RSS is an XML content type (application/rss+xml), not an HTML page, so it is
// NOT routed through the resolve.ContentResolver (which serves HTML). The
// integrator wires the RSS routes (/rss, /rss/:variant, /:kind/rss/:id)
// directly to rssfeed.Service.Feed. This package only provides a typed wrapper
// so the RSS01 surface has a single import point.
package rsspage

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/rssfeed"
)

// Service wraps the production RSS feed service.
type Service struct {
	feed *rssfeed.Service
}

// New returns a Service over the given rssfeed.Service.
func New(feed *rssfeed.Service) *Service { return &Service{feed: feed} }

// Feed renders the feed for a variant / map directory / site.
func (s *Service) Feed(ctx context.Context, variant, mapDir string, siteID *int64, requestDomain string) (string, error) {
	if s.feed == nil {
		return "", rssfeed.ErrNotFound
	}
	return s.feed.Feed(ctx, variant, mapDir, siteID, requestDomain)
}
