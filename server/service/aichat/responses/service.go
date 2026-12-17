package responses

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"
)

// zh-Hans label strings (v11 lang/zh-Hans.php; the site default per confirmed
// decision D2/D3). The HTTP adapter may localize these; the streaming service
// uses them as the default message text.
const (
	labelRunStarted       = "正在理解你的问题"
	labelFastFound        = "找到 %d 部相关影片"
	labelStepLimit        = "已达到本次检索的步数上限，先给出目前的结果"
	labelErrorUnavailable = "AI 找片暂不可用"
	labelErrorUpstream    = "AI 服务出错了，请重试"
	labelEmptyNoMatch     = "没找到相关影片，可以试试智能搜索"
	labelEmptyUnavailable = "片库暂时不可用，请稍后再试"
	labelToolImageDone    = "图片已开始生成，请稍候"
)

// toolLabels maps a server tool name to its zh-Hans phase label (v11
// ai_chat.r_tool_*). compare_candidates has no v11 lang key (thinkphp falls
// back to the raw key); Go supplies a real label — a cosmetic difference.
var toolLabels = map[string]string{
	"catalog_recall":          "查片库",
	"semantic_expand":         "语义扩展",
	"catalog_search":          "检索片库",
	"rerank":                  "重排候选",
	"external_recall":         "站外召回",
	"compare_candidates":      "对比同名影片",
	"present_recommendations": "整理推荐",
	"generate_followups":      "生成追问",
	"image_generation":        "生成图片",
}

// toolLabel returns the phase label for a tool name.
func toolLabel(name string) string {
	if l, ok := toolLabels[name]; ok {
		return l
	}
	return name
}

// msgItemID builds the message item id `msg_<hex>` (v11 'msg_'.substr(responseId,5)).
func msgItemID(responseID string) string {
	return "msg_" + strings.TrimPrefix(responseID, "resp_")
}

// Deps is the set of collaborators the streaming service needs. Every field is
// optional: a nil field falls back to a fail-closed / no-op implementation so
// the package stays usable without a full stack wired (see New).
type Deps struct {
	Config     ConfigProvider
	Threads    ThreadStore
	Quota      Quota
	Recall     Recaller
	Expand     Expander
	Rerank     Reranker
	Federation Federation
	Image      ImageService
	Driver     Driver
	Actions    ActionStore
	Feedback   FeedbackStore
	Variants   VariantResolver
	Limiter    Limiter
}

// Service implements the D14 AI movie-search streaming slice (Prepare / Run /
// ClientToolResults / Feedback).
type Service struct {
	config     ConfigProvider
	threads    ThreadStore
	quota      Quota
	recall     Recaller
	expand     Expander
	rerank     Reranker
	federation Federation
	image      ImageService
	driver     Driver
	actions    ActionStore
	feedback   FeedbackStore
	variants   VariantResolver
	limiter    Limiter
	now        func() time.Time
	idGen      func(prefix string) string
}

// New returns a Service wired from d. Nil collaborators fall back to
// fail-closed / no-op implementations; the production integrator wires the real
// ai_thread / member-quota / catalog / driver / action / feedback adapters.
func New(d Deps) *Service {
	s := &Service{
		config:     d.Config,
		threads:    d.Threads,
		quota:      d.Quota,
		recall:     d.Recall,
		expand:     d.Expand,
		rerank:     d.Rerank,
		federation: d.Federation,
		image:      d.Image,
		driver:     d.Driver,
		actions:    d.Actions,
		feedback:   d.Feedback,
		variants:   d.Variants,
		limiter:    d.Limiter,
		now:        func() time.Time { return time.Now() },
		idGen:      func(prefix string) string { return prefix + randomHex(12) },
	}
	if s.config == nil {
		s.config = func() Config { return Config{} }
	}
	if s.threads == nil {
		s.threads = unavailableThreads{}
	}
	if s.quota == nil {
		s.quota = unavailableQuota{}
	}
	if s.recall == nil {
		s.recall = unavailableRecaller{}
	}
	if s.expand == nil {
		s.expand = unavailableExpander{}
	}
	if s.rerank == nil {
		s.rerank = unavailableReranker{}
	}
	if s.federation == nil {
		s.federation = unavailableFederation{}
	}
	if s.image == nil {
		s.image = unavailableImage{}
	}
	if s.driver == nil {
		s.driver = unavailableDriver{}
	}
	if s.actions == nil {
		s.actions = unavailableActions{}
	}
	if s.feedback == nil {
		s.feedback = unavailableFeedback{}
	}
	if s.variants == nil {
		s.variants = unavailableVariants{}
	}
	if s.limiter == nil {
		s.limiter = noopLimiter{}
	}
	return s
}

// Enabled reports whether the streaming endpoint is switched on (v11
// enabled(): ai_search.enabled && ai_search.responses_enabled). The gate
// consults this before calling Prepare.
func (s *Service) Enabled() bool {
	cfg := s.config()
	return cfg.Enabled && cfg.ResponsesEnabled
}

// Prepare resolves the turn before any event stream is emitted (v11 prepare()):
// generate a client id for an anonymous guest, resolve the session (not your
// own → 404, full → 409), and charge 1 member credit for the thinking mode
// (insufficient → 429). On a charge failure the freshly-created empty session
// is discarded.
func (s *Service) Prepare(ctx context.Context, owner ThreadOwner, req Request) (*ResponseTurn, error) {
	owner = withGeneratedClientID(owner)
	responseID := s.idGen("resp_")

	thread, isNew, err := s.threads.ResolveForTurn(ctx, owner, req.ThreadID, req.PreviousResponseID, req.Input, req.SearchMode)
	if err != nil {
		return nil, err
	}

	ledgerID := int64(0)
	if req.SearchMode == ModeThinking && owner.IsMember() {
		if err := s.quota.AssertCanSpend(ctx, owner.UserID); err != nil {
			if isNew {
				_ = s.threads.DiscardIfEmpty(ctx, thread.ID)
			}
			return nil, err
		}
		ledgerID, err = s.quota.Charge(ctx, owner.UserID, "ai_search_smart", 1, "ai_response", responseID)
		if err != nil {
			if isNew {
				_ = s.threads.DiscardIfEmpty(ctx, thread.ID)
			}
			return nil, err
		}
	}

	return &ResponseTurn{
		Owner:       owner,
		Request:     req,
		ResponseID:  responseID,
		ThreadID:    thread.ID,
		ThreadUID:   thread.UID,
		IsNewThread: isNew,
		LedgerID:    ledgerID,
	}, nil
}

// Run executes one turn and streams the SSE frames. It never returns an error:
// a failure is streamed as response.failed (after rollback) and a client
// disconnect rolls back silently (v11 run()).
func (s *Service) Run(ctx context.Context, turn *ResponseTurn, w EventWriter) {
	if err := w.Emit(EventResponseCreated, map[string]any{"response": s.responseHead(turn, "in_progress")}); err != nil {
		s.rollback(ctx, turn)
		return
	}
	if err := w.Emit(EventRunEventCreated, map[string]any{"run_event": map[string]any{"type": "run.started", "label": labelRunStarted}}); err != nil {
		s.rollback(ctx, turn)
		return
	}

	var result RunResult
	var err error
	if turn.Request.SearchMode == ModeThinking {
		result, err = s.runThinking(ctx, turn, w)
	} else {
		result, err = s.runFast(ctx, turn, w)
	}
	if err != nil {
		if errors.Is(err, ErrClientDisconnected) {
			s.rollback(ctx, turn)
			return
		}
		s.fail(ctx, turn, w, CodeInternalError, true)
		return
	}
	if result.Error != "" {
		s.fail(ctx, turn, w, result.Error, result.Retryable)
		return
	}

	if len(result.Cards) > 0 {
		if err := w.Emit(EventMoviePreviewCreated, map[string]any{"movies": result.Cards}); err != nil {
			s.rollback(ctx, turn)
			return
		}
	}

	images := []ImageTask{}
	if len(result.Images) > 0 {
		images, err = s.image.Statuses(ctx, turn.Owner.UserID, result.Images)
		if err != nil {
			s.fail(ctx, turn, w, CodeInternalError, true)
			return
		}
	}

	pending := result.PendingAction
	var emptyReason any
	if len(result.Cards) == 0 {
		emptyReason = result.EmptyReason
	}
	var degradedReason any
	if result.DegradedReason != "" {
		degradedReason = result.DegradedReason
	}
	payload := map[string]any{
		"strategy":        result.Strategy,
		"candidate_count": result.CandidateCount,
		"result_count":    len(result.Cards),
		"sources":         result.Sources,
		"followups":       result.Followups,
		"degraded":        result.DegradedReason != "",
		"degraded_reason": degradedReason,
		"empty_reason":    emptyReason,
		"movies":          result.Cards,
		"images":          images,
		"pending_action":  pending,
	}

	if turn.Resume != nil {
		if err := s.threads.AppendAssistant(ctx, turn.ThreadID, turn.ResponseID, result.Text, payload); err != nil {
			s.fail(ctx, turn, w, CodeInternalError, true)
			return
		}
	} else {
		if err := s.threads.AppendTurn(ctx, turn.ThreadID, turn.ResponseID, turn.Request.Input, result.Text, payload, turn.Request.SearchMode); err != nil {
			s.fail(ctx, turn, w, CodeInternalError, true)
			return
		}
	}

	status := "completed"
	if pending != nil {
		status = "requires_action"
	}
	if err := w.Emit(EventCompleted, map[string]any{
		"response": mergeMaps(s.responseHead(turn, status), mergeMaps(payload, map[string]any{"output_text": result.Text})),
	}); err != nil {
		// Client disconnected after the messages were committed: no rollback.
		return
	}
}

// runFast executes the fast mode (v11 runFast): one catalog_recall tool step
// (strategy fast_catalog_v3), no model call. A recall failure propagates (the
// caller streams response.failed internal_error).
func (s *Service) runFast(ctx context.Context, turn *ResponseTurn, w EventWriter) (RunResult, error) {
	item, err := s.toolStart(w, "catalog_recall", 0)
	if err != nil {
		return RunResult{}, err
	}
	recall, err := s.recall.Recall(ctx, turn.Request.Input, nil, 1, ResultLimit, turn.Request.Filter, false)
	if err != nil {
		return RunResult{}, err
	}
	if err := w.Emit(EventMovieToolProgress, map[string]any{
		"output_index": 0,
		"item_id":      item,
		"progress": map[string]any{
			"name":            "catalog_recall",
			"strategy":        StrategyFast,
			"candidate_count": recall.CandidateCount,
			"result_count":    len(recall.Cards),
			"sources":         recall.Sources,
		},
	}); err != nil {
		return RunResult{}, err
	}
	if err := s.toolDone(w, "catalog_recall", 0, item); err != nil {
		return RunResult{}, err
	}

	text := ""
	if len(recall.Cards) > 0 {
		text = fmt.Sprintf(labelFastFound, len(recall.Cards))
		if err := w.Emit(EventOutputTextDelta, map[string]any{
			"item_id":      msgItemID(turn.ResponseID),
			"output_index": 1,
			"delta":        text,
		}); err != nil {
			return RunResult{}, err
		}
	}

	return RunResult{
		Cards:          recall.Cards,
		CandidateCount: recall.CandidateCount,
		Sources:        recall.Sources,
		Strategy:       StrategyFast,
		Text:           text,
		Followups:      []string{},
		Images:         []int64{},
		EmptyReason:    s.emptyReason(recall.Sources),
	}, nil
}

// runThinking executes the thinking mode (v11 runThinking): the streaming
// driver loop over server tools, capped at llm_call_cap, with client-action
// pause/resume. A driver failure returns a streamed ai_upstream_failed result
// (retryable unless marked non-retryable); a tool failure propagates.
func (s *Service) runThinking(ctx context.Context, turn *ResponseTurn, w EventWriter) (RunResult, error) {
	cfg := s.config()
	empty := RunResult{
		Strategy:  StrategySemanticHybrid,
		Followups: []string{},
		Images:    []int64{},
		Sources:   []any{},
	}
	if !strings.EqualFold(strings.TrimSpace(cfg.Provider), "openai") || strings.TrimSpace(cfg.APIKey) == "" {
		return empty.withError(CodeUnavailable, false), nil
	}

	resume := turn.Resume
	state := NewAgentState()
	if resume != nil {
		state = resume.State
	}

	tools := append(s.toolDefinitions(turn.Owner.IsMember() && s.image.Enabled()), clientToolDefinitions(turn.Request.ClientTools)...)

	base := strings.TrimRight(strings.TrimSpace(cfg.APIBase), "/")
	timeout := math.Max(3, cfg.Timeout)
	cap := maxInt(1, cfg.LLMCallCap)
	messageItem := msgItemID(turn.ResponseID)
	text := ""
	degraded := ""
	var pending map[string]any
	var history []Message
	calls := 0

	if resume != nil {
		history = append(append([]Message{}, resume.History...), Message{Role: "tool", ToolCallID: resume.ToolCallID, Content: resume.ToolResult})
		calls = resume.Calls
	} else {
		var err error
		history, err = s.threads.Context(ctx, turn.ThreadID)
		if err != nil {
			return RunResult{}, err
		}
		history = append(history, Message{Role: "user", Content: turn.Request.Input})
		calls = 0
	}

	for {
		if calls >= cap {
			degraded = "step_limit"
			break
		}
		calls++

		model := strings.TrimSpace(cfg.Model)
		if model == "" {
			model = "gpt-4o-mini"
		}
		req := DriverRequest{
			Endpoint:        (defaultEndpoint(base)) + "/chat/completions",
			Secret:          strings.TrimSpace(cfg.APIKey),
			Model:           model,
			SystemPrompt:    s.systemPrompt(turn),
			MaxOutputTokens: MaxOutputTokens,
			TimeoutSeconds:  math.Max(60.0, timeout),
			History:         history,
			Tools:           tools,
			Temperature:     0.3,
			ToolChoice:      "auto",
		}

		result, err := s.driver.Stream(ctx, req, func(ev DriverEvent) error {
			switch ev.Type {
			case "text_delta":
				return w.Emit(EventOutputTextDelta, map[string]any{"item_id": messageItem, "output_index": 0, "delta": ev.Text})
			case "reasoning_delta":
				return w.Emit(EventReasoningTextDelta, map[string]any{"item_id": messageItem, "output_index": 0, "delta": ev.Text})
			default:
				return nil
			}
		})
		if err != nil {
			if errors.Is(err, ErrClientDisconnected) {
				// The client is gone: propagate so Run rolls back silently
				// without emitting response.failed (v11 AiClientDisconnectedException).
				return RunResult{}, err
			}
			s.limiter.RecordLlmCall(false)
			return empty.withError(CodeUpstreamFailed, upstreamRetryable(err)), nil
		}
		s.limiter.RecordLlmCall(true)
		text += result.Text

		if len(result.ToolCalls) == 0 {
			break
		}

		history = append(history, Message{Role: "assistant", Content: result.Text, ToolCalls: result.ToolCalls})

		var pc *pendingCall
		for _, call := range result.ToolCalls {
			if pc != nil {
				history = append(history, Message{Role: "tool", ToolCallID: call.ID, Content: `{"error":"waiting_for_client_action"}`})
				continue
			}
			if contains(turn.Request.ClientTools, call.Name) {
				prepared, err := s.prepareClientCall(ctx, call.Name, call.Arguments, state.VersionConfirmed, turn.Request.ClientTools)
				if err != nil {
					return RunResult{}, err
				}
				if prepared.Result != "" {
					history = append(history, Message{Role: "tool", ToolCallID: call.ID, Content: prepared.Result})
				} else {
					pc = &pendingCall{ID: call.ID, Action: prepared.Action, Arguments: prepared.Arguments}
				}
				continue
			}
			out, err := s.runTool(ctx, turn, w, &state, tools, call.Name, call.Arguments)
			if err != nil {
				return RunResult{}, err
			}
			history = append(history, Message{Role: "tool", ToolCallID: call.ID, Content: out})
		}

		if pc != nil {
			created, err := s.actions.Create(ctx, ClientActionInput{
				ThreadID:   turn.ThreadID,
				ResponseID: turn.ResponseID,
				Name:       pc.Action,
				Arguments:  pc.Arguments,
				StateJSON:  s.resumeStateJSON(history, state, calls, pc.ID, turn.Request),
				CreatedAt:  s.now().Format(DateTimeLayout),
			})
			if err != nil {
				return RunResult{}, err
			}
			pending = map[string]any{"action_id": created, "action": pc.Action, "arguments": pc.Arguments}
			if err := w.Emit(EventClientActionCreated, pending); err != nil {
				return RunResult{}, err
			}
			break
		}
	}

	if pending == nil && len(state.Presented) == 0 && len(state.Candidates) > 0 {
		state.Presented = firstCards(state.candidatesValues(), ResultLimit)
	}
	if degraded != "" && text == "" {
		text = labelStepLimit
		if err := w.Emit(EventOutputTextDelta, map[string]any{"item_id": messageItem, "output_index": 0, "delta": text}); err != nil {
			return RunResult{}, err
		}
	}

	strategy := StrategyCatalogSearch
	if turn.Request.Filter.PersonName != "" {
		strategy = StrategyPersonFilter
	} else if state.Expanded {
		strategy = StrategySemanticHybrid
	}

	return RunResult{
		Cards:          state.Presented,
		CandidateCount: len(state.Candidates),
		Sources:        state.Sources,
		Strategy:       strategy,
		Text:           text,
		Followups:      state.Followups,
		Images:         state.Images,
		DegradedReason: degraded,
		EmptyReason:    s.emptyReason(state.Sources),
		PendingAction:  pending,
	}, nil
}

// pendingCall is a client action the model requested (to be executed by the
// front-end, then resumed).
type pendingCall struct {
	ID        string
	Action    string
	Arguments map[string]any
}

// runTool executes one server tool and emits the three tool events (v11
// runTool). It returns the tool result handed back to the model (a JSON
// string). A tool's persistence/recall failure propagates as an error (the
// caller streams response.failed internal_error).
func (s *Service) runTool(ctx context.Context, turn *ResponseTurn, w EventWriter, state *AgentState, tools []Tool, name, arguments string) (string, error) {
	state.OutputIndex++
	index := state.OutputIndex

	args := decodeArgs(arguments)
	query := turn.Request.Input
	if q, ok := args["query"].(string); ok && strings.TrimSpace(q) != "" {
		query = truncateRunes(strings.TrimSpace(q), 200)
	}

	if !hasTool(tools, name) {
		return `{"error":"unknown_tool"}`, nil
	}

	item, err := s.toolStart(w, name, index)
	if err != nil {
		return "", err
	}
	progress := map[string]any{"name": name}
	var out map[string]any

	switch name {
	case "semantic_expand":
		terms, err := s.expand.ExpandTerms(ctx, "vod", query)
		if err != nil {
			return "", err
		}
		state.Expanded = true
		state.Terms = dedupeStrings(append(append([]string{}, state.Terms...), terms...))
		progress["terms"] = terms
		out = map[string]any{"terms": terms}

	case "catalog_search":
		filter := turn.Request.Filter.Merge(CatalogFilterFromArray(args))
		limit := ResultLimit
		if l := toPositiveInt(args["limit"]); l > 0 {
			limit = clampInt(int(l), 1, 20)
		}
		recall, err := s.recall.Recall(ctx, query, state.Terms, 1, limit, filter, false)
		if err != nil {
			return "", err
		}
		for _, c := range recall.Cards {
			if id := cardID(c); id > 0 {
				state.Candidates[id] = c
			}
		}
		state.Sources = recall.Sources
		progress["candidate_count"] = recall.CandidateCount
		progress["result_count"] = len(recall.Cards)
		progress["sources"] = recall.Sources
		items := make([]map[string]any, 0, len(recall.Cards))
		for _, c := range recall.Cards {
			items = append(items, map[string]any{"id": cardID(c), "name": cardField(c, "name"), "actor": cardField(c, "actor")})
		}
		out = map[string]any{"count": len(recall.Cards), "items": items}

	case "rerank":
		ranked, err := s.rerank.Rerank(ctx, query, state.candidatesValues(), func(c Card) string {
			return cardField(c, "name") + " | " + cardField(c, "actor")
		})
		if err != nil {
			return "", err
		}
		state.Candidates = map[int64]Card{}
		for _, c := range ranked {
			if id := cardID(c); id > 0 {
				state.Candidates[id] = c
			}
		}
		progress["candidate_count"] = len(state.Candidates)
		ids := make([]int64, 0, len(state.Candidates))
		for id := range state.Candidates {
			ids = append(ids, id)
		}
		sortInt64s(ids)
		out = map[string]any{"ids": ids}

	case "external_recall":
		rows, err := s.federation.SearchAndStore(ctx, query, "vod", 6)
		if err != nil {
			return "", err
		}
		progress["result_count"] = len(rows)
		items := make([]map[string]any, 0, len(rows))
		for _, r := range rows {
			items = append(items, map[string]any{"title": r.Title, "url": r.URL})
		}
		out = map[string]any{"items": items}

	case "compare_candidates":
		var variants []Variant
		var err error
		if toPositiveInt(args["variant_id"]) > 0 {
			variants, err = s.variants.SameNameVariants(ctx, toPositiveInt(args["variant_id"]))
		} else if title, ok := args["title"].(string); ok {
			variants, err = s.variants.VariantsNamed(ctx, truncateRunes(strings.TrimSpace(title), 200))
		} else {
			variants = []Variant{}
		}
		if err != nil {
			return "", err
		}
		progress["result_count"] = len(variants)
		out = map[string]any{"candidates": variants}

	case "present_recommendations":
		picked := map[int64]Card{}
		if rawIDs, ok := args["ids"].([]any); ok {
			for _, id := range rawIDs {
				n := toPositiveInt(id)
				if c, ok := state.Candidates[n]; ok && picked[n] == nil {
					picked[n] = c
				}
			}
		}
		ids := make([]int64, 0, len(picked))
		for id := range picked {
			ids = append(ids, id)
		}
		sortInt64s(ids)
		presented := make([]Card, 0, len(ids))
		for _, id := range ids {
			presented = append(presented, picked[id])
		}
		state.Presented = firstCards(presented, ResultLimit)
		progress["result_count"] = len(state.Presented)
		out = map[string]any{"presented": len(state.Presented)}

	case "image_generation":
		prompt := turn.Request.Input
		if p, ok := args["prompt"].(string); ok && strings.TrimSpace(p) != "" {
			prompt = strings.TrimSpace(p)
		}
		task, err := s.image.Create(ctx, turn.Owner.UserID, truncateRunes(prompt, s.image.PromptMax()), turn.ThreadUID)
		if err != nil {
			// v11 downgrades only ApiException (a coded, expected failure like
			// quota/concurrency) back to the model; anything else propagates to
			// internal_error. Coded errors map to *Error here.
			if code := Code(err); code != "" {
				progress["error"] = code
				out = map[string]any{"error": code}
			} else {
				return "", err
			}
		} else {
			state.Images = append(state.Images, task.ID)
			progress["image_task"] = map[string]any{"id": task.ID, "status": task.Status}
			out = map[string]any{"task_id": task.ID, "status": task.Status}
		}

	default: // generate_followups
		var questions []string
		if raw, ok := args["questions"].([]any); ok {
			for _, q := range raw {
				if s, ok := q.(string); ok && strings.TrimSpace(s) != "" {
					questions = append(questions, truncateRunes(stripTags(strings.TrimSpace(s)), MaxFollowupChars))
				}
			}
		}
		state.Followups = firstStrings(dedupeStrings(questions), MaxFollowups)
		progress["count"] = len(state.Followups)
		out = map[string]any{"ok": true}
	}

	if err := w.Emit(EventMovieToolProgress, map[string]any{"output_index": index, "item_id": item, "progress": progress}); err != nil {
		return "", err
	}
	if err := s.toolDone(w, name, index, item); err != nil {
		return "", err
	}
	return jsonString(out), nil
}

// toolStart emits response.output_item.added and returns the generated item id
// (v11 toolStart).
func (s *Service) toolStart(w EventWriter, name string, index int) (string, error) {
	item := "mt_" + randomHex(8)
	if err := w.Emit(EventOutputItemAdded, map[string]any{
		"output_index": index,
		"item": map[string]any{
			"id": item, "type": "movie_tool_call", "name": name,
			"status": "in_progress", "label": toolLabel(name),
		},
	}); err != nil {
		return "", err
	}
	return item, nil
}

// toolDone emits response.output_item.done (v11 toolDone).
func (s *Service) toolDone(w EventWriter, name string, index int, item string) error {
	return w.Emit(EventOutputItemDone, map[string]any{
		"output_index": index,
		"item": map[string]any{
			"id": item, "type": "movie_tool_call", "name": name,
			"status": "completed", "label": toolLabel(name),
		},
	})
}

// fail rolls back the turn and streams response.failed (v11 fail()).
func (s *Service) fail(ctx context.Context, turn *ResponseTurn, w EventWriter, code string, retryable bool) {
	s.rollback(ctx, turn)
	key := labelErrorUpstream
	if code == CodeUnavailable {
		key = labelErrorUnavailable
	}
	_ = w.Emit(EventFailed, map[string]any{
		"response": mergeMaps(s.responseHead(turn, "failed"), map[string]any{
			"error": map[string]any{"code": code, "message": key, "retryable": retryable},
		}),
	})
}

// rollback undoes an unfinished turn (v11 rollback): refund the member credit,
// release a consumed client action, and discard this turn's freshly-created
// empty session. Messages are never written on the rollback path. Failures are
// best-effort (logged upstream, never propagated) — v11 wraps them in try/catch.
func (s *Service) rollback(ctx context.Context, turn *ResponseTurn) {
	if turn.LedgerID > 0 {
		_ = s.quota.Refund(ctx, turn.LedgerID)
	}
	if turn.Resume != nil {
		_ = s.actions.Release(ctx, turn.Resume.ActionRowID)
	}
	if turn.IsNewThread {
		_ = s.threads.DiscardIfEmpty(ctx, turn.ThreadID)
	}
}

// emptyReason maps recall sources to the empty result reason (v11 emptyReason):
// catalog_unavailable when Meili missed and SQL errored, otherwise no_match.
// sources is either a populated map (a recall happened) or an empty array (no
// recall yet — the thinking mode before any catalog_search); both are handled.
func (s *Service) emptyReason(sources any) string {
	m, ok := sources.(map[string]any)
	if !ok {
		return "no_match"
	}
	if stringField(m["meili"]) != "hit" && stringField(m["sql"]) == "error" {
		return "catalog_unavailable"
	}
	return "no_match"
}

// systemPrompt builds the thinking-mode system prompt (v11 systemPrompt()).
func (s *Service) systemPrompt(turn *ResponseTurn) string {
	prompt := "You are the movie-finding assistant of this video site. Only titles returned by catalog_search exist on this site; never recommend anything else.\n" +
		"Steps: optionally semantic_expand the request, call catalog_search (pass structured filters when the user gives year/area/language/genre/person), optionally rerank, " +
		"then call present_recommendations with the ids you recommend, optionally generate_followups with up to 3 short follow-up questions, " +
		"and finally answer briefly in the language of the user."
	if len(turn.Request.ClientTools) > 0 {
		prompt += "\nThe page can also run player actions (" + strings.Join(turn.Request.ClientTools, ", ") + "); call one only when the user asks to watch or control playback, " +
			"using ids from catalog_search. If several titles share a name, use compare_candidates and let the user confirm the version."
	}
	if len(turn.Request.ClientContext) > 0 {
		prompt += "\nPage state: " + jsonString(turn.Request.ClientContext)
	}
	if len(turn.Request.MovieContext) > 0 {
		prompt += "\nRequest context: " + jsonString(turn.Request.MovieContext)
	}
	return prompt
}

// toolDefinitions returns the server tool definitions (v11 toolDefinitions()),
// adding image_generation when withImage (member + member image enabled).
func (s *Service) toolDefinitions(withImage bool) []Tool {
	query := map[string]any{"type": "string", "description": "search text"}
	tools := []Tool{
		{Name: "semantic_expand", Description: "Expand the request into related search terms.", Parameters: map[string]any{"type": "object", "properties": map[string]any{"query": query}, "required": []string{"query"}}},
		{Name: "catalog_search", Description: "Search the site catalog. Returns matching titles with ids.", Parameters: map[string]any{"type": "object", "properties": map[string]any{
			"query":       query,
			"year":        map[string]any{"type": "integer"},
			"area":        map[string]any{"type": "string"},
			"language":    map[string]any{"type": "string"},
			"genre":       map[string]any{"type": "string"},
			"person_name": map[string]any{"type": "string"},
			"exclude_ids": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
			"playable":    map[string]any{"type": "boolean"},
			"limit":       map[string]any{"type": "integer", "minimum": 1, "maximum": 20},
		}, "required": []string{"query"}}},
		{Name: "rerank", Description: "Re-rank the titles found so far by relevance to the query.", Parameters: map[string]any{"type": "object", "properties": map[string]any{"query": query}, "required": []string{"query"}}},
		{Name: "external_recall", Description: "Look up the request in external movie databases (for context only; those titles are not on this site).", Parameters: map[string]any{"type": "object", "properties": map[string]any{"query": query}, "required": []string{"query"}}},
		{Name: "compare_candidates", Description: "List the catalog titles sharing a name (different versions): id, year, area, number of playback sources.", Parameters: map[string]any{"type": "object", "properties": map[string]any{
			"variant_id": map[string]any{"type": "integer", "description": "catalog id of one of the titles"},
			"title":      map[string]any{"type": "string", "description": "exact title, when no id is known"},
		}}},
		{Name: "present_recommendations", Description: "Show these catalog titles to the user as recommendation cards.", Parameters: map[string]any{"type": "object", "properties": map[string]any{"ids": map[string]any{"type": "array", "items": map[string]any{"type": "integer"}}}, "required": []string{"ids"}}},
		{Name: "generate_followups", Description: "Suggest up to 3 short follow-up questions.", Parameters: map[string]any{"type": "object", "properties": map[string]any{"questions": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}, "required": []string{"questions"}}},
	}
	if withImage {
		tools = append(tools, Tool{Name: "image_generation", Description: "Generate a poster or mood image when the user asks for one. The image is produced asynchronously; tell the user it is being generated.", Parameters: map[string]any{"type": "object", "properties": map[string]any{"prompt": map[string]any{"type": "string", "description": "image description"}}, "required": []string{"prompt"}}})
	}
	return tools
}

// resumeStateJSON serializes the client-action resume snapshot (history, agent
// state, loop counter, tool_call_id and the original request) into
// ai_client_action.state (v11 AiClientActionService::create).
func (s *Service) resumeStateJSON(history []Message, state AgentState, calls int, toolCallID string, req Request) string {
	hm := make([]map[string]any, 0, len(history))
	for _, m := range history {
		item := map[string]any{"role": m.Role, "content": m.Content}
		if m.ToolCallID != "" {
			item["tool_call_id"] = m.ToolCallID
		}
		if len(m.ToolCalls) > 0 {
			tc := make([]map[string]any, 0, len(m.ToolCalls))
			for _, c := range m.ToolCalls {
				tc = append(tc, map[string]any{"id": c.ID, "name": c.Name, "arguments": c.Arguments})
			}
			item["tool_calls"] = tc
		}
		hm = append(hm, item)
	}
	return jsonString(map[string]any{
		"history":      hm,
		"agent":        state.ToMap(),
		"calls":        calls,
		"tool_call_id": toolCallID,
		"request": map[string]any{
			"movie":          req.Movie,
			"context":        req.MovieContext,
			"client_tools":   req.ClientTools,
			"client_context": req.ClientContext,
		},
	})
}

// decodeArgs decodes a tool-call arguments JSON string into a map (empty on
// failure), mirroring v11 json_decode($arguments, true) with an is_array guard.
func decodeArgs(arguments string) map[string]any {
	var m map[string]any
	if err := json.Unmarshal([]byte(arguments), &m); err != nil || m == nil {
		return map[string]any{}
	}
	return m
}

// hasTool reports whether a tool name is in the offered set.
func hasTool(tools []Tool, name string) bool {
	for _, t := range tools {
		if t.Name == name {
			return true
		}
	}
	return false
}

// defaultEndpoint returns the OpenAI-compatible base URL (v11 runThinking).
func defaultEndpoint(base string) string {
	if base != "" {
		return base
	}
	return "https://api.openai.com/v1"
}

// firstCards returns the first n cards.
func firstCards(cards []Card, n int) []Card {
	if len(cards) <= n {
		return cards
	}
	return cards[:n]
}

// firstStrings returns the first n strings.
func firstStrings(vals []string, n int) []string {
	if len(vals) <= n {
		return vals
	}
	return vals[:n]
}

// stripTags removes <...> tags (a minimal strip_tags analogue for followup
// sanitization).
func stripTags(s string) string {
	var b strings.Builder
	inTag := false
	for _, r := range s {
		switch r {
		case '<':
			inTag = true
		case '>':
			inTag = false
		default:
			if !inTag {
				b.WriteRune(r)
			}
		}
	}
	return b.String()
}

// maxInt returns the larger of a and b.
func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// clampInt clamps v into [lo, hi].
func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
