package alert

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/permissions"
	alertsvc "github.com/flipped-aurora/gin-vue-admin/server/service/ops/alert"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ops/metrics"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fixedClock is a frozen clock whose minute epoch is exact (1750000020 ==
// 60 * 29166667), so the metrics bucket and the evaluator share one minute.
func fixedClock() func() time.Time {
	t := time.Unix(1750000020, 0)
	return func() time.Time { return t }
}

// testConfig is a ConfigSource double with a notify_user_ids credential so the
// G07 notify channel is considered configured.
type testConfig struct{ monitor map[string]string }

func (c testConfig) MonitorHas(key string) bool {
	v, ok := c.monitor[key]
	return ok && strings.TrimSpace(v) != ""
}
func (c testConfig) MailRecipients() []string { return nil }

// fixedActor resolves a fixed permission set (or a fixed error).
type fixedActor struct {
	set *permissions.Set
	err error
}

func (a fixedActor) Resolve(*gin.Context) (*permissions.Set, error) {
	if a.err != nil {
		return nil, a.err
	}
	return a.set, nil
}

// fullSet holds every alert rule/event action (all coarse points).
func fullSet() *permissions.Set {
	return permissions.NewSet(
		ruleActionList, ruleActionCreate, ruleActionRecommend, ruleActionShow,
		ruleActionUpdate, ruleActionDelete, ruleActionStatus,
		eventActionList, eventActionAck,
	)
}

// spyRuleService / spyEventService are controllable fakes for the error path.
type spyRuleService struct {
	listErr    error
	findErr    error
	createErr  error
	updateErr  error
	deleteErr  error
	statusErr  error
	recommendN int64
	recommendE error
}

func (s *spyRuleService) List(context.Context, int, int) ([]alertsvc.AlertRule, int64, error) {
	if s.listErr != nil {
		return nil, 0, s.listErr
	}
	return []alertsvc.AlertRule{{ID: 1, Name: "r"}}, 1, nil
}
func (s *spyRuleService) Find(_ context.Context, id uint64) (*alertsvc.AlertRule, error) {
	if s.findErr != nil {
		return nil, s.findErr
	}
	return &alertsvc.AlertRule{ID: id, Name: "r"}, nil
}
func (s *spyRuleService) Create(_ context.Context, _ map[string]any) (*alertsvc.AlertRule, error) {
	if s.createErr != nil {
		return nil, s.createErr
	}
	return &alertsvc.AlertRule{ID: 1, Name: "r"}, nil
}
func (s *spyRuleService) Update(_ context.Context, id uint64, _ map[string]any) (*alertsvc.AlertRule, error) {
	if s.updateErr != nil {
		return nil, s.updateErr
	}
	return &alertsvc.AlertRule{ID: id, Name: "r"}, nil
}
func (s *spyRuleService) Delete(context.Context, uint64) error { return s.deleteErr }
func (s *spyRuleService) UpdateStatus(_ context.Context, id uint64, _ int) (*alertsvc.AlertRule, error) {
	if s.statusErr != nil {
		return nil, s.statusErr
	}
	return &alertsvc.AlertRule{ID: id, Name: "r"}, nil
}
func (s *spyRuleService) EnableRecommended(context.Context) (int64, error) {
	return s.recommendN, s.recommendE
}

type spyEventService struct {
	listErr error
	ackErr  error
}

func (s *spyEventService) List(context.Context, *uint64, string, int, int) ([]alertsvc.AlertEvent, int64, error) {
	if s.listErr != nil {
		return nil, 0, s.listErr
	}
	return []alertsvc.AlertEvent{{ID: 1, Status: "triggered"}}, 1, nil
}
func (s *spyEventService) Acknowledge(_ context.Context, id uint64) (*alertsvc.AlertEvent, error) {
	if s.ackErr != nil {
		return nil, s.ackErr
	}
	return &alertsvc.AlertEvent{ID: id, Status: "acknowledged"}, nil
}

// newMemoryAPI builds a full adapter over the real delivered services backed
// by MemoryStore, with a fixed full-permission actor.
func newMemoryAPI(t *testing.T) (*AlertApi, *alertsvc.MemoryStore) {
	t.Helper()
	store := alertsvc.NewMemoryStore()
	cfg := testConfig{monitor: map[string]string{"notify_user_ids": "1"}}
	rules := alertsvc.NewRuleService(store, cfg)
	events := alertsvc.NewEventService(store)
	return NewAlertApi(rules, events, fixedActor{set: fullSet()}), store
}

func newRouter(api *AlertApi) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	InitAlertRouter(r.Group("/admin"), api)
	return r
}

// envelope is the GVA code/data/msg body for decoding.
type envelope struct {
	Code int             `json:"code"`
	Data json.RawMessage `json:"data"`
	Msg  string          `json:"msg"`
}

func do(t *testing.T, r *gin.Engine, method, path string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(method, path, nil))
	return w
}

func doJSON(t *testing.T, r *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w
}

func decodeEnv(t *testing.T, w *httptest.ResponseRecorder) envelope {
	t.Helper()
	var env envelope
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("decode response %q: %v", w.Body.String(), err)
	}
	return env
}

func decodeData(t *testing.T, env envelope, target any) {
	t.Helper()
	if err := json.Unmarshal(env.Data, target); err != nil {
		t.Fatalf("decode data %q: %v", env.Data, err)
	}
}

// ——— 验收入口（TestD15 / G07） ———

// TestD15 is the domain-15 HTTP entry owned by this package: the /admin/
// alert-rules and /admin/alert-events endpoints (V46938–V47311) over the real
// delivered service/ops/alert services, plus the G07 state-machine flow.
func TestD15(t *testing.T) {
	t.Run("G07", testG07HTTPStateMachine)
	t.Run("V46938", testV46938ListRules)
	t.Run("V46981", testV46981CreateRule)
	t.Run("V47031", testV47031ShowRule)
	t.Run("V47061", testV47061UpdateRule)
	t.Run("V47103", testV47103DeleteRule)
	t.Run("V47134", testV47134UpdateStatus)
	t.Run("V47234", testV47234EnableRecommended)
	t.Run("V47268", testV47268AcknowledgeEvent)
	t.Run("V47311", testV47311ListEvents)
}

// testG07HTTPStateMachine is 15-ops.md G7 at the HTTP layer: create an
// http_error rule (threshold=1, for_minutes=0, channel=notify) → inject one 500
// through the real MetricsService → alert:evaluate → the triggered alert_event
// is observable via GET /admin/alert-events → ack via
// POST /admin/alert-events/:id/ack → status becomes acknowledged.
func testG07HTTPStateMachine(t *testing.T) {
	api, store := newMemoryAPI(t)
	r := newRouter(api)
	ctx := context.Background()

	// 1. Create the rule via HTTP.
	w := doJSON(t, r, http.MethodPost, "/admin/alert-rules",
		`{"name":"http-error-alert","metric":"http_error","comparator":"gte","threshold":1,"for_minutes":0,"channels":["notify"]}`)
	if w.Code != http.StatusOK {
		t.Fatalf("POST /admin/alert-rules status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var created struct {
		ID       uint64   `json:"id"`
		Metric   string   `json:"metric"`
		Channels []string `json:"channels"`
	}
	decodeData(t, decodeEnv(t, w), &created)
	if created.ID == 0 || created.Metric != "http_error" {
		t.Fatalf("created rule = %+v, want id>0 metric=http_error", created)
	}
	if len(created.Channels) != 1 || created.Channels[0] != "notify" {
		t.Fatalf("created rule channels = %v, want [notify]", created.Channels)
	}

	// 2. Inject one 500 and run the evaluator (alert:evaluate) over the real
	// MetricsService + real AlertEvaluateService.
	rdb := newTestRedis()
	ms := metrics.NewMetricsService(rdb, metrics.WithClock(fixedClock()))
	ms.IncrementCounter(metrics.MetricHTTPError, "", 1)
	eval := alertsvc.NewEvaluateService(store, ms, nil, alertsvc.WithClock(fixedClock()))
	stat := eval.EvaluateAll(ctx, alertsvc.SourceMetric)
	if stat.Evaluated != 1 || stat.Triggered != 1 {
		t.Fatalf("evaluate stat = %+v, want evaluated=1 triggered=1", stat)
	}

	// 3. The triggered event is observable via GET /admin/alert-events.
	w = do(t, r, http.MethodGet, "/admin/alert-events")
	if w.Code != http.StatusOK {
		t.Fatalf("GET /admin/alert-events status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var list struct {
		Items []struct {
			ID     uint64  `json:"id"`
			Status string  `json:"status"`
			Value  float64 `json:"value"`
		} `json:"items"`
	}
	decodeData(t, decodeEnv(t, w), &list)
	if len(list.Items) != 1 {
		t.Fatalf("alert-events items = %d, want 1", len(list.Items))
	}
	ev := list.Items[0]
	if ev.Status != alertsvc.StatusTriggered {
		t.Fatalf("event status = %q, want triggered", ev.Status)
	}
	if ev.Value != 1 {
		t.Fatalf("event value = %v, want 1", ev.Value)
	}

	// 4. Ack via HTTP → acknowledged.
	w = do(t, r, http.MethodPost, "/admin/alert-events/"+strconv.FormatUint(ev.ID, 10)+"/ack")
	if w.Code != http.StatusOK {
		t.Fatalf("POST ack status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var acked struct {
		ID     uint64 `json:"id"`
		Status string `json:"status"`
	}
	decodeData(t, decodeEnv(t, w), &acked)
	if acked.Status != alertsvc.StatusAcknowledged {
		t.Fatalf("acked status = %q, want acknowledged", acked.Status)
	}

	// 5. The acknowledged status is observable via the list endpoint.
	w = do(t, r, http.MethodGet, "/admin/alert-events?status=acknowledged")
	if w.Code != http.StatusOK {
		t.Fatalf("GET acknowledged status = %d, want 200", w.Code)
	}
	decodeData(t, decodeEnv(t, w), &list)
	if len(list.Items) != 1 || list.Items[0].Status != alertsvc.StatusAcknowledged {
		t.Fatalf("acknowledged list = %+v, want single acknowledged event", list.Items)
	}
}

// ——— V46938 GET /admin/alert-rules ———

func testV46938ListRules(t *testing.T) {
	t.Run("list_paginated", testListRulesPaginated)
	t.Run("unknown_key_422", func(t *testing.T) {
		api := NewAlertApi(&spyRuleService{}, &spyEventService{}, fixedActor{set: fullSet()})
		r := newRouter(api)
		w := do(t, r, http.MethodGet, "/admin/alert-rules?bogus=1")
		assert422(t, w)
	})
	t.Run("per_page_over_422", func(t *testing.T) {
		api := NewAlertApi(&spyRuleService{}, &spyEventService{}, fixedActor{set: fullSet()})
		r := newRouter(api)
		w := do(t, r, http.MethodGet, "/admin/alert-rules?per_page=101")
		assert422(t, w)
	})
	t.Run("page_over_max_422", func(t *testing.T) {
		api := NewAlertApi(&spyRuleService{}, &spyEventService{}, fixedActor{set: fullSet()})
		r := newRouter(api)
		w := do(t, r, http.MethodGet, "/admin/alert-rules?page=1000000001")
		assert422(t, w)
	})
	t.Run("unauthenticated_401", func(t *testing.T) { testNoToken401(t, http.MethodGet, "/admin/alert-rules") })
	t.Run("no_permission_403", func(t *testing.T) { testNoPermission403(t, http.MethodGet, "/admin/alert-rules") })
}

func testListRulesPaginated(t *testing.T) {
	api, _ := newMemoryAPI(t)
	r := newRouter(api)

	// Seed two rules: one enabled, one disabled (enabled first, id asc).
	for _, body := range []string{
		`{"name":"a","metric":"http_error"}`,
		`{"name":"b","metric":"http_request","enabled":0}`,
	} {
		w := doJSON(t, r, http.MethodPost, "/admin/alert-rules", body)
		if w.Code != http.StatusOK {
			t.Fatalf("seed status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
	}

	w := do(t, r, http.MethodGet, "/admin/alert-rules")
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var data struct {
		Items []struct {
			ID       uint64   `json:"id"`
			Name     string   `json:"name"`
			Enabled  int      `json:"enabled"`
			Channels []string `json:"channels"`
		} `json:"items"`
		Pagination struct {
			Page       int   `json:"page"`
			PerPage    int   `json:"per_page"`
			Total      int64 `json:"total"`
			TotalPages int64 `json:"total_pages"`
		} `json:"pagination"`
	}
	decodeData(t, decodeEnv(t, w), &data)
	if len(data.Items) != 2 || data.Pagination.Total != 2 {
		t.Fatalf("items = %d total = %d, want 2", len(data.Items), data.Pagination.Total)
	}
	// Enabled first, then id asc.
	if data.Items[0].Name != "a" || data.Items[0].Enabled != 1 {
		t.Fatalf("first item = %+v, want enabled rule 'a'", data.Items[0])
	}
	if data.Items[1].Name != "b" || data.Items[1].Enabled != 0 {
		t.Fatalf("second item = %+v, want disabled rule 'b'", data.Items[1])
	}
	if data.Pagination.Page != 1 || data.Pagination.PerPage != 20 || data.Pagination.TotalPages != 1 {
		t.Fatalf("pagination = %+v, want page 1 / per_page 20 / total_pages 1", data.Pagination)
	}
	// channels defaults to [notify] (v11 assertChannels default).
	if len(data.Items[0].Channels) != 1 || data.Items[0].Channels[0] != "notify" {
		t.Fatalf("default channels = %v, want [notify]", data.Items[0].Channels)
	}
}

// ——— V46981 POST /admin/alert-rules ———

func testV46981CreateRule(t *testing.T) {
	t.Run("create_success", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		w := doJSON(t, r, http.MethodPost, "/admin/alert-rules", `{"name":"x","metric":"http_error"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var d struct {
			ID        uint64 `json:"id"`
			Source    string `json:"source"`
			Metric    string `json:"metric"`
			Aggregate string `json:"aggregate"`
		}
		decodeData(t, decodeEnv(t, w), &d)
		if d.ID == 0 || d.Source != "metric" || d.Metric != "http_error" || d.Aggregate != "count" {
			t.Fatalf("created = %+v, want source=metric aggregate=count", d)
		}
	})
	t.Run("unknown_metric_422", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		w := doJSON(t, r, http.MethodPost, "/admin/alert-rules", `{"name":"x","metric":"not a metric!"}`)
		assert422(t, w)
	})
	t.Run("window_over_max_422", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		w := doJSON(t, r, http.MethodPost, "/admin/alert-rules", `{"name":"x","metric":"http_error","window_minutes":1441}`)
		assert422(t, w)
	})
	t.Run("unknown_key_422", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		w := doJSON(t, r, http.MethodPost, "/admin/alert-rules", `{"name":"x","metric":"http_error","bogus":1}`)
		assert422(t, w)
	})
	t.Run("null_value_422", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		w := doJSON(t, r, http.MethodPost, "/admin/alert-rules", `{"name":"x","metric":"http_error","threshold":null}`)
		assert422(t, w)
	})
	t.Run("missing_required_422", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		w := doJSON(t, r, http.MethodPost, "/admin/alert-rules", `{"name":"x"}`)
		assert422(t, w)
	})
	t.Run("non_object_422", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		for _, body := range []string{`[1,2]`, `"abc"`, `123`, ``} {
			w := doJSON(t, r, http.MethodPost, "/admin/alert-rules", body)
			assert422(t, w)
		}
	})
	t.Run("unauthenticated_401", func(t *testing.T) { testNoToken401(t, http.MethodPost, "/admin/alert-rules") })
	t.Run("no_permission_403", func(t *testing.T) { testNoPermission403(t, http.MethodPost, "/admin/alert-rules") })
}

// ——— V47031 GET /admin/alert-rules/:id ———

func testV47031ShowRule(t *testing.T) {
	t.Run("show_success", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		w := doJSON(t, r, http.MethodPost, "/admin/alert-rules", `{"name":"s","metric":"http_error"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("seed status = %d", w.Code)
		}
		var created struct {
			ID uint64 `json:"id"`
		}
		decodeData(t, decodeEnv(t, w), &created)

		w = do(t, r, http.MethodGet, "/admin/alert-rules/"+strconv.FormatUint(created.ID, 10))
		if w.Code != http.StatusOK {
			t.Fatalf("show status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var d struct {
			ID        uint64   `json:"id"`
			Name      string   `json:"name"`
			LastValue *float64 `json:"last_value"`
		}
		decodeData(t, decodeEnv(t, w), &d)
		if d.ID != created.ID || d.Name != "s" {
			t.Fatalf("shown = %+v, want id=%d name=s", d, created.ID)
		}
		if d.LastValue != nil {
			t.Fatalf("last_value = %v, want null before evaluator", *d.LastValue)
		}
	})
	t.Run("missing_404", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		w := do(t, r, http.MethodGet, "/admin/alert-rules/999")
		assert404(t, w)
	})
	t.Run("non_numeric_404", func(t *testing.T) {
		api := NewAlertApi(&spyRuleService{}, &spyEventService{}, fixedActor{set: fullSet()})
		r := newRouter(api)
		w := do(t, r, http.MethodGet, "/admin/alert-rules/abc")
		assert404(t, w)
	})
	t.Run("unauthenticated_401", func(t *testing.T) { testNoToken401(t, http.MethodGet, "/admin/alert-rules/1") })
	t.Run("no_permission_403", func(t *testing.T) { testNoPermission403(t, http.MethodGet, "/admin/alert-rules/1") })
}

// ——— V47061 PUT /admin/alert-rules/:id ———

func testV47061UpdateRule(t *testing.T) {
	t.Run("update_success", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		w := doJSON(t, r, http.MethodPost, "/admin/alert-rules", `{"name":"old","metric":"http_error"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("seed status = %d", w.Code)
		}
		var created struct {
			ID uint64 `json:"id"`
		}
		decodeData(t, decodeEnv(t, w), &created)

		w = doJSON(t, r, http.MethodPut, "/admin/alert-rules/"+strconv.FormatUint(created.ID, 10), `{"name":"new"}`)
		if w.Code != http.StatusOK {
			t.Fatalf("update status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var d struct {
			ID     uint64 `json:"id"`
			Name   string `json:"name"`
			Metric string `json:"metric"`
		}
		decodeData(t, decodeEnv(t, w), &d)
		if d.Name != "new" || d.Metric != "http_error" {
			t.Fatalf("updated = %+v, want name=new metric=http_error (unsubmitted key kept)", d)
		}
	})
	t.Run("missing_404", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		w := doJSON(t, r, http.MethodPut, "/admin/alert-rules/999", `{"name":"x"}`)
		assert404(t, w)
	})
	t.Run("invalid_422", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		w := doJSON(t, r, http.MethodPost, "/admin/alert-rules", `{"name":"u","metric":"http_error"}`)
		var created struct {
			ID uint64 `json:"id"`
		}
		decodeData(t, decodeEnv(t, w), &created)
		w = doJSON(t, r, http.MethodPut, "/admin/alert-rules/"+strconv.FormatUint(created.ID, 10), `{"window_minutes":1441}`)
		assert422(t, w)
	})
	t.Run("unauthenticated_401", func(t *testing.T) { testNoToken401(t, http.MethodPut, "/admin/alert-rules/1") })
	t.Run("no_permission_403", func(t *testing.T) { testNoPermission403(t, http.MethodPut, "/admin/alert-rules/1") })
}

// ——— V47103 DELETE /admin/alert-rules/:id ———

func testV47103DeleteRule(t *testing.T) {
	t.Run("delete_success", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		w := doJSON(t, r, http.MethodPost, "/admin/alert-rules", `{"name":"d","metric":"http_error"}`)
		var created struct {
			ID uint64 `json:"id"`
		}
		decodeData(t, decodeEnv(t, w), &created)

		w = do(t, r, http.MethodDelete, "/admin/alert-rules/"+strconv.FormatUint(created.ID, 10))
		if w.Code != http.StatusOK {
			t.Fatalf("delete status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		// The rule is gone.
		w = do(t, r, http.MethodGet, "/admin/alert-rules/"+strconv.FormatUint(created.ID, 10))
		assert404(t, w)
	})
	t.Run("missing_404", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		w := do(t, r, http.MethodDelete, "/admin/alert-rules/999")
		assert404(t, w)
	})
	t.Run("unauthenticated_401", func(t *testing.T) { testNoToken401(t, http.MethodDelete, "/admin/alert-rules/1") })
	t.Run("no_permission_403", func(t *testing.T) { testNoPermission403(t, http.MethodDelete, "/admin/alert-rules/1") })
}

// ——— V47134 PUT /admin/alert-rules/:id/status ———

func testV47134UpdateStatus(t *testing.T) {
	t.Run("enable_disable", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		w := doJSON(t, r, http.MethodPost, "/admin/alert-rules", `{"name":"st","metric":"http_error"}`)
		var created struct {
			ID uint64 `json:"id"`
		}
		decodeData(t, decodeEnv(t, w), &created)
		id := strconv.FormatUint(created.ID, 10)

		w = doJSON(t, r, http.MethodPut, "/admin/alert-rules/"+id+"/status", `{"enabled":0}`)
		if w.Code != http.StatusOK {
			t.Fatalf("disable status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var d struct {
			Enabled int `json:"enabled"`
		}
		decodeData(t, decodeEnv(t, w), &d)
		if d.Enabled != 0 {
			t.Fatalf("enabled = %d, want 0", d.Enabled)
		}

		w = doJSON(t, r, http.MethodPut, "/admin/alert-rules/"+id+"/status", `{"enabled":1}`)
		if w.Code != http.StatusOK {
			t.Fatalf("enable status = %d, want 200", w.Code)
		}
		decodeData(t, decodeEnv(t, w), &d)
		if d.Enabled != 1 {
			t.Fatalf("enabled = %d, want 1", d.Enabled)
		}
	})
	t.Run("extra_key_422", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		w := doJSON(t, r, http.MethodPut, "/admin/alert-rules/1/status", `{"enabled":1,"bogus":2}`)
		assert422(t, w)
	})
	t.Run("missing_enabled_422", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		w := doJSON(t, r, http.MethodPut, "/admin/alert-rules/1/status", `{}`)
		assert422(t, w)
	})
	t.Run("invalid_value_422", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		for _, body := range []string{`{"enabled":2}`, `{"enabled":"1"}`, `{"enabled":true}`, `{"enabled":null}`} {
			w := doJSON(t, r, http.MethodPut, "/admin/alert-rules/1/status", body)
			assert422(t, w)
		}
	})
	t.Run("missing_404", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		w := doJSON(t, r, http.MethodPut, "/admin/alert-rules/999/status", `{"enabled":1}`)
		assert404(t, w)
	})
	t.Run("unauthenticated_401", func(t *testing.T) { testNoToken401(t, http.MethodPut, "/admin/alert-rules/1/status") })
	t.Run("no_permission_403", func(t *testing.T) { testNoPermission403(t, http.MethodPut, "/admin/alert-rules/1/status") })
}

// ——— V47234 POST /admin/alert-rules/enable-recommended ———

func testV47234EnableRecommended(t *testing.T) {
	t.Run("enables_disabled_metric_only", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		// One disabled metric rule and one disabled analytics rule.
		for _, body := range []string{
			`{"name":"m","metric":"http_error","enabled":0}`,
			`{"name":"a","source":"analytics","metric":"analytics.pv","enabled":0}`,
		} {
			w := doJSON(t, r, http.MethodPost, "/admin/alert-rules", body)
			if w.Code != http.StatusOK {
				t.Fatalf("seed status = %d (body %s)", w.Code, w.Body.String())
			}
		}
		w := do(t, r, http.MethodPost, "/admin/alert-rules/enable-recommended")
		if w.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var d struct {
			Enabled int64 `json:"enabled"`
		}
		decodeData(t, decodeEnv(t, w), &d)
		if d.Enabled != 1 {
			t.Fatalf("enabled = %d, want 1 (only the metric rule)", d.Enabled)
		}
	})
	t.Run("non_empty_body_422", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		w := doJSON(t, r, http.MethodPost, "/admin/alert-rules/enable-recommended", `{"x":1}`)
		assert422(t, w)
	})
	t.Run("non_empty_query_422", func(t *testing.T) {
		api := NewAlertApi(&spyRuleService{recommendN: 2}, &spyEventService{}, fixedActor{set: fullSet()})
		r := newRouter(api)
		w := do(t, r, http.MethodPost, "/admin/alert-rules/enable-recommended?foo=1")
		assert422(t, w)
	})
	t.Run("unauthenticated_401", func(t *testing.T) { testNoToken401(t, http.MethodPost, "/admin/alert-rules/enable-recommended") })
	t.Run("no_permission_403", func(t *testing.T) { testNoPermission403(t, http.MethodPost, "/admin/alert-rules/enable-recommended") })
}

// ——— V47268 POST /admin/alert-events/:id/ack ———

func testV47268AcknowledgeEvent(t *testing.T) {
	t.Run("triggered_becomes_acknowledged", func(t *testing.T) {
		api, store := newMemoryAPI(t)
		r := newRouter(api)
		ruleID := seedRuleViaHTTP(t, r,
			`{"name":"ack","metric":"http_error","comparator":"gte","threshold":0,"for_minutes":0}`)

		// Fire the event via the evaluator (real MetricsService + stub hit).
		rdb := newTestRedis()
		ms := metrics.NewMetricsService(rdb, metrics.WithClock(fixedClock()))
		ms.IncrementCounter(metrics.MetricHTTPError, "", 1)
		eval := alertsvc.NewEvaluateService(store, ms, nil, alertsvc.WithClock(fixedClock()))
		if stat := eval.EvaluateAll(context.Background(), alertsvc.SourceMetric); stat.Triggered != 1 {
			t.Fatalf("stat = %+v, want triggered=1", stat)
		}

		// The event id is the only one (ruleID is for the rule).
		w := do(t, r, http.MethodGet, "/admin/alert-events")
		var list struct {
			Items []struct {
				ID          uint64 `json:"id"`
				AlertRuleID uint64 `json:"alert_rule_id"`
			} `json:"items"`
		}
		decodeData(t, decodeEnv(t, w), &list)
		if len(list.Items) != 1 || list.Items[0].AlertRuleID != ruleID {
			t.Fatalf("events = %+v, want one for rule %d", list.Items, ruleID)
		}

		w = do(t, r, http.MethodPost, "/admin/alert-events/"+strconv.FormatUint(list.Items[0].ID, 10)+"/ack")
		if w.Code != http.StatusOK {
			t.Fatalf("ack status = %d, want 200 (body %s)", w.Code, w.Body.String())
		}
		var acked struct {
			ID     uint64 `json:"id"`
			Status string `json:"status"`
		}
		decodeData(t, decodeEnv(t, w), &acked)
		if acked.Status != alertsvc.StatusAcknowledged {
			t.Fatalf("acked status = %q, want acknowledged", acked.Status)
		}
	})
	t.Run("missing_404", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		w := do(t, r, http.MethodPost, "/admin/alert-events/999/ack")
		assert404(t, w)
	})
	t.Run("non_empty_body_422", func(t *testing.T) {
		api, _ := newMemoryAPI(t)
		r := newRouter(api)
		w := doJSON(t, r, http.MethodPost, "/admin/alert-events/1/ack", `{"x":1}`)
		assert422(t, w)
	})
	t.Run("non_empty_query_422", func(t *testing.T) {
		api := NewAlertApi(&spyRuleService{}, &spyEventService{}, fixedActor{set: fullSet()})
		r := newRouter(api)
		w := do(t, r, http.MethodPost, "/admin/alert-events/1/ack?foo=1")
		assert422(t, w)
	})
	t.Run("unauthenticated_401", func(t *testing.T) { testNoToken401(t, http.MethodPost, "/admin/alert-events/1/ack") })
	t.Run("no_permission_403", func(t *testing.T) { testNoPermission403(t, http.MethodPost, "/admin/alert-events/1/ack") })
}

// ——— V47311 GET /admin/alert-events ———

func testV47311ListEvents(t *testing.T) {
	t.Run("list_with_filters", testListEventsFilters)
	t.Run("unknown_key_422", func(t *testing.T) {
		api := NewAlertApi(&spyRuleService{}, &spyEventService{}, fixedActor{set: fullSet()})
		r := newRouter(api)
		w := do(t, r, http.MethodGet, "/admin/alert-events?bogus=1")
		assert422(t, w)
	})
	t.Run("bad_status_422", func(t *testing.T) {
		api := NewAlertApi(&spyRuleService{}, &spyEventService{}, fixedActor{set: fullSet()})
		r := newRouter(api)
		w := do(t, r, http.MethodGet, "/admin/alert-events?status=nope")
		assert422(t, w)
	})
	t.Run("bad_rule_id_422", func(t *testing.T) {
		api := NewAlertApi(&spyRuleService{}, &spyEventService{}, fixedActor{set: fullSet()})
		r := newRouter(api)
		for _, q := range []string{"alert_rule_id=0", "alert_rule_id=-1", "alert_rule_id=abc"} {
			w := do(t, r, http.MethodGet, "/admin/alert-events?"+q)
			assert422(t, w)
		}
	})
	t.Run("unauthenticated_401", func(t *testing.T) { testNoToken401(t, http.MethodGet, "/admin/alert-events") })
	t.Run("no_permission_403", func(t *testing.T) { testNoPermission403(t, http.MethodGet, "/admin/alert-events") })
}

func testListEventsFilters(t *testing.T) {
	api, store := newMemoryAPI(t)
	r := newRouter(api)
	ctx := context.Background()

	// Two rules; fire an event for each.
	rule1 := seedRuleViaHTTP(t, r, `{"name":"r1","metric":"http_error","comparator":"gte","threshold":0,"for_minutes":0}`)
	rule2 := seedRuleViaHTTP(t, r, `{"name":"r2","metric":"http_request","comparator":"gte","threshold":0,"for_minutes":0}`)

	rdb := newTestRedis()
	ms := metrics.NewMetricsService(rdb, metrics.WithClock(fixedClock()))
	ms.IncrementCounter(metrics.MetricHTTPError, "", 1)
	ms.IncrementCounter(metrics.MetricHTTPRequest, "", 1)
	eval := alertsvc.NewEvaluateService(store, ms, nil, alertsvc.WithClock(fixedClock()))
	if stat := eval.EvaluateAll(ctx, alertsvc.SourceMetric); stat.Triggered != 2 {
		t.Fatalf("stat = %+v, want triggered=2", stat)
	}

	w := do(t, r, http.MethodGet, "/admin/alert-events")
	if w.Code != http.StatusOK {
		t.Fatalf("list status = %d", w.Code)
	}
	var data struct {
		Items []struct {
			AlertRuleID uint64 `json:"alert_rule_id"`
			Status      string `json:"status"`
		} `json:"items"`
		Pagination struct {
			Total int64 `json:"total"`
		} `json:"pagination"`
	}
	decodeData(t, decodeEnv(t, w), &data)
	if data.Pagination.Total != 2 || len(data.Items) != 2 {
		t.Fatalf("events total = %d, want 2", data.Pagination.Total)
	}

	// Filter by rule id.
	w = do(t, r, http.MethodGet, "/admin/alert-events?alert_rule_id="+strconv.FormatUint(rule1, 10))
	decodeData(t, decodeEnv(t, w), &data)
	if data.Pagination.Total != 1 || data.Items[0].AlertRuleID != rule1 {
		t.Fatalf("rule1 filter total = %d, want 1 for rule %d", data.Pagination.Total, rule1)
	}

	// Filter by status.
	w = do(t, r, http.MethodGet, "/admin/alert-events?status=triggered")
	decodeData(t, decodeEnv(t, w), &data)
	if data.Pagination.Total != 2 {
		t.Fatalf("status=triggered total = %d, want 2", data.Pagination.Total)
	}
	_ = rule2
}

// seedRuleViaHTTP creates a rule through the router and returns its id.
func seedRuleViaHTTP(t *testing.T, r *gin.Engine, body string) uint64 {
	t.Helper()
	w := doJSON(t, r, http.MethodPost, "/admin/alert-rules", body)
	if w.Code != http.StatusOK {
		t.Fatalf("seed rule status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var created struct {
		ID uint64 `json:"id"`
	}
	decodeData(t, decodeEnv(t, w), &created)
	return created.ID
}

// ——— 权限分离 / 错误路径 ———

// TestAlertPermissionSeparation pins the coarse permission actions: each
// endpoint authorizes only under its own action (or a wildcard super-admin).
func TestAlertPermissionSeparation(t *testing.T) {
	cases := []struct {
		name   string
		method string
		path   string
		action permissions.Action
	}{
		{"read_allows_list_rules", http.MethodGet, "/admin/alert-rules", ruleActionList},
		{"save_allows_create_rule", http.MethodPost, "/admin/alert-rules", ruleActionCreate},
		{"recommend_allows_enable_recommended", http.MethodPost, "/admin/alert-rules/enable-recommended", ruleActionRecommend},
		{"read_allows_show_rule", http.MethodGet, "/admin/alert-rules/1", ruleActionShow},
		{"save_allows_update_rule", http.MethodPut, "/admin/alert-rules/1", ruleActionUpdate},
		{"delete_allows_delete_rule", http.MethodDelete, "/admin/alert-rules/1", ruleActionDelete},
		{"status_allows_status", http.MethodPut, "/admin/alert-rules/1/status", ruleActionStatus},
		{"read_allows_list_events", http.MethodGet, "/admin/alert-events", eventActionList},
		{"ack_allows_ack", http.MethodPost, "/admin/alert-events/1/ack", eventActionAck},
	}
	allActions := fullSet()
	wildcard := permissions.NewSet(permissions.Wildcard)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("own_action_allows", func(t *testing.T) {
				api := NewAlertApi(&spyRuleService{}, &spyEventService{}, fixedActor{set: permissions.NewSet(tc.action)})
				r := newRouter(api)
				w := do(t, r, tc.method, tc.path)
				if w.Code == http.StatusForbidden {
					t.Fatalf("%s %s with own action = 403, want allowed", tc.method, tc.path)
				}
			})
			t.Run("other_action_denies", func(t *testing.T) {
				var other permissions.Action
				for _, a := range allActions.Actions() {
					if a != tc.action {
						other = a
						break
					}
				}
				api := NewAlertApi(&spyRuleService{}, &spyEventService{}, fixedActor{set: permissions.NewSet(other)})
				r := newRouter(api)
				w := do(t, r, tc.method, tc.path)
				if w.Code != http.StatusForbidden {
					t.Fatalf("%s %s with unrelated action = %d, want 403", tc.method, tc.path, w.Code)
				}
			})
			t.Run("wildcard_allows", func(t *testing.T) {
				api := NewAlertApi(&spyRuleService{}, &spyEventService{}, fixedActor{set: wildcard})
				r := newRouter(api)
				w := do(t, r, tc.method, tc.path)
				if w.Code == http.StatusForbidden {
					t.Fatalf("%s %s with wildcard = 403, want allowed", tc.method, tc.path)
				}
			})
		})
	}
}

// TestAlertServiceErrorMapsInternalError proves a service failure maps to 500
// internal_error without leaking the underlying error text.
func TestAlertServiceErrorMapsInternalError(t *testing.T) {
	api := NewAlertApi(&spyRuleService{listErr: errors.New("boom")}, &spyEventService{listErr: errors.New("boom")}, fixedActor{set: fullSet()})
	r := newRouter(api)

	for _, path := range []string{"/admin/alert-rules", "/admin/alert-events"} {
		w := do(t, r, http.MethodGet, path)
		if w.Code != http.StatusInternalServerError {
			t.Fatalf("GET %s status = %d, want 500", path, w.Code)
		}
		if !strings.Contains(w.Body.String(), "internal_error") {
			t.Fatalf("GET %s body = %s, want internal_error", path, w.Body.String())
		}
		if strings.Contains(w.Body.String(), "boom") {
			t.Fatalf("internal detail leaked: %s", w.Body.String())
		}
	}
}

// ——— 测试辅助 ———

// testNoToken401 drives an endpoint with a failing actor resolver (the 401
// path) and asserts 401 unauthorized without touching the service.
func testNoToken401(t *testing.T, method, path string) {
	api := NewAlertApi(&spyRuleService{}, &spyEventService{}, fixedActor{err: errors.New("expired")})
	r := newRouter(api)
	w := do(t, r, method, path)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("%s %s status = %d, want 401", method, path, w.Code)
	}
	if !strings.Contains(w.Body.String(), "unauthorized") {
		t.Fatalf("%s %s body = %s, want unauthorized", method, path, w.Body.String())
	}
}

// testNoPermission403 drives an endpoint with an actor lacking the action and
// asserts 403 forbidden without touching the service.
func testNoPermission403(t *testing.T, method, path string) {
	api := NewAlertApi(&spyRuleService{}, &spyEventService{}, fixedActor{set: permissions.NewSet()})
	r := newRouter(api)
	w := do(t, r, method, path)
	if w.Code != http.StatusForbidden {
		t.Fatalf("%s %s status = %d, want 403", method, path, w.Code)
	}
	if !strings.Contains(w.Body.String(), "forbidden") {
		t.Fatalf("%s %s body = %s, want forbidden", method, path, w.Body.String())
	}
}

func assert422(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusUnprocessableEntity {
		t.Fatalf("status = %d, want 422 (body %s)", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "validation_failed") {
		t.Fatalf("body = %s, want validation_failed", w.Body.String())
	}
}

func assert404(t *testing.T, w *httptest.ResponseRecorder) {
	t.Helper()
	if w.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404 (body %s)", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "not_found") {
		t.Fatalf("body = %s, want not_found", w.Body.String())
	}
}

// ——— in-memory redis double (exercises the real metrics.MetricsService) ———

type testRedis struct {
	mu   sync.Mutex
	hash map[string]map[string]string
}

func newTestRedis() *testRedis { return &testRedis{hash: map[string]map[string]string{}} }

func (r *testRedis) HIncrBy(_ context.Context, key, field string, incr int64) *redis.IntCmd {
	r.mu.Lock()
	defer r.mu.Unlock()
	h := r.hash[key]
	if h == nil {
		h = map[string]string{}
		r.hash[key] = h
	}
	cur, _ := strconv.ParseInt(h[field], 10, 64)
	nv := cur + incr
	h[field] = strconv.FormatInt(nv, 10)
	return redis.NewIntResult(nv, nil)
}

func (r *testRedis) HIncrByFloat(_ context.Context, key, field string, incr float64) *redis.FloatCmd {
	r.mu.Lock()
	defer r.mu.Unlock()
	h := r.hash[key]
	if h == nil {
		h = map[string]string{}
		r.hash[key] = h
	}
	cur, _ := strconv.ParseFloat(h[field], 64)
	nv := cur + incr
	h[field] = strconv.FormatFloat(nv, 'g', -1, 64)
	return redis.NewFloatResult(nv, nil)
}

func (r *testRedis) HGetAll(_ context.Context, key string) *redis.MapStringStringCmd {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]string{}
	for k, v := range r.hash[key] {
		out[k] = v
	}
	return redis.NewMapStringStringResult(out, nil)
}

func (r *testRedis) Expire(_ context.Context, key string, expiration time.Duration) *redis.BoolCmd {
	return redis.NewBoolResult(true, nil)
}

func (r *testRedis) Eval(_ context.Context, script string, keys []string, args ...interface{}) *redis.Cmd {
	return redis.NewCmdResult(nil, errors.New("eval not used"))
}

// ——— GormStore end-to-end (real production store wiring) ———

// schemaDDL is the minimal synthetic alert_rule / alert_event schema for the
// GormStore-backed handler test (identical to the service's own GormStore
// regression DDL).
var schemaDDL = []string{
	`CREATE TABLE alert_rule (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		enabled INTEGER NOT NULL DEFAULT 1,
		source TEXT NOT NULL DEFAULT 'metric',
		metric TEXT NOT NULL,
		tag TEXT NOT NULL DEFAULT '',
		aggregate TEXT NOT NULL DEFAULT 'count',
		window_minutes INTEGER NOT NULL DEFAULT 5,
		comparator TEXT NOT NULL DEFAULT 'gt',
		threshold REAL NOT NULL DEFAULT 0,
		for_minutes INTEGER NOT NULL DEFAULT 3,
		severity INTEGER NOT NULL DEFAULT 2,
		silence_minutes INTEGER NOT NULL DEFAULT 30,
		recover_minutes INTEGER NOT NULL DEFAULT 3,
		channels TEXT NOT NULL DEFAULT '',
		channel_target TEXT NOT NULL DEFAULT '',
		detect_mode TEXT NOT NULL DEFAULT 'threshold',
		detect_param TEXT NOT NULL DEFAULT '',
		pending_since INTEGER NOT NULL DEFAULT 0,
		pending_last_hit INTEGER NOT NULL DEFAULT 0,
		recover_since INTEGER NOT NULL DEFAULT 0,
		last_value REAL,
		last_evaluated_at TEXT,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`,
	`CREATE TABLE alert_event (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		alert_rule_id INTEGER NOT NULL,
		rule_name TEXT NOT NULL DEFAULT '',
		metric TEXT NOT NULL DEFAULT '',
		severity INTEGER NOT NULL DEFAULT 2,
		status TEXT NOT NULL DEFAULT 'triggered',
		value REAL NOT NULL DEFAULT 0,
		baseline REAL NOT NULL DEFAULT 0,
		threshold REAL NOT NULL DEFAULT 0,
		summary TEXT NOT NULL DEFAULT '',
		start_ts INTEGER NOT NULL DEFAULT 0,
		last_ts INTEGER NOT NULL DEFAULT 0,
		end_ts INTEGER NOT NULL DEFAULT 0,
		notify_ts INTEGER NOT NULL DEFAULT 0,
		notify_cnt INTEGER NOT NULL DEFAULT 0,
		notify_result TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL
	)`,
}

func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "alert.db") + "?_txlock=immediate&_pragma=busy_timeout(10000)"
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	for _, s := range schemaDDL {
		if err := db.Exec(s).Error; err != nil {
			t.Fatalf("create schema: %v", err)
		}
	}
	return db
}

// TestAlertGormStoreEndToEnd proves the adapter works over the real
// alertsvc.GormStore (not just MemoryStore): create → list → show → delete,
// persisted to a real SQL database.
func TestAlertGormStoreEndToEnd(t *testing.T) {
	db := openTestDB(t)
	store := alertsvc.NewGormStore(db)
	cfg := testConfig{monitor: map[string]string{"notify_user_ids": "1"}}
	api := NewAlertApi(alertsvc.NewRuleService(store, cfg), alertsvc.NewEventService(store), fixedActor{set: fullSet()})
	r := newRouter(api)

	w := doJSON(t, r, http.MethodPost, "/admin/alert-rules", `{"name":"gorm-http","metric":"http_error"}`)
	if w.Code != http.StatusOK {
		t.Fatalf("create status = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	var created struct {
		ID uint64 `json:"id"`
	}
	decodeData(t, decodeEnv(t, w), &created)
	if created.ID == 0 {
		t.Fatalf("created id = 0")
	}

	// List sees the persisted row.
	w = do(t, r, http.MethodGet, "/admin/alert-rules")
	var data struct {
		Items      []map[string]any `json:"items"`
		Pagination struct {
			Total int64 `json:"total"`
		} `json:"pagination"`
	}
	decodeData(t, decodeEnv(t, w), &data)
	if data.Pagination.Total != 1 || len(data.Items) != 1 {
		t.Fatalf("list total = %d, want 1", data.Pagination.Total)
	}

	// Show returns the row.
	w = do(t, r, http.MethodGet, "/admin/alert-rules/"+strconv.FormatUint(created.ID, 10))
	if w.Code != http.StatusOK {
		t.Fatalf("show status = %d, want 200", w.Code)
	}

	// Delete removes it.
	w = do(t, r, http.MethodDelete, "/admin/alert-rules/"+strconv.FormatUint(created.ID, 10))
	if w.Code != http.StatusOK {
		t.Fatalf("delete status = %d, want 200", w.Code)
	}
	var n int64
	if err := db.Table("alert_rule").Count(&n).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if n != 0 {
		t.Fatalf("alert_rule rows = %d, want 0 after delete", n)
	}
}
