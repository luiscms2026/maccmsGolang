package responses

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/aichat/thread"
)

var (
	threadIDPattern = regexp.MustCompile(`^thr_[0-9a-f]{24}$`)
	responseIDPat   = regexp.MustCompile(`^resp_[0-9a-f]{24}$`)
	actionIDPattern = regexp.MustCompile(`^act_[0-9a-f]{24}$`)
)

// ValidClientID reports whether a guest X-Client-Id is well-formed
// (v11 AiThreadOwner::CLIENT_ID_PATTERN), shared with the thread slice.
var ValidClientID = thread.ValidClientID

// topKeys / movieScalarKeys / playbackKeys are the v11 AiResponsesRequest
// shape whitelists.
var topKeys = map[string]bool{
	"input": true, "model": true, "previous_response_id": true, "stream": true,
	"tools": true, "client_context": true, "metadata": true, "movie": true,
}

var movieScalarKeys = map[string]bool{
	"kind": true, "year": true, "area": true, "language": true, "genre": true,
	"person_name": true, "person_role": true, "search_fields": true,
	"relation_type": true, "seed_query": true, "seed_variant_id": true,
	"same_kind": true, "sort": true, "playable": true, "suggested_plan": true,
}

var playbackKeys = map[string]bool{
	"variant_id": true, "playback_group_id": true, "episode": true, "status": true,
}

// ParseRequest parses and shape-validates a /api/ai/responses body (v11
// AiResponsesRequest::fromBody). It returns ErrValidation (validation_failed)
// on any shape error. Only the shape is validated here; the gate (enabled /
// length / rate limit / captcha / budget) is a separate slice.
func ParseRequest(body []byte) (Request, error) {
	var raw map[string]any
	if err := json.Unmarshal(body, &raw); err != nil {
		return Request{}, ErrValidation
	}
	for k := range raw {
		if !topKeys[k] {
			return Request{}, ErrValidation
		}
	}
	input, ok := raw["input"].(string)
	if !ok {
		return Request{}, ErrValidation
	}

	meta, ok := raw["metadata"].(map[string]any)
	if raw["metadata"] == nil {
		meta = map[string]any{}
		ok = true
	}
	if !ok {
		return Request{}, ErrValidation
	}
	mode := ModeFast
	if v, present := meta["search_mode"]; present && v != nil {
		m, ok := v.(string)
		if !ok || (m != ModeFast && m != ModeThinking) {
			return Request{}, ErrValidation
		}
		mode = m
	}
	threadID, err := optionalID(meta["thread_id"], threadIDPattern)
	if err != nil {
		return Request{}, ErrValidation
	}
	prevID, err := optionalID(raw["previous_response_id"], responseIDPat)
	if err != nil {
		return Request{}, ErrValidation
	}

	movie, ok := raw["movie"].(map[string]any)
	if raw["movie"] == nil {
		movie = map[string]any{}
		ok = true
	}
	if !ok {
		return Request{}, ErrValidation
	}
	context := map[string]any{}
	for key, value := range movie {
		if key == "exclude_ids" {
			ids, ok := value.([]any)
			if !ok || len(ids) > MaxExclude {
				return Request{}, ErrValidation
			}
			for _, id := range ids {
				if !isJSONInt(id) {
					return Request{}, ErrValidation
				}
			}
			context[key] = value
			continue
		}
		if !movieScalarKeys[key] || (value != nil && !isScalar(value)) {
			return Request{}, ErrValidation
		}
		if key == "playable" && value != nil {
			if _, ok := value.(bool); !ok {
				return Request{}, ErrValidation
			}
		}
		if s, ok := value.(string); ok && s != "" {
			context[key] = truncateRunes(s, 100)
		} else if value != nil {
			context[key] = value
		}
	}

	clientTools, err := parseClientTools(raw["tools"])
	if err != nil {
		return Request{}, ErrValidation
	}
	clientContext, err := parseClientContext(raw["client_context"])
	if err != nil {
		return Request{}, ErrValidation
	}

	return Request{
		Input:              strings.TrimSpace(input),
		SearchMode:         mode,
		ThreadID:           threadID,
		PreviousResponseID: prevID,
		Filter:             CatalogFilterFromArray(movie),
		MovieContext:       context,
		ClientTools:        clientTools,
		ClientContext:      clientContext,
		Movie:              movie,
	}, nil
}

// optionalID validates an optional id against pattern (v11 optionalId): null or
// an empty string is "not provided"; any non-string value or a string not
// matching the pattern is validation_failed.
func optionalID(v any, pattern *regexp.Regexp) (string, error) {
	if v == nil {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", ErrValidation
	}
	if s == "" {
		return "", nil
	}
	if !pattern.MatchString(s) {
		return "", ErrValidation
	}
	return s, nil
}

// isScalar reports whether v is a JSON scalar (string/number/bool).
func isScalar(v any) bool {
	switch v.(type) {
	case string, float64, bool, json.Number:
		return true
	default:
		return false
	}
}

// parseClientTools parses the `tools` whitelist (v11 clientTools): nil → empty;
// array ≤ maxClientTools; each item a string name or {type:"client", name}
// from the registered set; duplicates dropped.
func parseClientTools(v any) ([]string, error) {
	if v == nil {
		return nil, nil
	}
	arr, ok := v.([]any)
	if !ok || len(arr) > maxClientTools {
		return nil, ErrValidation
	}
	var names []string
	seen := map[string]bool{}
	for _, item := range arr {
		name := ""
		switch t := item.(type) {
		case string:
			name = t
		case map[string]any:
			for k := range t {
				if k != "type" && k != "name" {
					return nil, ErrValidation
				}
			}
			if typ, present := t["type"]; present && typ != nil && typ != "client" {
				return nil, ErrValidation
			}
			name, _ = t["name"].(string)
		default:
			return nil, ErrValidation
		}
		if !isClientTool(name) {
			return nil, ErrValidation
		}
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	return names, nil
}

// parseClientContext parses `client_context` (v11 clientContext): {page?,
// playback?{variant_id,playback_group_id,episode,status}} with scalar values.
func parseClientContext(v any) (map[string]any, error) {
	if v == nil {
		return nil, nil
	}
	ctx, ok := v.(map[string]any)
	if !ok {
		return nil, ErrValidation
	}
	for k := range ctx {
		if k != "page" && k != "playback" {
			return nil, ErrValidation
		}
	}
	out := map[string]any{}
	if page, present := ctx["page"]; present && page != nil {
		s, ok := page.(string)
		if !ok {
			return nil, ErrValidation
		}
		out["page"] = truncateRunes(s, 60)
	}
	if pb, present := ctx["playback"]; present && pb != nil {
		pbm, ok := pb.(map[string]any)
		if !ok {
			return nil, ErrValidation
		}
		for k := range pbm {
			if !playbackKeys[k] {
				return nil, ErrValidation
			}
		}
		inner := map[string]any{}
		for k, value := range pbm {
			if value != nil && !isScalar(value) {
				return nil, ErrValidation
			}
			if s, ok := value.(string); ok {
				inner[k] = truncateRunes(s, 40)
			} else {
				inner[k] = value
			}
		}
		out["playback"] = inner
	}
	return out, nil
}
