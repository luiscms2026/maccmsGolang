package cachepolicy

// Request carries the request context shared by resolve, replay and backfill.
type Request struct {
	// ThemeDesignPreview is true while the theme designer preview is active
	// (v11: $request->themeDesignPreview !== null). A preview request must
	// render fresh output and never read from or write to the page cache.
	ThemeDesignPreview bool `json:"theme_design_preview"`
	AjaxTemplate       bool `json:"ajax_template,omitempty"`
	HtmxRequest        bool `json:"htmx_request,omitempty"`
	// Authenticated is the login state (v11 auth0/auth1). It is a single bit,
	// never a user id.
	Authenticated bool `json:"authenticated"`
	// PopedomFilter is true when content_list.popedom_filter is enabled; only
	// then does the login state force a full cache bypass (condition 5).
	PopedomFilter bool `json:"popedom_filter"`
}

// RenderOnly reports whether the request must bypass the page cache entirely:
// previews, fragments and group-specific pages cannot share full-page bytes.
// The licence also checks the resolved domain and significant query keys.
func (p Policy) RenderOnly(r Request) bool {
	return r.ThemeDesignPreview || r.AjaxTemplate || r.HtmxRequest || (r.Authenticated && r.PopedomFilter)
}

// Shared reports whether the response may be written to the shared cache,
// mirroring cache.md §2 condition 7 / §6:
//
//	shared = enabled && !(authenticated && disable_for_authenticated)
//
// When Shared is false the gate still renders the response but must not put()
// it, so personalised data is never published to the shared cache. In
// particular the default disable_for_authenticated=true means an authenticated
// request never writes, while it may still read (the corresponding key was
// never written for auth1 requests, cache.md §2).
func (p Policy) Shared(r Request) bool {
	return p.enabled && !(r.Authenticated && p.disableForAuthenticated)
}
