package auth

import (
	"context"
	"errors"
	"time"

	systemReq "github.com/flipped-aurora/gin-vue-admin/server/model/system/request"
	jwt "github.com/golang-jwt/jwt/v5"
)

// TokenIssuer 签发管理员 token，返回 token 与其有效期。生产用 NewJWTIssuer
// 构造，与 GVA 的 request.CustomClaims 结构兼容，使后续 JWTAuth 中间件能直接
// 用同一 SigningKey 解析。
type TokenIssuer interface {
	Issue(ctx context.Context, adminID uint, username string) (token string, expiresIn time.Duration, err error)
}

// JWTIssuer 是 TokenIssuer 的 HS256 实现，不依赖 global 配置（SigningKey/TTL
// 由构造函数注入，接线方从 global.GVA_CONFIG.JWT.SigningKey 取同一密钥）。
type JWTIssuer struct {
	key []byte
	ttl time.Duration
}

// NewJWTIssuer 构造 JWT 签发器。signingKey 必须与 GVA JWT 中间件所用密钥一致；
// ttl 为 token 有效期（管理员登录恒为 TokenTTL = 7200s）。
func NewJWTIssuer(signingKey string, ttl time.Duration) *JWTIssuer {
	return &JWTIssuer{key: []byte(signingKey), ttl: ttl}
}

// Issue 实现 TokenIssuer。
func (j *JWTIssuer) Issue(_ context.Context, adminID uint, username string) (string, time.Duration, error) {
	if len(j.key) == 0 {
		return "", 0, errors.New("auth: jwt signing key is empty")
	}
	if j.ttl <= 0 {
		return "", 0, errors.New("auth: jwt ttl must be positive")
	}
	now := time.Now()
	claims := systemReq.CustomClaims{
		BaseClaims: systemReq.BaseClaims{
			ID:       adminID,
			Username: username,
		},
		RegisteredClaims: jwt.RegisteredClaims{
			NotBefore: jwt.NewNumericDate(now.Add(-time.Minute)),
			ExpiresAt: jwt.NewNumericDate(now.Add(j.ttl)),
			Issuer:    "maccmsgo-admin",
		},
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(j.key)
	if err != nil {
		return "", 0, err
	}
	return signed, j.ttl, nil
}
