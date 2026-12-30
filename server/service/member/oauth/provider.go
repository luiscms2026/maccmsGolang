package oauth

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type providerEndpoints struct{ authorize, token, profile, scope string }

var providerURLs = map[string]providerEndpoints{
	ProviderGithub: {"https://github.com/login/oauth/authorize", "https://github.com/login/oauth/access_token", "https://api.github.com/user", "read:user user:email"},
	ProviderGitee:  {"https://gitee.com/oauth/authorize", "https://gitee.com/oauth/token", "https://gitee.com/api/v5/user", ""},
	ProviderQQ:     {"https://graph.qq.com/oauth2.0/authorize", "https://graph.qq.com/oauth2.0/token", "https://graph.qq.com/user/get_user_info", "get_user_info"},
	ProviderWeixin: {"https://open.weixin.qq.com/connect/qrconnect", "https://api.weixin.qq.com/sns/oauth2/access_token", "https://api.weixin.qq.com/sns/userinfo", "snsapi_login"},
}

type providerDriver struct {
	providerEndpoints
	provider, clientID, secret string
	client                     *http.Client
}

func Drivers(config ConfigProvider, transport http.RoundTripper) DriverFactory {
	client := &http.Client{Transport: transport, Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return func(provider string) (Driver, error) {
		settings := config()
		endpoints, known := providerURLs[provider]
		if !known || !settings.available(provider) {
			return nil, ErrProviderUnsupported
		}
		id, secret, _ := settings.credentials(provider)
		return providerDriver{endpoints, provider, id, secret, client}, nil
	}
}
func (driver providerDriver) BuildAuthorizeURL(state, callback string) string {
	values := url.Values{"redirect_uri": {callback}, "state": {state}, "response_type": {"code"}}
	if driver.scope != "" {
		values.Set("scope", driver.scope)
	}
	if driver.provider == ProviderWeixin {
		values.Set("appid", driver.clientID)
		return driver.authorize + "?" + values.Encode() + "#wechat_redirect"
	}
	values.Set("client_id", driver.clientID)
	return driver.authorize + "?" + values.Encode()
}
func (driver providerDriver) request(ctx context.Context, endpoint string, form url.Values, bearer string, output any) error {
	method := http.MethodGet
	var body io.Reader
	if form != nil {
		method = http.MethodPost
		body = strings.NewReader(form.Encode())
	}
	request, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return ErrExchangeFailed
	}
	request.Header.Set("Accept", "application/json")
	if form != nil {
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if bearer != "" {
		request.Header.Set("Authorization", "Bearer "+bearer)
	}
	response, err := driver.client.Do(request)
	if err != nil {
		return ErrExchangeFailed
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return ErrExchangeFailed
	}
	payload, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil || len(payload) >= 1<<20 {
		return ErrExchangeFailed
	}
	if err := json.Unmarshal(payload, output); err != nil {
		return ErrExchangeFailed
	}
	return nil
}
func (driver providerDriver) FetchProfile(ctx context.Context, code, callback string) (Profile, error) {
	values := url.Values{"client_id": {driver.clientID}, "client_secret": {driver.secret}, "code": {code}, "redirect_uri": {callback}, "grant_type": {"authorization_code"}}
	endpoint := driver.token
	switch driver.provider {
	case ProviderQQ:
		values.Set("fmt", "json")
		endpoint += "?" + values.Encode()
		values = nil
	case ProviderWeixin:
		params := url.Values{"appid": {driver.clientID}, "secret": {driver.secret}, "code": {code}, "grant_type": {"authorization_code"}}
		endpoint += "?" + params.Encode()
		values = nil
	}
	var token struct {
		Access string `json:"access_token"`
		OpenID string `json:"openid"`
	}
	if err := driver.request(ctx, endpoint, values, "", &token); err != nil || token.Access == "" {
		return Profile{}, ErrExchangeFailed
	}
	profileURL := driver.profile
	bearer := ""
	params := url.Values{"access_token": {token.Access}}
	switch driver.provider {
	case ProviderGithub:
		bearer = token.Access
	case ProviderGitee:
		profileURL += "?" + params.Encode()
	case ProviderQQ:
		var identity struct {
			OpenID   string `json:"openid"`
			ClientID string `json:"client_id"`
		}
		if err := driver.request(ctx, "https://graph.qq.com/oauth2.0/me?fmt=json&"+params.Encode(), nil, "", &identity); err != nil || identity.OpenID == "" || identity.ClientID != driver.clientID {
			return Profile{}, ErrExchangeFailed
		}
		token.OpenID = identity.OpenID
		params.Set("openid", token.OpenID)
		params.Set("oauth_consumer_key", driver.clientID)
		profileURL += "?" + params.Encode()
	case ProviderWeixin:
		if token.OpenID == "" {
			return Profile{}, ErrExchangeFailed
		}
		params.Set("openid", token.OpenID)
		profileURL += "?" + params.Encode()
	}
	var user struct {
		ID                           json.Number
		Name, Login, Nickname, Email string
		Ret, Errcode                 int
	}
	if err := driver.request(ctx, profileURL, nil, bearer, &user); err != nil || user.Ret != 0 || user.Errcode != 0 {
		return Profile{}, ErrExchangeFailed
	}
	profile := Profile{OpenID: token.OpenID, Nickname: user.Nickname}
	if driver.provider == ProviderGithub || driver.provider == ProviderGitee {
		profile.OpenID = user.ID.String()
		profile.Nickname = user.Name
		if profile.Nickname == "" {
			profile.Nickname = user.Login
		}
		profile.Email = user.Email
		if driver.provider == ProviderGithub && profile.Email == "" {
			var addresses []struct {
				Email             string
				Primary, Verified bool
			}
			if err := driver.request(ctx, "https://api.github.com/user/emails", nil, bearer, &addresses); err == nil {
				for _, address := range addresses {
					if address.Primary && address.Verified {
						profile.Email = address.Email
						break
					}
				}
			}
		}
	}
	if profile.OpenID == "" || len(profile.OpenID) > 128 {
		return Profile{}, ErrExchangeFailed
	}
	return profile, nil
}
