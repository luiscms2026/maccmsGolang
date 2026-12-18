package webpush

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin"
	notifywebpush "github.com/flipped-aurora/gin-vue-admin/server/service/notify/webpush"
	"github.com/gin-gonic/gin"
)

// memoryConfig is an in-memory ConfigSource double. It records the last
// persisted key pair, counts SaveVapidKeys calls (so a denied request can be
// proven to have no side effect) and can inject a write failure. All values are
// synthetic.
type memoryConfig struct {
	publicKey  string
	privateKey string
	calls      int
	err        error
}

func (m *memoryConfig) SaveVapidKeys(_ context.Context, publicKey, privateKey string) error {
	m.calls++
	if m.err != nil {
		return m.err
	}
	m.publicKey = publicKey
	m.privateKey = privateKey
	return nil
}

// base64url87Re is the v11 acceptance shape for vapid_public_key
// (SystemConfigIssue839Test E3: /^[A-Za-z0-9_-]{87}$/).
var base64url87Re = regexp.MustCompile(`^[A-Za-z0-9_-]{87}$`)

func newRouter(api *Api) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitRouter(r.Group("admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

func do(t *testing.T, r *gin.Engine) (*httptest.ResponseRecorder, envelope, string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/admin/config/webpush/vapid-keys", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env, w.Body.String()
}

func errorCode(t *testing.T, env envelope) string {
	t.Helper()
	var m map[string]string
	if err := json.Unmarshal(env.Data, &m); err != nil {
		t.Fatalf("decode error data %q: %v", env.Data, err)
	}
	return m["error"]
}

func dataMap(t *testing.T, env envelope) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(env.Data, &m); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
	return m
}

// --- 正例 V34966：生成成功仅回公钥（87 字符 base64url），私钥/subject 不出响应 ---

func TestVapidKeysSuccessReturnsOnlyPublicKey(t *testing.T) {
	cfg := &memoryConfig{}
	api := NewApi(notifywebpush.NewVapidKeyGenerator(cfg), cmsadmin.NewPointAuthorizer("*"))
	r := newRouter(api)

	w, env, body := do(t, r)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, body)
	}
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0 (body %s)", env.Code, body)
	}
	data := dataMap(t, env)
	if len(data) != 1 {
		t.Fatalf("data has %d keys %#v, want exactly {vapid_public_key}", len(data), data)
	}
	pub, ok := data["vapid_public_key"].(string)
	if !ok {
		t.Fatalf("vapid_public_key = %#v, want string", data["vapid_public_key"])
	}
	if !base64url87Re.MatchString(pub) {
		t.Fatalf("vapid_public_key = %q, want exactly 87 base64url chars", pub)
	}
	// The private key and vapid_subject must never appear in the response body.
	if cfg.privateKey == "" {
		t.Fatal("private key was not persisted, test double misconfigured")
	}
	for _, forbidden := range []string{cfg.privateKey, "vapid_private_key", "vapid_subject", "PRIVATE KEY"} {
		if strings.Contains(body, forbidden) {
			t.Fatalf("response leaks %q: %s", forbidden, body)
		}
	}
}

// --- 正例：返回的公钥与经 ConfigSource 持久化的公钥一致，私钥为单行 base64 ---

func TestVapidKeysPersistedPairMatchesReturned(t *testing.T) {
	cfg := &memoryConfig{}
	api := NewApi(notifywebpush.NewVapidKeyGenerator(cfg), cmsadmin.NewPointAuthorizer("config.update"))
	r := newRouter(api)

	_, env, body := do(t, r)
	if env.Code != 0 {
		t.Fatalf("code = %d, want 0 (body %s)", env.Code, body)
	}
	data := dataMap(t, env)
	pub := data["vapid_public_key"].(string)

	if cfg.calls != 1 {
		t.Fatalf("SaveVapidKeys calls = %d, want 1", cfg.calls)
	}
	if cfg.publicKey != pub {
		t.Fatalf("persisted public key = %q, returned = %q, want equal", cfg.publicKey, pub)
	}
	if cfg.privateKey == "" {
		t.Fatal("persisted private key is empty")
	}
	if strings.ContainsAny(cfg.privateKey, "\r\n") {
		t.Fatal("persisted private key must be a single base64 line")
	}
}

// --- 反例：无权限 403 且不触发生成（无副作用）---

func TestVapidKeysDeniedDoesNotGenerate(t *testing.T) {
	cfg := &memoryConfig{}
	// config.read alone (and no config_scope.webpush) does not authorize the write.
	api := NewApi(notifywebpush.NewVapidKeyGenerator(cfg), cmsadmin.NewPointAuthorizer("config.read"))
	r := newRouter(api)

	w, env, body := do(t, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403 (body %s)", w.Code, body)
	}
	if code := errorCode(t, env); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}
	if cfg.calls != 0 {
		t.Fatalf("SaveVapidKeys calls = %d, want 0 (denied request must not generate)", cfg.calls)
	}
	if cfg.publicKey != "" || cfg.privateKey != "" {
		t.Fatalf("denied request persisted public=%q private=%q, want empty", cfg.publicKey, cfg.privateKey)
	}
}

// --- 反例：nil authorizer 默认拒绝，且不触发生成 ---

func TestVapidKeysDefaultDenyWithoutAuthorizer(t *testing.T) {
	cfg := &memoryConfig{}
	api := NewApi(notifywebpush.NewVapidKeyGenerator(cfg), nil)
	r := newRouter(api)

	w, env, _ := do(t, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403", w.Code)
	}
	if code := errorCode(t, env); code != "forbidden" {
		t.Fatalf("error code = %q, want forbidden", code)
	}
	if cfg.calls != 0 {
		t.Fatalf("SaveVapidKeys calls = %d, want 0 (default deny must not generate)", cfg.calls)
	}
}

// --- 反例：ConfigSource 写失败返回错误不假成功 ---

func TestVapidKeysWriteFailureReturnsError(t *testing.T) {
	sentinel := errors.New("webpush: synthetic config write failure")
	cfg := &memoryConfig{err: sentinel}
	api := NewApi(notifywebpush.NewVapidKeyGenerator(cfg), cmsadmin.NewPointAuthorizer("*"))
	r := newRouter(api)

	w, env, body := do(t, r)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, body)
	}
	if env.Code == 0 {
		t.Fatalf("code = 0, want non-zero (must not fake success), body %s", body)
	}
	if code := errorCode(t, env); code != "internal_error" {
		t.Fatalf("error code = %q, want internal_error", code)
	}
	// The failure must surface verbatim through the service, and no public key
	// may be returned.
	if strings.Contains(body, "vapid_public_key") {
		t.Fatalf("response returns a public key on write failure: %s", body)
	}
	if cfg.calls != 1 {
		t.Fatalf("SaveVapidKeys calls = %d, want 1 (attempted once)", cfg.calls)
	}
}

// --- 反例：nil generator 失败关闭（500，不 panic）---

func TestVapidKeysNilGeneratorFailsClosed(t *testing.T) {
	api := NewApi(nil, cmsadmin.NewPointAuthorizer("*"))
	r := newRouter(api)

	w, env, body := do(t, r)
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500 (body %s)", w.Code, body)
	}
	if code := errorCode(t, env); code != "internal_error" {
		t.Fatalf("error code = %q, want internal_error", code)
	}
}

// --- 权限矩阵：config.update / config_scope.webpush / "*" 允许，其余拒绝 ---

func TestVapidKeysPermissionMatrix(t *testing.T) {
	cases := []struct {
		name   string
		points []string
		want   int
	}{
		{name: "coarse_update_allows", points: []string{"config.update"}, want: http.StatusOK},
		{name: "scope_webpush_allows", points: []string{"config_scope.webpush"}, want: http.StatusOK},
		{name: "wildcard_allows", points: []string{"*"}, want: http.StatusOK},
		{name: "coarse_read_denies", points: []string{"config.read"}, want: http.StatusForbidden},
		{name: "scope_mail_denies", points: []string{"config_scope.mail"}, want: http.StatusForbidden},
		{name: "empty_denies", points: nil, want: http.StatusForbidden},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &memoryConfig{}
			api := NewApi(notifywebpush.NewVapidKeyGenerator(cfg), cmsadmin.NewPointAuthorizer(tc.points...))
			r := newRouter(api)
			w, _, body := do(t, r)
			if w.Code != tc.want {
				t.Fatalf("status = %d, want %d (body %s)", w.Code, tc.want, body)
			}
			if tc.want == http.StatusForbidden && cfg.calls != 0 {
				t.Fatalf("denied request generated %d keys, want 0", cfg.calls)
			}
			if tc.want == http.StatusOK && cfg.calls != 1 {
				t.Fatalf("allowed request generated %d keys, want 1", cfg.calls)
			}
		})
	}
}
