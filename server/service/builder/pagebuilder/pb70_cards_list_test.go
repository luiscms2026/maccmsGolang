package pagebuilder

import (
	"bytes"
	"strings"
	"testing"
)

// TestPB70 is the PB70 entry: it locks the cards_list component wiring — the
// page-tree -> typed-props -> HTML chain through the cardslisttemplate component
// — under stable sub-test names so `go test -run '^TestPB70$'` selects every
// case instead of matching zero tests.
func TestPB70(t *testing.T) {
	t.Run("render_cards", testCardsListRender)
	t.Run("default_path", testCardsListDefaultPath)
	t.Run("sanitizer_preserves", testCardsListSanitizerPreserves)
}

func renderCardsListBlock(t *testing.T, block map[string]any, rt CardsListRuntime) string {
	t.Helper()
	var buf bytes.Buffer
	if err := RenderCardsList(&buf, block, rt); err != nil {
		t.Fatalf("RenderCardsList: %v", err)
	}
	return buf.String()
}

func testCardsListRender(t *testing.T) {
	rt := CardsListRuntime{Path: "/", PathTpl: "/theme/"}
	block := map[string]any{"component": "cards_list"}
	out := renderCardsListBlock(t, block, rt)
	if !strings.Contains(out, `data-component="cards_list"`) {
		t.Fatalf("missing data-component: %s", out)
	}
	if !strings.Contains(out, `data-mac-user-cards`) {
		t.Fatalf("missing data-mac-user-cards: %s", out)
	}
	if !strings.Contains(out, `data-api-base="/api.php"`) {
		t.Fatalf("api base missing: %s", out)
	}
	if !strings.Contains(out, "卡密充值") || !strings.Contains(out, "提交充值") {
		t.Fatalf("recharge form missing: %s", out)
	}
	if !strings.Contains(out, `src="/theme/page-builder-components/cards_list/script.js"`) {
		t.Fatalf("script src missing: %s", out)
	}
}

func testCardsListDefaultPath(t *testing.T) {
	out := renderCardsListBlock(t, map[string]any{"component": "cards_list"}, CardsListRuntime{})
	if !strings.Contains(out, `data-api-base="/api.php"`) {
		t.Fatalf("default api base missing: %s", out)
	}
}

func testCardsListSanitizerPreserves(t *testing.T) {
	s := NewSanitizer()
	page := mustJSON(t, `{
		"template": "user/cards",
		"regions": {
			"content": [{"component": "cards_list"}]
		}
	}`)
	out := s.SanitizePbPage("user/cards", page)
	b := blockByComponent(asPage(out), "content", "cards_list")
	if b == nil {
		t.Fatal("cards_list block dropped from content")
	}
}
