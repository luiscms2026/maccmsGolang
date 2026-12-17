package aicontent

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/suggestion"
)

// ConfigProvider returns the resolved `plugin.aicontent` scope, read fresh per
// request. A nil provider yields the fail-closed DefaultConfig (disabled).
type ConfigProvider func() Config

// Repository is the persistence boundary the plugin reads: the current vod's
// descriptive fields and its tag names. A GORM adapter implements it in
// production (vod + content_tag join); MemoryRepo backs tests. TagNames is the
// v11 ContentTaxonomyReader::tagNames(MeiliMid::VOD, id) query — an empty
// slice means "no tags", which counts the tag field as missing.
type Repository interface {
	// FindVod returns the current vod row's descriptive fields (before the
	// save). found=false means the id no longer exists, in which case the
	// Handle is a no-op.
	FindVod(ctx context.Context, id int64) (Vod, bool, error)
	// TagNames returns the vod's current tag names. Only consulted for the
	// tag type.
	TagNames(ctx context.Context, id int64) ([]string, error)
}

// Enqueuer queues one pending ai_suggestion for (mid, type, rids), mirroring
// v11 AiSuggestionService::enqueue(MeiliMid::VOD, $type, [$id]). A non-nil
// error — most importantly suggestion.ErrDailyQuotaExceeded — propagates out
// of the Handle and is isolated by the dispatcher (non-blocking hook), so the
// save is never blocked. Production wires the real suggestion.Service.Enqueue.
type Enqueuer interface {
	Enqueue(ctx context.Context, mid int64, typ string, rids []int64) error
}

// Service is the aicontent decision logic. It is stateless: the config is read
// fresh per request, and all persistence/AI work goes through the injected
// capabilities.
type Service struct {
	config  ConfigProvider
	repo    Repository
	enqueue Enqueuer
}

// New returns a Service backed by the given capabilities. A nil config yields
// the fail-closed DefaultConfig; a nil repo reports every vod as missing (so
// the Handle short-circuits on FindVod==false); a nil enqueuer is a no-op that
// records nothing.
func New(config ConfigProvider, repo Repository, enqueue Enqueuer) *Service {
	if config == nil {
		config = DefaultConfig
	}
	if repo == nil {
		repo = noopRepo{}
	}
	if enqueue == nil {
		enqueue = noopEnqueuer{}
	}
	return &Service{config: config, repo: repo, enqueue: enqueue}
}

// HandleVodBeforeSave is the core of the `vod.before_save` Handle. It returns
// nil when the save is a create, the plugin config is disabled, the resolved
// type set is empty, or the vod no longer exists. For an update whose current
// row has an empty descriptive field that the incoming submit also leaves
// empty, it enqueues one pending suggestion per such field. The first enqueue
// error aborts the remaining types and propagates (v11: the AiSuggestionService
// exception travels up through handle() and is isolated by the dispatcher).
func (s *Service) HandleVodBeforeSave(ctx context.Context, payload map[string]any) error {
	id, ok := payloadID(payload)
	if !ok {
		// Create: no id yet, so there is no rid to anchor a suggestion on.
		return nil
	}

	cfg := s.config()
	if !cfg.Enabled {
		return nil
	}
	types := intersectTypes(cfg.Types)
	if len(types) == 0 {
		return nil
	}

	vod, found, err := s.repo.FindVod(ctx, id)
	if err != nil {
		return err
	}
	if !found {
		return nil
	}

	incoming := incomingData(payload)
	for _, typ := range types {
		missing, err := s.isFieldMissing(ctx, typ, incoming, vod, id)
		if err != nil {
			return err
		}
		if !missing {
			continue
		}
		if err := s.enqueue.Enqueue(ctx, midVod, typ, []int64{id}); err != nil {
			return err
		}
	}
	return nil
}

// isFieldMissing decides whether a draft field is missing: the incoming submit
// did not fill it (the key is absent, or present but empty after trim) AND the
// current row's value is empty. For the tag type the "current value" is the set
// of tag names; an explicitly submitted `tags` key — even an empty one — is an
// explicit choice and never counts as missing (v11 isFieldMissing).
func (s *Service) isFieldMissing(ctx context.Context, typ string, incoming map[string]any, vod Vod, id int64) (bool, error) {
	if typ == suggestion.TypeTag {
		if _, ok := incoming["tags"]; ok {
			return false, nil
		}
		names, err := s.repo.TagNames(ctx, id)
		if err != nil {
			return false, err
		}
		return len(names) == 0, nil
	}

	column, ok := contentColumn(typ)
	if !ok {
		// Not one of the three single-column kinds: never auto-queued here.
		return false, nil
	}
	if raw, ok := incoming[column]; ok {
		return phpTrim(asString(raw)) == "", nil
	}
	return phpTrim(vod.columnValue(column)) == "", nil
}

// intersectTypes returns the configured types filtered to the four supported
// kinds, in configured order with duplicates dropped (v11 array_intersect on
// array_map('strval', $configuredTypes) vs SUPPORTED_TYPES, then array_values).
func intersectTypes(configured []string) []string {
	seen := make(map[string]struct{}, len(configured))
	out := make([]string, 0, len(configured))
	for _, t := range configured {
		if !isSupportedType(t) {
			continue
		}
		if _, dup := seen[t]; dup {
			continue
		}
		seen[t] = struct{}{}
		out = append(out, t)
	}
	return out
}

// payloadID extracts the vod id from the payload, mirroring v11
// `$payload['id'] ?? null` + `is_int($id)`. ok=false for a create (no id, a nil
// id, or a non-integer id). The integer types match what the future
// vod.before_save firing point and the JSON-decoded payload can produce.
func payloadID(payload map[string]any) (int64, bool) {
	raw, ok := payload["id"]
	if !ok || raw == nil {
		return 0, false
	}
	switch v := raw.(type) {
	case int:
		return int64(v), true
	case int8:
		return int64(v), true
	case int16:
		return int64(v), true
	case int32:
		return int64(v), true
	case int64:
		return v, true
	case uint:
		return int64(v), true
	case uint8:
		return int64(v), true
	case uint16:
		return int64(v), true
	case uint32:
		return int64(v), true
	case uint64:
		return int64(v), true
	default:
		return 0, false
	}
}

// incomingData returns the submitted top-level fields, mirroring v11
// `is_array($payload['data'] ?? null) ? $payload['data'] : []`.
func incomingData(payload map[string]any) map[string]any {
	if m, ok := payload["data"].(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

// noopRepo is the nil-repository fallback: every vod is missing and has no
// tags. FindVod returning false makes the Handle a no-op, which is the
// conservative default until a real adapter is wired.
type noopRepo struct{}

func (noopRepo) FindVod(context.Context, int64) (Vod, bool, error) { return Vod{}, false, nil }
func (noopRepo) TagNames(context.Context, int64) ([]string, error) { return nil, nil }

// noopEnqueuer drops every enqueue (nil-enqueuer fallback): it records nothing
// and never fails, so the decision logic stays exercisable without a queue.
type noopEnqueuer struct{}

func (noopEnqueuer) Enqueue(context.Context, int64, string, []int64) error { return nil }
