// Package art wires the public ART01 article password-verify endpoint
// (POST /api/arts/:id/password), mirroring v11 app/api/controller/Art.php:94-108.
// It reads the stored art.pwd, constant-time compares the submitted pwd, and
// sets a Valkey unlock-evidence key the internal page listener's PasswordUnlock
// (pagewire/art) re-checks — so the detail_pwd wall can actually be passed.
package art

import (
	"crypto/subtle"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
)

// unlockTTL mirrors v11 PasswordUnlockService::UNLOCK_TTL.
const unlockTTL = 7200 * time.Second

// Mount mounts POST /api/arts/:id/password on the given public group (which
// already carries the /api prefix). db/valkey/authSvc must be non-nil or the
// whole group is skipped (fail-closed).
func Mount(group *gin.RouterGroup, db *gorm.DB, valkey redis.UniversalClient, authSvc *auth.Service, prefix string) {
	if db == nil || valkey == nil {
		return
	}
	h := &handler{db: db, valkey: valkey, authSvc: authSvc, prefix: prefix}
	group.POST("arts/:id/password", h.verifyPassword)
}

type handler struct {
	db      *gorm.DB
	valkey  redis.UniversalClient
	authSvc *auth.Service
	prefix  string
}

func (h *handler) verifyPassword(c *gin.Context) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 32)
	if err != nil || id <= 0 {
		h.fail(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}

	var pwd string
	if ct := c.ContentType(); strings.Contains(ct, "application/json") {
		var raw map[string]json.RawMessage
		if err := json.NewDecoder(c.Request.Body).Decode(&raw); err != nil {
			h.fail(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
			return
		}
		// v11 PasswordVerifyRequest: additionalProperties=false — only `pwd`.
		for k := range raw {
			if k != "pwd" {
				h.fail(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
				return
			}
		}
		if v, ok := raw["pwd"]; ok {
			_ = json.Unmarshal(v, &pwd)
		}
	} else {
		// The default theme detail_pwd form POSTs application/x-www-form-urlencoded.
		pwd = c.PostForm("pwd")
	}
	if pwd == "" || len(pwd) > 10 {
		h.fail(c, http.StatusUnprocessableEntity, "validation_failed", "参数校验失败")
		return
	}

	// v11 PasswordUnlockService::assertMinInterval: 5s per-identity min interval.
	identity := h.identity(c)
	spanKey := h.prefix + "pwdspan:" + identity
	ok, err := h.valkey.SetNX(c.Request.Context(), spanKey, "1", 5*time.Second).Result()
	if err != nil {
		h.fail(c, http.StatusServiceUnavailable, "dependency_unavailable", "服务暂不可用")
		return
	}
	if !ok {
		c.Header("Retry-After", "5")
		h.fail(c, http.StatusTooManyRequests, "too_many_requests", "操作过于频繁")
		return
	}

	var stored string
	err = h.db.WithContext(c.Request.Context()).Table("art").
		Select("pwd").Where("id = ? AND recycled_at IS NULL", id).
		Scan(&stored).Error
	if err != nil {
		h.fail(c, http.StatusInternalServerError, "internal_error", "内部错误")
		return
	}
	if stored == "" {
		// v11 PasswordUnlockService::verify returns not_found for a missing/
		// recycled row and password_not_required only when the row exists with
		// an empty password. The Scan above cannot tell the two apart, so the
		// existence check is done first.
		var exists int64
		if err := h.db.WithContext(c.Request.Context()).Table("art").
			Where("id = ? AND recycled_at IS NULL", id).Count(&exists).Error; err == nil && exists == 0 {
			h.fail(c, http.StatusNotFound, "not_found", "未找到")
			return
		}
		h.fail(c, http.StatusUnprocessableEntity, "password_not_required", "本文无需密码")
		return
	}
	if subtle.ConstantTimeCompare([]byte(stored), []byte(pwd)) != 1 {
		h.fail(c, http.StatusUnprocessableEntity, "password_incorrect", "密码错误")
		return
	}

	// v11 ClientIdentity::resolve: member -> u:{id}, guest -> ip:{ip}. The key
	// matches pagewire/art.UnlockKey so the internal listener re-checks the
	// same evidence.
	key := h.prefix + "pwdok:art:view:" + strconv.FormatInt(id, 10) + ":" + identity
	if err := h.valkey.Set(c.Request.Context(), key, "1", unlockTTL).Err(); err != nil {
		h.fail(c, http.StatusServiceUnavailable, "dependency_unavailable", "服务暂不可用")
		return
	}

	c.JSON(http.StatusOK, gin.H{"status": "ok", "data": gin.H{"unlocked": true}, "trace_id": ""})
}

// userID resolves the member user id from the Authorization bearer token (0 for
// guest), so the unlock evidence is keyed u:{user_id}.
func (h *handler) userID(c *gin.Context) int64 {
	token := bearerToken(c.GetHeader("Authorization"))
	if token == "" || h.authSvc == nil {
		return 0
	}
	u, err := h.authSvc.ResolveUser(c.Request.Context(), token)
	if err != nil || u == nil {
		return 0
	}
	return int64(u.ID)
}

// identity returns the v11 identity string (u:{id} for members, ip:{ip} for
// guests).
func (h *handler) identity(c *gin.Context) string {
	if uid := h.userID(c); uid > 0 {
		return "u:" + strconv.FormatInt(uid, 10)
	}
	return "ip:" + clientIP(c)
}

func bearerToken(header string) string {
	const prefix = "Bearer "
	if len(header) <= len(prefix) || !strings.EqualFold(header[:len(prefix)], prefix) {
		return ""
	}
	return strings.TrimSpace(header[len(prefix):])
}

func clientIP(c *gin.Context) string {
	// v11 ClientIp::resolve: no trusted proxy configured -> ignore XFF. gin's
	// RemoteIP() returns the socket remote addr, ignoring X-Forwarded-For and
	// the (unconfigured) trusted-proxy list.
	return c.RemoteIP()
}

func (h *handler) fail(c *gin.Context, status int, code, msg string) {
	c.JSON(status, gin.H{"status": "error", "error": code, "message": msg, "trace_id": ""})
}
