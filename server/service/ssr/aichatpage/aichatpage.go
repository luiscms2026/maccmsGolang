// Package aichatpage implements the AICHAT01 AI-chat page read service: the
// AI chat landing page (/ai-chat) data — the site/lang envelope and the
// ai_chat front-end config (api/captcha/verify/login/search URLs + max_chars).
// No DB query; the chat API itself is D14 (server/service/ai/*).
package aichatpage

import (
	"context"
	"errors"
)

const (
	CodeNotFound = "not_found"
)

var ErrNotFound = errors.New("aichatpage: not_found")

func Code(err error) string {
	if errors.Is(err, ErrNotFound) {
		return CodeNotFound
	}
	return ""
}

type Config struct {
	SiteName     string
	DefaultLang  string
	EnabledLangs []string
	MaxChars     int
}

func (c Config) defaultLang() string {
	if c.DefaultLang == "" {
		return "zh-Hans"
	}
	return c.DefaultLang
}
func (c Config) maxChars() int {
	if c.MaxChars <= 0 {
		return 8000
	}
	return c.MaxChars
}

type AiChatConfig struct {
	ApiURL     string `json:"api_url"`
	CaptchaURL string `json:"captcha_url"`
	VerifyURL  string `json:"verify_url"`
	LoginURL   string `json:"login_url"`
	SearchURL  string `json:"search_url"`
	MaxChars   int    `json:"max_chars"`
}

type AiChatData struct {
	SiteName   string        `json:"site_name,omitempty"`
	Lang       string        `json:"lang,omitempty"`
	AiChat     *AiChatConfig `json:"ai_chat,omitempty"`
	Alternates []AiAlternate `json:"alternates,omitempty"`
}

type AiAlternate struct {
	Lang string `json:"lang"`
	Href string `json:"href"`
}

type Service struct {
	cfg Config
}

func New(cfg Config) *Service { return &Service{cfg: cfg} }

func (s *Service) Page(ctx context.Context, lang string) (AiChatData, error) {
	if err := s.requireLang(lang); err != nil {
		return AiChatData{}, err
	}
	searchURL := "/search"
	if lang != s.cfg.defaultLang() {
		searchURL = "/" + lang + "/search"
	}
	alts := make([]AiAlternate, 0, len(s.cfg.EnabledLangs))
	for _, alt := range s.cfg.EnabledLangs {
		href := "/ai-chat"
		if alt != s.cfg.defaultLang() {
			href = "/" + alt + "/ai-chat"
		}
		alts = append(alts, AiAlternate{Lang: alt, Href: href})
	}
	return AiChatData{
		SiteName: s.cfg.SiteName, Lang: lang,
		AiChat: &AiChatConfig{
			ApiURL: "/api/ai/chat", CaptchaURL: "/api/captcha", VerifyURL: "/api/verify/check",
			LoginURL: "/user/login", SearchURL: searchURL, MaxChars: s.cfg.maxChars(),
		},
		Alternates: alts,
	}, nil
}

func (s *Service) requireLang(lang string) error {
	if lang == "" {
		lang = s.cfg.defaultLang()
	}
	for _, l := range s.cfg.EnabledLangs {
		if l == lang {
			return nil
		}
	}
	if len(s.cfg.EnabledLangs) == 0 {
		return nil
	}
	return ErrNotFound
}
