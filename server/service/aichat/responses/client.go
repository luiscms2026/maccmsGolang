package responses

import (
	"context"
	"encoding/json"
	"strings"
)

// Client-tool constants (v11 AiClientTools).
var (
	// playerCommands is the control_player command whitelist.
	playerCommands = []string{"play", "pause", "seek", "restart", "next_episode", "prev_episode", "fullscreen"}
	// opensVariant are the actions that open a title (subject to version
	// confirmation when several titles share a name).
	opensVariant = []string{"open_player", "open_player_preview", "play_episode"}
)

// feedback kinds (v11 AiResponseFeedbackService).
const (
	KindFeedback  = "feedback"
	KindBugReport = "bug_report"
)

// clientToolDefinitions builds the client tool definitions for the declared
// names (v11 AiClientTools::definitions).
func clientToolDefinitions(names []string) []Tool {
	variant := map[string]any{"type": "integer", "description": "catalog id of the title (from catalog_search)"}
	group := map[string]any{"type": "integer", "description": "playback source number (sid)"}
	episode := map[string]any{"type": "integer", "description": "episode number (nid)"}
	all := map[string]struct {
		desc     string
		props    map[string]any
		required []string
	}{
		"open_player":                 {"Open the player for a title.", map[string]any{"variant_id": variant, "playback_group_id": group, "episode": episode}, []string{"variant_id"}},
		"open_player_preview":         {"Show a small preview player for a title.", map[string]any{"variant_id": variant}, []string{"variant_id"}},
		"verify_playback":             {"Ask the page to check that a title/episode can actually play.", map[string]any{"variant_id": variant, "playback_group_id": group, "episode": episode}, []string{"variant_id"}},
		"play_episode":                {"Play a specific episode.", map[string]any{"variant_id": variant, "playback_group_id": group, "episode": episode}, []string{"variant_id", "episode"}},
		"switch_playback_group":       {"Switch to another playback source of the current title.", map[string]any{"variant_id": variant, "playback_group_id": group}, []string{"variant_id", "playback_group_id"}},
		"control_player":              {"Control the player.", map[string]any{"command": map[string]any{"type": "string", "enum": playerCommands}, "seconds": map[string]any{"type": "integer", "minimum": 0}}, []string{"command"}},
		"get_current_playback_status": {"Read what the page is playing now.", map[string]any{}, []string{}},
		"confirm_version":             {"Ask the user which version to play when several titles share a name.", map[string]any{"variant_id": variant}, []string{"variant_id"}},
	}
	var out []Tool
	for _, name := range clientToolNames {
		if !contains(names, name) {
			continue
		}
		spec := all[name]
		out = append(out, Tool{
			Name:        name,
			Description: spec.desc,
			Parameters: map[string]any{
				"type": "object", "properties": spec.props, "required": spec.required,
			},
		})
	}
	return out
}

// preparedCall is prepareClientCall's outcome: either a tool result handed back
// to the model (Result non-empty) or an action dispatched to the front-end
// (Action/Arguments set).
type preparedCall struct {
	Result    string
	Action    string
	Arguments map[string]any
}

// prepareClientCall mirrors v11 AiClientTools::prepareCall: validate the model's
// client-tool call arguments, decide whether to dispatch the action, downgrade
// an open to confirm_version when several titles share a name, or hand an error
// back to the model.
func (s *Service) prepareClientCall(ctx context.Context, name, arguments string, versionConfirmed bool, declared []string) (preparedCall, error) {
	args := decodeArgs(arguments)
	bad := preparedCall{Result: `{"error":"invalid_target"}`}

	if name == "get_current_playback_status" {
		return preparedCall{Action: name, Arguments: map[string]any{}}, nil
	}
	if name == "control_player" {
		command, ok := args["command"].(string)
		if !ok || !contains(playerCommands, command) {
			return bad, nil
		}
		out := map[string]any{"command": command}
		if seconds, present := args["seconds"]; present && seconds != nil {
			n, ok := intArg(seconds)
			if !ok || n < 0 || n > 86400 {
				return bad, nil
			}
			out["seconds"] = n
		}
		return preparedCall{Action: name, Arguments: out}, nil
	}

	needsGroup := name == "switch_playback_group"
	needsEpisode := name == "play_episode"
	takesTarget := contains([]string{"open_player", "verify_playback", "play_episode", "switch_playback_group"}, name)

	var group, episode any
	if takesTarget {
		group = args["playback_group_id"]
		if name != "switch_playback_group" {
			episode = args["episode"]
		}
	}
	if (needsGroup && group == nil) || (needsEpisode && episode == nil) {
		return bad, nil
	}

	var variantID, groupID, episodeID *int64
	if v := toPositiveInt(args["variant_id"]); v > 0 {
		variantID = &v
	} else {
		return bad, nil
	}
	if group != nil {
		g := toPositiveInt(group)
		if g <= 0 {
			return bad, nil
		}
		groupID = &g
	}
	if episode != nil {
		e := toPositiveInt(episode)
		if e <= 0 {
			return bad, nil
		}
		episodeID = &e
	}

	target, err := s.variants.ValidateTarget(ctx, variantID, groupID, episodeID)
	if err != nil {
		return preparedCall{}, err
	}
	if target == nil {
		return bad, nil
	}

	if name == "confirm_version" || (contains(opensVariant, name) && !versionConfirmed) {
		candidates, err := s.variants.SameNameVariants(ctx, target.VariantID)
		if err != nil {
			return preparedCall{}, err
		}
		if name == "confirm_version" || len(candidates) > 1 {
			if !contains(declared, "confirm_version") {
				return preparedCall{Result: jsonString(map[string]any{"error": "version_unconfirmed", "candidates": candidates})}, nil
			}
			confirm := map[string]any{
				"variant_id": target.VariantID,
				"title":      target.Title,
				"candidates": candidates,
			}
			if name != "confirm_version" {
				confirm["requested_action"] = name
				confirm["requested_arguments"] = targetToMap(target)
			}
			return preparedCall{Action: "confirm_version", Arguments: confirm}, nil
		}
	}

	return preparedCall{Action: name, Arguments: targetToMap(target)}, nil
}

// targetToMap renders a PlaybackTarget as the action arguments map (non-null
// fields only).
func targetToMap(t *PlaybackTarget) map[string]any {
	out := map[string]any{"variant_id": t.VariantID, "title": t.Title}
	if t.PlaybackGroupID != nil {
		out["playback_group_id"] = *t.PlaybackGroupID
	}
	if t.Episode != nil {
		out["episode"] = *t.Episode
	}
	return out
}

// clientToolResultBody is the parsed client-tool-results request body.
type clientToolResultBody struct {
	ResponseID string
	ActionID   string
	Action     string
	OK         bool
	Status     string
	Snapshot   map[string]any
	HasResult  bool
	Result     any
}

var snapshotKeys = map[string]bool{"variant_id": true, "title": true, "episode": true, "playback_group_id": true}

// parseClientToolResultBody shape-validates the body (v11
// AiClientActionService::prepareResult first block).
func parseClientToolResultBody(body []byte) (clientToolResultBody, error) {
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return clientToolResultBody{}, ErrValidation
	}
	for k := range raw {
		switch k {
		case "response_id", "action_id", "action", "ok", "status", "snapshot", "result":
		default:
			return clientToolResultBody{}, ErrValidation
		}
	}
	respID, ok := raw["response_id"].(string)
	if !ok || !responseIDPat.MatchString(respID) {
		return clientToolResultBody{}, ErrValidation
	}
	actionID, ok := raw["action_id"].(string)
	if !ok || !actionIDPattern.MatchString(actionID) {
		return clientToolResultBody{}, ErrValidation
	}
	action, ok := raw["action"].(string)
	if !ok {
		return clientToolResultBody{}, ErrValidation
	}
	okVal, ok := raw["ok"].(bool)
	if !ok {
		return clientToolResultBody{}, ErrValidation
	}
	out := clientToolResultBody{ResponseID: respID, ActionID: actionID, Action: action, OK: okVal}
	if status, present := raw["status"]; present && status != nil {
		s, ok := status.(string)
		if !ok || len([]rune(s)) > 40 {
			return clientToolResultBody{}, ErrValidation
		}
		out.Status = s
	}
	if snapshot, present := raw["snapshot"]; present && snapshot != nil {
		var m map[string]any
		switch t := snapshot.(type) {
		case map[string]any:
			m = t
		case []any:
			if len(t) != 0 {
				return clientToolResultBody{}, ErrValidation
			}
			m = map[string]any{}
		default:
			return clientToolResultBody{}, ErrValidation
		}
		for k := range m {
			if !snapshotKeys[k] {
				return clientToolResultBody{}, ErrValidation
			}
		}
		out.Snapshot = m
	}
	if result, present := raw["result"]; present {
		out.HasResult = true
		out.Result = result
	}
	return out, nil
}

// ClientToolResults resumes a paused client action (v11
// AiClientActionService::prepareResult + the subsequent Run). It validates the
// body, finds and claims (pending→consumed) the action, checks ownership/snapshot/
// message limit, and returns the resume turn to pass to Run.
func (s *Service) ClientToolResults(ctx context.Context, owner ThreadOwner, body []byte) (*ResponseTurn, error) {
	req, err := parseClientToolResultBody(body)
	if err != nil {
		return nil, err
	}

	row, found, err := s.actions.Find(ctx, req.ActionID, req.ResponseID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, ErrNotFound
	}
	thread, err := s.threads.OwnedByID(ctx, owner, row.ThreadID)
	if err != nil {
		return nil, err
	}
	if thread == nil {
		return nil, ErrNotFound
	}
	if req.Action != row.Name {
		return nil, ErrValidation
	}

	var snapshot map[string]any
	if req.Snapshot != nil {
		snapshot, err = s.validateSnapshot(ctx, req.Snapshot)
		if err != nil {
			return nil, err
		}
	}
	if thread.MessageCount+1 > MaxMessages {
		return nil, ErrThreadMessageLimit
	}

	consumed, err := s.actions.Consume(ctx, row.ID)
	if err != nil {
		return nil, err
	}
	if !consumed {
		return nil, ErrClientActionConsumed
	}

	stored := parseJSONMap(row.StateJSON)
	agent := AgentStateFromMap(asMap(stored["agent"]))
	if row.Name == "confirm_version" && req.OK {
		agent.VersionConfirmed = true
	}

	tool := map[string]any{"ok": req.OK}
	if req.Status != "" {
		tool["status"] = req.Status
	}
	if snapshot != nil {
		tool["snapshot"] = snapshot
	}
	if req.HasResult && req.Result != nil {
		tool["result"] = truncateRunes(resultString(req.Result), MaxResultChars)
	}

	return &ResponseTurn{
		Owner:      owner,
		Request:    restoreRequest(stored["request"]),
		ResponseID: s.idGen("resp_"),
		ThreadID:   thread.ID,
		ThreadUID:  thread.UID,
		LedgerID:   0,
		Resume: &Resume{
			ActionRowID:        row.ID,
			PreviousResponseID: row.ResponseID,
			History:            historyFrom(stored["history"]),
			State:              agent,
			Calls:              int(toPositiveInt(stored["calls"])),
			ToolCallID:         stringField(stored["tool_call_id"]),
			ToolResult:         jsonString(tool),
		},
	}, nil
}

// validateSnapshot checks the client-reported snapshot against the catalog
// (v11 AiClientActionService::validateSnapshot). A field that is present with
// an invalid value (non-numeric, zero, negative, fractional) is rejected with
// ai_client_snapshot_invalid — it is never silently treated as "not provided"
// (v11 uses isset() to distinguish absent/null from present-but-invalid).
func (s *Service) validateSnapshot(ctx context.Context, snapshot map[string]any) (map[string]any, error) {
	vidVal, hasVariant := snapshot["variant_id"]
	if !hasVariant || vidVal == nil {
		if gVal, has := snapshot["playback_group_id"]; has && gVal != nil {
			return nil, ErrClientSnapshotInvalid
		}
		if eVal, has := snapshot["episode"]; has && eVal != nil {
			return nil, ErrClientSnapshotInvalid
		}
		return map[string]any{}, nil
	}
	vid, ok := positiveInt(vidVal)
	if !ok {
		return nil, ErrClientSnapshotInvalid
	}
	var gid, eid *int64
	if gVal, has := snapshot["playback_group_id"]; has && gVal != nil {
		g, ok := positiveInt(gVal)
		if !ok {
			return nil, ErrClientSnapshotInvalid
		}
		gid = &g
	}
	if eVal, has := snapshot["episode"]; has && eVal != nil {
		e, ok := positiveInt(eVal)
		if !ok {
			return nil, ErrClientSnapshotInvalid
		}
		eid = &e
	}
	target, err := s.variants.ValidateTarget(ctx, &vid, gid, eid)
	if err != nil {
		return nil, err
	}
	if target == nil {
		return nil, ErrClientSnapshotInvalid
	}
	return targetToMap(target), nil
}

// restoreRequest rebuilds a resume request from the stored request map (v11
// AiResponsesRequest::restore).
func restoreRequest(v any) Request {
	m := asMap(v)
	movie := asMap(m["movie"])
	context := asMap(m["context"])
	var clientTools []string
	for _, t := range stringSlice(m["client_tools"]) {
		if isClientTool(t) {
			clientTools = append(clientTools, t)
		}
	}
	return Request{
		Input:         "",
		SearchMode:    ModeThinking,
		Filter:        CatalogFilterFromArray(movie),
		MovieContext:  context,
		ClientTools:   clientTools,
		ClientContext: asMap(m["client_context"]),
		Movie:         movie,
	}
}

// historyFrom restores the stored model-message snapshot (v11
// AiClientActionService::history).
func historyFrom(v any) []Message {
	raw, ok := v.([]any)
	if !ok {
		return nil
	}
	var out []Message
	for _, e := range raw {
		m := asMap(e)
		role := stringField(m["role"])
		content := stringField(m["content"])
		if role == "" {
			continue
		}
		item := Message{Role: role, Content: content, ToolCallID: stringField(m["tool_call_id"])}
		if tcs, ok := m["tool_calls"].([]any); ok {
			for _, tc := range tcs {
				tcm := asMap(tc)
				id := stringField(tcm["id"])
				name := stringField(tcm["name"])
				if id == "" || name == "" {
					continue
				}
				item.ToolCalls = append(item.ToolCalls, ToolCall{ID: id, Name: name, Arguments: stringField(tcm["arguments"])})
			}
		}
		out = append(out, item)
	}
	return out
}

// parseJSONMap decodes a JSON object string into a map (empty on failure).
func parseJSONMap(raw string) map[string]any {
	var m map[string]any
	if err := json.Unmarshal([]byte(raw), &m); err != nil || m == nil {
		return map[string]any{}
	}
	return m
}

// asMap returns v as map[string]any (nil-safe).
func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{}
}

// resultString renders the client tool result body as a string (v11
// prepareResult result handling).
func resultString(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return jsonString(v)
}

// Feedback submits a response feedback / bug report (v11
// AiResponseFeedbackService::submit). It resolves the response to the caller's
// own thread (else 404), enforces the one-feedback-per-caller update-on-resubmit
// rule and the bug-report cap, and returns the stored row.
func (s *Service) Feedback(ctx context.Context, owner ThreadOwner, responseID string, body []byte) (*FeedbackRow, error) {
	fb, err := parseFeedbackBody(body)
	if err != nil {
		return nil, err
	}

	threadID, err := s.threads.ThreadIDByResponseID(ctx, responseID)
	if err != nil {
		return nil, err
	}
	owned, err := s.threads.OwnedByID(ctx, owner, threadID)
	if err != nil {
		return nil, err
	}
	if owned == nil {
		return nil, ErrNotFound
	}

	now := s.now().Format(DateTimeLayout)
	detail := fb.Detail
	build := func(id int64, createdAt string) *FeedbackRow {
		return &FeedbackRow{
			ID: id, ResponseID: responseID, ThreadID: threadID,
			UserID: owner.UserID, ClientID: owner.ClientID,
			Kind: fb.Kind, Rating: fb.Rating, Reason: fb.Reason,
			Detail: presentDetail(detail), CreatedAt: createdAt, UpdatedAt: now,
		}
	}

	if fb.Kind == KindFeedback {
		id, createdAt, found, err := s.feedback.FindFeedbackID(ctx, responseID, fb.Kind, owner)
		if err != nil {
			return nil, err
		}
		if found {
			if err := s.feedback.Update(ctx, id, fb.Rating, fb.Reason, detail); err != nil {
				return nil, err
			}
			// v11 re-reads the row after update, so created_at stays the original
			// insert time (only updated_at changes).
			return build(id, createdAt), nil
		}
		id, err = s.feedback.Insert(ctx, FeedbackInput{
			ResponseID: responseID, ThreadID: threadID,
			UserID: owner.UserID, ClientID: owner.ClientID,
			Kind: fb.Kind, Rating: fb.Rating, Reason: fb.Reason,
			Detail: detail, CreatedAt: now, UpdatedAt: now,
		})
		if err != nil {
			return nil, err
		}
		return build(id, now), nil
	}

	// bug_report: append-only, capped at MaxBugReports.
	count, err := s.feedback.CountBugReports(ctx, responseID, owner)
	if err != nil {
		return nil, err
	}
	if count >= MaxBugReports {
		return nil, ErrFeedbackLimit
	}
	id, err := s.feedback.Insert(ctx, FeedbackInput{
		ResponseID: responseID, ThreadID: threadID,
		UserID: owner.UserID, ClientID: owner.ClientID,
		Kind: fb.Kind, Rating: fb.Rating, Reason: fb.Reason,
		Detail: detail, CreatedAt: now, UpdatedAt: now,
	})
	if err != nil {
		return nil, err
	}
	return build(id, now), nil
}

// presentDetail renders the outward detail value (v11 present()): an empty
// detail serializes as an empty object `{}` (JSON), never null.
func presentDetail(detail map[string]any) map[string]any {
	if len(detail) == 0 {
		return map[string]any{}
	}
	return detail
}

// feedbackBody is the parsed feedback request body.
type feedbackBody struct {
	Kind   string
	Rating string
	Reason string
	Detail map[string]any
}

// maxDetailKeys / maxDetailValue bound the feedback detail object.
const (
	maxDetailKeys  = 20
	maxDetailValue = 200
)

// parseFeedbackBody shape-validates the feedback body (v11
// AiResponseFeedbackService::submit first block).
func parseFeedbackBody(body []byte) (feedbackBody, error) {
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return feedbackBody{}, ErrValidation
	}
	for k := range raw {
		switch k {
		case "kind", "rating", "reason", "detail":
		default:
			return feedbackBody{}, ErrValidation
		}
	}
	kind, _ := raw["kind"].(string)
	if kind != KindFeedback && kind != KindBugReport {
		return feedbackBody{}, ErrValidation
	}
	rating := ""
	if v, present := raw["rating"]; present && v != nil {
		r, ok := v.(string)
		if !ok || (r != "up" && r != "down") {
			return feedbackBody{}, ErrValidation
		}
		rating = r
	}
	reason := ""
	if v, present := raw["reason"]; present && v != nil {
		r, ok := v.(string)
		if !ok || len([]rune(r)) > MaxReason {
			return feedbackBody{}, ErrValidation
		}
		reason = strings.TrimSpace(stripTags(r))
	}
	if kind == KindFeedback && rating == "" && reason == "" {
		return feedbackBody{}, ErrValidation
	}
	detail, err := parseDetail(raw["detail"])
	if err != nil {
		return feedbackBody{}, ErrValidation
	}
	return feedbackBody{Kind: kind, Rating: rating, Reason: reason, Detail: detail}, nil
}

// parseDetail validates the feedback detail object (v11 detail()): a JSON
// object of scalar values (≤ 20 keys, string values ≤ 200 runes), or an empty
// JSON array (≡ no detail). A non-empty JSON array and any non-object value are
// rejected (v11 array_is_list && !== [] guard).
func parseDetail(v any) (map[string]any, error) {
	if v == nil {
		return nil, nil
	}
	switch t := v.(type) {
	case map[string]any:
		if len(t) > maxDetailKeys {
			return nil, ErrValidation
		}
		out := map[string]any{}
		for k, value := range t {
			if len([]rune(k)) > 40 || (value != nil && !isScalar(value)) {
				return nil, ErrValidation
			}
			if s, ok := value.(string); ok {
				out[k] = truncateRunes(stripTags(s), maxDetailValue)
			} else {
				out[k] = value
			}
		}
		return out, nil
	case []any:
		if len(t) == 0 {
			return nil, nil
		}
		return nil, ErrValidation
	default:
		return nil, ErrValidation
	}
}
