package channelstrip

import (
	"embed"
	"sort"
	"strings"
)

// iconFS embeds the seven channel_strip .svg files: the five img-mode desktop
// icons (channel-hot / channel-rank / channel-manga / channel-art /
// channel-topic) referenced by template.html via <img src>, plus the two family
// icons (channel-actor / channel-role) that complete the v11 channel_strip
// icon set. The four inline fragments (channel-live / channel-gbook /
// channel-map / chevron-down) are inlined in template.html and have no .svg
// serving need. The bytes are byte-faithful copies of the v11
// page-builder-kit/components/chrome/channel_strip/icons/*.svg files.
//
//go:embed icons/*.svg
var iconFS embed.FS

// DesktopIconNames returns the five img-mode icon names in the template's
// fixed order.
func DesktopIconNames() []string {
	return []string{"channel-hot", "channel-rank", "channel-manga", "channel-art", "channel-topic"}
}

// IconSVG returns the byte-faithful .svg body of one img-mode desktop icon by
// name (without a trailing newline). It reports false for an unknown name.
func IconSVG(name string) (string, bool) {
	name = strings.TrimSpace(name)
	if !strings.HasSuffix(name, ".svg") {
		name += ".svg"
	}
	b, err := iconFS.ReadFile("icons/" + name)
	if err != nil {
		return "", false
	}
	return strings.TrimRight(string(b), "\n"), true
}

// IconPaths returns the sorted list of embedded icon asset paths (relative to
// the iconFS root), for the asset-serving side and for tests.
func IconPaths() []string {
	entries, err := iconFS.ReadDir("icons")
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".svg") {
			out = append(out, "icons/"+e.Name())
		}
	}
	sort.Strings(out)
	return out
}
