package market

import (
	"context"
	"testing"
)

func TestRefreshMockNoInstall(t *testing.T) {
	f := newFixture(Config{Enabled: true, Mock: true})
	svc := f.service(nil)
	_, err := svc.Refresh(context.Background(), 1, "1.1.1.1")
	if code := Code(err); code != CodeMarketMockNoInstall {
		t.Fatalf("Refresh error = %v (code %q), want %q", err, code, CodeMarketMockNoInstall)
	}
	if f.source.Calls() != 0 {
		t.Fatalf("source called %d times, want 0", f.source.Calls())
	}
}

func TestRefreshDisabled(t *testing.T) {
	f := newFixture(Config{Enabled: false})
	svc := f.service(nil)
	_, err := svc.Refresh(context.Background(), 1, "1.1.1.1")
	if code := Code(err); code != CodeMarketDisabled {
		t.Fatalf("Refresh error code = %q, want %q", code, CodeMarketDisabled)
	}
}

func TestRefreshRateLimited429(t *testing.T) {
	f := newFixture(Config{Enabled: true, Mock: false, RateLimit: 1, CatalogURL: "https://catalog.example.test"})
	svc := f.service(nil)
	// The first call consumes the only token for this admin+IP; the second must
	// be rate-limited with market_rate_limited (429).
	if _, err := svc.Refresh(context.Background(), 1, "1.1.1.1"); err != nil {
		t.Fatalf("first Refresh error = %v", err)
	}
	_, err := svc.Refresh(context.Background(), 1, "1.1.1.1")
	if code := Code(err); code != CodeMarketRateLimited {
		t.Fatalf("second Refresh code = %q, want %q", code, CodeMarketRateLimited)
	}
	if st := HTTPStatus(codeOf(err)); st != 429 {
		t.Fatalf("HTTP status = %d, want 429", st)
	}
}

func TestRateLimitIPDimension(t *testing.T) {
	// Two different admins sharing one IP must still be limited by the IP
	// dimension (v11 assertRateLimit keys admin:<id> and ip:<ip> separately).
	f := newFixture(Config{Enabled: true, Mock: false, RateLimit: 1, CatalogURL: "https://catalog.example.test"})
	svc := f.service(nil)
	if _, err := svc.Refresh(context.Background(), 1, "1.1.1.1"); err != nil {
		t.Fatalf("first Refresh error = %v", err)
	}
	_, err := svc.Refresh(context.Background(), 2, "1.1.1.1")
	if code := Code(err); code != CodeMarketRateLimited {
		t.Fatalf("second admin same IP code = %q, want %q", code, CodeMarketRateLimited)
	}
}

func TestRateLimitAdminDimension(t *testing.T) {
	// The same admin from a different IP must still be limited by the admin
	// dimension.
	f := newFixture(Config{Enabled: true, Mock: false, RateLimit: 1, CatalogURL: "https://catalog.example.test"})
	svc := f.service(nil)
	if _, err := svc.Refresh(context.Background(), 1, "1.1.1.1"); err != nil {
		t.Fatalf("first Refresh error = %v", err)
	}
	_, err := svc.Refresh(context.Background(), 1, "2.2.2.2")
	if code := Code(err); code != CodeMarketRateLimited {
		t.Fatalf("same admin new IP code = %q, want %q", code, CodeMarketRateLimited)
	}
}

func TestInstallRateLimited429(t *testing.T) {
	// Install shares the same admin+IP limit as refresh; a second install from
	// the same admin+IP must be rejected with market_rate_limited (429) before
	// any catalog fetch.
	key, pub := generateRSAKey(t)
	raw := signCatalogPHP(t, key, itemsJSON(phpItemJSON("cat-1", "myplug")))
	f := newFixture(Config{Enabled: true, Mock: false, RateLimit: 1, PublicKey: pub})
	f.source = NewStaticCatalogSource(raw, FetchOK)
	svc := f.service(f.source)
	if _, err := svc.Install(context.Background(), "cat-1", 1, "1.1.1.1"); err != nil {
		t.Fatalf("first Install error = %v", err)
	}
	_, err := svc.Install(context.Background(), "cat-1", 1, "1.1.1.1")
	if code := Code(err); code != CodeMarketRateLimited {
		t.Fatalf("second Install code = %q, want %q", code, CodeMarketRateLimited)
	}
	if st := HTTPStatus(codeOf(err)); st != 429 {
		t.Fatalf("HTTP status = %d, want 429", st)
	}
}

func TestInstallMockNoInstall(t *testing.T) {
	f := newFixture(Config{Enabled: true, Mock: true})
	svc := f.service(nil)
	_, err := svc.Install(context.Background(), "cat-1", 1, "1.1.1.1")
	if code := Code(err); code != CodeMarketMockNoInstall {
		t.Fatalf("Install error = %v (code %q), want %q", err, code, CodeMarketMockNoInstall)
	}
	if f.install.called != 0 {
		t.Fatalf("installer called %d times, want 0 (mock install must be rejected)", f.install.called)
	}
	if f.source.Calls() != 0 {
		t.Fatalf("source called %d times, want 0", f.source.Calls())
	}
}

func TestInstallUnreachableCatalog502(t *testing.T) {
	f := newFixture(Config{Enabled: true, Mock: false, RateLimit: 10, CatalogURL: "https://catalog.example.test"})
	f.source = NewStaticCatalogSource(nil, FetchNetwork)
	svc := f.service(f.source)
	_, err := svc.Install(context.Background(), "cat-1", 1, "1.1.1.1")
	if code := Code(err); code != CodeMarketCatalogUnavailable {
		t.Fatalf("Install error = %v (code %q), want %q", err, code, CodeMarketCatalogUnavailable)
	}
	if st := HTTPStatus(codeOf(err)); st != 502 {
		t.Fatalf("HTTP status = %d, want 502", st)
	}
}

func TestInstallItemNotFound(t *testing.T) {
	key, pub := generateRSAKey(t)
	raw := signCatalogPHP(t, key, itemsJSON(phpItemJSON("cat-1", "myplug")))
	f := newFixture(Config{Enabled: true, Mock: false, PublicKey: pub})
	f.source = NewStaticCatalogSource(raw, FetchOK)
	svc := f.service(f.source)

	_, err := svc.Install(context.Background(), "missing", 1, "1.1.1.1")
	if code := Code(err); code != CodeMarketItemNotFound {
		t.Fatalf("Install code = %q, want %q", code, CodeMarketItemNotFound)
	}
}

func TestInstallSlugConflict409(t *testing.T) {
	key, pub := generateRSAKey(t)
	raw := signCatalogPHP(t, key, itemsJSON(phpItemJSON("cat-1", "mpt"))) // mpt is builtin
	f := newFixture(Config{Enabled: true, Mock: false, PublicKey: pub})
	f.source = NewStaticCatalogSource(raw, FetchOK)
	svc := f.service(f.source)

	_, err := svc.Install(context.Background(), "cat-1", 1, "1.1.1.1")
	if code := Code(err); code != CodePluginSlugConflict {
		t.Fatalf("Install code = %q, want %q", code, CodePluginSlugConflict)
	}
	if st := HTTPStatus(codeOf(err)); st != 409 {
		t.Fatalf("HTTP status = %d, want 409", st)
	}
}

func TestInstallDelegatesToInstaller(t *testing.T) {
	key, pub := generateRSAKey(t)
	raw := signCatalogPHP(t, key, itemsJSON(phpItemJSON("cat-1", "myplug")))
	f := newFixture(Config{Enabled: true, Mock: false, PublicKey: pub, RateLimit: 10})
	f.source = NewStaticCatalogSource(raw, FetchOK)
	svc := f.service(f.source)

	res, err := svc.Install(context.Background(), "cat-1", 7, "1.1.1.1")
	if err != nil {
		t.Fatalf("Install error = %v", err)
	}
	if f.install.called != 1 {
		t.Fatalf("installer called %d times, want 1", f.install.called)
	}
	if res.CatalogItemID != "cat-1" {
		t.Fatalf("install result = %+v, want catalog_item_id cat-1", res)
	}
}

// TestD07 is the domain entry for the market slice (07-plugin.md §G6). It
// asserts the four acceptance behaviors end-to-end at the service level:
// mock refresh/install → market_mock_no_install; rollback switches to a
// retained version; versions returns the switch events; an unreachable catalog
// surfaces as market_catalog_unavailable (502).
func TestD07(t *testing.T) {
	t.Run("G06_market_catalog_and_version_switch", func(t *testing.T) {
		t.Run("mock_refresh_install_no_install", func(t *testing.T) {
			f := newFixture(Config{Enabled: true, Mock: true})
			svc := f.service(nil)
			if _, err := svc.Refresh(context.Background(), 1, "1.1.1.1"); Code(err) != CodeMarketMockNoInstall {
				t.Fatalf("refresh = %v, want %s", err, CodeMarketMockNoInstall)
			}
			if _, err := svc.Install(context.Background(), "x", 1, "1.1.1.1"); Code(err) != CodeMarketMockNoInstall {
				t.Fatalf("install = %v, want %s", err, CodeMarketMockNoInstall)
			}
		})

		t.Run("rollback_switches_retained_version", func(t *testing.T) {
			f := newFixture(Config{Enabled: true, Mock: true})
			svc := f.service(nil)
			v1 := "20261001000001"
			v2 := "20261001000002"
			f.store.SeedVersion("myplug", v1, &VersionManifest{Slug: "myplug", Name: "One", Version: "1.0", Author: "a", EntryClass: "e1", PackageHash: "sha256:a"}, &Provenance{SignatureVerified: true, Source: "catalog"})
			f.store.SeedVersion("myplug", v2, &VersionManifest{Slug: "myplug", Name: "Two", Version: "1.1", Author: "a", EntryClass: "e2", PackageHash: "sha256:b"}, &Provenance{SignatureVerified: true, Source: "catalog"})
			f.store.SeedRow(PluginRow{Slug: "myplug", Source: "market", Status: 2, MarketVersion: v2, Version: "1.1", Name: "Two"})

			res, err := svc.Rollback(context.Background(), "myplug", v1, 1, true)
			if err != nil {
				t.Fatalf("Rollback error = %v", err)
			}
			if res.Direction != "rollback" || res.ToVersion != v1 || res.FromVersion != v2 {
				t.Fatalf("Rollback = %+v, want rollback %s→%s", res, v2, v1)
			}
			row, _ := f.store.Row(context.Background(), "myplug")
			if row.MarketVersion != v1 {
				t.Fatalf("market_version = %q, want %q", row.MarketVersion, v1)
			}
			if row.Status != 1 {
				t.Fatalf("status = %d, want 1 (enabled→installed)", row.Status)
			}
		})

		t.Run("versions_return_switch_events", func(t *testing.T) {
			f := newFixture(Config{Enabled: true, Mock: true})
			svc := f.service(nil)
			v1 := "20261001000001"
			v2 := "20261001000002"
			f.store.SeedVersion("myplug", v1, &VersionManifest{Slug: "myplug", Name: "One", Version: "1.0", Author: "a", PackageHash: "sha256:a"}, &Provenance{SignatureVerified: true, Source: "catalog"})
			f.store.SeedVersion("myplug", v2, &VersionManifest{Slug: "myplug", Name: "Two", Version: "1.1", Author: "a", PackageHash: "sha256:b"}, &Provenance{SignatureVerified: true, Source: "catalog"})
			f.store.SeedRow(PluginRow{Slug: "myplug", Source: "market", Status: 1, MarketVersion: v2, Version: "1.1", Name: "Two"})

			if _, err := svc.Rollback(context.Background(), "myplug", v1, 1, true); err != nil {
				t.Fatalf("Rollback error = %v", err)
			}
			res, err := svc.Versions(context.Background(), "myplug")
			if err != nil {
				t.Fatalf("Versions error = %v", err)
			}
			if res.CurrentVersion != v1 {
				t.Fatalf("current_version = %q, want %q", res.CurrentVersion, v1)
			}
			if len(res.Events) != 1 || res.Events[0].Action != "rollback" || res.Events[0].ToVersion != v1 {
				t.Fatalf("events = %+v, want one rollback event to %s", res.Events, v1)
			}
			if len(res.Versions) != 2 || res.Versions[0].Version != v2 {
				t.Fatalf("versions = %+v, want two versions newest-first", res.Versions)
			}
		})

		t.Run("catalog_unreachable_502", func(t *testing.T) {
			f := newFixture(Config{Enabled: true, Mock: false, RateLimit: 10, CatalogURL: "https://catalog.example.test"})
			f.source = NewStaticCatalogSource(nil, FetchNetwork)
			svc := f.service(f.source)
			_, err := svc.Install(context.Background(), "cat-1", 1, "1.1.1.1")
			if Code(err) != CodeMarketCatalogUnavailable {
				t.Fatalf("install = %v, want %s", err, CodeMarketCatalogUnavailable)
			}
			if HTTPStatus(Code(err)) != 502 {
				t.Fatalf("status = %d, want 502", HTTPStatus(Code(err)))
			}
		})
	})
}

// codeOf extracts the machine code from an error (tests' shorthand).
func codeOf(err error) string { return Code(err) }
