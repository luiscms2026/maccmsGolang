package invite

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	invitecode "github.com/flipped-aurora/gin-vue-admin/server/service/member/invitecode"
)

// TestD08 is the D08 domain acceptance entry for the member invite HTTP slice
// (docs/AGENTS.md requires a TestDxx entry; run with -run '^TestD08$'). It
// aggregates the trace.tsv V IDs owned by this slice — V24730 invite-code,
// V24772 invitees, V24838 summary — each as a subtest that performs a real
// HTTP request through the gin router and asserts the v11 status/envelope
// contract, so an empty or skipped run cannot masquerade as a pass.
func TestD08(t *testing.T) {
	t.Run("V24730/invite_code_generate_and_concurrent_same_unique_code", testD08InviteCode)
	t.Run("V24772/invitees_level_filter_three_fields_and_validation", testD08Invitees)
	t.Run("V24838/summary_aggregation_and_any_query_key_422", testD08Summary)
}

// testD08InviteCode covers V24730: 401 for a guest, 200 with the generated
// code, idempotent retrieval of an existing code, and the affected===1
// concurrency gate — N concurrent POSTs all converge on the same unique code
// and the store ends with exactly that one code.
func testD08InviteCode(t *testing.T) {
	// Guest → 401 before any store access.
	r := newTestRouter(invitecode.New(invitecode.NewMemoryStore(), invitecode.Deps{}), &fakeResolver{deny: true})
	w := doJSON(t, r, http.MethodPost, "/api/user/invite-code", nil, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("guest status = %d, want 401", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != "unauthenticated" {
		t.Fatalf("guest error = %v, want unauthenticated", decodeEnvelope(t, w)["error"])
	}

	// Success → 200 {"invite_code":"…"}; the member's code is assigned.
	store := invitecode.NewMemoryStore(invitecode.Member{ID: 1, InviteCode: ""})
	svc := invitecode.New(store, invitecode.Deps{Codegen: seqCodes("ABCDEFGH")})
	r = newTestRouter(svc, &fakeResolver{m: invitecode.User{ID: 1}})
	w = doJSON(t, r, http.MethodPost, "/api/user/invite-code", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("generate status = %d, want 200", w.Code)
	}
	data := decodeEnvelope(t, w)["data"].(map[string]any)
	if data["invite_code"] != "ABCDEFGH" {
		t.Fatalf("invite_code = %v, want ABCDEFGH", data["invite_code"])
	}
	if store.Code(1) != "ABCDEFGH" {
		t.Fatalf("stored code = %q, want ABCDEFGH", store.Code(1))
	}

	// Idempotent: an already-stored code is retrieved unchanged (the resolver
	// returns a member view with the stored code, short-circuiting assignment).
	r2 := newTestRouter(svc, &fakeResolver{m: invitecode.User{ID: 1, InviteCode: "ABCDEFGH"}})
	w = doJSON(t, r2, http.MethodPost, "/api/user/invite-code", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("idempotent status = %d, want 200", w.Code)
	}
	if decodeEnvelope(t, w)["data"].(map[string]any)["invite_code"] != "ABCDEFGH" {
		t.Fatalf("idempotent invite_code = %v, want ABCDEFGH", decodeEnvelope(t, w)["data"])
	}

	// Concurrency: N requests racing with a stale empty-code view all converge.
	concurrent := invitecode.NewMemoryStore(invitecode.Member{ID: 7, InviteCode: ""})
	var next atomic.Uint64
	concurrentSvc := invitecode.New(concurrent, invitecode.Deps{Codegen: func() string {
		return fmt.Sprintf("%08X", next.Add(1))
	}})
	r3 := newTestRouter(concurrentSvc, &fakeResolver{m: invitecode.User{ID: 7}})

	const n = 16
	type result struct {
		status int
		body   string
	}
	results := make([]result, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, "/api/user/invite-code", strings.NewReader(""))
			rec := httptest.NewRecorder()
			r3.ServeHTTP(rec, req)
			results[i] = result{status: rec.Code, body: rec.Body.String()}
		}(i)
	}
	wg.Wait()

	var code string
	for i, res := range results {
		if res.status != http.StatusOK {
			t.Fatalf("concurrent request %d status = %d, want 200 (body=%s)", i, res.status, res.body)
		}
		var env map[string]any
		if err := json.Unmarshal([]byte(res.body), &env); err != nil {
			t.Fatalf("concurrent request %d body not JSON: %v", i, err)
		}
		c := env["data"].(map[string]any)["invite_code"].(string)
		if c == "" {
			t.Fatalf("concurrent request %d invite_code empty", i)
		}
		if code == "" {
			code = c
		} else if c != code {
			t.Fatalf("concurrent codes diverge: %q vs %q", code, c)
		}
	}
	if got := concurrent.Code(7); got != code {
		t.Fatalf("stored code = %q, want %q (exactly one unique code)", got, code)
	}
}

// testD08Invitees covers V24772: 401 for a guest, the level-filtered paginated
// downline restricted to id/nick_name/created_at, and the 422 validation
// failures (missing level, out-of-range level, unknown key, page<1, per_page>100).
func testD08Invitees(t *testing.T) {
	store := invitecode.NewMemoryStore(
		invitecode.Member{ID: 1, InviteCode: "MINE1234"},
		invitecode.Member{ID: 2, NickName: "甲", CreatedAt: fixedTime, PID: 1},
		invitecode.Member{ID: 3, NickName: "乙", CreatedAt: fixedTime.Add(hour), PID: 1},
		invitecode.Member{ID: 4, PID2: 1}, // level 2, not level 1
	)
	svc := invitecode.New(store, invitecode.Deps{})
	r := newTestRouter(svc, &fakeResolver{m: invitecode.User{ID: 1, InviteCode: "MINE1234"}})

	// Guest → 401.
	rGuest := newTestRouter(svc, &fakeResolver{deny: true})
	w := doJSON(t, rGuest, http.MethodGet, "/api/user/invitees?level=1", nil, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("guest status = %d, want 401", w.Code)
	}

	// Success: level=1 → two downline rows, newest first, only three fields.
	w = doJSON(t, r, http.MethodGet, "/api/user/invitees?level=1", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	data := decodeEnvelope(t, w)["data"].(map[string]any)
	items := data["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items = %d, want 2", len(items))
	}
	first := items[0].(map[string]any)
	if first["id"] != float64(3) || first["nick_name"] != "乙" {
		t.Fatalf("first item = %v, want id=3 nick_name=乙", first)
	}
	if len(first) != 3 {
		t.Fatalf("first item keys = %d %v, want exactly id/nick_name/created_at", len(first), first)
	}
	if _, leak := first["name"]; leak {
		t.Fatalf("invitee leaked login name: %v", first)
	}
	if _, leak := first["email"]; leak {
		t.Fatalf("invitee leaked email: %v", first)
	}
	pagination := data["pagination"].(map[string]any)
	if pagination["total"] != float64(2) || pagination["per_page"] != float64(20) || pagination["total_pages"] != float64(1) {
		t.Fatalf("pagination = %v, want total=2 per_page=20 total_pages=1", pagination)
	}

	// Level 2 → only the pid_2 downline.
	w = doJSON(t, r, http.MethodGet, "/api/user/invitees?level=2", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("level=2 status = %d, want 200", w.Code)
	}
	data2 := decodeEnvelope(t, w)["data"].(map[string]any)
	if got := data2["items"].([]any); len(got) != 1 {
		t.Fatalf("level=2 items = %d, want 1", len(got))
	}

	// Validation failures → 422 (missing level, out-of-range level, unknown key,
	// page<1, per_page>100, non-integer).
	for _, q := range []string{
		"",
		"?level=0",
		"?level=4",
		"?level=1&foo=bar",
		"?level=1&page=0",
		"?level=1&per_page=101",
		"?level=x",
	} {
		w = doJSON(t, r, http.MethodGet, "/api/user/invitees"+q, nil, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("query %q status = %d, want 422", q, w.Code)
		}
		if decodeEnvelope(t, w)["error"] != "validation_failed" {
			t.Fatalf("query %q error = %v, want validation_failed", q, decodeEnvelope(t, w)["error"])
		}
	}
}

// testD08Summary covers V24838: 401 for a guest, the read-only aggregation
// envelope (invite_code / invitees / milestone / points_totals), and the 422
// for any query key.
func testD08Summary(t *testing.T) {
	store := invitecode.NewMemoryStore(
		invitecode.Member{ID: 1, InviteCode: "MINE1234"},
		invitecode.Member{ID: 2, PID: 1},
		invitecode.Member{ID: 3, PID: 1},
		invitecode.Member{ID: 4, PID2: 1},
	)
	svc := invitecode.New(store, invitecode.Deps{
		Config: func() invitecode.MilestoneConfig {
			return invitecode.MilestoneConfig{
				Status: true,
				Tiers:  `[{"count":5,"group_id":0,"duration":"","points":100},{"count":10,"group_id":0,"duration":"","points":200}]`,
			}
		},
		Points: func(_ context.Context, _ uint32, biz string) (int64, error) {
			return map[string]int64{"invite_register": 100, "invite_visit": 50}[biz], nil
		},
	})
	member := invitecode.User{ID: 1, InviteCode: "MINE1234", InviteCount: 7, InviteRewardLevel: 5}
	r := newTestRouter(svc, &fakeResolver{m: member})

	// Guest → 401.
	rGuest := newTestRouter(svc, &fakeResolver{deny: true})
	w := doJSON(t, rGuest, http.MethodGet, "/api/user/invite/summary", nil, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("guest status = %d, want 401", w.Code)
	}

	// Any query key → 422 (v11 summary() throws when get() !== []).
	w = doJSON(t, r, http.MethodGet, "/api/user/invite/summary?foo=1", nil, "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("query-key status = %d, want 422", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != "validation_failed" {
		t.Fatalf("query-key error = %v, want validation_failed", decodeEnvelope(t, w)["error"])
	}

	// Success: full aggregation envelope.
	w = doJSON(t, r, http.MethodGet, "/api/user/invite/summary", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	data := decodeEnvelope(t, w)["data"].(map[string]any)
	if data["invite_code"] != "MINE1234" {
		t.Fatalf("invite_code = %v, want MINE1234", data["invite_code"])
	}
	invitees := data["invitees"].(map[string]any)
	if invitees["level_1"] != float64(2) || invitees["level_2"] != float64(1) || invitees["level_3"] != float64(0) {
		t.Fatalf("invitees = %v, want {2 1 0}", invitees)
	}
	milestone := data["milestone"].(map[string]any)
	if milestone["status"] != true || milestone["invite_count"] != float64(7) || milestone["reward_level"] != float64(5) {
		t.Fatalf("milestone = %v, want status=true count=7 level=5", milestone)
	}
	next := milestone["next_tier"].(map[string]any)
	if next["count"] != float64(10) || next["remaining"] != float64(3) {
		t.Fatalf("next_tier = %v, want {count:10 remaining:3}", next)
	}
	points := data["points_totals"].(map[string]any)
	if points["invite_register"] != float64(100) || points["invite_visit"] != float64(50) {
		t.Fatalf("points_totals = %v, want register=100 visit=50", points)
	}
	if points["invite_milestone"] != float64(0) || points["invite_commission"] != float64(0) {
		t.Fatalf("points_totals = %v, want milestone/commission 0", points)
	}
}
