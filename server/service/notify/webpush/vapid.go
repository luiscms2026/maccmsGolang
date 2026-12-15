package webpush

import (
	"context"
	"strings"
)

// VapidPublicView is the ONLY shape the anonymous GET /api/push/vapid may
// return. It has exactly two fields — enabled and vapid_public — mirroring v11
// LegacyUserService::vapidPublicPayload (array{enabled: int, vapid_public:
// string}). The VAPID private key and vapid_subject have no field here, so no
// serializer (JSON, template, log, ...) can ever surface them from this type.
type VapidPublicView struct {
	// Enabled is true when Web Push is ready (switch on AND public key present),
	// false otherwise. The adapter maps it to v11's 1/0.
	Enabled bool
	// VapidPublic is the public key when ready, "" otherwise.
	VapidPublic string
}

// VapidSource supplies only the public VAPID configuration fields. The
// interface is deliberately narrow: the enabled switch and the public key are
// reachable, but the private key and vapid_subject are absent from this
// boundary by construction — they cannot leak into the response even by
// accident. The integrator implements it over config.webpush; tests use a
// synthetic source.
type VapidSource interface {
	// PublicConfig returns the webpush enabled switch and the VAPID public key.
	PublicConfig(ctx context.Context) (enabled bool, publicKey string, err error)
}

// Vapid implements the anonymous public-key endpoint (GET /api/push/vapid).
type Vapid struct {
	src VapidSource
}

// NewVapid returns a Vapid backed by src.
func NewVapid(src VapidSource) *Vapid {
	return &Vapid{src: src}
}

// Public returns the GET /api/push/vapid payload. It mirrors v11
// PushReadiness::isReady + LegacyUserService::vapidPublicPayload: enabled is
// true only when the webpush switch is on AND the public key is non-empty
// (after trimming); when not ready, enabled is false and vapid_public is "".
// The private key and vapid_subject are never read (they are not part of
// VapidSource) and never returned (they are not part of VapidPublicView).
func (v *Vapid) Public(ctx context.Context) (VapidPublicView, error) {
	enabled, pub, err := v.src.PublicConfig(ctx)
	if err != nil {
		return VapidPublicView{}, err
	}
	if !enabled || strings.TrimSpace(pub) == "" {
		return VapidPublicView{}, nil
	}
	return VapidPublicView{Enabled: true, VapidPublic: pub}, nil
}
