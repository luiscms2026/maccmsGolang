// Package checkinpage implements the CHECKIN01 member sign-in read service:
// the authenticated sign-in status (today/serial days/signed dates/milestones)
// for the /user/checkin member-center page. It reuses the D18 points/sign
// service; the actual sign-in write (POST) is the API-side SignInService, not
// the SSR page. The page is private (NoStore).
package checkinpage

import (
	"context"
	"errors"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/sign"
)

const (
	CodeUnauthorized = "unauthenticated"
	CodeNotFound     = "not_found"
)

var (
	ErrUnauthorized = errors.New("checkinpage: unauthenticated")
	ErrNotFound     = errors.New("checkinpage: not_found")
)

func Code(err error) string {
	switch {
	case errors.Is(err, ErrUnauthorized):
		return CodeUnauthorized
	case errors.Is(err, ErrNotFound):
		return CodeNotFound
	default:
		return ""
	}
}

type Identity struct {
	UserID        int64
	Authenticated bool
}

var Guest = Identity{}

type Config struct {
	SiteName    string
	DefaultLang string
}

type MilestoneView struct {
	ID        int64  `json:"id"`
	Name      string `json:"name"`
	Days      int    `json:"days"`
	Points    int64  `json:"points"`
	Achieved  bool   `json:"achieved"`
	Claimed   bool   `json:"claimed"`
	Claimable bool   `json:"claimable"`
}

type CheckinData struct {
	SiteName      string          `json:"site_name,omitempty"`
	Lang          string          `json:"lang,omitempty"`
	Authenticated bool            `json:"authenticated"`
	SignedToday   bool            `json:"signed_today"`
	SerialDays    int             `json:"serial_days"`
	SignedDates   []string        `json:"signed_dates,omitempty"`
	Milestones    []MilestoneView `json:"milestones,omitempty"`
}

type Service struct {
	sign *sign.Service
	cfg  Config
}

func New(signSvc *sign.Service, cfg Config) *Service { return &Service{sign: signSvc, cfg: cfg} }

func (s *Service) Status(ctx context.Context, lang string, identity Identity) (CheckinData, error) {
	if err := s.requireLang(lang); err != nil {
		return CheckinData{}, err
	}
	if identity.UserID <= 0 || !identity.Authenticated {
		return CheckinData{SiteName: s.cfg.SiteName, Lang: lang, Authenticated: false}, ErrUnauthorized
	}
	if s.sign == nil {
		return CheckinData{}, ErrNotFound
	}
	info, err := s.sign.Info(ctx, identity.UserID)
	if err != nil {
		return CheckinData{}, err
	}
	milestones := make([]MilestoneView, 0, len(info.Milestones))
	for _, m := range info.Milestones {
		milestones = append(milestones, MilestoneView{ID: m.ID, Name: m.Name, Days: m.Days, Points: m.Points, Achieved: m.Achieved, Claimed: m.Claimed, Claimable: m.Claimable})
	}
	return CheckinData{
		SiteName: s.cfg.SiteName, Lang: lang, Authenticated: true,
		SignedToday: info.SignedToday, SerialDays: info.SerialDays, SignedDates: info.SignedDates, Milestones: milestones,
	}, nil
}

func (s *Service) requireLang(lang string) error {
	if lang == "" {
		lang = s.cfg.DefaultLang
		if lang == "" {
			lang = "zh-Hans"
		}
	}
	return nil
}
