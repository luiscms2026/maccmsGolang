// Package cacheping is the HTTP adapter for POST /admin/system/cache-ping
// (16-jobs.md 系统维护; reference/raw/routes.tsv 374, trace V35009; v11
// app/admin/controller/SystemCache.php:23). It pings the deployed Valkey
// connection once and reports {ok, latency_ms, reason} — the v11「测试缓存连接」
// (issue #839, v10 System::test_cache()).
//
// The handler takes no request body (v11 SystemCache::ping reads none) and is
// strictly read-only: the only Valkey command issued is PING (the narrow
// valkeyPingClient surface has deliberately no SET/DEL/FLUSH/RPUSH, so a
// successful or failed ping can never mutate cache state).
//
// Authorization is config.update|config_scope.site (v11 AdminPermission OR
// semantics, app/admin/route/route.php:1100), enforced BEFORE the ping through
// the injected cmsadmin.Authorizer with (ActionUpdate, "site") — the same
// boundary the /admin/config/:scope, /admin/config/*/test and webpush adapters
// use, so the shared PointAuthorizer already implements the coarse-point +
// scope-point + "*" semantics and the production casbinAuthorizer resolves the
// same real casbin_rule policies. A denied request (nil authorizer, or a
// permission set holding neither config.update nor config_scope.site nor "*")
// is refused 403 and never reaches the pinger (no ping, no side effect). The
// 401 boundary for a missing token is the upstream JWTAuth + identity-gate
// middleware (router/cmsadmin), which runs before this handler — mirroring v11
// AdminAuth (401) then AdminPermission (403).
//
// This file does not register routes into the global router (shared wiring
// stays with the integrator); InitRouter exposes the route group for mounting
// and tests.
package cacheping

import (
	"context"
	"errors"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/cmsadmin"
	"github.com/flipped-aurora/gin-vue-admin/server/model/common/response"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
)

// reasonMaxLen mirrors v11 CacheHealthService::ping's mb_substr($error, 0, 200).
const reasonMaxLen = 200

// reasonNotConfigured is the bounded reason reported when the Valkey command
// surface is not wired (a missing dependency): ok=false, never a fake success.
const reasonNotConfigured = "valkey_not_configured"

// reasonUnexpectedReply mirrors v11 CacheHealthService's "unexpected reply"
// branch (a PING that does not echo PONG).
const reasonUnexpectedReply = "unexpected reply"

// Pinger is the minimal cache-health boundary this adapter needs: a single
// PING against the deployed Valkey. The production ValkeyPinger satisfies it;
// tests use a synthetic one. It never returns a fake ok=true when the
// dependency is missing or the connection fails.
type Pinger interface {
	Ping(ctx context.Context) Result
}

// Result is the service and wire shape of the cache health check (v11
// CacheHealthService::ping): {ok, latency_ms, reason}. It carries no
// credentials and no host/port — the deployed Valkey address is unreachable by
// construction from this type.
type Result struct {
	OK        bool   `json:"ok"`
	LatencyMs int64  `json:"latency_ms"`
	Reason    string `json:"reason"`
}

// Api is the HTTP adapter for POST /admin/system/cache-ping.
type Api struct {
	pinger     Pinger
	authorizer cmsadmin.Authorizer
}

// NewApi builds the adapter. authorizer may be nil to force default deny, and
// a nil pinger is a programming error surfaced as 500 on first use (the
// endpoint is unusable without its dependency).
func NewApi(pinger Pinger, authorizer cmsadmin.Authorizer) *Api {
	return &Api{pinger: pinger, authorizer: authorizer}
}

// InitRouter mounts the cache-ping endpoint onto the given router group. The
// caller owns the group prefix (normally /admin) and the upstream
// JWTAuth + identity middleware; this adapter performs the permission check
// through its authorizer, never by reading claims itself.
func InitRouter(group *gin.RouterGroup, api *Api) {
	group.POST("system/cache-ping", api.CachePing)
}

// CachePing handles POST /admin/system/cache-ping. Order mirrors v11
// SystemCache::ping: permission (403) -> PING the Valkey connection ->
// report {ok, latency_ms, reason}. A ping failure is reported as ok=false with
// a bounded reason (never a fake ok=true), and a missing Valkey dependency is
// ok=false (never a silent success).
func (a *Api) CachePing(c *gin.Context) {
	if !a.allowed(c) {
		a.writeError(c, http.StatusForbidden, "forbidden", "权限不足")
		return
	}
	if a.pinger == nil {
		a.writeError(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	res := a.pinger.Ping(c.Request.Context())
	response.OkWithData(res, c)
}

// allowed resolves the authorization boundary, defaulting to deny when no
// authorizer is wired. scope is "site", so the authorizer checks config.update
// (coarse) or config_scope.site (scope point), plus "*" — matching v11's
// "config.update|config_scope.site" route spec.
func (a *Api) allowed(c *gin.Context) bool {
	if a.authorizer == nil {
		return false
	}
	return a.authorizer.Authorize(c, cmsadmin.ActionUpdate, "site")
}

// writeError emits the GVA code/data/msg envelope (code=7) with the v11
// machine code kept in data.error and a correct HTTP status, mirroring the
// sibling cmsadmin adapters.
func (a *Api) writeError(c *gin.Context, httpStatus int, code, msg string) {
	c.AbortWithStatusJSON(httpStatus, response.Response{
		Code: response.ERROR,
		Data: gin.H{"error": code},
		Msg:  msg,
	})
}

// valkeyPingClient is the narrow Valkey command surface the pinger needs:
// PING only. There is deliberately no SET/DEL/FLUSH/RPUSH here — the pinger
// can never write cache state.
type valkeyPingClient interface {
	Ping(ctx context.Context) *redis.StatusCmd
}

// ValkeyPinger implements Pinger over a go-redis command surface, mirroring
// v11 CacheHealthService: it measures the PING round-trip and reports
// {ok, latency_ms, reason}, folding any failure (nil client, connection
// refused, timeout, unexpected reply) into ok=false with a bounded reason —
// never a fake ok=true.
type ValkeyPinger struct {
	client valkeyPingClient
}

// NewValkeyPinger returns a ValkeyPinger over the given client. A nil client
// yields ok=false (reason valkey_not_configured) on Ping, never a panic.
func NewValkeyPinger(client valkeyPingClient) *ValkeyPinger {
	return &ValkeyPinger{client: client}
}

// NewValkeyPingerFromRedis returns a Pinger backed by a go-redis command
// surface (any *redis.Client, *redis.ClusterClient or redis.UniversalClient).
// It is the production wiring the integrator passes into the adapter. A nil
// cmd yields ok=false at Ping time (fail closed), never a panic.
func NewValkeyPingerFromRedis(cmd redis.Cmdable) Pinger {
	return NewValkeyPinger(redisPingClient{cmd: cmd})
}

// Ping implements Pinger.
func (p *ValkeyPinger) Ping(ctx context.Context) Result {
	start := time.Now()
	if p.client == nil {
		return Result{OK: false, LatencyMs: 0, Reason: reasonNotConfigured}
	}
	reply, err := p.client.Ping(ctx).Result()
	latency := latencyMs(time.Since(start))
	if err != nil {
		if errors.Is(err, errNilRedisClient) {
			return Result{OK: false, LatencyMs: latency, Reason: reasonNotConfigured}
		}
		return Result{OK: false, LatencyMs: latency, Reason: truncateReason(err.Error())}
	}
	if !isPong(reply) {
		return Result{OK: false, LatencyMs: latency, Reason: reasonUnexpectedReply}
	}
	return Result{OK: true, LatencyMs: latency}
}

// latencyMs mirrors v11 CacheHealthService's `(int) round(ns / 1_000_000)`:
// milliseconds rounded to the nearest integer (not truncated), so a 1.5 ms
// round-trip reports 2, matching v11.
func latencyMs(d time.Duration) int64 {
	return int64(math.Round(float64(d) / 1e6))
}

// isPong mirrors v11 CacheHealthService's stripos($reply, 'PONG') !== false.
func isPong(reply string) bool {
	return strings.Contains(strings.ToUpper(reply), "PONG")
}

// truncateReason bounds the reason to reasonMaxLen runes, mirroring v11
// mb_substr($error, 0, 200).
func truncateReason(reason string) string {
	if utf8.RuneCountInString(reason) <= reasonMaxLen {
		return reason
	}
	return string([]rune(reason)[:reasonMaxLen])
}

// redisPingClient adapts a go-redis command surface to the plain
// valkeyPingClient interface. The zero value is not usable; construct via
// NewValkeyPingerFromRedis.
type redisPingClient struct {
	cmd redis.Cmdable
}

// errNilRedisClient is returned when the adapted go-redis command surface is
// nil (a missing dependency), so a NewValkeyPingerFromRedis(nil, ...) wired by
// a mis-configured integrator fails closed at Ping time instead of panicking
// on a nil Cmdable call.
var errNilRedisClient = errors.New("cacheping: valkey pinger: nil redis client")

// Ping implements valkeyPingClient.
func (r redisPingClient) Ping(ctx context.Context) *redis.StatusCmd {
	if r.cmd == nil {
		return redis.NewStatusResult("", errNilRedisClient)
	}
	return r.cmd.Ping(ctx)
}
