package credentials

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

// testKey is a synthetic 32-byte AES key for tests only.
func testKey() []byte { return bytes.Repeat([]byte{0x2a}, 32) }

// scriptedRandom returns a fixed queue of byte chunks, failing if a caller asks
// for a size different from the next scripted chunk or exhausts the queue.
type scriptedRandom struct {
	chunks [][]byte
	i      int
}

func (s *scriptedRandom) Bytes(n int) ([]byte, error) {
	if s.i >= len(s.chunks) {
		return nil, errors.New("scripted random exhausted")
	}
	b := s.chunks[s.i]
	s.i++
	if len(b) != n {
		return nil, fmt.Errorf("scripted random: chunk %d has len %d, want %d", s.i, len(b), n)
	}
	return b, nil
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("decode hex %q: %v", s, err)
	}
	return b
}

func newTestService(t *testing.T, random RandomSource) (*Service, *MemoryStore, *MemoryCache, *AESProtector) {
	t.Helper()
	store := NewMemoryStore()
	cache := NewMemoryCache()
	prot, err := NewAESProtector(testKey())
	if err != nil {
		t.Fatalf("NewAESProtector: %v", err)
	}
	svc := New(store, cache, random, prot)
	svc.now = func() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) }
	return svc, store, cache, prot
}

// scriptCreate builds a random source for a single Create: one 32-byte secret
// then the given 16-byte app keys in order.
func scriptCreate(secretHex string, appKeys ...string) *scriptedRandom {
	chunks := [][]byte{mustHexNop(secretHex)}
	for _, k := range appKeys {
		chunks = append(chunks, mustHexNop(k))
	}
	return &scriptedRandom{chunks: chunks}
}

func mustHexNop(s string) []byte {
	b, _ := hex.DecodeString(s)
	return b
}

const (
	secretA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa" // 64 hex (32 bytes)
	keyA    = "01010101010101010101010101010101"                                 // 32 hex (16 bytes)
	keyB    = "02020202020202020202020202020202"
)

func TestCreateReturnsOneShotPlaintextAndProtectedStorage(t *testing.T) {
	svc, store, _, prot := newTestService(t, scriptCreate(secretA, keyA))

	out, err := svc.Create(context.Background(), CreateInput{Name: "app-one"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if out.AppSecret != secretA {
		t.Fatalf("Create AppSecret = %q, want plaintext %q", out.AppSecret, secretA)
	}
	if len(out.AppKey) != 32 {
		t.Fatalf("app_key length = %d, want 32", len(out.AppKey))
	}
	if out.AppKey != keyA {
		t.Fatalf("app_key = %q, want %q", out.AppKey, keyA)
	}
	if out.Status != StatusEnabled {
		t.Fatalf("status = %d, want enabled(1)", out.Status)
	}
	if !equalScopes(out.Scope, []string{ScopeContentRead}) {
		t.Fatalf("default scope = %v, want [content:read]", out.Scope)
	}
	if out.DailyQuota != DefaultDailyQuota {
		t.Fatalf("default daily_quota = %d, want %d", out.DailyQuota, DefaultDailyQuota)
	}

	rows := store.Rows()
	if len(rows) != 1 {
		t.Fatalf("stored rows = %d, want 1", len(rows))
	}
	stored := rows[0].AppSecret
	if stored == secretA {
		t.Fatalf("stored AppSecret is plaintext; protected storage violated")
	}
	revealed, err := prot.Reveal(context.Background(), stored)
	if err != nil {
		t.Fatalf("Reveal stored secret: %v", err)
	}
	if revealed != secretA {
		t.Fatalf("Reveal(stored) = %q, want %q", revealed, secretA)
	}
}

func TestDetailAndListMaskSecret(t *testing.T) {
	svc, _, _, _ := newTestService(t, scriptCreate(secretA, keyA))
	if _, err := svc.Create(context.Background(), CreateInput{Name: "app-one"}); err != nil {
		t.Fatalf("Create: %v", err)
	}

	detail, err := svc.Detail(context.Background(), 1)
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if detail.AppSecret != SecretMask {
		t.Fatalf("Detail AppSecret = %q, want SecretMask %q", detail.AppSecret, SecretMask)
	}
	if detail.AppSecret == secretA {
		t.Fatal("Detail leaked the plaintext secret")
	}

	page, err := svc.List(context.Background(), ListQuery{Page: 1, PerPage: 20})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if page.Total != 1 || len(page.Items) != 1 {
		t.Fatalf("List total/items = %d/%d, want 1/1", page.Total, len(page.Items))
	}
	if page.Items[0].AppSecret != SecretMask {
		t.Fatalf("List item AppSecret = %q, want SecretMask", page.Items[0].AppSecret)
	}
}

func TestCreateValidation(t *testing.T) {
	cases := []struct {
		name string
		in   CreateInput
	}{
		{"empty name", CreateInput{Name: "  "}},
		{"over-long name", CreateInput{Name: strings.Repeat("x", NameMaxLength+1)}},
		{"name with control char", CreateInput{Name: "bad\x00name"}},
		{"name with format char", CreateInput{Name: "bad\u200ename"}}, // U+200E LRM (Cf)
		{"unknown scope", CreateInput{Name: "n", Scope: []string{"content:admin"}}},
		{"negative quota", CreateInput{Name: "n", DailyQuota: intPtr(-1)}},
		{"over-long remark", CreateInput{Name: "n", Remark: strings.Repeat("r", RemarkMaxLength+1)}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, store, _, _ := newTestService(t, scriptCreate(secretA, keyA))
			if _, err := svc.Create(context.Background(), tc.in); !errors.Is(err, ErrValidationFailed) {
				t.Fatalf("Create(%v) error = %v, want ErrValidationFailed", tc.name, err)
			}
			if store.RowCount() != 0 {
				t.Fatalf("Create rejected but wrote %d rows", store.RowCount())
			}
		})
	}
}

func TestCreateScopeDedupAndExplicitValues(t *testing.T) {
	svc, _, _, _ := newTestService(t, scriptCreate(secretA, keyA))
	zero := 0
	out, err := svc.Create(context.Background(), CreateInput{
		Name:       "app",
		Scope:      []string{ScopeContentRead, ScopeContentIngest, ScopeContentRead},
		DailyQuota: &zero,
		Remark:     "  trimmed  ",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if !equalScopes(out.Scope, []string{ScopeContentRead, ScopeContentIngest}) {
		t.Fatalf("scope = %v, want deduped [content:read content:ingest]", out.Scope)
	}
	if out.DailyQuota != 0 {
		t.Fatalf("daily_quota = %d, want 0 (explicit unlimited)", out.DailyQuota)
	}
	if out.Remark != "trimmed" {
		t.Fatalf("remark = %q, want trimmed", out.Remark)
	}
}

func TestCreateAppKeyCollisionRetries(t *testing.T) {
	svc, store, _, _ := newTestService(t, nil)
	// Pre-seed an app with keyA so the first generated key collides.
	seedProtected := "v1:not-plaintext"
	if _, err := store.Insert(context.Background(), Row{Name: "existing", AppKey: keyA, AppSecret: seedProtected, Status: StatusEnabled, Scope: []string{ScopeContentRead}, DailyQuota: DefaultDailyQuota}); err != nil {
		t.Fatalf("seed: %v", err)
	}

	// First generated key collides (keyA), second succeeds (keyB).
	svc.random = scriptCreate(secretA, keyA, keyB)

	out, err := svc.Create(context.Background(), CreateInput{Name: "app-two"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if out.AppKey != keyB {
		t.Fatalf("app_key = %q, want %q (retry regenerated)", out.AppKey, keyB)
	}
	if store.RowCount() != 2 {
		t.Fatalf("rows = %d, want 2", store.RowCount())
	}
}

func TestCreateAppKeyExhaustionInternalError(t *testing.T) {
	svc, store, _, _ := newTestService(t, nil)
	if _, err := store.Insert(context.Background(), Row{Name: "existing", AppKey: keyA, AppSecret: "v1:x", Status: StatusEnabled, Scope: []string{ScopeContentRead}, DailyQuota: DefaultDailyQuota}); err != nil {
		t.Fatalf("seed: %v", err)
	}
	// Every generated key collides with keyA.
	chunks := [][]byte{mustHexNop(secretA)}
	for i := 0; i < AppKeyRetryLimit; i++ {
		chunks = append(chunks, mustHexNop(keyA))
	}
	svc.random = &scriptedRandom{chunks: chunks}

	if _, err := svc.Create(context.Background(), CreateInput{Name: "app-two"}); !errors.Is(err, ErrInternal) {
		t.Fatalf("Create error = %v, want ErrInternal", err)
	}
	if store.RowCount() != 1 {
		t.Fatalf("rows = %d, want 1 (no new row)", store.RowCount())
	}
}

func TestUpdatePartialPatchMasksAndForgetsCache(t *testing.T) {
	svc, _, cache, _ := newTestService(t, scriptCreate(secretA, keyA))
	if _, err := svc.Create(context.Background(), CreateInput{Name: "app-one", Remark: "before"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.GetEffective(context.Background(), 1); err != nil {
		t.Fatalf("GetEffective: %v", err)
	}
	if !cache.Has(1) {
		t.Fatal("cache should hold app 1 after GetEffective")
	}

	scope := []string{ScopeContentRead, ScopeContentIngest}
	quota := 5
	out, err := svc.Update(context.Background(), 1, UpdateInput{Remark: strPtr("after"), Scope: &scope, DailyQuota: &quota})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if out.Remark != "after" {
		t.Fatalf("remark = %q, want after", out.Remark)
	}
	if !equalScopes(out.Scope, scope) {
		t.Fatalf("scope = %v, want %v", out.Scope, scope)
	}
	if out.DailyQuota != 5 {
		t.Fatalf("daily_quota = %d, want 5", out.DailyQuota)
	}
	if out.AppSecret != SecretMask {
		t.Fatalf("Update returned AppSecret %q, want SecretMask", out.AppSecret)
	}
	// name unchanged
	if out.Name != "app-one" {
		t.Fatalf("name = %q, want app-one (unchanged)", out.Name)
	}
	if cache.Has(1) {
		t.Fatal("cache should be precisely invalidated after Update")
	}
}

func TestUpdateEmptyPatchStillChecksExistenceAndForgets(t *testing.T) {
	svc, _, cache, _ := newTestService(t, scriptCreate(secretA, keyA))
	if _, err := svc.Create(context.Background(), CreateInput{Name: "app-one"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.GetEffective(context.Background(), 1); err != nil {
		t.Fatalf("GetEffective: %v", err)
	}

	out, err := svc.Update(context.Background(), 1, UpdateInput{})
	if err != nil {
		t.Fatalf("Update(empty): %v", err)
	}
	if out.AppSecret != SecretMask {
		t.Fatalf("AppSecret = %q, want SecretMask", out.AppSecret)
	}
	if cache.Has(1) {
		t.Fatal("cache should be forgotten even on an empty-patch update")
	}

	if _, err := svc.Update(context.Background(), 999, UpdateInput{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Update(empty, missing) error = %v, want ErrNotFound", err)
	}
}

func TestUpdateStatusValidatesAndInvalidates(t *testing.T) {
	svc, _, cache, _ := newTestService(t, scriptCreate(secretA, keyA))
	if _, err := svc.Create(context.Background(), CreateInput{Name: "app-one"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.GetEffective(context.Background(), 1); err != nil {
		t.Fatalf("GetEffective: %v", err)
	}

	if _, err := svc.UpdateStatus(context.Background(), 1, 2); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("UpdateStatus(2) error = %v, want ErrValidationFailed", err)
	}

	out, err := svc.UpdateStatus(context.Background(), 1, StatusDisabled)
	if err != nil {
		t.Fatalf("UpdateStatus(0): %v", err)
	}
	if out.Status != StatusDisabled {
		t.Fatalf("status = %d, want disabled", out.Status)
	}
	if cache.Has(1) {
		t.Fatal("cache should be precisely invalidated after UpdateStatus")
	}

	eff, err := svc.GetEffective(context.Background(), 1)
	if err != nil {
		t.Fatalf("GetEffective after disable: %v", err)
	}
	if eff.Status != StatusDisabled {
		t.Fatalf("effective status = %d, want disabled (disable takes effect immediately)", eff.Status)
	}
}

func TestResetSecretRotatesAndInvalidates(t *testing.T) {
	svc, store, cache, prot := newTestService(t, scriptCreate(secretA, keyA))
	if _, err := svc.Create(context.Background(), CreateInput{Name: "app-one"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.GetEffective(context.Background(), 1); err != nil {
		t.Fatalf("GetEffective: %v", err)
	}

	newSecret := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb" // 64 hex
	svc.random = &scriptedRandom{chunks: [][]byte{mustHexNop(newSecret)}}

	out, err := svc.ResetSecret(context.Background(), 1)
	if err != nil {
		t.Fatalf("ResetSecret: %v", err)
	}
	if out.AppSecret != newSecret {
		t.Fatalf("ResetSecret AppSecret = %q, want plaintext %q", out.AppSecret, newSecret)
	}
	if out.AppKey != keyA {
		t.Fatalf("app_key changed to %q, want unchanged %q", out.AppKey, keyA)
	}
	if cache.Has(1) {
		t.Fatal("cache should be precisely invalidated after ResetSecret")
	}

	rows := store.Rows()
	revealed, err := prot.Reveal(context.Background(), rows[0].AppSecret)
	if err != nil {
		t.Fatalf("Reveal: %v", err)
	}
	if revealed != newSecret {
		t.Fatalf("stored secret reveals %q, want new %q (old secret invalid)", revealed, newSecret)
	}
	if revealed == secretA {
		t.Fatal("old secret still recoverable after reset")
	}

	// Read paths must still mask.
	d, err := svc.Detail(context.Background(), 1)
	if err != nil {
		t.Fatalf("Detail: %v", err)
	}
	if d.AppSecret != SecretMask {
		t.Fatalf("Detail after reset = %q, want SecretMask", d.AppSecret)
	}
}

func TestDeleteHardDelete(t *testing.T) {
	svc, store, cache, _ := newTestService(t, scriptCreate(secretA, keyA))
	if _, err := svc.Create(context.Background(), CreateInput{Name: "app-one"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.GetEffective(context.Background(), 1); err != nil {
		t.Fatalf("GetEffective: %v", err)
	}

	if err := svc.Delete(context.Background(), 1); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if store.RowCount() != 0 {
		t.Fatalf("rows after delete = %d, want 0 (hard delete)", store.RowCount())
	}
	if cache.Has(1) {
		t.Fatal("cache should be precisely invalidated after Delete")
	}
	if _, err := svc.Detail(context.Background(), 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Detail after delete error = %v, want ErrNotFound", err)
	}
	if _, err := svc.GetEffective(context.Background(), 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetEffective after delete error = %v, want ErrNotFound", err)
	}
	if err := svc.Delete(context.Background(), 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Delete(missing) error = %v, want ErrNotFound", err)
	}
}

func TestGetEffectivePreciseInvalidationPerApp(t *testing.T) {
	svc, _, cache, _ := newTestService(t, nil)
	// Two creates: each consumes a fresh scripted secret+key.
	svc.random = &scriptedRandom{chunks: [][]byte{
		mustHexNop(secretA), mustHexNop(keyA),
		mustHexNop(secretA), mustHexNop(keyB),
	}}

	if _, err := svc.Create(context.Background(), CreateInput{Name: "a"}); err != nil {
		t.Fatalf("Create a: %v", err)
	}
	if _, err := svc.Create(context.Background(), CreateInput{Name: "b"}); err != nil {
		t.Fatalf("Create b: %v", err)
	}

	if _, err := svc.GetEffective(context.Background(), 1); err != nil {
		t.Fatalf("GetEffective(1): %v", err)
	}
	if _, err := svc.GetEffective(context.Background(), 2); err != nil {
		t.Fatalf("GetEffective(2): %v", err)
	}
	if !cache.Has(1) || !cache.Has(2) {
		t.Fatal("both apps should be cached")
	}

	// Changing app 1 must invalidate only app 1, never app 2.
	if _, err := svc.UpdateStatus(context.Background(), 1, StatusDisabled); err != nil {
		t.Fatalf("UpdateStatus: %v", err)
	}
	if cache.Has(1) {
		t.Fatal("app 1 cache should be invalidated")
	}
	if !cache.Has(2) {
		t.Fatal("app 2 cache must survive app 1's write (precise invalidation)")
	}
}

func TestGetEffectiveNeverExposesSecret(t *testing.T) {
	svc, _, _, _ := newTestService(t, scriptCreate(secretA, keyA))
	if _, err := svc.Create(context.Background(), CreateInput{Name: "app-one"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	eff, err := svc.GetEffective(context.Background(), 1)
	if err != nil {
		t.Fatalf("GetEffective: %v", err)
	}
	// EffectiveCredential has no secret field at all; verify the shape we care
	// about is present and does not carry the plaintext anywhere.
	if eff.ID != 1 || eff.Status != StatusEnabled || eff.DailyQuota != DefaultDailyQuota {
		t.Fatalf("effective = %+v", eff)
	}
	if strings.Contains(fmt.Sprintf("%+v", eff), secretA) {
		t.Fatal("effective credential leaked the plaintext secret")
	}
}

func TestListStatusFilterAndPagination(t *testing.T) {
	svc, _, _, _ := newTestService(t, nil)
	chunks := [][]byte{}
	for i := 0; i < 5; i++ {
		chunks = append(chunks, mustHexNop(secretA), mustHexNop(fmt.Sprintf("%032x", i+1)))
	}
	svc.random = &scriptedRandom{chunks: chunks}
	for i := 0; i < 5; i++ {
		if _, err := svc.Create(context.Background(), CreateInput{Name: fmt.Sprintf("app-%d", i+1)}); err != nil {
			t.Fatalf("Create %d: %v", i+1, err)
		}
	}
	// disable app 3 and 4
	if _, err := svc.UpdateStatus(context.Background(), 3, StatusDisabled); err != nil {
		t.Fatalf("disable 3: %v", err)
	}
	if _, err := svc.UpdateStatus(context.Background(), 4, StatusDisabled); err != nil {
		t.Fatalf("disable 4: %v", err)
	}

	enabled := int8(StatusEnabled)
	page, err := svc.List(context.Background(), ListQuery{Page: 1, PerPage: 100, Status: &enabled})
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if page.Total != 3 {
		t.Fatalf("enabled total = %d, want 3", page.Total)
	}
	// id descending: 5, 2, 1
	want := []uint64{5, 2, 1}
	if len(page.Items) != 3 {
		t.Fatalf("items = %d, want 3", len(page.Items))
	}
	for i, w := range want {
		if page.Items[i].ID != w {
			t.Fatalf("items[%d].ID = %d, want %d (id desc)", i, page.Items[i].ID, w)
		}
	}

	// page 2 of per_page 2 → last item (id 1)
	p2, err := svc.List(context.Background(), ListQuery{Page: 2, PerPage: 2, Status: &enabled})
	if err != nil {
		t.Fatalf("List p2: %v", err)
	}
	if p2.Total != 3 || len(p2.Items) != 1 || p2.Items[0].ID != 1 {
		t.Fatalf("page2 = total %d items %+v, want total 3 items [id 1]", p2.Total, p2.Items)
	}

	if _, err := svc.List(context.Background(), ListQuery{Page: 1, PerPage: 20, Status: int8Ptr(9)}); !errors.Is(err, ErrValidationFailed) {
		t.Fatalf("List(status=9) error = %v, want ErrValidationFailed", err)
	}
}

func TestCode(t *testing.T) {
	if got := Code(ErrValidationFailed); got != "validation_failed" {
		t.Fatalf("Code(ErrValidationFailed) = %q", got)
	}
	if got := Code(ErrNotFound); got != "not_found" {
		t.Fatalf("Code(ErrNotFound) = %q", got)
	}
	if got := Code(ErrInternal); got != "internal_error" {
		t.Fatalf("Code(ErrInternal) = %q", got)
	}
	if got := Code(errors.New("other")); got != "" {
		t.Fatalf("Code(other) = %q, want empty", got)
	}
}

func intPtr(v int) *int       { return &v }
func int8Ptr(v int8) *int8    { return &v }
func strPtr(v string) *string { return &v }
func equalScopes(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// ctxAwareCache fails Forget when called with a cancelled context, like a real
// Valkey adapter bound to the request context.
type ctxAwareCache struct {
	*MemoryCache
}

func (c ctxAwareCache) Forget(ctx context.Context, id uint64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return c.MemoryCache.Forget(ctx, id)
}

// cancelAfterWriteStore cancels the request context right after the write
// commits, simulating a client deadline racing with post-commit invalidation.
type cancelAfterWriteStore struct {
	*MemoryStore
	cancel context.CancelFunc
}

func (s cancelAfterWriteStore) LockAndUpdateStatus(ctx context.Context, id uint64, status int8, updatedAt string) error {
	err := s.MemoryStore.LockAndUpdateStatus(ctx, id, status, updatedAt)
	s.cancel()
	return err
}

func TestWriteInvalidatesCacheAfterContextCancel(t *testing.T) {
	baseStore := NewMemoryStore()
	cache := NewMemoryCache()
	prot, err := NewAESProtector(testKey())
	if err != nil {
		t.Fatalf("NewAESProtector: %v", err)
	}
	svc := New(baseStore, cache, scriptCreate(secretA, keyA), prot)
	if _, err := svc.Create(context.Background(), CreateInput{Name: "app-one"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.GetEffective(context.Background(), 1); err != nil {
		t.Fatalf("GetEffective: %v", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	wrapped := New(cancelAfterWriteStore{MemoryStore: baseStore, cancel: cancel}, ctxAwareCache{cache}, nil, prot)
	if _, err := wrapped.UpdateStatus(ctx, 1, StatusDisabled); err != nil {
		t.Fatalf("UpdateStatus: %v", err)
	}
	if cache.Has(1) {
		t.Fatal("cache entry survived a cancelled-request write; invalidation was silently skipped")
	}
	eff, err := wrapped.GetEffective(context.Background(), 1)
	if err != nil {
		t.Fatalf("GetEffective after disable: %v", err)
	}
	if eff.Status != StatusDisabled {
		t.Fatalf("effective status = %d, want disabled immediately", eff.Status)
	}
}

// failingForgetCache fails every Forget call to prove invalidation failures are
// surfaced instead of silently ignored.
type failingForgetCache struct {
	*MemoryCache
	err error
}

func (c failingForgetCache) Forget(context.Context, uint64) error { return c.err }

func TestWriteSurfacesCacheInvalidationFailure(t *testing.T) {
	svc, store, cache, prot := newTestService(t, scriptCreate(secretA, keyA))
	if _, err := svc.Create(context.Background(), CreateInput{Name: "app-one"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if _, err := svc.GetEffective(context.Background(), 1); err != nil {
		t.Fatalf("GetEffective: %v", err)
	}
	sentinel := errors.New("valkey unavailable")
	wrapped := New(store, failingForgetCache{MemoryCache: cache, err: sentinel}, nil, prot)
	if _, err := wrapped.UpdateStatus(context.Background(), 1, StatusDisabled); err == nil {
		t.Fatal("UpdateStatus() error = nil, want cache invalidation failure surfaced")
	} else if !errors.Is(err, sentinel) || !errors.Is(err, ErrInternal) {
		t.Fatalf("UpdateStatus() err = %v, want wrapping sentinel and ErrInternal", err)
	}
}
