// Package payconfig implements the D09 pay-config slice: the frontend
// whitelist `PublicConfig` (GET /api/trade/pay-config) plus the admin-masked
// read/update path, both built on the D01 `settings` package's `pay` scope
// (settings.PayScope(): 40 fields, 8 sensitive).
//
// A02 red line: this package only reads, validates and persists the
// `config.pay` scope. It never touches payment_order.status, never constructs
// a payment driver, never calls out to a gateway and never credits or debits a
// ledger. The public config is a strict whitelist — it serialises only
// enabled/is_login/user_points/min/scale/pay_types/card and can never carry a
// secret, merchant number, app id or gateway URL (v11
// PayConfigService::get(), app/common/service/trade/PayConfigService.php:49-80).
package payconfig

import (
	"context"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/cmsadmin/settings"
)

// PayScopeName is the config scope owned by this slice.
const PayScopeName = "pay"

// PointsProvider returns a user's available points for the frontend
// `user_points` field (v11 `$user->points`). The payconfig slice only reads the
// balance; it never mutates points (the 18 domain owns the ledger). A nil
// provider yields 0, matching the guest case.
type PointsProvider func(ctx context.Context, userID uint64) (int64, error)

// Service is the D09 PayConfigService. It wraps the D01 settings service for
// the `pay` scope and adds the frontend whitelist view.
type Service struct {
	settings *settings.Service
	points   PointsProvider
}

// New builds a PayConfigService over store, owning the `pay` scope defined by
// settings.PayScope(). points may be nil, in which case the frontend
// user_points field always reads 0.
func New(store settings.Store, points PointsProvider) *Service {
	if points == nil {
		points = func(context.Context, uint64) (int64, error) { return 0, nil }
	}
	return &Service{
		settings: settings.New(settings.NewDefinition(settings.PayScope()), store),
		points:   points,
	}
}

// Get returns the real (unmasked) pay scope values with defaults applied.
// Internal-only: never surface to the admin or the frontend.
func (s *Service) Get(ctx context.Context) (map[string]any, error) {
	return s.settings.Get(ctx, PayScopeName)
}

// GetForAdmin returns the admin-masked view: the 8 sensitive fields read back
// as the fixed placeholder settings.SecretMask ("********"); an unconfigured
// secret stays the empty string. Non-secret fields are returned unchanged.
func (s *Service) GetForAdmin(ctx context.Context) (map[string]any, error) {
	return s.settings.GetForAdmin(ctx, PayScopeName)
}

// Update applies a partial patch to the pay scope. A sensitive field submitted
// with settings.SecretMask or the empty string is treated as "unchanged" and
// never overwrites the stored value; unknown keys are rejected before anything
// is written. It returns the admin-masked view of the updated scope and has no
// side effect outside the config store — it never touches payment_order.status
// and never constructs a payment driver (A02).
func (s *Service) Update(ctx context.Context, patch map[string]any) (map[string]any, error) {
	return s.settings.Update(ctx, PayScopeName, patch)
}

// PublicConfig returns the frontend whitelist served by GET /api/trade/pay-config.
// It reads the real pay scope (internal-only) to derive the channel list and
// card link, then serialises a strict whitelist that can never leak a secret,
// merchant number, app id or gateway URL.
func (s *Service) PublicConfig(ctx context.Context, userID *uint) (*PublicPayConfig, error) {
	cfg, err := s.Get(ctx)
	if err != nil {
		return nil, err
	}

	var pts int64
	if userID != nil {
		if pts, err = s.points(ctx, uint64(*userID)); err != nil {
			return nil, err
		}
	}

	cardURL := strings.TrimSpace(strValue(cfg["card_url"]))

	return &PublicPayConfig{
		Enabled:    boolValue(cfg["enabled"], true),
		IsLogin:    userID != nil,
		UserPoints: pts,
		Min:        minNumber(cfg["min"]),
		Scale:      intValue(cfg["scale"], 1),
		PayTypes:   payTypes(cfg),
		Card: CardInfo{
			Enabled: cardURL != "",
			URL:     cardURL,
		},
	}, nil
}

// PublicPayConfig is the whitelist returned by PublicConfig. The top-level
// field set is fixed; adding a field that carries a secret, merchant number,
// app id or gateway value violates the A02 whitelist and must not happen.
type PublicPayConfig struct {
	Enabled    bool      `json:"enabled"`
	IsLogin    bool      `json:"is_login"`
	UserPoints int64     `json:"user_points"`
	Min        float64   `json:"min"`
	Scale      int64     `json:"scale"`
	PayTypes   []PayType `json:"pay_types"`
	Card       CardInfo  `json:"card"`
}

// PayType is one ready channel in the public config. It carries display info
// only — no secret, merchant number, app id or gateway URL.
type PayType struct {
	Code     string       `json:"code"`
	Name     string       `json:"name"`
	Icon     string       `json:"icon"`
	SubTypes []PaySubType `json:"sub_types,omitempty"`
}

// PaySubType is one sub-channel entry (codepay/zhapay/jeepay). Value is the
// gateway sub-channel code, Label the display name, LabelKey the language-pack
// key when the operator configured `code=lang_key` (empty otherwise).
type PaySubType struct {
	Value    string `json:"value"`
	Label    string `json:"label"`
	LabelKey string `json:"label_key"`
}

// CardInfo is the external card-purchase link slice (config.pay.card_url).
type CardInfo struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
}

// boolValue extracts a bool from a settings value, falling back to def.
func boolValue(v any, def bool) bool {
	if b, ok := v.(bool); ok {
		return b
	}
	return def
}

// intValue extracts an int64 from a settings value (int/int32/int64/float64),
// falling back to def.
func intValue(v any, def int64) int64 {
	switch n := v.(type) {
	case int:
		return int64(n)
	case int32:
		return int64(n)
	case int64:
		return n
	case float64:
		return int64(n)
	default:
		return def
	}
}

// strValue extracts a string from a settings value, falling back to "".
func strValue(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// minNumber returns the `min` value as a JSON number, mirroring v11
// YuanAmount::normalize (int for whole yuan, float otherwise). settings stores
// `min` as a non-negative decimal with at most two places, so the stored
// float64 already matches the normalised v11 form when marshalled to JSON
// (10.0 -> 10, 10.5 -> 10.5).
func minNumber(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	default:
		return 0
	}
}
