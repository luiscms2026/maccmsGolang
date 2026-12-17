package market

import (
	"context"
	"testing"
)

func seedTwoVersions(f *fixture, slug string) (string, string) {
	v1 := "20261001000001"
	v2 := "20261001000002"
	f.store.SeedVersion(slug, v1, &VersionManifest{Slug: slug, Name: "One", Version: "1.0", Author: "a", EntryClass: "e1", PackageHash: "sha256:a"}, &Provenance{SignatureVerified: true, Source: "catalog", CatalogItemID: strPtr("cat-1")})
	f.store.SeedVersion(slug, v2, &VersionManifest{Slug: slug, Name: "Two", Version: "1.1", Author: "a", EntryClass: "e2", PackageHash: "sha256:b"}, &Provenance{SignatureVerified: true, Source: "catalog", CatalogItemID: strPtr("cat-2")})
	return v1, v2
}

func TestRollbackAlreadyCurrent(t *testing.T) {
	f := newFixture(Config{Enabled: true, Mock: true})
	svc := f.service(nil)
	v1, _ := seedTwoVersions(f, "myplug")
	f.store.SeedRow(PluginRow{Slug: "myplug", Source: "market", Status: 1, MarketVersion: v1, Version: "1.0"})

	_, err := svc.Rollback(context.Background(), "myplug", v1, 1, true)
	if code := Code(err); code != CodePluginVersionAlreadyCur {
		t.Fatalf("Rollback code = %q, want %q", code, CodePluginVersionAlreadyCur)
	}
}

func TestRollbackVersionNotFound(t *testing.T) {
	f := newFixture(Config{Enabled: true, Mock: true})
	svc := f.service(nil)
	v1, _ := seedTwoVersions(f, "myplug")
	f.store.SeedRow(PluginRow{Slug: "myplug", Source: "market", Status: 1, MarketVersion: v1, Version: "1.0"})

	_, err := svc.Rollback(context.Background(), "myplug", "20261001000009", 1, true)
	if code := Code(err); code != CodePluginVersionNotFound {
		t.Fatalf("Rollback code = %q, want %q", code, CodePluginVersionNotFound)
	}
	if st := HTTPStatus(codeOf(err)); st != 404 {
		t.Fatalf("HTTP status = %d, want 404", st)
	}
}

func TestRollbackNotInstalled(t *testing.T) {
	f := newFixture(Config{Enabled: true, Mock: true})
	svc := f.service(nil)
	// No row at all.
	if _, err := svc.Rollback(context.Background(), "myplug", "20261001000001", 1, true); Code(err) != CodePluginNotInstalled {
		t.Fatalf("no row: code = %q, want %q", Code(err), CodePluginNotInstalled)
	}
	// A row with status 0 (uninstalled).
	f.store.SeedRow(PluginRow{Slug: "myplug", Source: "market", Status: 0, MarketVersion: "20261001000001"})
	if _, err := svc.Rollback(context.Background(), "myplug", "20261001000002", 1, true); Code(err) != CodePluginNotInstalled {
		t.Fatalf("status 0: code = %q, want %q", Code(err), CodePluginNotInstalled)
	}
}

func TestRollbackBuiltinNotInstalled(t *testing.T) {
	// P1 regression: a builtin row is not a market plugin; Rollback must reject
	// it with plugin_not_installed (v11 MarketPluginLifecycleService::row
	// filters source='market'), not rewrite its version pointer.
	f := newFixture(Config{Enabled: true, Mock: true})
	svc := f.service(nil)
	v1, v2 := seedTwoVersions(f, "mpt")
	f.store.SeedRow(PluginRow{Slug: "mpt", Source: "builtin", Status: 2, MarketVersion: v2, Version: "1.1", Name: "MPT"})

	_, err := svc.Rollback(context.Background(), "mpt", v1, 1, true)
	if code := Code(err); code != CodePluginNotInstalled {
		t.Fatalf("builtin row: code = %q, want %q", code, CodePluginNotInstalled)
	}
	row, _ := f.store.Row(context.Background(), "mpt")
	if row.MarketVersion != v2 {
		t.Fatalf("builtin market_version = %q, want unchanged %q", row.MarketVersion, v2)
	}
	if row.Status != 2 {
		t.Fatalf("builtin status = %d, want unchanged 2", row.Status)
	}
}

func TestVersionsBuiltinNotFound(t *testing.T) {
	// P1 regression: Versions on a builtin row reads as not_found (404).
	f := newFixture(Config{Enabled: true, Mock: true})
	svc := f.service(nil)
	v2 := "20261001000002"
	f.store.SeedRow(PluginRow{Slug: "mpt", Source: "builtin", Status: 2, MarketVersion: v2, Version: "1.1"})

	_, err := svc.Versions(context.Background(), "mpt")
	if code := Code(err); code != CodeNotFound {
		t.Fatalf("builtin Versions code = %q, want %q", code, CodeNotFound)
	}
	if st := HTTPStatus(codeOf(err)); st != 404 {
		t.Fatalf("HTTP status = %d, want 404", st)
	}
}

func TestRollbackRejectedRecordsSwitchRejectedEvent(t *testing.T) {
	// P1 regression: a rejected switch (target not found / already current)
	// records a switch_rejected history event with the machine-code reason.
	f := newFixture(Config{Enabled: true, Mock: true})
	svc := f.service(nil)
	v1, _ := seedTwoVersions(f, "myplug")
	f.store.SeedRow(PluginRow{Slug: "myplug", Source: "market", Status: 1, MarketVersion: v1, Version: "1.0"})

	// Target not found → switch_rejected with plugin_version_not_found.
	if _, err := svc.Rollback(context.Background(), "myplug", "20261001000009", 1, true); Code(err) != CodePluginVersionNotFound {
		t.Fatalf("Rollback code = %q, want %q", Code(err), CodePluginVersionNotFound)
	}
	events, _ := f.history.Recent(context.Background(), "myplug", 10)
	if len(events) != 1 {
		t.Fatalf("events = %+v, want 1 switch_rejected event", events)
	}
	if events[0].Action != "switch_rejected" || events[0].Result != "failed" {
		t.Fatalf("event = %+v, want switch_rejected/failed", events[0])
	}
	if events[0].Reason == nil || *events[0].Reason != CodePluginVersionNotFound {
		t.Fatalf("reason = %v, want %q", events[0].Reason, CodePluginVersionNotFound)
	}

	// Already current → a second switch_rejected event.
	if _, err := svc.Rollback(context.Background(), "myplug", v1, 1, true); Code(err) != CodePluginVersionAlreadyCur {
		t.Fatalf("Rollback code = %q, want %q", Code(err), CodePluginVersionAlreadyCur)
	}
	events, _ = f.history.Recent(context.Background(), "myplug", 10)
	if len(events) != 2 {
		t.Fatalf("events = %+v, want 2 switch_rejected events", events)
	}
	if events[0].Reason == nil || *events[0].Reason != CodePluginVersionAlreadyCur {
		t.Fatalf("reason = %v, want %q", events[0].Reason, CodePluginVersionAlreadyCur)
	}
}

func TestRollbackNotInstalledRecordsNoEvent(t *testing.T) {
	// The not-installed rejection happens before `from` is known and must not
	// write a history event (v11 throws before the try block).
	f := newFixture(Config{Enabled: true, Mock: true})
	svc := f.service(nil)
	if _, err := svc.Rollback(context.Background(), "myplug", "20261001000001", 1, true); Code(err) != CodePluginNotInstalled {
		t.Fatalf("code = %q, want %q", Code(err), CodePluginNotInstalled)
	}
	events, _ := f.history.Recent(context.Background(), "myplug", 10)
	if len(events) != 0 {
		t.Fatalf("events = %+v, want none", events)
	}
}

func TestRollbackUpgradeDirection(t *testing.T) {
	f := newFixture(Config{Enabled: true, Mock: true})
	svc := f.service(nil)
	v1, v2 := seedTwoVersions(f, "myplug")
	f.store.SeedRow(PluginRow{Slug: "myplug", Source: "market", Status: 1, MarketVersion: v1, Version: "1.0"})

	res, err := svc.Rollback(context.Background(), "myplug", v2, 1, true)
	if err != nil {
		t.Fatalf("Rollback error = %v", err)
	}
	if res.Direction != "upgrade" || res.ToVersion != v2 {
		t.Fatalf("Rollback = %+v, want upgrade to %s", res, v2)
	}
}

func TestRollbackUnsignedForbidden(t *testing.T) {
	f := newFixture(Config{Enabled: true, Mock: true})
	svc := f.service(nil)
	v1, v2 := seedTwoVersions(f, "myplug")
	// v2 is unsigned (no provenance).
	f.store.SeedVersion("myplug", v2, &VersionManifest{Slug: "myplug", Name: "Two", Version: "1.1", Author: "a", PackageHash: "sha256:b"}, nil)
	f.store.SeedRow(PluginRow{Slug: "myplug", Source: "market", Status: 1, MarketVersion: v1, Version: "1.0"})

	if _, err := svc.Rollback(context.Background(), "myplug", v2, 1, false); Code(err) != CodeForbidden {
		t.Fatalf("without permission: code = %q, want %q", Code(err), CodeForbidden)
	}
	if _, err := svc.Rollback(context.Background(), "myplug", v2, 1, true); err != nil {
		t.Fatalf("with permission: error = %v, want success", err)
	}
	row, _ := f.store.Row(context.Background(), "myplug")
	if row.SignatureVerified {
		t.Fatalf("signature_verified = true, want false after switching to unsigned version")
	}
}

func TestRollbackInvalidInput(t *testing.T) {
	f := newFixture(Config{Enabled: true, Mock: true})
	svc := f.service(nil)
	for _, c := range []struct{ slug, version string }{
		{"Bad-Slug", "20261001000001"}, // market slug forbids hyphen
		{"myplug", "abc"},              // version must be 14 digits
		{"myplug", "123"},              // too short
	} {
		if _, err := svc.Rollback(context.Background(), c.slug, c.version, 1, true); Code(err) != CodeValidation {
			t.Fatalf("Rollback(%q,%q) code = %q, want %q", c.slug, c.version, Code(err), CodeValidation)
		}
	}
}

func TestVersionsNotFound(t *testing.T) {
	f := newFixture(Config{Enabled: true, Mock: true})
	svc := f.service(nil)
	if _, err := svc.Versions(context.Background(), "Bad-Slug"); Code(err) != CodeNotFound {
		t.Fatalf("bad slug code = %q, want %q", Code(err), CodeNotFound)
	}
	if _, err := svc.Versions(context.Background(), "nosuchslug"); Code(err) != CodeNotFound {
		t.Fatalf("absent slug code = %q, want %q", Code(err), CodeNotFound)
	}
}

func TestVersionsDescribesRetainedVersions(t *testing.T) {
	f := newFixture(Config{Enabled: true, Mock: true})
	svc := f.service(nil)
	v1, v2 := seedTwoVersions(f, "myplug")
	f.store.SeedRow(PluginRow{Slug: "myplug", Source: "market", Status: 1, MarketVersion: v2, Version: "1.1"})

	res, err := svc.Versions(context.Background(), "myplug")
	if err != nil {
		t.Fatalf("Versions error = %v", err)
	}
	if res.CurrentVersion != v2 {
		t.Fatalf("current_version = %q, want %q", res.CurrentVersion, v2)
	}
	if len(res.Versions) != 2 {
		t.Fatalf("versions = %+v, want 2", res.Versions)
	}
	// Newest first.
	if res.Versions[0].Version != v2 || res.Versions[1].Version != v1 {
		t.Fatalf("version order = %v, want [%s %s]", res.Versions, v2, v1)
	}
	if !res.Versions[0].IsCurrent || res.Versions[1].IsCurrent {
		t.Fatalf("is_current flags wrong: %+v", res.Versions)
	}
	if !res.Versions[0].SignatureVerified || res.Versions[0].Source != "catalog" {
		t.Fatalf("version 0 provenance = %+v", res.Versions[0])
	}
	if res.Versions[0].ManifestVersion != "1.1" || res.Versions[0].Name != "Two" {
		t.Fatalf("version 0 manifest = %+v", res.Versions[0])
	}
}

func TestHistoryCappedAtFifty(t *testing.T) {
	f := newFixture(Config{Enabled: true, Mock: true})
	svc := f.service(nil)
	v1, _ := seedTwoVersions(f, "myplug")
	f.store.SeedRow(PluginRow{Slug: "myplug", Source: "market", Status: 1, MarketVersion: v1, Version: "1.0"})
	// Seed 55 historical events directly, then assert Versions caps at 50.
	for i := 0; i < 55; i++ {
		f.history.Record(context.Background(), "myplug", Event{Action: "rollback", FromVersion: v1, ToVersion: v1, Result: "ok"})
	}
	res, err := svc.Versions(context.Background(), "myplug")
	if err != nil {
		t.Fatalf("Versions error = %v", err)
	}
	if len(res.Events) != 50 {
		t.Fatalf("events = %d, want 50 (capped)", len(res.Events))
	}
}
