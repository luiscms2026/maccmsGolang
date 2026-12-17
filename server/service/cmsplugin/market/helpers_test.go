package market

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"strings"
	"testing"
	"time"
)

// generateRSAKey returns a fresh RSA-2048 key pair and the PEM-encoded public
// key. Used only in tests to produce real RS256 signatures.
func generateRSAKey(t *testing.T) (*rsa.PrivateKey, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	pubDER, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatalf("marshal public key: %v", err)
	}
	pubPEM := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pubDER})
	return key, string(pubPEM)
}

// phpItemJSON builds one catalog item with v11's fixed, non-alphabetical key
// order (id,slug,title,version,intro,author,image,price,status,cms_compat plus
// the package_url/package_hash the validator requires). The order is deliberate:
// it is independent of Go's encoding/json map ordering, so the RS256 tests
// prove the verifier matches PHP's insertion-order canonicalization rather than
// a self-consistent (but incompatible) alphabetical one.
func phpItemJSON(id, slug string) string {
	return `{"id":"` + id + `","slug":"` + slug + `","title":"Title ` + slug + `","version":"1.0","intro":"intro ` + slug + `","author":"author","image":"","price":"0.00","status":"approved","cms_compat":{"min":"","max":""},"package_url":"https://packages.example.test/` + slug + `.zip","package_hash":"sha256:` + strings.Repeat("a", 64) + `"}`
}

// signCatalogPHP signs the canonical payload {"items": <items>} exactly the way
// v11 CatalogSignatureVerifier re-encodes it (compact, insertion key order) and
// returns the raw catalog body. The body is a literal PHP-style JSON string, so
// the test is independent of Go's own canonicalization.
func signCatalogPHP(t *testing.T, key *rsa.PrivateKey, itemsJSON string) []byte {
	t.Helper()
	payload := `{"items":` + itemsJSON + `}`
	digest := sha256.Sum256([]byte(payload))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign: %v", err)
	}
	return []byte(`{"sig_alg":"RS256","items":` + itemsJSON + `,"signature":"` + base64.StdEncoding.EncodeToString(sig) + `"}`)
}

// itemsJSON joins item JSON strings into an array literal.
func itemsJSON(items ...string) string {
	return "[" + strings.Join(items, ",") + "]"
}

// approvedItem builds a well-formed approved catalog item as a map (used by the
// mock catalog and the merge/search tests, where key order is irrelevant).
func approvedItem(id, slug string) CatalogItem {
	return CatalogItem{
		"id":           id,
		"slug":         slug,
		"title":        "Title " + slug,
		"name":         "Name " + slug,
		"version":      "1.0",
		"intro":        "intro " + slug,
		"author":       "author",
		"image":        "",
		"status":       "approved",
		"package_url":  "https://packages.example.test/" + slug + ".zip",
		"package_hash": "sha256:" + strings.Repeat("a", 64),
	}
}

// recordingInstaller captures the item passed to Install and returns a fixed
// result, so tests can assert the delegation without any real download.
type recordingInstaller struct {
	called int
	item   CatalogItem
	result InstallResult
}

func (r *recordingInstaller) Install(_ context.Context, item CatalogItem, _ int64) (InstallResult, error) {
	r.called++
	r.item = item
	return r.result, nil
}

// fixture assembles the market service over in-memory doubles.
type fixture struct {
	cfg     Config
	source  *StaticCatalogSource
	limiter *MemoryRateLimiter
	store   *MemoryVersionStore
	history *MemoryHistory
	install *recordingInstaller
	now     func() time.Time
}

func newFixture(cfg Config) *fixture {
	now := func() time.Time { return time.Unix(1790899200, 0).UTC() }
	f := &fixture{
		cfg:     cfg,
		source:  NewStaticCatalogSource(nil, FetchOK),
		limiter: NewMemoryRateLimiter(now),
		store:   NewMemoryVersionStore(now),
		history: NewMemoryHistory(now),
		install: &recordingInstaller{result: InstallResult{Slug: "s", Version: "20261001000001", PackageHash: "sha256:" + strings.Repeat("a", 64), CatalogItemID: "cat-1", SignatureVerified: true}},
		now:     now,
	}
	return f
}

// service assembles a Service over the fixture's doubles (optionally with an
// overridden source), so tests can rebuild the service after seeding a catalog.
func (f *fixture) service(src CatalogSource) *Service {
	if src == nil {
		src = f.source
	}
	return New(Deps{
		Config:   ConfigFunc(func() Config { return f.cfg }),
		Source:   src,
		Limiter:  f.limiter,
		Versions: f.store,
		History:  f.history,
		Mock:     MockCatalogFunc(func() []CatalogItem { return []CatalogItem{approvedItem("mock-1", "mockplug")} }),
		Builtin:  BuiltinSet{"adminloginbg": {}, "aicontent": {}, "aivideo": {}, "kanjutheme": {}, "lulutheme": {}, "mpt": {}, "socialws": {}},
		Install:  f.install,
		AppVer:   AppVersionFunc(func() string { return "2.9.2-stable" }),
	})
}
