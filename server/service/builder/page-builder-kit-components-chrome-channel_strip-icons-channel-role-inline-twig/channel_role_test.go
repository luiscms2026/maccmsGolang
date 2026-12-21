package channelroleinline

import (
	"bytes"
	"strings"
	"testing"
)

// TestRenderMatchesV11 asserts the fragment is the byte-faithful v11
// channel-role inline body.
func TestRenderMatchesV11(t *testing.T) {
	const want = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <circle cx="9" cy="8" r="3.5"/>
  <path d="M3 20c1.2-2.8 3.4-4 6-4s4.8 1.2 6 4"/>
  <circle cx="17.5" cy="9" r="2.5"/>
  <path d="M14.5 20c.8-1.8 2.2-2.8 3.5-2.8s2.7 1 3.5 2.8"/>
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
	if m.Name != "channel-role" || m.Component != "channel_strip" || m.Category != "chrome" || m.Mode != "inline" {
		t.Fatalf("Component() = %+v", m)
	}
	if m.Path != "page-builder-kit/components/chrome/channel_strip/icons/channel-role.inline.twig" {
		t.Fatalf("Path = %q", m.Path)
	}
}
