package users

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	memberadmin "github.com/flipped-aurora/gin-vue-admin/server/service/member/admin"
	"github.com/gin-gonic/gin"
)

// fakeActor is a synthetic ActorResolver.
type fakeActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (f fakeActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return f.id, f.set, f.err
}

func wildcardActor() fakeActor {
	return fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)}
}

type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
}

func newHarness() (*UsersApi, *gin.Engine) {
	store := memberadmin.NewMemoryStore()
	store.SeedGroup(memberadmin.Group{ID: 1, Name: "游客", Status: 1})
	store.SeedGroup(memberadmin.Group{ID: 2, Name: "默认会员", Status: 1})
	svc := memberadmin.New(store, memberadmin.Deps{
		Now: func() time.Time { return time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC) },
	})
	api := NewUsersApi(svc, wildcardActor())
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitUsersRouter(r.Group("/admin"), api)
	return api, r
}

func do(t *testing.T, r *gin.Engine, method, path, body string) (*httptest.ResponseRecorder, envelope) {
	t.Helper()
	var req *http.Request
	if body == "" {
		req = httptest.NewRequest(method, path, nil)
	} else {
		req = httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode %q: %v", w.Body.String(), err)
	}
	return w, env
}

func TestCreateAndList(t *testing.T) {
	_, r := newHarness()

	w, env := do(t, r, http.MethodPost, "/admin/users", `{"name":"alice","password":"pass1234","nick_name":"A"}`)
	if w.Code != http.StatusOK || env.Code != 0 {
		t.Fatalf("create status=%d env=%+v", w.Code, env)
	}
	if env.Data["name"] != "alice" {
		t.Fatalf("create name = %v", env.Data["name"])
	}

	w, env = do(t, r, http.MethodGet, "/admin/users", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list status=%d", w.Code)
	}
	items := env.Data["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("list items = %d, want 1", len(items))
	}
}

func TestUpdateProfile(t *testing.T) {
	_, r := newHarness()
	_, _ = do(t, r, http.MethodPost, "/admin/users", `{"name":"alice","password":"pass1234"}`)

	w, env := do(t, r, http.MethodPut, "/admin/users/1", `{"nick_name":"新昵称"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("update status=%d body=%s", w.Code, w.Body.String())
	}
	if env.Data["nick_name"] != "新昵称" || env.Data["name"] != "alice" {
		t.Fatalf("update = %+v, want nick=新昵称 name=alice", env.Data)
	}
}

func TestPermissionDenied(t *testing.T) {
	store := memberadmin.NewMemoryStore()
	svc := memberadmin.New(store, memberadmin.Deps{})
	api := NewUsersApi(svc, fakeActor{id: 1, set: permissions.NewSet(userListAction)})
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitUsersRouter(r.Group("/admin"), api)

	w, env := do(t, r, http.MethodDelete, "/admin/users", `{"ids":[1]}`)
	if w.Code != http.StatusForbidden || env.Data["error"] != "forbidden" {
		t.Fatalf("delete status=%d err=%v, want 403/forbidden", w.Code, env.Data["error"])
	}
}

func TestUpdateProfileNameDuplicate(t *testing.T) {
	_, r := newHarness()
	_, _ = do(t, r, http.MethodPost, "/admin/users", `{"name":"alice","password":"pass1234"}`)
	_, _ = do(t, r, http.MethodPost, "/admin/users", `{"name":"bob","password":"pass1234"}`)

	w, env := do(t, r, http.MethodPut, "/admin/users/1", `{"name":"bob"}`)
	if w.Code != http.StatusUnprocessableEntity || env.Data["error"] != "user_name_duplicate" {
		t.Fatalf("rename status=%d err=%v, want 422/user_name_duplicate", w.Code, env.Data["error"])
	}
}
