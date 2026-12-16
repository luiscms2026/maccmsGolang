package ipblock

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	ipblocksvc "github.com/flipped-aurora/gin-vue-admin/server/service/ops/ipblock"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// errUnauthenticated is a synthetic identity-resolution failure (401).
var errUnauthenticated = errors.New("unauthorized")

// ---------------------------------------------------------------------------
// test doubles
// ---------------------------------------------------------------------------

// staticActor is a synthetic ActorResolver returning a fixed username,
// permission set and optional error (error non-nil → 401).
type staticActor struct {
	name string
	set  *permissions.Set
	err  error
}

func (s staticActor) Resolve(*gin.Context) (string, *permissions.Set, error) {
	return s.name, s.set, s.err
}

// fakeValkey is an in-memory Valkey double implementing ipblocksvc.ValkeyClient,
// mirroring the service package's own test double. It records the active-index
// set and entry keys so the tests can prove the create path actually activated
// the block (防空跑).
type fakeValkey struct {
	mu      sync.Mutex
	entries map[string]string   // key -> JSON entry value
	active  map[string]struct{} // active-set members (id strings)
}

func newFakeValkey() *fakeValkey {
	return &fakeValkey{
		entries: make(map[string]string),
		active:  make(map[string]struct{}),
	}
}

func (f *fakeValkey) SMembers(_ context.Context, key string) *redis.StringSliceCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	if key != ipblocksvc.ActiveSetKey {
		return redis.NewStringSliceResult(nil, nil)
	}
	out := make([]string, 0, len(f.active))
	for id := range f.active {
		out = append(out, id)
	}
	sort.Strings(out)
	return redis.NewStringSliceResult(out, nil)
}

func (f *fakeValkey) SAdd(_ context.Context, key string, members ...interface{}) *redis.IntCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	var added int64
	for _, m := range members {
		id := m.(string)
		if _, ok := f.active[id]; !ok {
			f.active[id] = struct{}{}
			added++
		}
	}
	return redis.NewIntResult(added, nil)
}

func (f *fakeValkey) SRem(_ context.Context, key string, members ...interface{}) *redis.IntCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	var removed int64
	for _, m := range members {
		id := m.(string)
		if _, ok := f.active[id]; ok {
			delete(f.active, id)
			removed++
		}
	}
	return redis.NewIntResult(removed, nil)
}

func (f *fakeValkey) Get(_ context.Context, key string) *redis.StringCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.entries[key]
	if !ok {
		return redis.NewStringResult("", redis.Nil)
	}
	return redis.NewStringResult(v, nil)
}

func (f *fakeValkey) Set(_ context.Context, key string, value interface{}, _ time.Duration) *redis.StatusCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.entries[key] = stringValue(value)
	return redis.NewStatusResult("OK", nil)
}

func stringValue(v interface{}) string {
	switch t := v.(type) {
	case string:
		return t
	case []byte:
		return string(t)
	default:
		return ""
	}
}

func (f *fakeValkey) Del(_ context.Context, keys ...string) *redis.IntCmd {
	f.mu.Lock()
	defer f.mu.Unlock()
	var n int64
	for _, k := range keys {
		if _, ok := f.entries[k]; ok {
			delete(f.entries, k)
			n++
		}
	}
	return redis.NewIntResult(n, nil)
}

// ---------------------------------------------------------------------------
// fixture & request helpers
// ---------------------------------------------------------------------------

// fixture bundles a real IpBlockService (MemoryStore + in-memory Valkey) so the
// tests exercise the actual service create/revoke/list and the Valkey
// activation, not a stub.
type fixture struct {
	svc    *ipblocksvc.IpBlockService
	store  *ipblocksvc.MemoryStore
	valkey *fakeValkey
}

func newFixture() *fixture {
	v := newFakeValkey()
	st := ipblocksvc.NewMemoryStore()
	return &fixture{svc: ipblocksvc.New(v, st), store: st, valkey: v}
}

func newRouter(api *IpBlockApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitIpBlockRouter(r.Group("/admin"), api)
	return r
}

// gvaEnvelope is the GVA code/data/msg body for decoding.
type gvaEnvelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

func doRequest(t *testing.T, r *gin.Engine, method, path, body, remoteIP string) (*httptest.ResponseRecorder, gvaEnvelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	if remoteIP != "" {
		req.RemoteAddr = remoteIP
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env gvaEnvelope
	if w.Body.Len() > 0 {
		if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
			t.Fatalf("decode response %q: %v", w.Body.String(), err)
		}
	}
	return w, env
}

func errorCode(t *testing.T, env gvaEnvelope) string {
	t.Helper()
	var d struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(env.Data, &d); err != nil {
		t.Fatalf("decode error data %s: %v", string(env.Data), err)
	}
	return d.Error
}

func decodeBlock(t *testing.T, env gvaEnvelope) blockView {
	t.Helper()
	var b blockView
	if err := json.Unmarshal(env.Data, &b); err != nil {
		t.Fatalf("decode block data %s: %v", string(env.Data), err)
	}
	return b
}

type paginationView struct {
	Page       int   `json:"page"`
	PerPage    int   `json:"per_page"`
	Total      int64 `json:"total"`
	TotalPages int64 `json:"total_pages"`
}

func decodeList(t *testing.T, env gvaEnvelope) ([]blockView, paginationView) {
	t.Helper()
	var d struct {
		Items      []blockView    `json:"items"`
		Pagination paginationView `json:"pagination"`
	}
	if err := json.Unmarshal(env.Data, &d); err != nil {
		t.Fatalf("decode list data %s: %v", string(env.Data), err)
	}
	return d.Items, d.Pagination
}

func decodeRevoked(t *testing.T, env gvaEnvelope) int {
	t.Helper()
	var d struct {
		Revoked int `json:"revoked"`
	}
	if err := json.Unmarshal(env.Data, &d); err != nil {
		t.Fatalf("decode revoked data %s: %v", string(env.Data), err)
	}
	return d.Revoked
}

// wildcard is the super-admin permission set.
func wildcard() *permissions.Set { return permissions.NewSet(permissions.Wildcard) }

// TestD15 is the D15 domain entry for the IP-block admin HTTP slice. It groups
// the four v11 acceptance traces (V45509/V45561/V45667/V45697) under stable
// sub-test names so `go test -run '^TestD15$'` selects them.
func TestD15(t *testing.T) {
	t.Run("V45509", testV45509List)
	t.Run("V45561", testV45561Create)
	t.Run("V45667", testV45667Delete)
	t.Run("V45697", testV45697Unban)
}

// testV45509List covers GET /admin/ip-blocks: 401 without identity, 403 without
// the read/access point, 422 on unknown query key and bad per_page, and 200
// with the filtered paginated list.
func testV45509List(t *testing.T) {
	t.Run("unauthenticated_401", func(t *testing.T) {
		f := newFixture()
		api := NewIpBlockApi(f.svc, staticActor{err: errUnauthenticated})
		r := newRouter(api)
		w, env := doRequest(t, r, http.MethodGet, "/admin/ip-blocks", "", "")
		if w.Code != http.StatusUnauthorized || errorCode(t, env) != "unauthorized" {
			t.Fatalf("status=%d error=%q, want 401 unauthorized", w.Code, errorCode(t, env))
		}
	})
	t.Run("no_permission_403", func(t *testing.T) {
		f := newFixture()
		api := NewIpBlockApi(f.svc, staticActor{name: "op", set: permissions.NewSet(ipBlockActionCreate)})
		r := newRouter(api)
		w, env := doRequest(t, r, http.MethodGet, "/admin/ip-blocks", "", "")
		if w.Code != http.StatusForbidden || errorCode(t, env) != "forbidden" {
			t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errorCode(t, env))
		}
	})
	t.Run("unknown_query_key_422", func(t *testing.T) {
		f := newFixture()
		api := NewIpBlockApi(f.svc, staticActor{name: "op", set: wildcard()})
		r := newRouter(api)
		w, env := doRequest(t, r, http.MethodGet, "/admin/ip-blocks?unknown_key=1", "", "")
		if w.Code != http.StatusUnprocessableEntity || errorCode(t, env) != "validation_failed" {
			t.Fatalf("status=%d error=%q, want 422 validation_failed", w.Code, errorCode(t, env))
		}
	})
	t.Run("per_page_over_100_422", func(t *testing.T) {
		f := newFixture()
		api := NewIpBlockApi(f.svc, staticActor{name: "op", set: wildcard()})
		r := newRouter(api)
		w, _ := doRequest(t, r, http.MethodGet, "/admin/ip-blocks?per_page=101", "", "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("status=%d, want 422", w.Code)
		}
	})
	t.Run("success_list_and_filter", func(t *testing.T) {
		f := newFixture()
		// Seed two manual rows, one active and one revoked.
		row, err := f.svc.Create(context.Background(), ipblocksvc.CreateRequest{
			IPOrCIDR: "198.51.100.10", Reason: "HTTP 层列表", Source: ipblocksvc.SourceManual, CreatedBy: "seed",
		})
		if err != nil {
			t.Fatalf("seed create: %v", err)
		}
		if err := f.svc.Revoke(context.Background(), row.ID, "seed"); err != nil {
			t.Fatalf("seed revoke: %v", err)
		}
		if _, err := f.svc.Create(context.Background(), ipblocksvc.CreateRequest{
			IPOrCIDR: "198.51.100.11", Reason: "active", Source: ipblocksvc.SourceManual, CreatedBy: "seed",
		}); err != nil {
			t.Fatalf("seed create 2: %v", err)
		}

		api := NewIpBlockApi(f.svc, staticActor{name: "op", set: wildcard()})
		r := newRouter(api)

		w, env := doRequest(t, r, http.MethodGet, "/admin/ip-blocks?active=1", "", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status=%d, want 200 (body %s)", w.Code, w.Body.String())
		}
		items, pag := decodeList(t, env)
		if pag.Total != 1 || len(items) != 1 {
			t.Fatalf("active=1 total=%d len=%d, want 1/1", pag.Total, len(items))
		}
		if items[0].IPOrCIDR != "198.51.100.11" {
			t.Fatalf("active item = %+v, want 198.51.100.11", items[0])
		}
	})
}

// testV45561Create covers POST /admin/ip-blocks: 401/403, missing/invalid
// input → 422, ip_block_self → 422, success → 200 with source=manual and the
// active Valkey key in effect, and the permanent sentinel.
func testV45561Create(t *testing.T) {
	t.Run("unauthenticated_401", func(t *testing.T) {
		f := newFixture()
		api := NewIpBlockApi(f.svc, staticActor{err: errUnauthenticated})
		r := newRouter(api)
		w, env := doRequest(t, r, http.MethodPost, "/admin/ip-blocks", `{"ip_or_cidr":"203.0.113.5"}`, "")
		if w.Code != http.StatusUnauthorized || errorCode(t, env) != "unauthorized" {
			t.Fatalf("status=%d error=%q, want 401 unauthorized", w.Code, errorCode(t, env))
		}
	})
	t.Run("no_permission_403", func(t *testing.T) {
		f := newFixture()
		api := NewIpBlockApi(f.svc, staticActor{name: "op", set: permissions.NewSet(ipBlockActionList)})
		r := newRouter(api)
		w, env := doRequest(t, r, http.MethodPost, "/admin/ip-blocks", `{"ip_or_cidr":"203.0.113.5"}`, "")
		if w.Code != http.StatusForbidden || errorCode(t, env) != "forbidden" {
			t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errorCode(t, env))
		}
	})
	t.Run("missing_ip_or_cidr_422", func(t *testing.T) {
		f := newFixture()
		api := NewIpBlockApi(f.svc, staticActor{name: "op", set: wildcard()})
		r := newRouter(api)
		w, env := doRequest(t, r, http.MethodPost, "/admin/ip-blocks", `{"reason":"缺 ip_or_cidr"}`, "")
		if w.Code != http.StatusUnprocessableEntity || errorCode(t, env) != "validation_failed" {
			t.Fatalf("status=%d error=%q, want 422 validation_failed", w.Code, errorCode(t, env))
		}
	})
	t.Run("invalid_ip_422", func(t *testing.T) {
		f := newFixture()
		api := NewIpBlockApi(f.svc, staticActor{name: "op", set: wildcard()})
		r := newRouter(api)
		w, env := doRequest(t, r, http.MethodPost, "/admin/ip-blocks", `{"ip_or_cidr":"not-an-ip"}`, "")
		if w.Code != http.StatusUnprocessableEntity || errorCode(t, env) != "validation_failed" {
			t.Fatalf("status=%d error=%q, want 422 validation_failed", w.Code, errorCode(t, env))
		}
	})
	t.Run("self_block_422", func(t *testing.T) {
		f := newFixture()
		api := NewIpBlockApi(f.svc, staticActor{name: "op", set: wildcard()})
		r := newRouter(api)
		w, env := doRequest(t, r, http.MethodPost, "/admin/ip-blocks", `{"ip_or_cidr":"203.0.113.0/24"}`, "203.0.113.9:1234")
		if w.Code != http.StatusUnprocessableEntity || errorCode(t, env) != "ip_block_self" {
			t.Fatalf("status=%d error=%q, want 422 ip_block_self", w.Code, errorCode(t, env))
		}
	})
	t.Run("success_activates_valkey", func(t *testing.T) {
		f := newFixture()
		api := NewIpBlockApi(f.svc, staticActor{name: "op", set: wildcard()})
		r := newRouter(api)

		w, env := doRequest(t, r, http.MethodPost, "/admin/ip-blocks",
			`{"ip_or_cidr":"203.0.113.5","reason":"HTTP 层创建"}`, "")
		if w.Code != http.StatusOK {
			t.Fatalf("status=%d, want 200 (body %s)", w.Code, w.Body.String())
		}
		b := decodeBlock(t, env)
		if b.IPOrCIDR != "203.0.113.5" || b.Source != ipblocksvc.SourceManual || b.CreatedBy != "op" || b.Reason != "HTTP 层创建" {
			t.Fatalf("created block = %+v", b)
		}
		// The active Valkey key is in effect: IsBlocked (real service, reading
		// only Valkey) reports a hit for the blocked IP.
		if hit := f.svc.IsBlocked(context.Background(), "203.0.113.5", nil); hit == nil || hit.ID != b.ID {
			t.Fatalf("IsBlocked after create = %+v, want hit id=%d (Valkey key not active)", hit, b.ID)
		}
	})
	t.Run("permanent_sentinel", func(t *testing.T) {
		f := newFixture()
		api := NewIpBlockApi(f.svc, staticActor{name: "op", set: wildcard()})
		r := newRouter(api)

		w, env := doRequest(t, r, http.MethodPost, "/admin/ip-blocks",
			`{"ip_or_cidr":"203.0.113.6","permanent":true}`, "")
		if w.Code != http.StatusOK {
			t.Fatalf("status=%d, want 200 (body %s)", w.Code, w.Body.String())
		}
		b := decodeBlock(t, env)
		if b.ExpiresAt != ipblocksvc.PermanentExpiresAt || !b.Permanent {
			t.Fatalf("permanent block = %+v, want expires_at=%s permanent=true", b, ipblocksvc.PermanentExpiresAt)
		}
	})
}

// testV45667Delete covers DELETE /admin/ip-blocks/:id: 401/403, missing id →
// 404, success → 200 with revoked_at set and the row absent from active=1, and
// idempotent re-delete.
func testV45667Delete(t *testing.T) {
	t.Run("unauthenticated_401", func(t *testing.T) {
		f := newFixture()
		api := NewIpBlockApi(f.svc, staticActor{err: errUnauthenticated})
		r := newRouter(api)
		w, env := doRequest(t, r, http.MethodDelete, "/admin/ip-blocks/1", "", "")
		if w.Code != http.StatusUnauthorized || errorCode(t, env) != "unauthorized" {
			t.Fatalf("status=%d error=%q, want 401 unauthorized", w.Code, errorCode(t, env))
		}
	})
	t.Run("no_permission_403", func(t *testing.T) {
		f := newFixture()
		api := NewIpBlockApi(f.svc, staticActor{name: "op", set: permissions.NewSet(ipBlockActionList)})
		r := newRouter(api)
		w, env := doRequest(t, r, http.MethodDelete, "/admin/ip-blocks/1", "", "")
		if w.Code != http.StatusForbidden || errorCode(t, env) != "forbidden" {
			t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errorCode(t, env))
		}
	})
	t.Run("missing_id_404", func(t *testing.T) {
		f := newFixture()
		api := NewIpBlockApi(f.svc, staticActor{name: "op", set: wildcard()})
		r := newRouter(api)
		w, env := doRequest(t, r, http.MethodDelete, "/admin/ip-blocks/999999999", "", "")
		if w.Code != http.StatusNotFound || errorCode(t, env) != "not_found" {
			t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errorCode(t, env))
		}
	})
	t.Run("non_numeric_id_404", func(t *testing.T) {
		f := newFixture()
		api := NewIpBlockApi(f.svc, staticActor{name: "op", set: wildcard()})
		r := newRouter(api)
		w, env := doRequest(t, r, http.MethodDelete, "/admin/ip-blocks/abc", "", "")
		if w.Code != http.StatusNotFound || errorCode(t, env) != "not_found" {
			t.Fatalf("status=%d error=%q, want 404 not_found", w.Code, errorCode(t, env))
		}
	})
	t.Run("revoke_marks_and_hides_from_active", func(t *testing.T) {
		f := newFixture()
		row, err := f.svc.Create(context.Background(), ipblocksvc.CreateRequest{
			IPOrCIDR: "198.51.100.20", Reason: "待解封", Source: ipblocksvc.SourceManual, CreatedBy: "seed",
		})
		if err != nil {
			t.Fatalf("seed create: %v", err)
		}
		api := NewIpBlockApi(f.svc, staticActor{name: "op", set: wildcard()})
		r := newRouter(api)

		w, _ := doRequest(t, r, http.MethodDelete, "/admin/ip-blocks/"+strconv.FormatInt(row.ID, 10), "", "")
		if w.Code != http.StatusOK {
			t.Fatalf("status=%d, want 200 (body %s)", w.Code, w.Body.String())
		}
		got, err := f.store.FindByID(context.Background(), row.ID)
		if err != nil {
			t.Fatalf("FindByID: %v", err)
		}
		if got.RevokedAt == nil || *got.RevokedBy != "op" {
			t.Fatalf("revoked row = %+v, want revoked_at set and revoked_by=op", got)
		}
		// active=1 no longer contains it.
		w, env := doRequest(t, r, http.MethodGet, "/admin/ip-blocks?active=1", "", "")
		if w.Code != http.StatusOK {
			t.Fatalf("list status=%d, want 200", w.Code)
		}
		items, _ := decodeList(t, env)
		for _, it := range items {
			if it.ID == row.ID {
				t.Fatalf("active=1 list still contains revoked id %d", row.ID)
			}
		}
		// Idempotent: re-delete the same (now revoked) id still succeeds.
		w, _ = doRequest(t, r, http.MethodDelete, "/admin/ip-blocks/"+strconv.FormatInt(row.ID, 10), "", "")
		if w.Code != http.StatusOK {
			t.Fatalf("re-delete status=%d, want 200 (idempotent)", w.Code)
		}
	})
}

// testV45697Unban covers POST /admin/ip-blocks/unban: 401/403, malformed body
// → 422, invalid target → 422, success → 200 {revoked:n} and idempotent replay
// → {revoked:0}.
func testV45697Unban(t *testing.T) {
	t.Run("unauthenticated_401", func(t *testing.T) {
		f := newFixture()
		api := NewIpBlockApi(f.svc, staticActor{err: errUnauthenticated})
		r := newRouter(api)
		w, env := doRequest(t, r, http.MethodPost, "/admin/ip-blocks/unban", `{"ip_or_cidr":"203.0.113.5"}`, "")
		if w.Code != http.StatusUnauthorized || errorCode(t, env) != "unauthorized" {
			t.Fatalf("status=%d error=%q, want 401 unauthorized", w.Code, errorCode(t, env))
		}
	})
	t.Run("no_permission_403", func(t *testing.T) {
		f := newFixture()
		api := NewIpBlockApi(f.svc, staticActor{name: "op", set: permissions.NewSet(ipBlockActionList)})
		r := newRouter(api)
		w, env := doRequest(t, r, http.MethodPost, "/admin/ip-blocks/unban", `{"ip_or_cidr":"203.0.113.5"}`, "")
		if w.Code != http.StatusForbidden || errorCode(t, env) != "forbidden" {
			t.Fatalf("status=%d error=%q, want 403 forbidden", w.Code, errorCode(t, env))
		}
	})
	t.Run("extra_key_422", func(t *testing.T) {
		f := newFixture()
		api := NewIpBlockApi(f.svc, staticActor{name: "op", set: wildcard()})
		r := newRouter(api)
		w, env := doRequest(t, r, http.MethodPost, "/admin/ip-blocks/unban", `{"ip_or_cidr":"203.0.113.5","reason":"x"}`, "")
		if w.Code != http.StatusUnprocessableEntity || errorCode(t, env) != "validation_failed" {
			t.Fatalf("status=%d error=%q, want 422 validation_failed", w.Code, errorCode(t, env))
		}
	})
	t.Run("invalid_target_422", func(t *testing.T) {
		f := newFixture()
		api := NewIpBlockApi(f.svc, staticActor{name: "op", set: wildcard()})
		r := newRouter(api)
		w, env := doRequest(t, r, http.MethodPost, "/admin/ip-blocks/unban", `{"ip_or_cidr":"bad"}`, "")
		if w.Code != http.StatusUnprocessableEntity || errorCode(t, env) != "validation_failed" {
			t.Fatalf("status=%d error=%q, want 422 validation_failed", w.Code, errorCode(t, env))
		}
	})
	t.Run("idempotent_revoke_count", func(t *testing.T) {
		f := newFixture()
		if _, err := f.svc.Create(context.Background(), ipblocksvc.CreateRequest{
			IPOrCIDR: "203.0.113.7", Reason: "x", Source: ipblocksvc.SourceManual, CreatedBy: "seed",
		}); err != nil {
			t.Fatalf("seed create: %v", err)
		}
		api := NewIpBlockApi(f.svc, staticActor{name: "op", set: wildcard()})
		r := newRouter(api)

		w, env := doRequest(t, r, http.MethodPost, "/admin/ip-blocks/unban", `{"ip_or_cidr":"203.0.113.7"}`, "")
		if w.Code != http.StatusOK {
			t.Fatalf("status=%d, want 200 (body %s)", w.Code, w.Body.String())
		}
		if n := decodeRevoked(t, env); n != 1 {
			t.Fatalf("revoked = %d, want 1", n)
		}
		w, env = doRequest(t, r, http.MethodPost, "/admin/ip-blocks/unban", `{"ip_or_cidr":"203.0.113.7"}`, "")
		if w.Code != http.StatusOK {
			t.Fatalf("replay status=%d, want 200", w.Code)
		}
		if n := decodeRevoked(t, env); n != 0 {
			t.Fatalf("replay revoked = %d, want 0 (idempotent)", n)
		}
	})
}
