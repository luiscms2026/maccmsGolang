package pwa

// Endpoint identifies one of the three PWA routes. The response-header policy
// is fixed per endpoint (v11 Pwa controller), so the integrator's HTTP
// handler can apply it without re-deriving which route it is serving.
type Endpoint int

const (
	// EndpointManifest is GET /pwa/manifest.json.
	EndpointManifest Endpoint = iota
	// EndpointServiceWorker is GET /pwa/sw.js.
	EndpointServiceWorker
	// EndpointOffline is GET /pwa/offline.
	EndpointOffline
)

// Headers is the fixed response-header policy for one endpoint. It is applied
// to both the 200 body and the 304 empty response (v11 Pwa::cached attaches
// the same headers to the 304).
type Headers struct {
	ContentType string
	// CacheControl is the Cache-Control value (public,max-age=3600 for
	// manifest/offline, no-cache for the service worker).
	CacheControl string
	// ServiceWorkerAllowed is "" except for the service worker, where it is
	// the fixed "/" scope.
	ServiceWorkerAllowed string
	// XContentTypeOptions is "nosniff" for the service worker only.
	XContentTypeOptions string
}

// HeadersFor returns the fixed response-header policy for an endpoint:
//
//	manifest: application/manifest+json, Cache-Control public,max-age=3600
//	sw:       application/javascript, no-cache, Service-Worker-Allowed /, nosniff
//	offline:  text/html, Cache-Control public,max-age=3600
func HeadersFor(e Endpoint) Headers {
	switch e {
	case EndpointServiceWorker:
		return Headers{
			ContentType:          ContentTypeSW,
			CacheControl:         CacheNoCache,
			ServiceWorkerAllowed: ServiceWorkerAllowed,
			XContentTypeOptions:  "nosniff",
		}
	case EndpointOffline:
		return Headers{
			ContentType:  ContentTypeOffline,
			CacheControl: CachePublicHour,
		}
	default:
		return Headers{
			ContentType:  ContentTypeManifest,
			CacheControl: CachePublicHour,
		}
	}
}
