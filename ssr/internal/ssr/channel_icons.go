package ssr

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"
)

// channelIconsFS embeds the five channel_strip desktop icon .svg files served
// by the SSR. The bytes are byte-faithful copies of the v11
// page-builder-kit/components/chrome/channel_strip/icons/*.svg files (the same
// bytes the server-side channelstrip package embeds); the SSR is a separate Go
// module and cannot import the server package, so it carries its own copy to
// serve the <img src> the server-rendered channel nav references.
//
//go:embed channel_icons/*.svg
var channelIconsFS embed.FS

// channelIconPrefix is the public URL prefix the server-rendered channel nav
// uses for its five desktop icons (path_tpl + page-builder-components/... with
// an empty path_tpl).
const channelIconPrefix = "/page-builder-components/channel_strip/icons/"

// serveChannelIcon serves one embedded channel_strip desktop icon .svg by name.
// It reports false when the request is not a channel-icon asset path.
func serveChannelIcon(w http.ResponseWriter, r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, channelIconPrefix) {
		return false
	}
	name := strings.TrimPrefix(r.URL.Path, channelIconPrefix)
	if name == "" || strings.Contains(name, "/") || !strings.HasSuffix(name, ".svg") {
		http.NotFound(w, r)
		return true
	}
	b, err := fs.ReadFile(channelIconsFS, "channel_icons/"+path.Clean(name))
	if err != nil {
		http.NotFound(w, r)
		return true
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	_, _ = w.Write(b)
	return true
}
