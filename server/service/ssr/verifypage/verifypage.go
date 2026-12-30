// Package verifypage implements the VERIFY01 verification-wall page read
// service: the public/verify wall page data (verify type + cookie prefix) for
// the search/show/ai_chat verification gates. The captcha image endpoint
// (/verify) is a PNG served directly by member/captcha (non-HTML), not this
// slice.
//
// NOTE: the wall page is a simple page (no DB data) — it only carries the site
// envelope, lang and the verify type/cookie the frontend script posts the
// captcha against.
package verifypage

import (
	"context"
	"errors"
)

const (
	CodeNotFound = "not_found"
)

var ErrNotFound = errors.New("verifypage: not_found")

func Code(err error) string {
	if errors.Is(err, ErrNotFound) {
		return CodeNotFound
	}
	return ""
}

// CookiePrefix mirrors v11 VerifyWall::COOKIE_PREFIX.
const CookiePrefix = "mac_verify_"

type Config struct {
	SiteName     string
	DefaultLang  string
	EnabledLangs []string
}

func (c Config) defaultLang() string {
	if c.DefaultLang == "" {
		return "zh-Hans"
	}
	return c.DefaultLang
}

type VerifyData struct {
	SiteName string `json:"site_name,omitempty"`
	Lang     string `json:"lang,omitempty"`
	Type     string `json:"type,omitempty"`
	Cookie   string `json:"cookie,omitempty"`
}

type Service struct {
	cfg Config
}

func New(cfg Config) *Service { return &Service{cfg: cfg} }

// Page returns the wall page data for a verify type. The type is one of
// search/show/ai_chat; an empty/unknown type falls back to "show" is NOT done
// here — an unknown type is ErrNotFound (fail-closed).
func (s *Service) Page(ctx context.Context, lang, typ string) (VerifyData, error) {
	if err := s.requireLang(lang); err != nil {
		return VerifyData{}, err
	}
	switch typ {
	case "search", "show", "ai_chat":
	default:
		return VerifyData{}, ErrNotFound
	}
	return VerifyData{SiteName: s.cfg.SiteName, Lang: lang, Type: typ, Cookie: CookiePrefix + typ}, nil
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
