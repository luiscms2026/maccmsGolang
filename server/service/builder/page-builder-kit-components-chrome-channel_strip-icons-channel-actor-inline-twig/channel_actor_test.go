package channelactorinline

import (
	"bytes"
	"strings"
	"testing"
)

// TestRenderMatchesV11 asserts the fragment is the byte-faithful v11
// channel-actor inline body.
func TestRenderMatchesV11(t *testing.T) {
	const want = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M12 3l2.2 4.5 5 .7-3.6 3.5.9 5L12 14.8 7.5 16.7l.9-5L4.8 8.2l5-.7L12 3z"/>
</svg>
`
	var buf bytes.Buffer
	if err := Render(&buf); err != nil {
		t.Fatalf("Render: %v", err)
	}
	if strings.TrimRight(buf.String(), "\n") != strings.TrimRight(want, "\n") {
		t.Fatalf("render differs from v11 inline body:\n got: %q\nwant: %q", buf.String(), want)
	}
}

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.Name != "channel-actor" || m.Component != "channel_strip" || m.Category != "chrome" || m.Mode != "inline" {
		t.Fatalf("Component() = %+v", m)
	}
	if m.Path != "page-builder-kit/components/chrome/channel_strip/icons/channel-actor.inline.twig" {
		t.Fatalf("Path = %q", m.Path)
	}
}
