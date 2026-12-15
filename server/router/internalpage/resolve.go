// Package internalpage owns a dedicated listener, never a public or admin group.
package internalpage

import (
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/api/v1/pagecache"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/cachewrite"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/gin-gonic/gin"
)

// New does not accept a caller-supplied group: both endpoints must always be protected.
func New(token string, pages *resolve.Service, cache *cachewrite.Service) (*gin.Engine, error) {
	if key, err := hex.DecodeString(token); err != nil || len(key) != 32 || cache == nil {
		return nil, errors.New("invalid internal page service configuration")
	}
	auth := []byte("Bearer " + token)
	engine := gin.New()
	engine.RedirectTrailingSlash = false
	engine.Use(func(c *gin.Context) {
		values := c.Request.Header.Values("Authorization")
		if len(values) != 1 || subtle.ConstantTimeCompare([]byte(values[0]), auth) != 1 {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"error": "unauthorized"})
			return
		}
		c.Request.Header.Del("Authorization")
		c.Next()
	})
	engine.POST(resolve.InternalResolvePath, gin.WrapH(resolve.NewHTTPHandler(pages)))
	engine.POST(pagecache.InternalCachePath, gin.WrapH(pagecache.NewHandler(cache)))
	return engine, nil
}
