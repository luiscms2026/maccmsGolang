package market

import (
	"context"
	"testing"
)

func TestCatalogDisabledNoOutbound(t *testing.T) {
	f := newFixture(Config{Enabled: false, Mock: false, CatalogURL: "https://catalog.example.test/catalog.json"})
	svc := f.service(nil)
	res, err := svc.Catalog(context.Background(), "")
	if err != nil {
		t.Fatalf("Catalog error: %v", err)
	}
	if res.Enabled || res.Mock || len(res.Items) != 0 || res.Error != nil {
		t.Fatalf("Catalog = %+v, want disabled empty result", res)
	}
	if f.source.Calls() != 0 {
		t.Fatalf("source called %d times, want 0 (disabled market must not go outbound)", f.source.Calls())
	}
}

func TestCatalogMockReadsLocalNoOutbound(t *testing.T) {
	f := newFixture(Config{Enabled: true, Mock: true, CatalogURL: "https://catalog.example.test/catalog.json"})
	svc := f.service(nil)
	res, err := svc.Catalog(context.Background(), "")
	if err != nil {
		t.Fatalf("Catalog error: %v", err)
	}
	if !res.Enabled || !res.Mock {
		t.Fatalf("Catalog = %+v, want enabled mock", res)
	}
	if f.source.Calls() != 0 {
		t.Fatalf("source called %d times, want 0 (mock mode must not go outbound)", f.source.Calls())
	}
	if len(res.Items) != 1 || res.Items[0]["slug"] != "mockplug" {
		t.Fatalf("mock items = %+v, want the local mockplug entry", res.Items)
	}
	// The mock entry must never expose package_url/package_hash/signature.
	for _, key := range []string{"package_url", "package_hash", "signature"} {
		if _, ok := res.Items[0][key]; ok {
			t.Fatalf("mock item still carries %q, want stripped", key)
		}
	}
}

func TestCatalogRealVerifiesAndStrips(t *testing.T) {
	key, pub := generateRSAKey(t)
	raw := signCatalogPHP(t, key, itemsJSON(phpItemJSON("cat-1", "myplug")))
	f := newFixture(Config{Enabled: true, Mock: false, CatalogURL: "https://catalog.example.test/catalog.json", PublicKey: pub})
	f.source = NewStaticCatalogSource(raw, FetchOK)
	svc := f.service(f.source)

	res, err := svc.Catalog(context.Background(), "")
	if err != nil {
		t.Fatalf("Catalog error: %v", err)
	}
	if !res.Enabled || res.Mock || res.Error != nil {
		t.Fatalf("Catalog = %+v, want enabled real with no error", res)
	}
	if len(res.Items) != 1 {
		t.Fatalf("items = %+v, want 1", res.Items)
	}
	for _, key := range []string{"package_url", "package_hash", "signature"} {
		if _, ok := res.Items[0][key]; ok {
			t.Fatalf("catalog item still carries %q, want stripped", key)
		}
	}
	if got := res.Items[0]["installed"]; got != false {
		t.Fatalf("installed = %v, want false", got)
	}
}

func TestCatalogSearchFilters(t *testing.T) {
	key, pub := generateRSAKey(t)
	raw := signCatalogPHP(t, key, itemsJSON(phpItemJSON("cat-1", "alpha"), phpItemJSON("cat-2", "beta")))
	f := newFixture(Config{Enabled: true, Mock: false, PublicKey: pub})
	f.source = NewStaticCatalogSource(raw, FetchOK)
	svc := f.service(f.source)

	res, err := svc.Catalog(context.Background(), "BET")
	if err != nil {
		t.Fatalf("Catalog error: %v", err)
	}
	if len(res.Items) != 1 || res.Items[0]["slug"] != "beta" {
		t.Fatalf("search items = %+v, want only beta", res.Items)
	}
}

func TestCatalogFetchFailureReportedAsErrorField(t *testing.T) {
	f := newFixture(Config{Enabled: true, Mock: false, PublicKey: "irrelevant"})
	f.source = NewStaticCatalogSource(nil, FetchNetwork)
	svc := f.service(f.source)

	res, err := svc.Catalog(context.Background(), "")
	if err != nil {
		t.Fatalf("Catalog error: %v (a fetch failure must be reported, not thrown)", err)
	}
	if res.Error == nil || *res.Error != "fetch" {
		t.Fatalf("Error = %v, want \"fetch\"", res.Error)
	}
	if len(res.Items) != 0 {
		t.Fatalf("items = %+v, want empty on unreachable catalog", res.Items)
	}
}

func TestCatalogBadSignatureReportedAsErrorField(t *testing.T) {
	key, pub := generateRSAKey(t)
	raw := signCatalogPHP(t, key, itemsJSON(phpItemJSON("cat-1", "myplug")))
	// Corrupt the signature: a bad signature surfaces as Error "signature".
	corrupt := []byte(string(raw[:len(raw)-6]) + `"dead"}`)
	f := newFixture(Config{Enabled: true, Mock: false, PublicKey: pub})
	f.source = NewStaticCatalogSource(corrupt, FetchOK)
	svc := f.service(f.source)

	res, err := svc.Catalog(context.Background(), "")
	if err != nil {
		t.Fatalf("Catalog error: %v", err)
	}
	if res.Error == nil || *res.Error != "signature" {
		t.Fatalf("Error = %v, want \"signature\"", res.Error)
	}
}

func TestCatalogMergeInstalledState(t *testing.T) {
	key, pub := generateRSAKey(t)
	raw := signCatalogPHP(t, key, itemsJSON(phpItemJSON("cat-1", "myplug")))
	f := newFixture(Config{Enabled: true, Mock: false, PublicKey: pub})
	f.source = NewStaticCatalogSource(raw, FetchOK)
	svc := f.service(f.source)
	f.store.SeedRow(PluginRow{Slug: "myplug", Source: "market", MarketVersion: "20261001000001", Version: "0.9", SignatureVerified: true, Status: 1})

	res, err := svc.Catalog(context.Background(), "")
	if err != nil {
		t.Fatalf("Catalog error: %v", err)
	}
	if len(res.Items) != 1 {
		t.Fatalf("items = %+v, want 1", res.Items)
	}
	item := res.Items[0]
	lmv, _ := item["local_market_version"].(*string)
	if item["installed"] != true || lmv == nil || *lmv != "20261001000001" {
		t.Fatalf("merged install state = %+v", item)
	}
	if item["local_cmp"] == nil {
		t.Fatalf("local_cmp = nil, want a comparison result")
	}
}
