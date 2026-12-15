package seo

import "testing"

func int64ptr(v int64) *int64 { return &v }

// TestCanonicalDomainMainSite mirrors v11 SeoMetaCanonicalTest's "canonical
// 指向主域" contract: the canonical domain is the first bind_type=site row,
// never the (possibly forged) request Host. Because the function takes no
// Host argument, this is enforced structurally, not by a runtime check.
func TestCanonicalDomainMainSite(t *testing.T) {
	rows := []DomainRow{
		{Domain: "m.example.com", BindType: BindTypeMobile},
		{Domain: "main.example", BindType: BindTypeSite},
		{Domain: "type.example", BindType: BindTypeType, BindID: int64ptr(1)},
	}

	if got := CanonicalDomain(rows, "main.example", nil); got != "main.example" {
		t.Fatalf("CanonicalDomain(nil siteID) = %q, want main.example", got)
	}
}

// TestCanonicalDomainFirstSiteRowWins mirrors v11's iteration order: the
// first bind_type=site row wins, even when later site rows exist (the known
// multi-site ambiguity documented in DomainResolver::canonicalDomain, kept
// intentionally).
func TestCanonicalDomainFirstSiteRowWins(t *testing.T) {
	rows := []DomainRow{
		{Domain: "site-b.example", BindType: BindTypeSite, BindID: int64ptr(2)},
		{Domain: "site-a.example", BindType: BindTypeSite, BindID: int64ptr(1)},
	}

	if got := CanonicalDomain(rows, "main.example", nil); got != "site-b.example" {
		t.Fatalf("CanonicalDomain(nil siteID) = %q, want first site row site-b.example", got)
	}
}

// TestCanonicalDomainFallbackToMainDomain mirrors v11's fallback: no
// bind_type=site row means the default site semantic falls back to the
// normalized site.url host.
func TestCanonicalDomainFallbackToMainDomain(t *testing.T) {
	rows := []DomainRow{
		{Domain: "m.example.com", BindType: BindTypeMobile},
	}

	if got := CanonicalDomain(rows, "main.example", nil); got != "main.example" {
		t.Fatalf("CanonicalDomain(nil siteID) = %q, want fallback main.example", got)
	}
	if got := CanonicalDomain(nil, "main.example", nil); got != "main.example" {
		t.Fatalf("CanonicalDomain(empty whitelist) = %q, want main.example", got)
	}
	// site.url unset -> empty fallback, mirroring mainDomain() === null.
	if got := CanonicalDomain(nil, "", nil); got != "" {
		t.Fatalf("CanonicalDomain(empty mainDomain) = %q, want empty", got)
	}
}

// TestCanonicalDomainSpecificSite mirrors v11's siteID!=nil branch: exact
// bind_id match with NO fallback to the default site.
func TestCanonicalDomainSpecificSite(t *testing.T) {
	rows := []DomainRow{
		{Domain: "main.example", BindType: BindTypeSite},
		{Domain: "site-a.example", BindType: BindTypeSite, BindID: int64ptr(1)},
	}

	if got := CanonicalDomain(rows, "main.example", int64ptr(1)); got != "site-a.example" {
		t.Fatalf("CanonicalDomain(siteID=1) = %q, want site-a.example", got)
	}
	// A specific site with no bound domain returns "" (null in v11), not the
	// default site's domain.
	if got := CanonicalDomain(rows, "main.example", int64ptr(42)); got != "" {
		t.Fatalf("CanonicalDomain(siteID=42) = %q, want empty (no fallback)", got)
	}
}

// TestCanonicalDomainBindIDNilOnlyMatchesNil mirrors the subtle v11 rule that
// a site row with bind_id=null is the default-site alias: a non-nil siteID
// must not match it.
func TestCanonicalDomainBindIDNilOnlyMatchesNil(t *testing.T) {
	rows := []DomainRow{
		{Domain: "alias.example", BindType: BindTypeSite, BindID: nil},
	}
	if got := CanonicalDomain(rows, "main.example", int64ptr(1)); got != "" {
		t.Fatalf("CanonicalDomain(siteID=1) = %q, want empty (bind_id nil != 1)", got)
	}
	if got := CanonicalDomain(rows, "main.example", nil); got != "alias.example" {
		t.Fatalf("CanonicalDomain(nil siteID) = %q, want alias.example", got)
	}
}

// TestMobileDomain mirrors v11 DomainResolver::mobileDomain: WAP domain for
// the alternate link, first match wins, no WAP binding means "".
func TestMobileDomain(t *testing.T) {
	rows := []DomainRow{
		{Domain: "main.example", BindType: BindTypeSite},
		{Domain: "m.example.com", BindType: BindTypeMobile, BindID: int64ptr(1)},
		{Domain: "m-default.example", BindType: BindTypeMobile},
	}

	if got := MobileDomain(rows, nil); got != "m.example.com" {
		t.Fatalf("MobileDomain(nil siteID) = %q, want first mobile row m.example.com", got)
	}
	if got := MobileDomain(rows, int64ptr(1)); got != "m.example.com" {
		t.Fatalf("MobileDomain(siteID=1) = %q, want m.example.com", got)
	}
	if got := MobileDomain(rows, int64ptr(2)); got != "" {
		t.Fatalf("MobileDomain(siteID=2) = %q, want empty", got)
	}
	if got := MobileDomain([]DomainRow{{Domain: "main.example", BindType: BindTypeSite}}, nil); got != "" {
		t.Fatalf("MobileDomain(no mobile row) = %q, want empty", got)
	}
}

// TestCanonicalDomainIgnoresNonSiteRows asserts type/topic rows never leak
// into the canonical main-domain result.
func TestCanonicalDomainIgnoresNonSiteRows(t *testing.T) {
	rows := []DomainRow{
		{Domain: "type.example", BindType: BindTypeType, BindID: int64ptr(1)},
		{Domain: "topic.example", BindType: BindTypeTopic, BindID: int64ptr(9)},
		{Domain: "main.example", BindType: BindTypeSite},
	}
	if got := CanonicalDomain(rows, "fallback.example", nil); got != "main.example" {
		t.Fatalf("CanonicalDomain = %q, want main.example (type/topic ignored)", got)
	}
}
