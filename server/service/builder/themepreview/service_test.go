package themepreview

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

// TestD06 is the domain-06 builder entry for this slice. G06 covers the preview
// asset acceptance (v11 tests/Feature/ThemeDesign/ThemePackAssetHttpTest.php and
// ThemeDesignPreviewHttpTest.php): no token / expired token / dir mismatch are
// uniformly rejected without leaking existence, and a valid token with an
// asset/ (or page-builder-components/) prefix hits — overlay first, object
// storage fallback. Additional cases cover PreviewLink issuance, secret
// generation-once semantics, the path whitelist and verify-never-writes.
func TestD06(t *testing.T) {
	t.Run("G06", func(t *testing.T) {
		t.Run("no_token_rejected_no_existence_leak", testG06NoTokenRejected)
		t.Run("expired_token_rejected", testG06ExpiredTokenRejected)
		t.Run("dir_mismatch_rejected", testG06DirMismatchRejected)
		t.Run("tampered_token_rejected", testG06TamperedTokenRejected)
		t.Run("valid_token_asset_prefix_hits_overlay", testG06AssetPrefixHitsOverlay)
		t.Run("valid_token_pagebuilder_components_prefix_hits", testG06PageBuilderPrefixHits)
		t.Run("overlay_miss_falls_back_to_object_storage", testG06OverlayMissFallback)
		t.Run("both_miss_not_found", testG06BothMissNotFound)
		t.Run("disallowed_prefix_rejected", testG06DisallowedPrefixRejected)
		t.Run("unsafe_relpath_rejected", testG06UnsafeRelpathRejected)
		t.Run("invalid_dir_name_rejected", testG06InvalidDirNameRejected)
		t.Run("verify_never_writes_secret", testG06VerifyNeverWritesSecret)
	})
	t.Run("preview_link_issues_token_and_url", testPreviewLinkIssues)
	t.Run("preview_link_secret_generated_once", testPreviewLinkSecretOnce)
	t.Run("preview_link_dir_missing_template_invalid_no_secret", testPreviewLinkDirMissing)
	t.Run("preview_link_invalid_dir_validation", testPreviewLinkInvalidDir)
	t.Run("preview_link_path_whitelist", testPreviewLinkPathWhitelist)
	t.Run("preview_link_path_normalization", testPreviewLinkPathNormalization)
}

// --- in-memory doubles ---

type memSecretStore struct {
	value string
	gets  int
	puts  int
	putFn func(secret string) error
}

func (m *memSecretStore) Get(context.Context) (string, error) {
	m.gets++
	return m.value, nil
}

func (m *memSecretStore) Put(_ context.Context, secret string) error {
	m.puts++
	if m.putFn != nil {
		return m.putFn(secret)
	}
	m.value = secret
	return nil
}

type memDirs struct {
	dirs map[string]bool
	err  error
}

func (m *memDirs) Exists(_ context.Context, dir string) (bool, error) {
	if m.err != nil {
		return false, m.err
	}
	return m.dirs[dir], nil
}

type memAssets struct {
	assets map[string][]byte
	err    error
	reads  int
}

func newMemAssets() *memAssets { return &memAssets{assets: map[string][]byte{}} }

func (m *memAssets) key(dir, relpath string) string { return dir + "\x00" + relpath }

func (m *memAssets) set(dir, relpath string, content []byte) {
	m.assets[m.key(dir, relpath)] = content
}

func (m *memAssets) ReadAsset(_ context.Context, dir, relpath string) ([]byte, error) {
	m.reads++
	if m.err != nil {
		return nil, m.err
	}
	if b, ok := m.assets[m.key(dir, relpath)]; ok {
		return b, nil
	}
	return nil, ErrNotFound
}

const fixedNow = int64(1750000000)

func fixedClock() time.Time { return time.Unix(fixedNow, 0) }

// newTestService wires a Service over the doubles with a warn observer so tests
// can assert "storage failures are only logged".
func newTestService(secret *memSecretStore, dirs *memDirs, overlay, objects *memAssets) (*Service, *observer.ObservedLogs) {
	core, logs := observer.New(zap.WarnLevel)
	s := New(secret,
		WithDirLister(dirs),
		WithOverlay(overlay),
		WithObjectSource(objects),
		WithClock(fixedClock),
		WithLogger(zap.New(core)),
	)
	return s, logs
}

// --- G06 acceptance ---

// testG06NoTokenRejected verifies an empty token is rejected with not_found
// before any storage access, and that "valid-looking token for a missing dir"
// and "bad token for an existing dir" collapse to the same not_found (no
// existence leak).
func testG06NoTokenRejected(t *testing.T) {
	secret := &memSecretStore{value: testSecret}
	dirs := &memDirs{dirs: map[string]bool{"sample": true}}
	overlay := newMemAssets()
	objects := newMemAssets()
	overlay.set("sample", "asset/css/pb-shell.css", []byte(".pbs-{}"))
	svc, _ := newTestService(secret, dirs, overlay, objects)
	ctx := context.Background()

	if _, err := svc.ServeAsset(ctx, "sample", "asset/css/pb-shell.css", ""); Code(err) != "not_found" {
		t.Fatalf("ServeAsset(no token): Code = %q, want not_found", Code(err))
	}
	// verify-first: no storage access happened for the rejected request.
	if overlay.reads != 0 || objects.reads != 0 {
		t.Fatalf("overlay/objects reads = %d/%d, want 0/0 (verify must precede storage)", overlay.reads, objects.reads)
	}

	// A structurally valid token minted for a dir that is not in the list still
	// yields the same not_found (no dir-existence distinction).
	tok, _, _ := issueToken("ghost", testSecret, fixedNow, DefaultTTL)
	if _, err := svc.ServeAsset(ctx, "ghost", "asset/css/x.css", tok); Code(err) != "not_found" {
		t.Fatalf("ServeAsset(missing dir): Code = %q, want not_found", Code(err))
	}
	// A bad token for the existing dir is also not_found (uniform).
	if _, err := svc.ServeAsset(ctx, "sample", "asset/css/pb-shell.css", "forged"); Code(err) != "not_found" {
		t.Fatalf("ServeAsset(bad token): Code = %q, want not_found", Code(err))
	}
}

func testG06ExpiredTokenRejected(t *testing.T) {
	secret := &memSecretStore{value: testSecret}
	svc, _ := newTestService(secret, &memDirs{dirs: map[string]bool{"sample": true}}, newMemAssets(), newMemAssets())
	ctx := context.Background()

	// Minted 10000s ago with TTL 300 → expired at fixedNow.
	expired, _, _ := issueToken("sample", testSecret, fixedNow-10000, 300)
	if _, err := svc.ServeAsset(ctx, "sample", "asset/css/x.css", expired); Code(err) != "not_found" {
		t.Fatalf("ServeAsset(expired): Code = %q, want not_found", Code(err))
	}
}

func testG06DirMismatchRejected(t *testing.T) {
	secret := &memSecretStore{value: testSecret}
	svc, _ := newTestService(secret, &memDirs{dirs: map[string]bool{"sample": true}}, newMemAssets(), newMemAssets())
	ctx := context.Background()

	tok, _, _ := issueToken("sample", testSecret, fixedNow, DefaultTTL)
	// Token bound to "sample" must not serve "other".
	if _, err := svc.ServeAsset(ctx, "other", "asset/css/x.css", tok); Code(err) != "not_found" {
		t.Fatalf("ServeAsset(dir mismatch): Code = %q, want not_found", Code(err))
	}
}

func testG06TamperedTokenRejected(t *testing.T) {
	secret := &memSecretStore{value: testSecret}
	svc, _ := newTestService(secret, &memDirs{dirs: map[string]bool{"sample": true}}, newMemAssets(), newMemAssets())
	ctx := context.Background()

	tok, _, _ := issueToken("sample", testSecret, fixedNow, DefaultTTL)
	if _, err := svc.ServeAsset(ctx, "sample", "asset/css/x.css", tampered(tok)); Code(err) != "not_found" {
		t.Fatalf("ServeAsset(tampered): Code = %q, want not_found", Code(err))
	}
}

func testG06AssetPrefixHitsOverlay(t *testing.T) {
	secret := &memSecretStore{value: testSecret}
	overlay := newMemAssets()
	overlay.set("sample", "asset/css/pb-shell.css", []byte(".pbs-main{}"))
	svc, _ := newTestService(secret, &memDirs{dirs: map[string]bool{"sample": true}}, overlay, newMemAssets())
	ctx := context.Background()

	tok, _, _ := issueToken("sample", testSecret, fixedNow, DefaultTTL)
	asset, err := svc.ServeAsset(ctx, "sample", "asset/css/pb-shell.css", tok)
	if err != nil {
		t.Fatalf("ServeAsset: %v", err)
	}
	if got := string(asset.Content); got != ".pbs-main{}" {
		t.Fatalf("Content = %q, want .pbs-main{}", got)
	}
	if asset.ContentType != "text/css; charset=utf-8" {
		t.Fatalf("ContentType = %q, want text/css; charset=utf-8", asset.ContentType)
	}
}

func testG06PageBuilderPrefixHits(t *testing.T) {
	secret := &memSecretStore{value: testSecret}
	overlay := newMemAssets()
	overlay.set("sample", "page-builder-components/user_member_hub/template.twig", []byte("{{ hub }}"))
	svc, _ := newTestService(secret, &memDirs{dirs: map[string]bool{"sample": true}}, overlay, newMemAssets())
	ctx := context.Background()

	tok, _, _ := issueToken("sample", testSecret, fixedNow, DefaultTTL)
	asset, err := svc.ServeAsset(ctx, "sample", "page-builder-components/user_member_hub/template.twig", tok)
	if err != nil {
		t.Fatalf("ServeAsset: %v", err)
	}
	if string(asset.Content) != "{{ hub }}" {
		t.Fatalf("Content = %q, want {{ hub }}", string(asset.Content))
	}
	if asset.ContentType != "application/octet-stream" {
		t.Fatalf("ContentType = %q, want application/octet-stream", asset.ContentType)
	}
}

func testG06OverlayMissFallback(t *testing.T) {
	secret := &memSecretStore{value: testSecret}
	overlay := newMemAssets()
	objects := newMemAssets()
	objects.set("sample", "asset/js/app.js", []byte("console.log(1)"))
	svc, _ := newTestService(secret, &memDirs{dirs: map[string]bool{"sample": true}}, overlay, objects)
	ctx := context.Background()

	tok, _, _ := issueToken("sample", testSecret, fixedNow, DefaultTTL)
	asset, err := svc.ServeAsset(ctx, "sample", "asset/js/app.js", tok)
	if err != nil {
		t.Fatalf("ServeAsset: %v", err)
	}
	if string(asset.Content) != "console.log(1)" {
		t.Fatalf("Content = %q, want console.log(1)", string(asset.Content))
	}
	if asset.ContentType != "application/javascript; charset=utf-8" {
		t.Fatalf("ContentType = %q, want application/javascript; charset=utf-8", asset.ContentType)
	}
}

func testG06BothMissNotFound(t *testing.T) {
	secret := &memSecretStore{value: testSecret}
	svc, _ := newTestService(secret, &memDirs{dirs: map[string]bool{"sample": true}}, newMemAssets(), newMemAssets())
	ctx := context.Background()

	tok, _, _ := issueToken("sample", testSecret, fixedNow, DefaultTTL)
	if _, err := svc.ServeAsset(ctx, "sample", "asset/css/nope.css", tok); Code(err) != "not_found" {
		t.Fatalf("ServeAsset(miss): Code = %q, want not_found", Code(err))
	}
}

func testG06DisallowedPrefixRejected(t *testing.T) {
	secret := &memSecretStore{value: testSecret}
	overlay := newMemAssets()
	overlay.set("sample", "html/index.twig", []byte("<html>"))
	svc, _ := newTestService(secret, &memDirs{dirs: map[string]bool{"sample": true}}, overlay, newMemAssets())
	ctx := context.Background()

	tok, _, _ := issueToken("sample", testSecret, fixedNow, DefaultTTL)
	// A non asset//page-builder-components/ relpath is rejected even though the
	// overlay holds it (existence not leaked through a prefix violation).
	if _, err := svc.ServeAsset(ctx, "sample", "html/index.twig", tok); Code(err) != "not_found" {
		t.Fatalf("ServeAsset(disallowed prefix): Code = %q, want not_found", Code(err))
	}
	if overlay.reads != 0 {
		t.Fatalf("overlay reads = %d, want 0 (path gate precedes storage)", overlay.reads)
	}
}

func testG06UnsafeRelpathRejected(t *testing.T) {
	secret := &memSecretStore{value: testSecret}
	overlay := newMemAssets()
	svc, _ := newTestService(secret, &memDirs{dirs: map[string]bool{"sample": true}}, overlay, newMemAssets())
	ctx := context.Background()

	tok, _, _ := issueToken("sample", testSecret, fixedNow, DefaultTTL)
	// Note: a backslash is first normalized to "/" (v11 str_replace), so
	// "asset/x\y.css" is actually a valid asset path; the traversal form
	// "..\secret" normalizes to "../secret" and is rejected by the ".." segment.
	for _, bad := range []string{"../secret", "asset/../../etc/passwd", "/etc/passwd", "asset/css/", "asset//x.css", "..\\secret"} {
		if _, err := svc.ServeAsset(ctx, "sample", bad, tok); Code(err) != "not_found" {
			t.Fatalf("ServeAsset(%q): Code = %q, want not_found", bad, Code(err))
		}
	}
	if overlay.reads != 0 {
		t.Fatalf("overlay reads = %d, want 0", overlay.reads)
	}
}

func testG06InvalidDirNameRejected(t *testing.T) {
	secret := &memSecretStore{value: testSecret}
	overlay := newMemAssets()
	svc, _ := newTestService(secret, &memDirs{dirs: map[string]bool{"sample": true}}, overlay, newMemAssets())
	ctx := context.Background()

	// A token for theme "x" would match dir "../x" after cleanTheme; the name
	// gate must reject the traversal before it can reach the object-key layout.
	tok, _, _ := issueToken("x", testSecret, fixedNow, DefaultTTL)
	if _, err := svc.ServeAsset(ctx, "../x", "asset/css/a.css", tok); Code(err) != "not_found" {
		t.Fatalf("ServeAsset(../x): Code = %q, want not_found", Code(err))
	}
	if overlay.reads != 0 {
		t.Fatalf("overlay reads = %d, want 0", overlay.reads)
	}
}

func testG06VerifyNeverWritesSecret(t *testing.T) {
	secret := &memSecretStore{} // empty secret
	svc, _ := newTestService(secret, &memDirs{dirs: map[string]bool{"sample": true}}, newMemAssets(), newMemAssets())
	ctx := context.Background()

	tok, _, _ := issueToken("sample", testSecret, fixedNow, DefaultTTL)
	if svc.Verify(ctx, tok, "sample") {
		t.Fatal("Verify with empty stored secret = true, want false")
	}
	if secret.puts != 0 {
		t.Fatalf("secret puts = %d, want 0 (verify must never write)", secret.puts)
	}
	// The token minted with testSecret must not verify when the store is empty
	// (secret identity matters).
	if _, err := svc.ServeAsset(ctx, "sample", "asset/css/a.css", tok); Code(err) != "not_found" {
		t.Fatalf("ServeAsset(empty secret): Code = %q, want not_found", Code(err))
	}
}

// --- PreviewLink ---

var previewTokenRe = regexp.MustCompile(`^\d{10}\.sample\.[0-9a-f]{32}$`)

func testPreviewLinkIssues(t *testing.T) {
	secret := &memSecretStore{value: testSecret}
	svc, _ := newTestService(secret, &memDirs{dirs: map[string]bool{"sample": true}}, newMemAssets(), newMemAssets())
	ctx := context.Background()

	link, err := svc.PreviewLink(ctx, "sample", "/")
	if err != nil {
		t.Fatalf("PreviewLink: %v", err)
	}
	if link.Theme != "sample" {
		t.Fatalf("Theme = %q, want sample", link.Theme)
	}
	if link.ExpiresAt != fixedNow+DefaultTTL {
		t.Fatalf("ExpiresAt = %d, want %d", link.ExpiresAt, fixedNow+DefaultTTL)
	}
	if !previewTokenRe.MatchString(link.Token) {
		t.Fatalf("Token %q does not match %s", link.Token, previewTokenRe)
	}
	if link.URL != "/?td_preview=1&td_theme=sample&td_pt="+link.Token {
		t.Fatalf("URL = %q, want /?td_preview=1&td_theme=sample&td_pt=%s", link.URL, link.Token)
	}
	if !svc.Verify(ctx, link.Token, "sample") {
		t.Fatal("Verify(issued token) = false, want true")
	}
}

func testPreviewLinkSecretOnce(t *testing.T) {
	secret := &memSecretStore{} // empty
	svc, _ := newTestService(secret, &memDirs{dirs: map[string]bool{"sample": true}}, newMemAssets(), newMemAssets())
	ctx := context.Background()

	if _, err := svc.PreviewLink(ctx, "sample", "/"); err != nil {
		t.Fatalf("PreviewLink: %v", err)
	}
	if secret.puts != 1 {
		t.Fatalf("secret puts = %d, want 1 (first issue generates)", secret.puts)
	}
	if len(secret.value) != 64 {
		t.Fatalf("generated secret length = %d, want 64 hex chars", len(secret.value))
	}
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(secret.value) {
		t.Fatalf("generated secret %q is not 64 lowercase hex", secret.value)
	}

	// Second issue reuses the persisted secret: no extra put.
	if _, err := svc.PreviewLink(ctx, "sample", "/"); err != nil {
		t.Fatalf("PreviewLink (2nd): %v", err)
	}
	if secret.puts != 1 {
		t.Fatalf("secret puts = %d, want 1 (generated only once)", secret.puts)
	}
}

func testPreviewLinkDirMissing(t *testing.T) {
	secret := &memSecretStore{}
	svc, _ := newTestService(secret, &memDirs{dirs: map[string]bool{"sample": true}}, newMemAssets(), newMemAssets())
	ctx := context.Background()

	if _, err := svc.PreviewLink(ctx, "no-such-pack", "/"); Code(err) != "template_invalid" {
		t.Fatalf("PreviewLink(missing dir): Code = %q, want template_invalid", Code(err))
	}
	// The dir check precedes secret generation, so a failed call never writes.
	if secret.puts != 0 {
		t.Fatalf("secret puts = %d, want 0 (failed PreviewLink must not generate)", secret.puts)
	}
}

func testPreviewLinkInvalidDir(t *testing.T) {
	secret := &memSecretStore{}
	svc, _ := newTestService(secret, &memDirs{dirs: map[string]bool{"sample": true}}, newMemAssets(), newMemAssets())
	ctx := context.Background()

	for _, bad := range []string{"../x", "", "a b", strings.Repeat("a", 61)} {
		if _, err := svc.PreviewLink(ctx, bad, "/"); Code(err) != "validation_failed" {
			t.Fatalf("PreviewLink(%q): Code = %q, want validation_failed", bad, Code(err))
		}
	}
	if secret.puts != 0 {
		t.Fatalf("secret puts = %d, want 0", secret.puts)
	}
}

func testPreviewLinkPathWhitelist(t *testing.T) {
	secret := &memSecretStore{value: testSecret}
	svc, _ := newTestService(secret, &memDirs{dirs: map[string]bool{"sample": true}}, newMemAssets(), newMemAssets())
	ctx := context.Background()

	good := []string{"/", "/vod/detail-1.html", "/%E4%B8%AD%E6%96%87", "/a_b-c.d~e", "/user/findpass?ac=email", "/" + strings.Repeat("a", 199)}
	for _, p := range good {
		link, err := svc.PreviewLink(ctx, "sample", p)
		if err != nil {
			t.Fatalf("PreviewLink(%q) = %v, want ok", p, err)
		}
		wantPath := normalizeThemePreviewPath(p)
		if !strings.HasPrefix(link.URL, wantPath+"?td_preview=1&td_theme=sample&td_pt=") &&
			!strings.HasPrefix(link.URL, wantPath+"&td_preview=1&td_theme=sample&td_pt=") {
			t.Fatalf("PreviewLink(%q).URL = %q, want prefix on %q", p, link.URL, wantPath)
		}
	}

	bad := []string{"//evil.example/x", "http://evil.example", "/a b", "/a?x=\"y", "/a?x=1#b", "/a?td_pt=x", "/a?", "/a#b", "/a\\b", "/" + strings.Repeat("a", 200)}
	for _, p := range bad {
		if _, err := svc.PreviewLink(ctx, "sample", p); Code(err) != "validation_failed" {
			t.Fatalf("PreviewLink(%q): Code = %q, want validation_failed", p, Code(err))
		}
	}
}

func testPreviewLinkPathNormalization(t *testing.T) {
	secret := &memSecretStore{value: testSecret}
	svc, _ := newTestService(secret, &memDirs{dirs: map[string]bool{"sample": true}}, newMemAssets(), newMemAssets())
	ctx := context.Background()

	for _, p := range []string{"", "index/index", "/index/index", "index/index/"} {
		link, err := svc.PreviewLink(ctx, "sample", p)
		if err != nil {
			t.Fatalf("PreviewLink(%q): %v", p, err)
		}
		if !strings.HasPrefix(link.URL, "/?td_preview=1") {
			t.Fatalf("PreviewLink(%q).URL = %q, want home /", p, link.URL)
		}
	}
	// A path without a leading slash is normalized to have one.
	link, err := svc.PreviewLink(ctx, "sample", "vod/detail-1.html")
	if err != nil {
		t.Fatalf("PreviewLink: %v", err)
	}
	if !strings.HasPrefix(link.URL, "/vod/detail-1.html?") {
		t.Fatalf("URL = %q, want /vod/detail-1.html?...", link.URL)
	}
}

// TestVerifyRejectsAndLogsOnStoreError verifies an unreadable secret fails
// closed (false) and is only logged, never surfaced as an error to the caller.
func TestVerifyRejectsAndLogsOnStoreError(t *testing.T) {
	core, logs := observer.New(zap.WarnLevel)
	s := New(&errSecretStore{},
		WithDirLister(&memDirs{dirs: map[string]bool{"sample": true}}),
		WithOverlay(newMemAssets()),
		WithObjectSource(newMemAssets()),
		WithClock(fixedClock),
		WithLogger(zap.New(core)),
	)
	ctx := context.Background()

	if s.Verify(ctx, "whatever", "sample") {
		t.Fatal("Verify with store error = true, want false")
	}
	if logs.Len() == 0 {
		t.Fatal("expected a warning log for the secret read failure")
	}
}

type errSecretStore struct{}

func (errSecretStore) Get(context.Context) (string, error) { return "", errors.New("config down") }
func (errSecretStore) Put(context.Context, string) error   { return errors.New("config down") }
