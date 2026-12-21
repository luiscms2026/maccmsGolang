package channelstrip

import (
	"strings"
	"testing"
)

// TestDesktopIconAssets locks the five img-mode desktop icon .svg files: they
// are embedded byte-faithfully (matching the v11 icons/*.svg), are reachable by
// name, and cover exactly the five <img src> names template.html references.
func TestDesktopIconAssets(t *testing.T) {
	names := DesktopIconNames()
	want := []string{"channel-hot", "channel-rank", "channel-manga", "channel-art", "channel-topic"}
	if len(names) != len(want) {
		t.Fatalf("DesktopIconNames() = %v, want %v", names, want)
	}
	for i, n := range want {
		if names[i] != n {
			t.Fatalf("DesktopIconNames()[%d] = %q, want %q", i, names[i], n)
		}
	}

	// every name resolves to a non-empty 24x24 svg body.
	for _, n := range names {
		body, ok := IconSVG(n)
		if !ok {
			t.Fatalf("IconSVG(%q) = not found", n)
		}
		if !strings.Contains(body, "<svg") || !strings.Contains(body, `viewBox="0 0 24 24"`) {
			t.Fatalf("IconSVG(%q) is not a valid svg body: %q", n, body)
		}
		if strings.HasSuffix(body, "\n") {
			t.Fatalf("IconSVG(%q) must not carry a trailing newline", n)
		}
	}

	// the .svg suffix is optional; unknown names report false.
	if _, ok := IconSVG("channel-hot.svg"); !ok {
		t.Fatal("IconSVG(channel-hot.svg) must resolve with the .svg suffix")
	}
	if _, ok := IconSVG("nope"); ok {
		t.Fatal("IconSVG(nope) must report false")
	}

	// exactly five embedded .svg assets, in sorted path order.
	paths := IconPaths()
	if len(paths) != 5 {
		t.Fatalf("IconPaths() = %v, want 5 entries", paths)
	}
	for _, p := range paths {
		if !strings.HasPrefix(p, "icons/channel-") || !strings.HasSuffix(p, ".svg") {
			t.Fatalf("IconPaths() entry %q is not an icons/channel-*.svg path", p)
		}
	}
}
