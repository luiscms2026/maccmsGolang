package pagewire

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/authlimit"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/artpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/mangapage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/redis/go-redis/v9"
	"gorm.io/gorm"
)

type PasswordAccess struct {
	DB     *gorm.DB
	Client redis.UniversalClient
	Prefix string
}
type grantKey struct{}

func grantName(module, dimension string, id int64) string {
	return fmt.Sprintf("%s:%s:%d", module, dimension, id)
}
func (access PasswordAccess) Verify(ctx context.Context, module, dimension string, id int64, password, ip, grant string) (string, int, error) {
	column := map[string]string{"vod:view": "pwd", "vod:play": "pwd_play", "vod:down": "pwd_down", "art:view": "pwd", "manga:view": "pwd"}[module+":"+dimension]
	if column == "" || id <= 0 || password == "" || len(password) > 128 {
		return "", 422, nil
	}
	target := grantName(module, dimension, id)
	identity := fmt.Sprintf("%x", sha256.Sum256([]byte(ip)))
	allowed, err := access.Client.SetNX(ctx, access.Prefix+"pwdspan:"+identity, "1", 5*time.Second).Result()
	if err != nil {
		return "", 503, err
	}
	if !allowed {
		return "", 429, nil
	}
	count, err := (authlimit.ValkeyCounter{Client: access.Client}).IncrFixedWindow(ctx, access.Prefix+"pwdattempt:"+target+":"+identity, 5*time.Minute)
	if err != nil {
		return "", 503, err
	}
	if count > 10 {
		return "", 429, nil
	}
	var row struct{ Password string }
	err = access.DB.WithContext(ctx).Table(module).Select(column+" AS password").Where("id=? AND status=1 AND recycled_at IS NULL", id).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", 404, nil
	}
	if err != nil {
		return "", 503, err
	}
	if row.Password == "" || subtle.ConstantTimeCompare([]byte(row.Password), []byte(password)) != 1 {
		return "", 403, nil
	}
	if len(grant) != 64 || strings.Trim(grant, "0123456789abcdef") != "" {
		var random [32]byte
		if _, err := rand.Read(random[:]); err != nil {
			return "", 503, err
		}
		grant = hex.EncodeToString(random[:])
	}
	key := access.Prefix + "pwdok:" + target + ":" + grant
	if err := access.Client.Set(ctx, key, "1", 2*time.Hour).Err(); err != nil {
		return "", 503, err
	}
	return grant, 200, nil
}
func (access PasswordAccess) allowed(ctx context.Context, module, dimension string, id int64) (bool, error) {
	grant, _ := ctx.Value(grantKey{}).(string)
	if access.Client == nil || len(grant) != 64 || strings.Trim(grant, "0123456789abcdef") != "" {
		return false, nil
	}
	count, err := access.Client.Exists(ctx, access.Prefix+"pwdok:"+grantName(module, dimension, id)+":"+grant).Result()
	return count == 1, err
}
func passwordWall(module, dimension string, id int64) (resolve.Result, error) {
	action := "password"
	if dimension != "view" {
		action = dimension + "-password"
	}
	return resolve.Result{Kind: resolve.KindReject, Status: 403, PasswordAction: "/api/" + module + "s/" + strconv.FormatInt(id, 10) + "/" + action}, nil
}
func (provider artPurchase) IsUnlocked(ctx context.Context, id int32, identity artpage.Identity) (bool, error) {
	return provider.passwords.allowed(ctx, "art", "view", int64(id))
}
func (provider mangaPurchase) IsUnlocked(ctx context.Context, id int32, identity mangapage.Identity) (bool, error) {
	return provider.passwords.allowed(ctx, "manga", "view", int64(id))
}
