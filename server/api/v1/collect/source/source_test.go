package source

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/collectcfg"
	collectsource "github.com/flipped-aurora/gin-vue-admin/server/service/collect/source"
	"github.com/gin-gonic/gin"
)

// publicURL is a public literal-IP endpoint so the SSRF guard never consults the
// resolver during parsing/probing tests.
const publicURL = "http://8.8.8.8/api.php"

// fakeTransport records every GET and returns a scripted response.
type fakeTransport struct {
	mu    sync.Mutex
	calls int
	urls  []string
	fn    func(url string, maxBytes int) (*collectsource.Response, error)
}

func (f *fakeTransport) Get(_ context.Context, url string, maxBytes int) (*collectsource.Response, error) {
	f.mu.Lock()
	f.calls++
	f.urls = append(f.urls, url)
	f.mu.Unlock()
	if f.fn != nil {
		return f.fn(url, maxBytes)
	}
	return &collectsource.Response{Status: 200, Header: map[string]string{}, Body: ""}, nil
}

func (f *fakeTransport) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeTransport) lastURL() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.urls) == 0 {
		return ""
	}
	return f.urls[len(f.urls)-1]
}

// fakeResolver returns a fixed host -> IPs mapping (default example.com).
type fakeResolver struct {
	fn func(host string) ([]string, error)
}

func (r *fakeResolver) LookupHost(_ context.Context, host string) ([]string, error) {
	if r.fn != nil {
		return r.fn(host)
	}
	return []string{"93.184.216.34"}, nil
}

func newTestClient(fn func(url string, maxBytes int) (*collectsource.Response, error)) (*collectsource.CollectSourceClient, *fakeTransport) {
	tr := &fakeTransport{fn: fn}
	return collectsource.New(collectsource.NewSafeHTTPClient(tr, &fakeResolver{})), tr
}

// fakeActor is a synthetic ActorResolver. A nil set denies everything; err maps
// to 401.
type fakeActor struct {
	id  uint
	set *permissions.Set
	err error
}

func (f fakeActor) Resolve(*gin.Context) (uint, *permissions.Set, error) {
	return f.id, f.set, f.err
}

// fakeLocalTypes implements LocalTypeStore.
type fakeLocalTypes struct {
	items []LocalType
	err   error
}

func (f fakeLocalTypes) ListByMid(_ context.Context, mid int) ([]LocalType, error) {
	if f.err != nil {
		return nil, f.err
	}
	out := make([]LocalType, 0, len(f.items))
	for _, it := range f.items {
		out = append(out, it)
	}
	return out, nil
}

// fakeRecorder records health-check calls for assertions.
type fakeRecorder struct {
	mu      sync.Mutex
	calls   []recordCall
	checked string
	err     error
}

type recordCall struct {
	id        int64
	status    int
	latencyMs *int
	errKind   *CheckError
}

func (f *fakeRecorder) RecordCheckResult(_ context.Context, id int64, status int, latencyMs *int, errKind *CheckError) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, recordCall{id: id, status: status, latencyMs: latencyMs, errKind: errKind})
	if f.err != nil {
		return "", f.err
	}
	if f.checked != "" {
		return f.checked, nil
	}
	return "2026-12-16 22:00:00", nil
}

func (f *fakeRecorder) last() *recordCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) == 0 {
		return nil
	}
	c := f.calls[len(f.calls)-1]
	return &c
}

func (f *fakeRecorder) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

// seedRow stages a collect row in an in-memory store.
func seedRow(id int64, url string, typ, mid int, binding map[string]int64) *collectcfg.MemoryStore {
	s := collectcfg.NewMemoryStore()
	s.SeedRow(collectcfg.Row{
		ID:      id,
		Name:    "站点",
		URL:     url,
		Type:    typ,
		Mid:     mid,
		AppID:   "app-1",
		AppKey:  "secret-key",
		Param:   "",
		Binding: binding,
	})
	return s
}

func jsonResponse(body string) func(url string, maxBytes int) (*collectsource.Response, error) {
	return func(url string, maxBytes int) (*collectsource.Response, error) {
		return &collectsource.Response{Status: 200, Header: map[string]string{"content-type": "application/json"}, Body: body}, nil
	}
}

// newRouter mounts the source route family under /admin.
func newRouter(api *SourceApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitSourceRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int            `json:"code"`
	Data map[string]any `json:"data"`
	Msg  string         `json:"msg"`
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
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return w, env
}

func errData(env envelope) string {
	if env.Data == nil {
		return ""
	}
	s, _ := env.Data["error"].(string)
	return s
}

// wildcardActor authorizes every action.
func wildcardActor() fakeActor {
	return fakeActor{id: 1, set: permissions.NewSet(permissions.Wildcard)}
}

// --- POST /admin/collects/test ---

func TestProbeJSONAutoDetect(t *testing.T) {
	body := `{"page":1,"pagecount":3,"total":42,"list":[{"vod_id":"1","vod_name":"A"}]}`
	client, tr := newTestClient(jsonResponse(body))
	api := NewSourceApi(client, nil, nil, nil, wildcardActor())
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/test", `{"url":"`+publicURL+`"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	typ, _ := env.Data["type"].(float64)
	total, _ := env.Data["total"].(float64)
	pc, _ := env.Data["pagecount"].(float64)
	if typ != float64(collectsource.TypeJSON) || total != 42 || pc != 3 {
		t.Fatalf("probe = type %v total %v pagecount %v, want 1/42/3", typ, total, pc)
	}
	if !strings.Contains(tr.lastURL(), "ac=list") {
		t.Fatalf("probe URL %q missing ac=list", tr.lastURL())
	}
}

func TestProbeXMLExplicit(t *testing.T) {
	xmlBody := `<rss><list page="1" pagecount="2" recordcount="9"><video><id>7</id><name>B</name></video></list></rss>`
	client, _ := newTestClient(jsonResponse(xmlBody))
	api := NewSourceApi(client, nil, nil, nil, wildcardActor())
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/test", `{"url":"`+publicURL+`","type":2}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	typ, _ := env.Data["type"].(float64)
	total, _ := env.Data["total"].(float64)
	if typ != float64(collectsource.TypeXML) || total != 9 {
		t.Fatalf("probe = type %v total %v, want 2/9", typ, total)
	}
}

func TestProbeTypeZeroAutoDetect(t *testing.T) {
	body := `{"page":1,"pagecount":1,"total":7,"list":[]}`
	client, tr := newTestClient(jsonResponse(body))
	api := NewSourceApi(client, nil, nil, nil, wildcardActor())
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/test", `{"url":"`+publicURL+`","type":0}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (type=0 = auto-detect), body %s", w.Code, w.Body.String())
	}
	if typ, _ := env.Data["type"].(float64); typ != float64(collectsource.TypeJSON) {
		t.Fatalf("type = %v, want 1 (JSON tried first)", typ)
	}
	if tr.callCount() != 1 {
		t.Fatalf("calls = %d, want 1 (JSON only)", tr.callCount())
	}
}

func TestProbeJSONThenXMLFallback(t *testing.T) {
	// First call (JSON) gets an unparsable body; second (XML) gets a valid one.
	var n int
	client, tr := newTestClient(func(url string, maxBytes int) (*collectsource.Response, error) {
		n++
		if n == 1 {
			return &collectsource.Response{Status: 200, Header: map[string]string{}, Body: "<html>not json</html>"}, nil
		}
		return &collectsource.Response{Status: 200, Header: map[string]string{}, Body: `<rss><list page="1" pagecount="1" recordcount="5"></list></rss>`}, nil
	})
	api := NewSourceApi(client, nil, nil, nil, wildcardActor())
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/test", `{"url":"`+publicURL+`"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if typ, _ := env.Data["type"].(float64); typ != float64(collectsource.TypeXML) {
		t.Fatalf("type = %v, want 2 (XML fallback)", typ)
	}
	if tr.callCount() != 2 {
		t.Fatalf("calls = %d, want 2 (JSON then XML)", tr.callCount())
	}
}

func TestProbeBlockedURL(t *testing.T) {
	client, tr := newTestClient(jsonResponse(`{}`))
	api := NewSourceApi(client, nil, nil, nil, wildcardActor())
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/test", `{"url":"http://10.0.0.1/api.php"}`)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502, body %s", w.Code, w.Body.String())
	}
	if errData(env) != collectsource.CodeUnreachable {
		t.Fatalf("error = %q, want %q", errData(env), collectsource.CodeUnreachable)
	}
	// No diagnosis detail for a non-parse failure.
	if _, has := env.Data["url"]; has {
		t.Fatalf("blocked failure must not carry url detail: %#v", env.Data)
	}
	if tr.callCount() != 0 {
		t.Fatalf("blocked URL must never reach the transport, calls=%d", tr.callCount())
	}
}

func TestProbeParseFailureDoesNotLeakAppkey(t *testing.T) {
	const secret = "super-secret-appkey"
	client, _ := newTestClient(jsonResponse("<html>not json</html>"))
	api := NewSourceApi(client, nil, nil, nil, wildcardActor())
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/test", `{"url":"`+publicURL+`","appkey":"`+secret+`"}`)
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502, body %s", w.Code, w.Body.String())
	}
	if errData(env) != collectsource.CodeUnreachable {
		t.Fatalf("error = %q, want %q", errData(env), collectsource.CodeUnreachable)
	}
	raw := w.Body.String()
	if strings.Contains(raw, secret) {
		t.Fatalf("response leaks raw appkey: %s", raw)
	}
	u, _ := env.Data["url"].(string)
	if !strings.Contains(u, "appkey=***") {
		t.Fatalf("parse failure should carry masked url, got %q", u)
	}
	if _, has := env.Data["response"]; !has {
		t.Fatalf("parse failure should carry the response prefix: %#v", env.Data)
	}
}

func TestProbeValidation(t *testing.T) {
	cases := []struct {
		name string
		body string
	}{
		{"no url", `{}`},
		{"relative url", `{"url":"/api.php"}`},
		{"bad type", `{"url":"` + publicURL + `","type":9}`},
		{"bad mid", `{"url":"` + publicURL + `","mid":99}`},
		{"masked appkey without collect_id", `{"url":"` + publicURL + `","appkey":"********"}`},
		{"unknown field", `{"url":"` + publicURL + `","not_a_field":1}`},
		{"null appkey", `{"url":"` + publicURL + `","appkey":null}`},
		{"null collect_id", `{"url":"` + publicURL + `","collect_id":null}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client, tr := newTestClient(jsonResponse(`{}`))
			api := NewSourceApi(client, nil, nil, nil, wildcardActor())
			r := newRouter(api)
			w, env := do(t, r, http.MethodPost, "/admin/collects/test", tc.body)
			if w.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status = %d, want 422, body %s", w.Code, w.Body.String())
			}
			if errData(env) != "validation_failed" {
				t.Fatalf("error = %q, want validation_failed", errData(env))
			}
			if tr.callCount() != 0 {
				t.Fatalf("invalid input must not probe, calls=%d", tr.callCount())
			}
		})
	}
}

func TestProbeCollectIDFallsBackToStoredCredentials(t *testing.T) {
	body := `{"page":1,"pagecount":1,"total":1,"list":[]}`
	client, tr := newTestClient(jsonResponse(body))
	store := seedRow(5, publicURL, collectsource.TypeJSON, collectsource.MidVod, nil)
	api := NewSourceApi(client, store, nil, nil, wildcardActor())
	r := newRouter(api)

	// Omitted appid/appkey fall back to the stored row's plaintext values.
	w, env := do(t, r, http.MethodPost, "/admin/collects/test", `{"url":"`+publicURL+`","collect_id":5}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("envelope code = %d, want 0", env.Code)
	}
	u := tr.lastURL()
	if !strings.Contains(u, "appid=app-1") {
		t.Fatalf("outbound URL %q should carry the stored appid", u)
	}
	if !strings.Contains(u, "appkey=secret-key") {
		t.Fatalf("outbound URL %q should carry the stored appkey", u)
	}
}

func TestProbeCollectIDMissingRow404WithoutOutbound(t *testing.T) {
	body := `{"page":1,"pagecount":1,"total":1,"list":[]}`
	client, tr := newTestClient(jsonResponse(body))
	api := NewSourceApi(client, collectcfg.NewMemoryStore(), nil, nil, wildcardActor())
	r := newRouter(api)

	// collect_id present with a non-mask appkey: the row must still be looked
	// up, and a missing row is 404 before any outbound.
	w, env := do(t, r, http.MethodPost, "/admin/collects/test", `{"url":"`+publicURL+`","appkey":"not-a-mask","collect_id":999}`)
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body %s", w.Code, w.Body.String())
	}
	if errData(env) != "not_found" {
		t.Fatalf("error = %q, want not_found", errData(env))
	}
	if tr.callCount() != 0 {
		t.Fatalf("missing collect_id must not probe, calls=%d", tr.callCount())
	}
}

func TestProbeMaskedAppkeyResolvedViaCollectID(t *testing.T) {
	const stored = "real-secret-appkey"
	body := `{"page":1,"pagecount":1,"total":1,"list":[]}`
	client, tr := newTestClient(jsonResponse(body))
	store := collectcfg.NewMemoryStore()
	store.SeedRow(collectcfg.Row{ID: 5, Name: "x", URL: publicURL, Type: collectsource.TypeJSON, Mid: collectsource.MidVod, AppID: "app-1", AppKey: stored})
	api := NewSourceApi(client, store, nil, nil, wildcardActor())
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/test", `{"url":"`+publicURL+`","appkey":"********","collect_id":5}`)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if env.Code != 0 {
		t.Fatalf("envelope code = %d, want 0", env.Code)
	}
	if got := tr.lastURL(); !strings.Contains(got, "appkey="+stored) {
		t.Fatalf("outbound URL %q should carry the stored plaintext appkey", got)
	}

	// A masked appkey pointing at a missing collect_id is a 404, not a probe.
	client2, tr2 := newTestClient(jsonResponse(body))
	api2 := NewSourceApi(client2, collectcfg.NewMemoryStore(), nil, nil, wildcardActor())
	r2 := newRouter(api2)
	w2, env2 := do(t, r2, http.MethodPost, "/admin/collects/test", `{"url":"`+publicURL+`","appkey":"********","collect_id":5}`)
	if w2.Code != http.StatusNotFound || errData(env2) != "not_found" {
		t.Fatalf("missing collect_id: status=%d error=%q, want 404 not_found", w2.Code, errData(env2))
	}
	if tr2.callCount() != 0 {
		t.Fatalf("missing collect_id must not probe, calls=%d", tr2.callCount())
	}
}

// --- POST /admin/collects/:id/test-connection ---

func TestTestConnectionSuccess(t *testing.T) {
	body := `{"page":1,"pagecount":2,"total":11,"list":[{"vod_id":"1"}]}`
	client, _ := newTestClient(jsonResponse(body))
	store := seedRow(5, publicURL, collectsource.TypeJSON, collectsource.MidVod, nil)
	rec := &fakeRecorder{checked: "2026-12-16 22:11:11"}
	api := NewSourceApi(client, store, nil, rec, wildcardActor())
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/5/test-connection", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	total, _ := env.Data["total"].(float64)
	pc, _ := env.Data["pagecount"].(float64)
	cs, _ := env.Data["check_status"].(float64)
	ca, _ := env.Data["checked_at"].(string)
	if total != 11 || pc != 2 || cs != float64(collectcfg.CheckStatusOk) || ca != "2026-12-16 22:11:11" {
		t.Fatalf("resp = total %v pc %v status %v checked_at %q", total, pc, cs, ca)
	}
	if rec.count() != 1 {
		t.Fatalf("recorder calls = %d, want 1", rec.count())
	}
	last := rec.last()
	if last.status != collectcfg.CheckStatusOk || last.latencyMs == nil || *last.latencyMs < 0 || last.errKind != nil {
		t.Fatalf("recorder call = %#v, want Ok + latencyMs + nil errKind", last)
	}
}

func TestTestConnectionFailureRecordsHealthBefore502(t *testing.T) {
	client, _ := newTestClient(jsonResponse("<html>bad</html>"))
	store := seedRow(7, publicURL, collectsource.TypeJSON, collectsource.MidVod, nil)
	rec := &fakeRecorder{}
	api := NewSourceApi(client, store, nil, rec, wildcardActor())
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/7/test-connection", "")
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502, body %s", w.Code, w.Body.String())
	}
	if errData(env) != collectsource.CodeUnreachable {
		t.Fatalf("error = %q, want %q", errData(env), collectsource.CodeUnreachable)
	}
	if rec.count() != 1 {
		t.Fatalf("recorder calls = %d, want 1 (failed health record)", rec.count())
	}
	last := rec.last()
	if last.status != collectcfg.CheckStatusFailed || last.latencyMs != nil || last.errKind == nil || *last.errKind != CheckErrorParse {
		t.Fatalf("recorder call = %#v, want Failed + nil latency + parse kind", last)
	}
}

func TestTestConnectionMissingCollect(t *testing.T) {
	client, _ := newTestClient(jsonResponse(`{}`))
	store := collectcfg.NewMemoryStore()
	api := NewSourceApi(client, store, nil, nil, wildcardActor())
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/404/test-connection", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body %s", w.Code, w.Body.String())
	}
	if errData(env) != "not_found" {
		t.Fatalf("error = %q, want not_found", errData(env))
	}
}

// --- GET /admin/collects/:id/remote-items ---

func TestRemoteItemsSuccess(t *testing.T) {
	body := `{"page":2,"pagecount":5,"total":20,
		"class":[{"type_id":"3","type_name":"动作"},{"type_id":"4","type_name":"喜剧"}],
		"list":[{"vod_id":"10","vod_name":"电影","type_id":"3","type_name":"动作","vod_time":"2026-01-01"}]}`
	client, _ := newTestClient(jsonResponse(body))
	store := seedRow(5, publicURL, collectsource.TypeJSON, collectsource.MidVod, map[string]int64{"3": 99})
	types := fakeLocalTypes{items: []LocalType{{ID: 99, Name: "动作片", PID: 0}, {ID: 100, Name: "喜剧片", PID: 0}}}
	api := NewSourceApi(client, store, types, nil, wildcardActor())
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/collects/5/remote-items?pg=2", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	pg, _ := env.Data["pagination"].(map[string]any)
	if page, _ := pg["page"].(float64); page != 2 {
		t.Fatalf("pagination.page = %v, want 2", page)
	}
	cats, _ := env.Data["categories"].([]any)
	if len(cats) != 2 {
		t.Fatalf("categories len = %d, want 2", len(cats))
	}
	firstCat := cats[0].(map[string]any)
	if tid, _ := firstCat["type_id"].(float64); tid != 99 {
		t.Fatalf("bound category type_id = %v, want 99", tid)
	}
	items, _ := env.Data["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("items len = %d, want 1", len(items))
	}
	firstItem := items[0].(map[string]any)
	if b, _ := firstItem["bound_type_id"].(float64); b != 99 {
		t.Fatalf("item bound_type_id = %v, want 99", b)
	}
	locals, _ := env.Data["local_types"].([]any)
	if len(locals) != 2 {
		t.Fatalf("local_types len = %d, want 2", len(locals))
	}
}

func TestRemoteItemsLocalTypesEmptyArrayWithoutStore(t *testing.T) {
	body := `{"page":1,"pagecount":1,"total":0,"list":[]}`
	client, _ := newTestClient(jsonResponse(body))
	store := seedRow(5, publicURL, collectsource.TypeJSON, collectsource.MidVod, nil)
	api := NewSourceApi(client, store, nil, nil, wildcardActor()) // types nil
	r := newRouter(api)

	w, _ := do(t, r, http.MethodGet, "/admin/collects/5/remote-items", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), `"local_types":[]`) {
		t.Fatalf("local_types must serialize as [] (not null), got %s", w.Body.String())
	}
}

func TestRemoteItemsValidation(t *testing.T) {
	client, _ := newTestClient(jsonResponse(`{}`))
	store := seedRow(5, publicURL, collectsource.TypeJSON, collectsource.MidVod, nil)
	api := NewSourceApi(client, store, nil, nil, wildcardActor())
	r := newRouter(api)

	for _, tc := range []struct{ path string }{
		{"/admin/collects/5/remote-items?pg=abc"},
		{"/admin/collects/5/remote-items?pg=01"},
		{"/admin/collects/5/remote-items?pg=+1"},
		{"/admin/collects/5/remote-items?pg=0"},
		{"/admin/collects/5/remote-items?wd=" + strings.Repeat("x", 101)},
		{"/admin/collects/5/remote-items?wd=" + url.QueryEscape("\u0085")}, // C1 NEL control char
	} {
		w, env := do(t, r, http.MethodGet, tc.path, "")
		if w.Code != http.StatusUnprocessableEntity {
			t.Fatalf("%s status = %d, want 422, body %s", tc.path, w.Code, w.Body.String())
		}
		if errData(env) != "validation_failed" {
			t.Fatalf("%s error = %q, want validation_failed", tc.path, errData(env))
		}
	}
}

func TestRemoteItemsUnreachable(t *testing.T) {
	client, _ := newTestClient(func(url string, maxBytes int) (*collectsource.Response, error) {
		return nil, errors.New("network down")
	})
	store := seedRow(5, publicURL, collectsource.TypeJSON, collectsource.MidVod, nil)
	api := NewSourceApi(client, store, nil, nil, wildcardActor())
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/collects/5/remote-items", "")
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502, body %s", w.Code, w.Body.String())
	}
	if errData(env) != collectsource.CodeUnreachable {
		t.Fatalf("error = %q, want %q", errData(env), collectsource.CodeUnreachable)
	}
}

// --- GET /admin/collects/:id/categories ---

func TestCategoriesSuccess(t *testing.T) {
	body := `{"class":[{"type_id":"3","type_name":"动作"},{"type_id":"4","type_name":"喜剧"}]}`
	client, _ := newTestClient(jsonResponse(body))
	store := seedRow(5, publicURL, collectsource.TypeJSON, collectsource.MidVod, map[string]int64{"3": 77})
	api := NewSourceApi(client, store, nil, nil, wildcardActor())
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/collects/5/categories", "")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, body %s", w.Code, w.Body.String())
	}
	items, _ := env.Data["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items len = %d, want 2", len(items))
	}
	first := items[0].(map[string]any)
	if tid, _ := first["type_id"].(float64); tid != 77 {
		t.Fatalf("bound type_id = %v, want 77", tid)
	}
	second := items[1].(map[string]any)
	if tid, _ := second["type_id"]; tid != nil {
		t.Fatalf("unbound category should have type_id null, got %#v", second)
	}
}

func TestCategoriesNotFound(t *testing.T) {
	client, _ := newTestClient(jsonResponse(`{}`))
	store := collectcfg.NewMemoryStore()
	api := NewSourceApi(client, store, nil, nil, wildcardActor())
	r := newRouter(api)

	w, env := do(t, r, http.MethodGet, "/admin/collects/9/categories", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404, body %s", w.Code, w.Body.String())
	}
	if errData(env) != "not_found" {
		t.Fatalf("error = %q, want not_found", errData(env))
	}
}

// --- dependency fault injection (health recorder) ---

func TestTestConnectionRecorderFailureSurfaces500(t *testing.T) {
	// Success fetch, but the health recorder (sitecheck placeholder) fails: the
	// endpoint must surface the write failure as 500 rather than return a
	// success response missing the persisted health record.
	client, _ := newTestClient(jsonResponse(`{"page":1,"pagecount":1,"total":1,"list":[]}`))
	store := seedRow(5, publicURL, collectsource.TypeJSON, collectsource.MidVod, nil)
	rec := &fakeRecorder{err: errors.New("db down")}
	api := NewSourceApi(client, store, nil, rec, wildcardActor())
	r := newRouter(api)

	w, env := do(t, r, http.MethodPost, "/admin/collects/5/test-connection", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500, body %s", w.Code, w.Body.String())
	}
	if errData(env) != "internal_error" {
		t.Fatalf("error = %q, want internal_error", errData(env))
	}

	// Failure fetch with a failing recorder: the record is attempted before the
	// 502, and the recorder failure (not the 502) wins.
	recFail := &fakeRecorder{err: errors.New("db down")}
	clientFail, _ := newTestClient(jsonResponse("<html>bad</html>"))
	apiFail := NewSourceApi(clientFail, store, nil, recFail, wildcardActor())
	r2 := newRouter(apiFail)
	w2, env2 := do(t, r2, http.MethodPost, "/admin/collects/5/test-connection", "")
	if w2.Code != http.StatusInternalServerError {
		t.Fatalf("failure path status = %d, want 500, body %s", w2.Code, w2.Body.String())
	}
	if errData(env2) != "internal_error" {
		t.Fatalf("failure path error = %q, want internal_error", errData(env2))
	}
	if recFail.count() != 1 {
		t.Fatalf("recorder calls = %d, want 1", recFail.count())
	}
}

// --- authorization ---

func TestAuthorizationDefaultDeny(t *testing.T) {
	client, tr := newTestClient(jsonResponse(`{}`))
	store := seedRow(5, publicURL, collectsource.TypeJSON, collectsource.MidVod, nil)

	// nil actor denies
	apiNil := NewSourceApi(client, store, nil, nil, nil)
	r := newRouter(apiNil)
	w, env := do(t, r, http.MethodGet, "/admin/collects/5/categories", "")
	if w.Code != http.StatusForbidden || errData(env) != "forbidden" {
		t.Fatalf("nil actor: status=%d error=%q, want 403 forbidden", w.Code, errData(env))
	}

	// insufficient set denies and performs no outbound
	apiDeny := NewSourceApi(client, store, nil, nil, fakeActor{id: 1, set: permissions.NewSet()})
	r2 := newRouter(apiDeny)
	w2, env2 := do(t, r2, http.MethodGet, "/admin/collects/5/categories", "")
	if w2.Code != http.StatusForbidden || errData(env2) != "forbidden" {
		t.Fatalf("insufficient set: status=%d error=%q, want 403 forbidden", w2.Code, errData(env2))
	}
	if tr.callCount() != 0 {
		t.Fatalf("denied request must not probe, calls=%d", tr.callCount())
	}
}
