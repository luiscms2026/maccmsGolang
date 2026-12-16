package cover

import (
	"context"
	"encoding/base64"
	"errors"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/budget"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ai/driver"
)

// ConfigProvider returns the resolved `ai_cover` config, read fresh per call.
// A nil provider yields the zero Config (fail closed: disabled), matching this
// codebase's nil-dependency stance.
type ConfigProvider func() Config

// ImageGenerator performs the image-generation outbound call (v11
// AiImageClient::generate). The production OpenAI /images/generations client
// is left to the integrator and MUST be built on the driver package's shared
// primitives: driver.ValidateForSend (SSRF) before send, the driver
// Authorization: Bearer header (secret never logged), and
// driver.AssertNotTestEnvironment as the very first step. Its errors are the
// driver package's error types — *driver.ResponseInvalidError (bad response
// body), *driver.NetworkError (classified outbound failure),
// *driver.BlockedURLError (SSRF) or driver.ErrTestEnvironmentBlocked — which
// the service maps in mapImageError.
type ImageGenerator interface {
	Generate(ctx context.Context, prompt string) (ImageResult, error)
}

// ImageResult is the generated image reference (v11 AiImageClient::generate
// result): Pic is a data:image/...;base64,... URL or an https:// URL;
// OutputTokens is the provider's usage count (0 when absent), used for budget
// spend accounting.
type ImageResult struct {
	Pic          string
	OutputTokens int
}

// BudgetGuard is the site-level budget boundary the cover's AI call consults
// (v11 AiBudgetGuard, reused from ai/budget). Production wires the real
// budget.Service; the scope is always `ai`.
type BudgetGuard interface {
	// HasSpendBudgetRemaining reports (read-only) whether the day's spend is
	// still below the limit. false → stop before calling/counting. A non-nil
	// error means the counter cannot be read (fail closed).
	HasSpendBudgetRemaining(ctx context.Context, scope string) (bool, error)
	// AssertDailyCallBudget counts one call and rejects at/over the daily call
	// limit.
	AssertDailyCallBudget(ctx context.Context, scope string) error
	// RecordSpend accumulates costCents into the day's spend counter (success
	// only). A non-positive cost is a no-op.
	RecordSpend(ctx context.Context, scope string, costCents int) error
	// CostForOutputTokens converts a real output-token count into the spend in
	// cents (cost_per_1k_output_tokens_cents, rounded up).
	CostForOutputTokens(scope string, outputTokens int) int
}

// Stored is the persisted image reference returned by ImageStore (v11
// storeImage → {pic, pic_thumb}). PicThumb is "" when no thumbnail was
// produced (v11 firstThumb returns ” when upload.thumb is off or failed).
type Stored struct {
	Pic      string
	PicThumb string
}

// ImageStore is the annex-injection boundary (D16 附件台账, not wired yet):
// it persists the generated cover through the annex ledger and returns the
// stored reference. The production adapter delegates to jobs/annex
// (storeGeneratedImage → annex.Service.Create with MID=annex.MidVod,
// RID=vodID, Disk=annex.DefaultDisk); the slice verifies against a stand-in.
type ImageStore interface {
	// StoreGenerated stores the decoded image bytes and returns the reference.
	StoreGenerated(ctx context.Context, vodID int64, data []byte) (Stored, error)
	// FetchRemote fetches an https:// URL and stores it, returning the
	// reference. v11 maps the remote fetch to RemoteUploadService::fetch.
	FetchRemote(ctx context.Context, vodID int64, url string) (Stored, error)
}

// Invalidator is the post-commit cache/Meili invalidation boundary (v11
// invalidate(): PageCacheInvalidator::invalidateContent + MeiliSyncService
// ::syncOne). It runs after a successful cover write; a nil invalidator is a
// no-op (no page cache / Meili wired yet).
type Invalidator interface {
	Invalidate(ctx context.Context, vodID, typeID int64) error
}

// Payload is prepare()'s output (v11 prepare return shape): the resolved vod
// identity, the built prompt, and the current cover columns captured before
// generation (used by revert-original accounting).
type Payload struct {
	VodID       int64
	Prompt      string
	Pic         string
	PicThumb    string
	PicOriginal string
}

// Service implements the D14 vod-cover slice (v11 VodAiCoverService): Prepare
// (config gate + vod load + prompt), Generate (image → store → vod update →
// spend → invalidate) and Revert (restore the pre-first-generation cover).
type Service struct {
	store       Store
	config      ConfigProvider
	image       ImageGenerator
	imageStore  ImageStore
	budget      BudgetGuard
	invalidator Invalidator
}

// New returns a Service backed by the given collaborators. Nil collaborators
// are replaced with fail-safe defaults: a nil config fails closed (disabled),
// a nil image generator returns an empty picture, a nil image store refuses
// every store with ai_cover_response_invalid, a nil budget behaves exactly
// like v11 (no call-count gate, no spend accounting), and a nil invalidator is
// a no-op. Production wires the resolved ai_cover config, the driver-backed
// image client, the annex image store and the real budget.Service.
func New(store Store, config ConfigProvider, image ImageGenerator, imageStore ImageStore, budget BudgetGuard, invalidator Invalidator) *Service {
	if store == nil {
		store = nilStore{}
	}
	if config == nil {
		config = func() Config { return Config{} }
	}
	if image == nil {
		image = emptyImage{}
	}
	if imageStore == nil {
		imageStore = nilImageStore{}
	}
	if budget == nil {
		budget = noopBudget{}
	}
	if invalidator == nil {
		invalidator = noopInvalidator{}
	}
	return &Service{
		store:       store,
		config:      config,
		image:       image,
		imageStore:  imageStore,
		budget:      budget,
		invalidator: invalidator,
	}
}

// Prepare mirrors v11 VodAiCoverService::prepare: the config gate
// (ai_cover.enabled → ai_cover_disabled, ai_cover.api_key → ai_cover_key_missing),
// the vod load (missing → not_found) and the prompt build. The integrator's
// controller calls Prepare, then the per-admin rate limiter (v11
// consumeRateLimit, cache-backed — out of this slice's scope), then Generate.
func (s *Service) Prepare(ctx context.Context, id int64, extraPrompt string) (Payload, error) {
	cfg := s.config()
	if !cfg.Enabled {
		return Payload{}, ErrDisabled
	}
	if strings.TrimSpace(cfg.APIKey) == "" {
		return Payload{}, ErrKeyMissing
	}

	vod, found, err := s.store.FindVod(ctx, id)
	if err != nil {
		return Payload{}, err
	}
	if !found {
		return Payload{}, ErrNotFound
	}

	return Payload{
		VodID:       id,
		Prompt:      BuildPrompt(*vod, cfg.PromptSuffix, extraPrompt),
		Pic:         vod.Pic,
		PicThumb:    vod.PicThumb,
		PicOriginal: vod.PicOriginal,
	}, nil
}

// Generate mirrors v11 VodAiCoverService::generate: budget gate → image
// generation → image store → vod update (pic always, pic_thumb when produced,
// first-generation pic_original backup) → spend accounting → cache
// invalidation. It accepts the payload produced by Prepare (or any payload with
// a resolved VodID/Prompt) and returns the updated cover.
func (s *Service) Generate(ctx context.Context, p Payload) (Result, error) {
	// Site-level budget ceiling: an exhausted spend budget or daily call count
	// rejects before any outbound call (v11 AiBudgetGuard 口径).
	remaining, err := s.budget.HasSpendBudgetRemaining(ctx, budget.ScopeAI)
	if err != nil {
		return Result{}, ErrDependencyUnavailable
	}
	if !remaining {
		return Result{}, ErrDailyQuotaExceeded
	}
	if err := s.budget.AssertDailyCallBudget(ctx, budget.ScopeAI); err != nil {
		if budget.Code(err) == budget.CodeDailyQuotaExceeded {
			return Result{}, ErrDailyQuotaExceeded
		}
		return Result{}, ErrDependencyUnavailable
	}

	img, err := s.image.Generate(ctx, p.Prompt)
	if err != nil {
		return Result{}, mapImageError(err)
	}

	stored, err := s.storeImage(ctx, img.Pic, p.VodID)
	if err != nil {
		return Result{}, err
	}

	// v11 generate() re-reads the vod before building the update, so a row
	// deleted between prepare and generate is handled gracefully.
	current, found, err := s.store.FindVod(ctx, p.VodID)
	if err != nil {
		return Result{}, err
	}
	if !found {
		return Result{Pic: img.Pic, PicThumb: "", PicOriginal: ""}, nil
	}

	pic := stored.Pic
	picThumb := current.PicThumb
	if stored.PicThumb != "" {
		picThumb = stored.PicThumb
	}
	picOriginal := current.PicOriginal
	if current.PicOriginal == "" && current.Pic != "" {
		// First generation: back up the pre-generation cover so Revert can
		// restore it (v11 issue #794).
		picOriginal = current.Pic
	}

	if err := s.store.UpdateCover(ctx, p.VodID, pic, picThumb, picOriginal); err != nil {
		return Result{}, err
	}

	// Record the call's spend (a non-positive cost is a no-op inside the guard).
	if err := s.budget.RecordSpend(ctx, budget.ScopeAI, s.budget.CostForOutputTokens(budget.ScopeAI, img.OutputTokens)); err != nil {
		return Result{}, ErrDependencyUnavailable
	}

	if err := s.invalidator.Invalidate(ctx, p.VodID, current.TypeID); err != nil {
		return Result{}, err
	}

	return Result{Pic: pic, PicThumb: picThumb, PicOriginal: picOriginal}, nil
}

// Revert mirrors v11 VodAiCoverService::revert: load the vod (missing →
// not_found), fail with ai_cover_original_missing when pic_original is empty,
// then restore pic = pic_original and clear pic_original with a guarded
// UPDATE, and invalidate.
func (s *Service) Revert(ctx context.Context, id int64) (Result, error) {
	vod, found, err := s.store.FindVod(ctx, id)
	if err != nil {
		return Result{}, err
	}
	if !found {
		return Result{}, ErrNotFound
	}

	original := strings.TrimSpace(vod.PicOriginal)
	if original == "" {
		return Result{}, ErrOriginalMissing
	}

	restored, err := s.store.RevertCover(ctx, id, original)
	if err != nil {
		return Result{}, err
	}
	if !restored {
		// A concurrent revert (or an out-of-band pic_original change) already
		// happened; re-read and report the current state rather than erroring.
		current, found, err := s.store.FindVod(ctx, id)
		if err != nil {
			return Result{}, err
		}
		if !found {
			return Result{}, ErrNotFound
		}
		return Result{Pic: current.Pic, PicThumb: current.PicThumb, PicOriginal: current.PicOriginal}, nil
	}

	if err := s.invalidator.Invalidate(ctx, id, vod.TypeID); err != nil {
		return Result{}, err
	}

	return Result{Pic: original, PicThumb: vod.PicThumb, PicOriginal: ""}, nil
}

// storeImage mirrors v11 VodAiCoverService::storeImage: a data: URL is decoded
// (strict base64) and stored; an https:// URL is fetched remotely; anything
// else is ai_cover_response_invalid.
func (s *Service) storeImage(ctx context.Context, pic string, vodID int64) (Stored, error) {
	switch {
	case strings.HasPrefix(pic, "data:"):
		data, err := decodeDataURL(pic)
		if err != nil {
			return Stored{}, ErrResponseInvalid
		}
		return s.imageStore.StoreGenerated(ctx, vodID, data)
	case strings.HasPrefix(pic, "https://"):
		return s.imageStore.FetchRemote(ctx, vodID, pic)
	default:
		return Stored{}, ErrResponseInvalid
	}
}

// decodeDataURL extracts the base64 payload of a data: URL (v11
// `base64_decode(substr($pic, strpos($pic, ',') + 1), true)`). It returns an
// error for a missing comma or invalid base64, so the caller can map it to
// ai_cover_response_invalid. It never interprets the MIME prefix — the annex
// adapter sniffs the real MIME from the bytes.
func decodeDataURL(pic string) ([]byte, error) {
	comma := strings.IndexByte(pic, ',')
	if comma < 0 {
		return nil, errors.New("cover: data URL has no comma")
	}
	raw := pic[comma+1:]
	data, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(data) == 0 {
		return nil, errors.New("cover: data URL is not valid base64")
	}
	return data, nil
}

// mapImageError maps the driver package's outbound error taxonomy to the
// cover's HTTP-facing codes: an invalid image response is ai_cover_response_invalid
// (422, v11 AiImageClient throws this on a bad body); every other driver error
// (network, blocked URL, test-environment guard) passes through unchanged for
// the HTTP adapter to classify (500 / guarded).
func mapImageError(err error) error {
	var respInvalid *driver.ResponseInvalidError
	if errors.As(err, &respInvalid) {
		return ErrResponseInvalid
	}
	return err
}

// noopBudget behaves exactly like v11 (the cover has no budget gate in v11):
// it allows every call, reports the spend budget as available and records
// nothing. The integrator wires budget.Service to opt the cover into the D14
// daily ceilings.
type noopBudget struct{}

func (noopBudget) HasSpendBudgetRemaining(context.Context, string) (bool, error) { return true, nil }
func (noopBudget) AssertDailyCallBudget(context.Context, string) error           { return nil }
func (noopBudget) RecordSpend(context.Context, string, int) error                { return nil }
func (noopBudget) CostForOutputTokens(string, int) int                           { return 0 }

// emptyImage returns an empty picture when no image generator is wired (never
// a real outbound call). storeImage then rejects the empty reference with
// ai_cover_response_invalid.
type emptyImage struct{}

func (emptyImage) Generate(context.Context, string) (ImageResult, error) {
	return ImageResult{}, nil
}

// nilImageStore refuses every store (fail closed): a service with no annex
// image store wired can never persist a generated cover.
type nilImageStore struct{}

func (nilImageStore) StoreGenerated(context.Context, int64, []byte) (Stored, error) {
	return Stored{}, ErrResponseInvalid
}
func (nilImageStore) FetchRemote(context.Context, int64, string) (Stored, error) {
	return Stored{}, ErrResponseInvalid
}

// noopInvalidator drops cache/Meili invalidation when none is wired.
type noopInvalidator struct{}

func (noopInvalidator) Invalidate(context.Context, int64, int64) error { return nil }
