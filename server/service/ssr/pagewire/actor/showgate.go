package actor

import (
	"context"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/member/captcha"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/actorpage"
	"github.com/redis/go-redis/v9"
)

// showGate is the production actorpage.ShowGate adapter: the v11 content-list
// verification wall (ContentListGateService::assertAccessible +
// VerifyChallengeService::check for the `show` domain).
//
//   - content_list.enabled == false -> ErrContentListDisabled (403);
//   - content_list.verify == false  -> allowed (the wall is on but token-less);
//   - otherwise the `show` pass token must verify (captcha.Service.Check);
//     a missing/expired token or a Valkey outage both mean "not verified",
//     mapped to ErrVerificationRequired (fail-closed).
type showGate struct {
	captcha *captcha.Service
	enabled bool
	verify  bool
}

// NewShowGate builds the production ShowGate. A nil captcha service with
// verify on makes every filtered request ErrVerificationRequired (fail-closed).
func NewShowGate(service *captcha.Service, cfg Config) actorpage.ShowGate {
	return &showGate{captcha: service, enabled: cfg.ContentListEnabled, verify: cfg.ContentListVerify}
}

// CheckShow implements actorpage.ShowGate.
func (g *showGate) CheckShow(ctx context.Context, token string) error {
	if !g.enabled {
		return actorpage.ErrContentListDisabled
	}
	if !g.verify {
		return nil
	}
	if g.captcha != nil && g.captcha.Check(ctx, captcha.TypeShow, token) {
		return nil
	}
	return actorpage.ErrVerificationRequired
}

// captchaStore adapts a go-redis client to captcha.Store (the Valkey GET/GETDEL/
// SET boundary the member/captcha service needs). It prepends the
// project/environment/site prefix to every key, matching the search/guard and
// tokens Valkey adapters' convention.
type captchaStore struct {
	client redis.UniversalClient
	prefix string
}

// NewCaptchaStore returns a captcha.Store over client. prefix is the physical
// key namespace (may be empty).
func NewCaptchaStore(client redis.UniversalClient, prefix string) captcha.Store {
	return &captchaStore{client: client, prefix: prefix}
}

func (s *captchaStore) Set(ctx context.Context, key, value string, ttl time.Duration) error {
	return s.client.Set(ctx, s.prefix+key, value, ttl).Err()
}

func (s *captchaStore) GetDel(ctx context.Context, key string) (string, bool, error) {
	v, err := s.client.GetDel(ctx, s.prefix+key).Result()
	if err == redis.Nil {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

func (s *captchaStore) Get(ctx context.Context, key string) (string, bool, error) {
	v, err := s.client.Get(ctx, s.prefix+key).Result()
	if err == redis.Nil {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

// NewShowCaptchaService wires the production captcha service over a go-redis
// client with the given prefix and a config provider (nil -> factory defaults).
func NewShowCaptchaService(client redis.UniversalClient, prefix string, config captcha.ConfigProvider) *captcha.Service {
	return captcha.New(NewCaptchaStore(client, prefix), config)
}
