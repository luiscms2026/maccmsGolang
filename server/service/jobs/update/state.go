package update

import (
	"context"
	"time"
)

// Site update state (协议 §10.2, issue #1732). All state lives in shared MySQL
// (multi-node reads the same row); nothing is written to a node-local disk.
// Each channel has one row: highest_sequence guards replay, trust_issued_at
// records the highest seen trust root, auto_install_security is the site install
// authorization.
type StateService struct {
	store Store
	audit *AuditService
	now   func() time.Time
}

// NewStateService returns a StateService over store.
func NewStateService(store Store, audit *AuditService) *StateService {
	return &StateService{store: store, audit: audit, now: time.Now}
}

func (s *StateService) clock() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

// Get returns the state row for channel, creating it (v11 defaults) if missing.
func (s *StateService) Get(ctx context.Context, channel string) (State, error) {
	return s.store.GetState(ctx, channel)
}

// Save writes the non-nil fields of patch onto channel's row.
func (s *StateService) Save(ctx context.Context, channel string, patch StatePatch) error {
	return s.store.SaveState(ctx, channel, patch)
}

// RecordManifest persists a verified manifest into the channel's state (v11
// UpdateStateService::recordManifest).
func (s *StateService) RecordManifest(ctx context.Context, m *VerifiedManifest, checkedAt time.Time) error {
	state, err := s.store.GetState(ctx, m.Channel)
	if err != nil {
		return err
	}
	highest := m.Sequence
	if state.HighestSequence > highest {
		highest = state.HighestSequence
	}
	published := m.PublishedAt
	expires := m.ExpiresAt
	manifestSHA := m.ManifestSHA256
	stateName := "available"
	clearErr := ""
	return s.store.SaveState(ctx, m.Channel, StatePatch{
		HighestSequence:   &highest,
		LatestVersion:     strPtr(m.Version),
		LatestSeverity:    strPtr(m.Severity),
		LatestPublishedAt: &published,
		LatestExpiresAt:   &expires,
		ManifestSHA256:    &manifestSHA,
		State:             &stateName,
		LastCheckedAt:     &checkedAt,
		LastError:         &clearErr,
	})
}

// RecordTrust records a trust root's issued_at / document sha into every
// channel whose recorded issued_at is not newer (v11
// UpdateStateService::recordTrust).
func (s *StateService) RecordTrust(ctx context.Context, root TrustRoot) error {
	for _, ch := range []string{channelStable, channelSecurity} {
		state, err := s.store.GetState(ctx, ch)
		if err != nil {
			return err
		}
		if state.TrustIssuedAt.IsZero() || !root.IssuedAt.Before(state.TrustIssuedAt) {
			issued := root.IssuedAt
			docSHA := root.DocumentSHA256
			if err := s.store.SaveState(ctx, ch, StatePatch{
				TrustDocSHA256: &docSHA,
				TrustIssuedAt:  &issued,
			}); err != nil {
				return err
			}
		}
	}
	return nil
}

// TrustIssuedAt returns the channel's recorded trust-root issued_at, or nil
// when none is recorded.
func (s *StateService) TrustIssuedAt(ctx context.Context, channel string) (*time.Time, error) {
	state, err := s.store.GetState(ctx, channel)
	if err != nil {
		return nil, err
	}
	if state.TrustIssuedAt.IsZero() {
		return nil, nil
	}
	t := state.TrustIssuedAt
	return &t, nil
}

// PolicyEnabled reports whether any channel has auto-install enabled (v11
// UpdateStateService::policyEnabled).
func (s *StateService) PolicyEnabled(ctx context.Context) (bool, error) {
	for _, ch := range []string{channelStable, channelSecurity} {
		state, err := s.store.GetState(ctx, ch)
		if err != nil {
			return false, err
		}
		if state.AutoInstallSecurity {
			return true, nil
		}
	}
	return false, nil
}

// SetPolicy writes the site auto-install authorization to both channels and
// audits the change (v11 UpdateStateService::setPolicy).
func (s *StateService) SetPolicy(ctx context.Context, enabled bool, actor string) error {
	for _, ch := range []string{channelStable, channelSecurity} {
		if err := s.store.SaveState(ctx, ch, StatePatch{AutoInstallSecurity: &enabled}); err != nil {
			return err
		}
	}
	return s.audit.Record(ctx, "update.policy.change", actor, "success", "", "", "", "")
}

// strPtr returns a pointer to s.
func strPtr(s string) *string { return &s }
