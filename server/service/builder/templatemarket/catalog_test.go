package templatemarket

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

// signCatalog builds a signed catalog envelope over items and returns the raw
// JSON bytes. The signature covers the canonical {"items":[...]} encoding.
func signCatalog(t *testing.T, priv ed25519.PrivateKey, items []map[string]any) []byte {
	t.Helper()
	payload, err := marshalJSON(map[string]any{"items": items})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	sig := ed25519.Sign(priv, payload)
	raw, err := marshalJSON(map[string]any{
		"items":     items,
		"sig_alg":   catalogSigAlg,
		"signature": base64.StdEncoding.EncodeToString(sig),
	})
	if err != nil {
		t.Fatalf("marshal envelope: %v", err)
	}
	return raw
}

func validItem() map[string]any {
	return map[string]any{
		"id":           "item-1",
		"name":         "My Theme",
		"dir":          "mytheme",
		"version":      "1.0.0",
		"package_url":  "https://market.example/pkg.zip",
		"package_hash": "sha256:" + strings.Repeat("a", 64),
	}
}

func TestVerifyCatalogAcceptsValidSignature(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	raw := signCatalog(t, priv, []map[string]any{validItem()})
	items, err := verifyCatalog(raw, pub)
	if err != nil {
		t.Fatalf("verifyCatalog: %v", err)
	}
	if len(items) != 1 || items[0].ID != "item-1" || items[0].Dir != "mytheme" {
		t.Fatalf("items = %+v, want one item-1/mytheme", items)
	}
}

func TestVerifyCatalogRejectsTamperedSignature(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	raw := signCatalog(t, priv, []map[string]any{validItem()})

	var env map[string]any
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	items := env["items"].([]any)
	items[0].(map[string]any)["dir"] = "evil"
	tampered, _ := marshalJSON(env)

	if _, err := verifyCatalog(tampered, pub); err == nil {
		t.Fatal("verifyCatalog accepted tampered items")
	}
}

func TestVerifyCatalogRejectsWrongKey(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	otherPub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	raw := signCatalog(t, priv, []map[string]any{validItem()})
	if _, err := verifyCatalog(raw, otherPub); err == nil {
		t.Fatal("verifyCatalog accepted a catalog signed by a different key")
	}
}

func TestVerifyCatalogRejectsWrongAlgorithm(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}
	payload, _ := marshalJSON(map[string]any{"items": []map[string]any{validItem()}})
	sig := ed25519.Sign(priv, payload)
	raw, _ := marshalJSON(map[string]any{
		"items":     []map[string]any{validItem()},
		"sig_alg":   "RS256",
		"signature": base64.StdEncoding.EncodeToString(sig),
	})
	if _, err := verifyCatalog(raw, pubOf(priv)); err == nil {
		t.Fatal("verifyCatalog accepted RS256 algorithm")
	}
}

func pubOf(priv ed25519.PrivateKey) ed25519.PublicKey {
	return priv.Public().(ed25519.PublicKey)
}

// TestVerifyCatalogErrorCategory locks the v11 fetch error classification: a
// well-signed catalog whose item is format-invalid (e.g. package_url not https)
// is a "format" failure (falls back and reports template_catalog_unavailable),
// while a tampered signature is a "signature" failure. This is the P2 fix that
// replaced fragile error-text matching with a structured category.
func TestVerifyCatalogErrorCategory(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey: %v", err)
	}

	bad := validItem()
	bad["package_url"] = "http://market.example/pkg.zip"
	raw := signCatalog(t, priv, []map[string]any{bad})
	if _, err := verifyCatalog(raw, pub); err == nil {
		t.Fatal("verifyCatalog accepted a format-invalid item")
	} else if got := catalogVerifyCategory(err); got != "format" {
		t.Fatalf("category = %q, want format", got)
	}

	raw = signCatalog(t, priv, []map[string]any{validItem()})
	var env map[string]any
	if err := json.Unmarshal(raw, &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	items := env["items"].([]any)
	items[0].(map[string]any)["dir"] = "evil"
	tampered, _ := marshalJSON(env)
	if _, err := verifyCatalog(tampered, pub); err == nil {
		t.Fatal("verifyCatalog accepted a tampered signature")
	} else if got := catalogVerifyCategory(err); got != "signature" {
		t.Fatalf("category = %q, want signature", got)
	}
}

func TestValidateItem(t *testing.T) {
	good := RawCatalogItem{ID: "Item-1", Name: "x", Dir: "my-theme", Version: "1", PackageURL: "https://a/b.zip", PackageHash: "sha256:" + strings.Repeat("A", 64)}
	if err := validateItem(good); err != nil {
		t.Fatalf("validateItem(good): %v", err)
	}

	bad := []struct {
		name   string
		mutate func(*RawCatalogItem)
	}{
		{"empty id", func(i *RawCatalogItem) { i.ID = "" }},
		{"bad id", func(i *RawCatalogItem) { i.ID = "has space" }},
		{"underscore dir", func(i *RawCatalogItem) { i.Dir = "_foo" }},
		{"bad dir", func(i *RawCatalogItem) { i.Dir = "has space" }},
		{"http url", func(i *RawCatalogItem) { i.PackageURL = "http://a/b.zip" }},
		{"bad hash", func(i *RawCatalogItem) { i.PackageHash = "sha256:short" }},
	}
	for _, tc := range bad {
		item := good
		tc.mutate(&item)
		if err := validateItem(item); err == nil {
			t.Errorf("%s: validateItem accepted invalid item", tc.name)
		}
	}
}

func TestNormalizeID(t *testing.T) {
	if got := normalizeID("  ABC.1 "); got != "abc.1" {
		t.Errorf("normalizeID = %q, want abc.1", got)
	}
	if got := normalizeID("a b"); got != "" {
		t.Errorf("normalizeID(space) = %q, want empty", got)
	}
	if got := normalizeID("-leading"); got != "" {
		t.Errorf("normalizeID(-leading) = %q, want empty", got)
	}
}

func TestParseTags(t *testing.T) {
	if got := parseTags(" a , b,,c "); len(got) != 3 || got[0] != "a" || got[1] != "b" || got[2] != "c" {
		t.Errorf("parseTags(string) = %v", got)
	}
	if got := parseTags([]any{"x", 1, " y "}); len(got) != 2 || got[0] != "x" || got[1] != "y" {
		t.Errorf("parseTags([]any) = %v", got)
	}
	if got := parseTags(nil); len(got) != 0 {
		t.Errorf("parseTags(nil) = %v, want empty", got)
	}
}
