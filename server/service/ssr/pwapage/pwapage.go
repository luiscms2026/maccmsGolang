// Package pwapage is the PWA01 entry point: a thin wrapper over the existing
// D05 PWA service (server/service/ssr/pwa). PWA01 is served by pwa.Service —
// Manifest (manifest.json, JSON), ServiceWorker (sw.js, JS) and OfflineHtml
// (the offline page, HTML). All three are non-resolve content types served
// directly by the integrator; this package only provides a typed wrapper so
// the PWA01 surface has a single import point.
package pwapage

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pwa"
)

// Service wraps the production PWA service.
type Service struct {
	pwa *pwa.Service
}

// New returns a Service over the given pwa.Service.
func New(p *pwa.Service) *Service { return &Service{pwa: p} }

var errNoService = errors.New("pwapage: no pwa service wired")

// Manifest returns the web manifest JSON bytes and content type.
func (s *Service) Manifest(ctx context.Context, siteID *int64, dir string) ([]byte, string, error) {
	if s.pwa == nil {
		return nil, "", errNoService
	}
	return s.pwa.Manifest(ctx, siteID, dir)
}

// ServiceWorker returns the service-worker JS bytes and content type.
func (s *Service) ServiceWorker(dir string) ([]byte, string, error) {
	if s.pwa == nil {
		return nil, "", errNoService
	}
	return s.pwa.ServiceWorker(dir)
}

// OfflineHtml returns the offline page HTML bytes and content type.
func (s *Service) OfflineHtml(requestedLang string) ([]byte, string, error) {
	if s.pwa == nil {
		return nil, "", errNoService
	}
	return s.pwa.OfflineHtml(requestedLang)
}
