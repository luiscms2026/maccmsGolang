package taskboard

import (
	"context"
	"encoding/json"
	"regexp"
)

// AI response feedback kind values (v11 AiResponseFeedbackService::KIND_*).
const (
	// KindFeedback is a rating/reason on an answer; one row per caller per
	// response, overwritten on re-submit.
	KindFeedback = "feedback"
	// KindBugReport is a bug report; each one is a new row, capped per response.
	KindBugReport = "bug_report"
)

// Feedback admin-list limits (v11 AiResponseFeedbackService).
const (
	// FeedbackPerPageDefault is the page size when per_page is omitted.
	FeedbackPerPageDefault = 20
	// FeedbackPerPageMax is the largest accepted per_page.
	FeedbackPerPageMax = 100
	// AnswerTruncate is the answer preview length in runes (mb_substr(..., 0, 200)).
	AnswerTruncate = 200
)

// responseIDPattern is the v11 response_id shape (^resp_[0-9a-f]{24}$).
var responseIDPattern = regexp.MustCompile(`^resp_[0-9a-f]{24}$`)

// FeedbackQuery is the admin-list filter (v11 adminList() parameters). Page and
// PerPage are 1-based; nil means "use the default" (1 and 20 respectively), a
// non-nil value is validated strictly (page < 1, per_page < 1 or > 100 are
// validation_failed). Kind, Rating and ResponseID are optional filters (nil =
// no filter).
type FeedbackQuery struct {
	Page       *int
	PerPage    *int
	Kind       *string
	Rating     *string
	ResponseID *string
}

// FeedbackListQuery is the resolved filter handed to FeedbackRepository.List:
// Page/PerPage are concrete (already defaulted and validated), the optional
// filters are still nilable.
type FeedbackListQuery struct {
	Page       int
	PerPage    int
	Kind       *string
	Rating     *string
	ResponseID *string
}

// FeedbackRow is one raw ai_response_feedback row read by the admin list. The
// columns not surfaced (thread_id, client_id) are omitted.
type FeedbackRow struct {
	ID         int64
	ResponseID string
	Kind       string
	Rating     string
	Reason     string
	Detail     *string
	UserID     int64
	CreatedAt  string
	UpdatedAt  string
}

// FeedbackItem is one outward feedback row: the present() columns plus the
// submitting user id and the (truncated) assistant answer.
type FeedbackItem struct {
	ID         int64   `json:"id"`
	ResponseID string  `json:"response_id"`
	Kind       string  `json:"kind"`
	Rating     *string `json:"rating"`
	Reason     string  `json:"reason"`
	Detail     any     `json:"detail"`
	UserID     int64   `json:"user_id"`
	Answer     string  `json:"answer"`
	CreatedAt  string  `json:"created_at"`
	UpdatedAt  string  `json:"updated_at"`
}

// FeedbackPage is the admin-list result (v11 adminList() return shape).
type FeedbackPage struct {
	Items   []FeedbackItem `json:"items"`
	Page    int            `json:"page"`
	PerPage int            `json:"per_page"`
	Total   int            `json:"total"`
}

// FeedbackService implements the read-only admin feedback list slice
// (v11 AiResponseFeedbackService::adminList).
type FeedbackService struct {
	repo FeedbackRepository
}

// NewFeedback returns a FeedbackService backed by repo.
func NewFeedback(repo FeedbackRepository) *FeedbackService {
	return &FeedbackService{repo: repo}
}

// AdminList implements GET /admin/ai-feedback (v11 adminList(), :101): validate
// the filter (unknown keys are rejected by the HTTP binder, not here), apply
// the page/per_page/kind/rating/response_id rules, list rows id DESC, and join
// the truncated assistant answer. page and per_page default to 1 and 20 when 0;
// page < 1, per_page < 1 or per_page > 100, an invalid kind/rating or a
// response_id that does not match resp_[0-9a-f]{24} are validation_failed.
func (s *FeedbackService) AdminList(ctx context.Context, q FeedbackQuery) (FeedbackPage, error) {
	page := 1
	if q.Page != nil {
		page = *q.Page
	}
	perPage := FeedbackPerPageDefault
	if q.PerPage != nil {
		perPage = *q.PerPage
	}
	if page < 1 || perPage < 1 || perPage > FeedbackPerPageMax {
		return FeedbackPage{}, ErrValidation
	}
	if q.Kind != nil && *q.Kind != KindFeedback && *q.Kind != KindBugReport {
		return FeedbackPage{}, ErrValidation
	}
	if q.Rating != nil && *q.Rating != "up" && *q.Rating != "down" {
		return FeedbackPage{}, ErrValidation
	}
	if q.ResponseID != nil && !responseIDPattern.MatchString(*q.ResponseID) {
		return FeedbackPage{}, ErrValidation
	}

	rows, total, err := s.repo.ListFeedback(ctx, FeedbackListQuery{
		Page:       page,
		PerPage:    perPage,
		Kind:       q.Kind,
		Rating:     q.Rating,
		ResponseID: q.ResponseID,
	})
	if err != nil {
		return FeedbackPage{}, err
	}
	items, err := s.present(ctx, rows)
	if err != nil {
		return FeedbackPage{}, err
	}
	return FeedbackPage{Items: items, Page: page, PerPage: perPage, Total: total}, nil
}

// present resolves the assistant answer for each row and formats the outward
// items.
func (s *FeedbackService) present(ctx context.Context, rows []FeedbackRow) ([]FeedbackItem, error) {
	// De-duplicate the response ids before the join, mirroring v11
	// array_unique(array_column($rows, 'response_id')).
	seen := make(map[string]struct{}, len(rows))
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		if _, dup := seen[r.ResponseID]; dup {
			continue
		}
		seen[r.ResponseID] = struct{}{}
		ids = append(ids, r.ResponseID)
	}

	answers, err := s.repo.AnswerContent(ctx, ids)
	if err != nil {
		return nil, err
	}

	items := make([]FeedbackItem, len(rows))
	for i, r := range rows {
		var rating *string
		if r.Rating != "" {
			rating = &r.Rating
		}
		items[i] = FeedbackItem{
			ID:         r.ID,
			ResponseID: r.ResponseID,
			Kind:       r.Kind,
			Rating:     rating,
			Reason:     r.Reason,
			Detail:     decodeDetail(r.Detail),
			UserID:     r.UserID,
			Answer:     truncateRunes(answers[r.ResponseID], AnswerTruncate),
			CreatedAt:  r.CreatedAt,
			UpdatedAt:  r.UpdatedAt,
		}
	}
	return items, nil
}

// decodeDetail mirrors v11 present(): a non-empty JSON array/object is decoded,
// anything else (empty array, empty object, scalar, invalid JSON, null) is the
// empty object.
func decodeDetail(raw *string) any {
	if raw == nil {
		return map[string]any{}
	}
	var v any
	if err := json.Unmarshal([]byte(*raw), &v); err == nil {
		switch t := v.(type) {
		case map[string]any:
			if len(t) > 0 {
				return t
			}
		case []any:
			if len(t) > 0 {
				return t
			}
		}
	}
	return map[string]any{}
}
