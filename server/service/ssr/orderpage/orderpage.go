// Package orderpage implements the ORDER01 member-order read service: the
// authenticated member's order list and order detail (masked) for the
// /user/orders and /user/order_info member-center pages. It reuses the D09
// trade/order GormStore; payment is config-only (A02, no real payment). The
// page is private (NoStore).
package orderpage

import (
	"context"
	"errors"
	"time"

	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/order"
	"gorm.io/gorm"
)

const (
	CodeUnauthorized = "unauthenticated"
	CodeNotFound     = "not_found"
)

var (
	ErrUnauthorized = errors.New("orderpage: unauthenticated")
	ErrNotFound     = errors.New("orderpage: not_found")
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

type OrderView struct {
	ID        int64  `json:"id"`
	Code      string `json:"code"`
	Status    int    `json:"status"`
	Price     string `json:"price"`
	Points    int64  `json:"points"`
	PayType   string `json:"pay_type,omitempty"`
	CreatedAt string `json:"created_at,omitempty"`
}

type OrderData struct {
	SiteName      string      `json:"site_name,omitempty"`
	Lang          string      `json:"lang,omitempty"`
	Authenticated bool        `json:"authenticated"`
	Items         []OrderView `json:"items,omitempty"`
	Order         *OrderView  `json:"order,omitempty"`
}

type Service struct {
	db    *gorm.DB
	store *order.GormStore
	cfg   Config
}

func New(db *gorm.DB, cfg Config) *Service {
	return &Service{db: db, store: order.NewGormStore(db), cfg: cfg}
}

func (s *Service) List(ctx context.Context, lang string, identity Identity) (OrderData, error) {
	if err := s.requireLang(lang); err != nil {
		return OrderData{}, err
	}
	if identity.UserID <= 0 || !identity.Authenticated {
		return OrderData{SiteName: s.cfg.SiteName, Lang: lang, Authenticated: false}, ErrUnauthorized
	}
	var rows []struct {
		ID        int64     `gorm:"column:id"`
		Code      string    `gorm:"column:code"`
		Status    int8      `gorm:"column:status"`
		Price     string    `gorm:"column:price"`
		Points    int64     `gorm:"column:points"`
		PayType   string    `gorm:"column:pay_type"`
		CreatedAt time.Time `gorm:"column:created_at"`
	}
	if err := s.db.WithContext(ctx).Table("payment_order").
		Select("id", "code", "status", "price", "points", "pay_type", "created_at").
		Where("user_id = ?", identity.UserID).
		Order("id DESC").Limit(100).Find(&rows).Error; err != nil {
		return OrderData{}, err
	}
	items := make([]OrderView, 0, len(rows))
	for _, r := range rows {
		items = append(items, OrderView{ID: r.ID, Code: r.Code, Status: int(r.Status), Price: r.Price, Points: r.Points, PayType: r.PayType, CreatedAt: r.CreatedAt.Format("2006-01-02 15:04:05")})
	}
	return OrderData{SiteName: s.cfg.SiteName, Lang: lang, Authenticated: true, Items: items}, nil
}

func (s *Service) Detail(ctx context.Context, lang, code string, identity Identity) (OrderData, error) {
	if err := s.requireLang(lang); err != nil {
		return OrderData{}, err
	}
	if identity.UserID <= 0 || !identity.Authenticated {
		return OrderData{SiteName: s.cfg.SiteName, Lang: lang, Authenticated: false}, ErrUnauthorized
	}
	o, found, err := s.store.FindByCode(ctx, code, identity.UserID)
	if err != nil {
		return OrderData{}, err
	}
	if !found {
		return OrderData{}, ErrNotFound
	}
	return OrderData{SiteName: s.cfg.SiteName, Lang: lang, Authenticated: true, Order: &OrderView{ID: o.ID, Code: o.Code, Status: int(o.Status), Price: o.Price, Points: o.Points, PayType: o.PayType, CreatedAt: o.CreatedAt.Format("2006-01-02 15:04:05")}}, nil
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
