package resolve

import (
	"context"
	"maps"
)

// WithPreviewVerifier accepts only a token bound to an installed theme.
func (s *Service) WithPreviewVerifier(verify func(context.Context, string, string) bool) *Service {
	s.preview = verify
	return s
}

// Preview controls are never content filters, canonical parameters or licence
// fields. An internal bypass flag alone cannot switch the active pack.
func (s *Service) preparePreview(ctx context.Context, site *Site, req *Request) *Site {
	last := func(key string) string {
		if values := req.Query[key]; len(values) > 0 {
			return values[len(values)-1]
		}
		return ""
	}
	flag, theme, token := last("td_preview"), last("td_theme"), last("td_pt")
	var cloned bool
	for _, key := range []string{"td_preview", "td_theme", "td_pt", "td_member_mock", "td_pb_edit", "_td"} {
		if _, ok := req.Query[key]; ok {
			if !cloned {
				req.Query = maps.Clone(req.Query)
				cloned = true
			}
			delete(req.Query, key)
		}
	}
	if site == nil || flag == "" || flag == "0" || token == "" || s.preview == nil || !s.preview(ctx, token, theme) {
		return site
	}
	req.ThemeDesignPreview = true
	local := *site
	local.Template = theme
	return &local
}
