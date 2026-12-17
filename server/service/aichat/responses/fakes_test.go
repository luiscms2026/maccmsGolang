package responses

import (
	"context"
	"testing"
)

// captureWriter records every emitted event (type + payload) without adding the
// SSE frame envelope or sequence_number — those are FrameWriter's job and are
// tested separately in writer_test.go.
type captureWriter struct {
	frames []capFrame
	// abortAt is the 1-based frame index at which Emit returns
	// ErrClientDisconnected; 0 means never abort.
	abortAt int
	// emitErr, when non-nil, is returned by every Emit (for failure-injection).
	emitErr error
}

type capFrame struct {
	typ  string
	data map[string]any
}

func (c *captureWriter) Emit(typ string, data map[string]any) error {
	c.frames = append(c.frames, capFrame{typ: typ, data: data})
	if c.emitErr != nil {
		return c.emitErr
	}
	if c.abortAt > 0 && len(c.frames) >= c.abortAt {
		return ErrClientDisconnected
	}
	return nil
}

func (c *captureWriter) types() []string {
	out := make([]string, 0, len(c.frames))
	for _, f := range c.frames {
		out = append(out, f.typ)
	}
	return out
}

func (c *captureWriter) find(typ string) (map[string]any, bool) {
	for _, f := range c.frames {
		if f.typ == typ {
			return f.data, true
		}
	}
	return nil, false
}

func (c *captureWriter) findAll(typ string) []map[string]any {
	var out []map[string]any
	for _, f := range c.frames {
		if f.typ == typ {
			out = append(out, f.data)
		}
	}
	return out
}

// fakeRecall is a Recaller double.
type fakeRecall struct {
	result     RecallResult
	err        error
	calls      int
	lastQuery  string
	lastTerms  []string
	lastFilter CatalogFilter
	lastRerank bool
}

func (f *fakeRecall) Recall(_ context.Context, query string, terms []string, mid int, limit int, filter CatalogFilter, rerank bool) (RecallResult, error) {
	f.calls++
	f.lastQuery = query
	f.lastTerms = terms
	f.lastFilter = filter
	f.lastRerank = rerank
	if f.err != nil {
		return RecallResult{}, f.err
	}
	return f.result, nil
}

// fakeDriver is a Driver double.
type fakeDriver struct {
	results []DriverResult
	// events, when set, drives the callback stream before returning the next
	// result (used to emit text/reasoning deltas).
	events  func(req DriverRequest, on func(DriverEvent) error) error
	err     error
	calls   int
	lastReq DriverRequest
}

func (f *fakeDriver) Stream(_ context.Context, req DriverRequest, on func(DriverEvent) error) (DriverResult, error) {
	f.calls++
	f.lastReq = req
	if f.events != nil {
		if err := f.events(req, on); err != nil {
			return DriverResult{}, err
		}
	}
	if f.err != nil {
		return DriverResult{}, f.err
	}
	if len(f.results) > 0 {
		r := f.results[0]
		f.results = f.results[1:]
		return r, nil
	}
	return DriverResult{}, nil
}

// fakeExpander is an Expander double.
type fakeExpander struct {
	terms []string
	err   error
}

func (f *fakeExpander) ExpandTerms(_ context.Context, scope, query string) ([]string, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.terms, nil
}

// fakeReranker is a Reranker double (identity order).
type fakeReranker struct {
	err error
}

func (f *fakeReranker) Rerank(_ context.Context, query string, cards []Card, doc func(Card) string) ([]Card, error) {
	if f.err != nil {
		return nil, f.err
	}
	return cards, nil
}

// fakeFederation is a Federation double.
type fakeFederation struct {
	items []ExternalItem
	err   error
}

func (f *fakeFederation) SearchAndStore(_ context.Context, query, kind string, limit int) ([]ExternalItem, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.items, nil
}

// fakeImage is an ImageService double.
type fakeImage struct {
	enabled   bool
	promptMax int
	createFn  func(ctx context.Context, userID int64, prompt, threadUID string) (ImageTask, error)
	statuses  map[int64]ImageTask
}

func (f *fakeImage) Enabled() bool { return f.enabled }
func (f *fakeImage) PromptMax() int {
	if f.promptMax == 0 {
		return 500
	}
	return f.promptMax
}
func (f *fakeImage) Create(ctx context.Context, userID int64, prompt, threadUID string) (ImageTask, error) {
	if f.createFn != nil {
		return f.createFn(ctx, userID, prompt, threadUID)
	}
	return ImageTask{ID: 1, Status: "queued"}, nil
}
func (f *fakeImage) Statuses(_ context.Context, userID int64, ids []int64) ([]ImageTask, error) {
	out := make([]ImageTask, 0, len(ids))
	for _, id := range ids {
		if t, ok := f.statuses[id]; ok {
			out = append(out, t)
		} else {
			out = append(out, ImageTask{ID: id, Status: "queued"})
		}
	}
	return out, nil
}

// fakeVariants is a VariantResolver double.
type fakeVariants struct {
	targets       map[int64]*PlaybackTarget
	sameName      map[int64][]Variant
	variantsNamed map[string][]Variant
	err           error
}

func (f *fakeVariants) ValidateTarget(_ context.Context, variantID *int64, groupID, episode *int64) (*PlaybackTarget, error) {
	if f.err != nil {
		return nil, f.err
	}
	if variantID == nil {
		return nil, nil
	}
	t, ok := f.targets[*variantID]
	if !ok {
		return nil, nil
	}
	if groupID != nil && (t.PlaybackGroupID == nil || *t.PlaybackGroupID != *groupID) {
		return nil, nil
	}
	if episode != nil && (t.Episode == nil || *t.Episode != *episode) {
		return nil, nil
	}
	return t, nil
}
func (f *fakeVariants) SameNameVariants(_ context.Context, variantID int64) ([]Variant, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.sameName[variantID], nil
}
func (f *fakeVariants) VariantsNamed(_ context.Context, title string) ([]Variant, error) {
	if f.err != nil {
		return nil, f.err
	}
	return f.variantsNamed[title], nil
}

// newTestService wires a Service over a Memory store plus the given tool fakes.
func newTestService(mem *Memory, cfg ConfigProvider, recall *fakeRecall, driver *fakeDriver) *Service {
	return New(Deps{
		Config:     cfg,
		Threads:    mem,
		Quota:      mem,
		Actions:    mem,
		Feedback:   mem,
		Recall:     recall,
		Expand:     &fakeExpander{},
		Rerank:     &fakeReranker{},
		Federation: &fakeFederation{},
		Image:      &fakeImage{},
		Driver:     driver,
		Variants:   &fakeVariants{},
	})
}

// fixedConfig returns a ConfigProvider with enabled responses + openai provider.
func fixedConfig(extra func(*Config)) ConfigProvider {
	return func() Config {
		c := Config{Enabled: true, ResponsesEnabled: true, Provider: "openai", APIKey: "k", Timeout: 10, LLMCallCap: 3}
		if extra != nil {
			extra(&c)
		}
		return c
	}
}

// card builds a synthetic catalog card.
func card(id int64, name, actor string) Card {
	return Card{"id": id, "name": name, "actor": actor}
}

// okFrame asserts a frame was emitted with the given type, failing otherwise.
func mustFind(t *testing.T, cw *captureWriter, typ string) map[string]any {
	t.Helper()
	d, ok := cw.find(typ)
	if !ok {
		t.Fatalf("expected event %q, got frames %v", typ, cw.types())
	}
	return d
}

// asMap returns m[k] as map[string]any.
func asMapVal(t *testing.T, m map[string]any, k string) map[string]any {
	t.Helper()
	v, ok := m[k].(map[string]any)
	if !ok {
		t.Fatalf("field %q is not a map: %#v", k, m[k])
	}
	return v
}

// strField returns m[k] as string.
func strFieldVal(t *testing.T, m map[string]any, k string) string {
	t.Helper()
	s, ok := m[k].(string)
	if !ok {
		t.Fatalf("field %q is not a string: %#v", k, m[k])
	}
	return s
}

// errCode asserts the error's machine code.
func errCode(t *testing.T, err error) string {
	t.Helper()
	c := Code(err)
	if c == "" {
		t.Fatalf("expected a coded error, got %v", err)
	}
	return c
}

// hasFrame reports whether cw emitted the given type.
func hasFrame(cw *captureWriter, typ string) bool {
	_, ok := cw.find(typ)
	return ok
}
