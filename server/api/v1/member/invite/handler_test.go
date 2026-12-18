package invite

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	invitecode "github.com/flipped-aurora/gin-vue-admin/server/service/member/invitecode"
	"github.com/gin-gonic/gin"
)

var fixedTime = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

const hour = time.Hour

// fakeResolver is the injectable bearer-auth resolver for the adapter. By
// default it resolves to m (an authenticated member); deny=true resolves to a
// guest (ok=false).
type fakeResolver struct {
	m    invitecode.User
	deny bool
}

func (f *fakeResolver) ResolveUser(*gin.Context) (invitecode.User, bool) {
	if f.deny {
		return invitecode.User{}, false
	}
	return f.m, true
}

// newTestRouter builds a gin engine with the adapter mounted on /api and the
// given service + resolver.
func newTestRouter(svc Service, users UserResolver) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("/api"), NewApi(svc, users))
	return r
}

// doJSON performs a JSON request through the router and returns the recorder.
func doJSON(t *testing.T, r http.Handler, method, path string, headers map[string]string, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rd *strings.Reader
	if body == "" {
		rd = strings.NewReader("")
	} else {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rd)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

// decodeEnvelope decodes a v11 envelope response body.
func decodeEnvelope(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v\nbody=%q", err, w.Body.String())
	}
	return out
}

// seqCodes returns a deterministic code generator yielding the given codes in
// order and then repeating the last (kept simple for the adapter tests; the
// service's own collision/retry coverage lives in service/member/invitecode).
func seqCodes(codes ...string) invitecode.CodeGenerator {
	i := 0
	return func() string {
		if i < len(codes) {
			c := codes[i]
			i++
			return c
		}
		return codes[len(codes)-1]
	}
}

// --- InviteCode endpoint unit tests ---

func TestInviteCodeGuest401(t *testing.T) {
	r := newTestRouter(invitecode.New(invitecode.NewMemoryStore(), invitecode.Deps{}), nil)
	w := doJSON(t, r, http.MethodPost, "/api/user/invite-code", nil, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != "unauthenticated" {
		t.Fatalf("error = %v, want unauthenticated", decodeEnvelope(t, w)["error"])
	}
}

func TestInviteCodeNilService500(t *testing.T) {
	r := newTestRouter(nil, &fakeResolver{m: invitecode.User{ID: 1}})
	w := doJSON(t, r, http.MethodPost, "/api/user/invite-code", nil, "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	if decodeEnvelope(t, w)["error"] != "internal_error" {
		t.Fatalf("error = %v, want internal_error", decodeEnvelope(t, w)["error"])
	}
}

func TestInviteCodeRetrievesStoredCodeOnStaleView(t *testing.T) {
	// The resolver reports an empty invite_code, but the store already has one
	// (as if a concurrent request wrote it). The affected===0 read-back path in
	// AssignCode must return the stored code, not a fresh one.
	store := invitecode.NewMemoryStore(invitecode.Member{ID: 1, InviteCode: "CONCUR01"})
	svc := invitecode.New(store, invitecode.Deps{Codegen: seqCodes("NEWCODE1")})
	r := newTestRouter(svc, &fakeResolver{m: invitecode.User{ID: 1}})

	w := doJSON(t, r, http.MethodPost, "/api/user/invite-code", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if got := decodeEnvelope(t, w)["data"].(map[string]any)["invite_code"]; got != "CONCUR01" {
		t.Fatalf("invite_code = %v, want CONCUR01", got)
	}
}

func TestInviteCodeServiceError500(t *testing.T) {
	store := invitecode.NewMemoryStore(invitecode.Member{ID: 1, InviteCode: ""})
	svc := invitecode.New(store, invitecode.Deps{})
	store.Fail(errors.New("synthetic db down"))
	r := newTestRouter(svc, &fakeResolver{m: invitecode.User{ID: 1}})

	w := doJSON(t, r, http.MethodPost, "/api/user/invite-code", nil, "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	// The underlying error text must never be echoed.
	if strings.Contains(w.Body.String(), "synthetic db down") {
		t.Fatalf("error text leaked: %s", w.Body.String())
	}
}

// --- Invitees endpoint unit tests ---

func TestInviteesCreatedAtFormatted(t *testing.T) {
	store := invitecode.NewMemoryStore(
		invitecode.Member{ID: 1, InviteCode: "MINE1234"},
		invitecode.Member{ID: 2, NickName: "甲", CreatedAt: fixedTime, PID: 1},
	)
	svc := invitecode.New(store, invitecode.Deps{})
	r := newTestRouter(svc, &fakeResolver{m: invitecode.User{ID: 1}})

	w := doJSON(t, r, http.MethodGet, "/api/user/invitees?level=1", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	item := decodeEnvelope(t, w)["data"].(map[string]any)["items"].([]any)[0].(map[string]any)
	if item["created_at"] != "2026-12-01 10:00:00" {
		t.Fatalf("created_at = %v, want v11 Y-m-d H:i:s shape", item["created_at"])
	}
}

func TestInviteesPaginationDefaults(t *testing.T) {
	store := invitecode.NewMemoryStore(
		invitecode.Member{ID: 1, InviteCode: "MINE1234"},
		invitecode.Member{ID: 2, PID: 1},
	)
	svc := invitecode.New(store, invitecode.Deps{})
	r := newTestRouter(svc, &fakeResolver{m: invitecode.User{ID: 1}})

	w := doJSON(t, r, http.MethodGet, "/api/user/invitees?level=1", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	p := decodeEnvelope(t, w)["data"].(map[string]any)["pagination"].(map[string]any)
	if p["page"] != float64(1) || p["per_page"] != float64(20) {
		t.Fatalf("pagination = %v, want page=1 per_page=20 defaults", p)
	}
}

func TestInviteesMissingLevel422(t *testing.T) {
	svc := invitecode.New(invitecode.NewMemoryStore(invitecode.Member{ID: 1, InviteCode: "MINE1234"}), invitecode.Deps{})
	r := newTestRouter(svc, &fakeResolver{m: invitecode.User{ID: 1}})

	w := doJSON(t, r, http.MethodGet, "/api/user/invitees", nil, "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
}

func TestInviteesLevelBounds(t *testing.T) {
	svc := invitecode.New(invitecode.NewMemoryStore(invitecode.Member{ID: 1, InviteCode: "MINE1234"}), invitecode.Deps{})
	r := newTestRouter(svc, &fakeResolver{m: invitecode.User{ID: 1}})

	for _, level := range []string{"0", "4", "-1", "99"} {
		w := doJSON(t, r, http.MethodGet, "/api/user/invitees?level="+level, nil, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("level=%s status = %d, want 422", level, w.Code)
		}
	}
}

func TestInviteesUnknownKey422(t *testing.T) {
	svc := invitecode.New(invitecode.NewMemoryStore(invitecode.Member{ID: 1, InviteCode: "MINE1234"}), invitecode.Deps{})
	r := newTestRouter(svc, &fakeResolver{m: invitecode.User{ID: 1}})

	w := doJSON(t, r, http.MethodGet, "/api/user/invitees?level=1&name=alice", nil, "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
}

// --- Summary endpoint unit tests ---

func TestSummaryAnyQueryKey422(t *testing.T) {
	svc := invitecode.New(invitecode.NewMemoryStore(invitecode.Member{ID: 1, InviteCode: "MINE1234"}), invitecode.Deps{})
	r := newTestRouter(svc, &fakeResolver{m: invitecode.User{ID: 1}})

	// Even an empty-value query key is rejected (v11 get() !== []).
	w := doJSON(t, r, http.MethodGet, "/api/user/invite/summary?foo=", nil, "")
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422", w.Code)
	}
}

func TestSummaryNextTierNullWhenExhausted(t *testing.T) {
	store := invitecode.NewMemoryStore(invitecode.Member{ID: 1, InviteCode: "MINE1234"})
	svc := invitecode.New(store, invitecode.Deps{
		Config: func() invitecode.MilestoneConfig {
			return invitecode.MilestoneConfig{Status: true, Tiers: `[{"count":5,"group_id":0,"duration":"","points":100}]`}
		},
	})
	member := invitecode.User{ID: 1, InviteCode: "MINE1234", InviteCount: 10, InviteRewardLevel: 5}
	r := newTestRouter(svc, &fakeResolver{m: member})

	w := doJSON(t, r, http.MethodGet, "/api/user/invite/summary", nil, "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	milestone := decodeEnvelope(t, w)["data"].(map[string]any)["milestone"].(map[string]any)
	if milestone["next_tier"] != nil {
		t.Fatalf("next_tier = %v, want null (all tiers reached)", milestone["next_tier"])
	}
}
