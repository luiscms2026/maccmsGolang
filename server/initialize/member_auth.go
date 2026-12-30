package initialize

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"time"

	authapi "github.com/flipped-aurora/gin-vue-admin/server/api/v1/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/auth"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/authlimit"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/captcha"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/groups"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/profileedit"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/registration"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/tokens"
	actorwire "github.com/flipped-aurora/gin-vue-admin/server/service/ssr/pagewire/actor"
	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
)

type memberSession struct {
	db     *gorm.DB
	auth   *auth.Service
	tokens tokens.Store
}

func (session memberSession) Issue(ctx context.Context, uid uint32) (string, int, error) {
	var bytes [32]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", 0, err
	}
	token := hex.EncodeToString(bytes[:])
	if err := session.tokens.Set(ctx, token, uid); err != nil {
		return "", 0, err
	}
	return token, auth.TokenTTL, nil
}
func (session memberSession) BearerToken(request *gin.Context) (string, bool) {
	token := bearerToken(request)
	return token, token != ""
}
func (session memberSession) ResolveUser(request *gin.Context) (authapi.Member, bool, error) {
	current, err := session.auth.ResolveUser(request.Request.Context(), bearerToken(request))
	if err != nil || current == nil {
		return authapi.Member{}, false, err
	}
	var member authapi.Member
	err = session.db.WithContext(request.Request.Context()).Table("user").Select("id,name,nick_name,qq,email,phone,vip_end_at,points,invite_code,portrait,portrait_thumb").Where("id=? AND status=1", current.ID).Take(&member).Error
	return member, err == nil, err
}
func (session memberSession) NameExists(ctx context.Context, name string) (bool, error) {
	var count int64
	err := session.db.WithContext(ctx).Table("user").Where("name=?", name).Count(&count).Error
	return count != 0, err
}
func (session memberSession) EmailExists(ctx context.Context, email string) (bool, error) {
	return registration.NewGormStore(session.db).EmailExists(ctx, email)
}
func (session memberSession) EffectiveGroupIDs(ctx context.Context, uid uint32) ([]uint16, error) {
	return groups.New(groups.NewGormStore(session.db)).EffectiveGroupIDs(ctx, uid, time.Now())
}
func (session memberSession) PrimaryGroupID(ctx context.Context, uid uint32) (uint16, error) {
	ids, err := session.EffectiveGroupIDs(ctx, uid)
	if err != nil || len(ids) == 0 {
		return 0, err
	}
	return ids[0], nil
}
func (session memberSession) Names(ctx context.Context, ids []uint16) (map[uint16]string, error) {
	var names []profileedit.Group
	if err := session.db.WithContext(ctx).Table("user_group").Select("id,name").Where("id IN ?", ids).Find(&names).Error; err != nil {
		return nil, err
	}
	result := make(map[uint16]string, len(names))
	for _, group := range names {
		result[group.ID] = group.Name
	}
	return result, nil
}

type captchaCheck struct {
	ctx     context.Context
	service *captcha.Service
}

func (check captchaCheck) Verify(id, code string) (bool, error) {
	return check.service.Verify(check.ctx, id, code)
}

type registrationHash struct{ err error }

func (hasher *registrationHash) Hash(password string) string {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	hasher.err = err
	return string(hash)
}

type memberConfig struct {
	Status      bool     `json:"status"`
	RegOpen     bool     `json:"reg_open"`
	RegStatus   bool     `json:"reg_status"`
	RegVerify   bool     `json:"reg_verify"`
	LoginVerify bool     `json:"login_verify"`
	RegPhoneSMS bool     `json:"reg_phone_sms"`
	RegEmailSMS bool     `json:"reg_email_sms"`
	RegNum      int      `json:"reg_num"`
	Strict      bool     `json:"strict_rate_limit"`
	FilterWords []string `json:"filter_words"`
	White       []string `json:"email_white_hosts"`
	Black       []string `json:"email_black_hosts"`
}

func memberSettings(ctx context.Context, db *gorm.DB) (memberConfig, error) {
	config := memberConfig{Status: true, RegOpen: true, RegStatus: true, RegNum: 1, FilterWords: []string{"admin", "cao", "sex", "xxx"}}
	var rows []struct{ Name, Value string }
	err := db.WithContext(ctx).Table("config").Select("name,value").Where("scope='user' AND name IN ?", []string{"status", "reg_open", "reg_status", "reg_verify", "login_verify", "reg_phone_sms", "reg_email_sms", "reg_num", "strict_rate_limit", "filter_words", "email_white_hosts", "email_black_hosts"}).Find(&rows).Error
	if err != nil {
		return memberConfig{}, err
	}
	raw := map[string]json.RawMessage{}
	for _, row := range rows {
		raw[row.Name] = json.RawMessage(row.Value)
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return memberConfig{}, err
	}
	err = json.Unmarshal(encoded, &config)
	return config, err
}

type pageCredentials struct {
	memberSession
	captcha *captcha.Service
}

func (credentials pageCredentials) Login(ctx context.Context, name, password, ip string, id, code *string) (auth.LoginOut, error) {
	settings, err := memberSettings(ctx, credentials.db)
	if err != nil {
		return auth.LoginOut{}, err
	}
	if !settings.Status {
		return auth.LoginOut{}, auth.ErrInvalidCredentials
	}
	service := auth.New(auth.NewGormStore(credentials.db), auth.NewTokenStoreAdapter(credentials.tokens), func() auth.Config { return auth.Config{LoginVerify: settings.LoginVerify} }, auth.Deps{Captcha: captchaCheck{ctx, credentials.captcha}})
	return service.Login(ctx, name, password, ip, id, code)
}
func (credentials pageCredentials) Register(ctx context.Context, request registration.Request) (*registration.Result, error) {
	settings, err := memberSettings(ctx, credentials.db)
	if err != nil {
		return nil, err
	}
	config := registration.Config{Status: settings.Status, RegOpen: settings.RegOpen, RegStatus: settings.RegStatus, RegVerify: settings.RegVerify, RegPhoneSms: settings.RegPhoneSMS, RegEmailSms: settings.RegEmailSMS, RegNum: settings.RegNum, FilterWords: settings.FilterWords, EmailWhiteHosts: settings.White, EmailBlackHosts: settings.Black}
	var result *registration.Result
	err = credentials.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		hasher := &registrationHash{}
		service := registration.New(registration.NewGormStore(tx), func() registration.Config { return config }, registration.Deps{Captcha: captchaCheck{ctx, credentials.captcha}, Hasher: hasher})
		var failure error
		result, failure = service.Register(ctx, request)
		if failure != nil {
			return failure
		}
		if hasher.err != nil {
			return hasher.err
		}
		if result == nil {
			return errors.New("registration returned no member")
		}
		return tx.Exec("INSERT INTO user_group_map(user_id,group_id,sort) VALUES(?,2,0)", result.UserID).Error
	})
	return result, err
}
func mountMemberAuth(group *gin.RouterGroup, db *gorm.DB, service *auth.Service) {
	session := memberSession{db, service, tokens.NewValkeyStoreFromRedis(global.GVA_REDIS, "")}
	mountOAuth(group, session)
	challenge := actorwire.NewShowCaptchaService(global.GVA_REDIS, "", nil)
	credentials := pageCredentials{session, challenge}
	limiter := authlimit.New(authlimit.ValkeyCounter{Client: global.GVA_REDIS})
	api := authapi.NewApi(authapi.Deps{Register: credentials, Login: credentials, Logout: service, Issuer: session, Limiter: limiter, LoginCfg: func() authapi.LoginConfig {
		settings, err := memberSettings(context.Background(), db)
		return authapi.LoginConfig{StrictRateLimit: err != nil || settings.Strict}
	}, Tokens: session, Me: session, Summary: profileedit.New(nil, session, session), Check: session, Captcha: challenge, IP: func(request *gin.Context) string { return request.RemoteIP() }})
	authapi.InitRouter(group.Group("", func(request *gin.Context) { request.Header("Cache-Control", "no-store"); request.Next() }), api)
}
