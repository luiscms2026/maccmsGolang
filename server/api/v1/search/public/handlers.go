package public

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/search/history"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/hot"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/hotflow"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/rebuild"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/recommend"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/recommendflow"
	searchsvc "github.com/flipped-aurora/gin-vue-admin/server/service/search/service"
	"github.com/flipped-aurora/gin-vue-admin/server/service/search/suggestflow"
	"github.com/gin-gonic/gin"
)

// ——— DTO shapes (v11 controller projections) ———

// searchItem is one merged search result item (v11 SearchService::formatItem).
// searchsvc.Item already carries the wire JSON tags; the paginated envelope
// serializes it directly.
type searchItem = searchsvc.Item

// suggestItemDTO is the v11 formatSuggestItem shape {id, module, name, pic}.
// name/pic are empty: the suggestflow slice returns only the ordered {mid,id}
// candidates, and the per-row name/pic enrichment is left unwired here.
type suggestItemDTO struct {
	ID     int32  `json:"id"`
	Module string `json:"module"`
	Name   string `json:"name"`
	Pic    string `json:"pic"`
}

// hotWordDTO is one hot-search entry {keyword, count}.
type hotWordDTO struct {
	Keyword string `json:"keyword"`
	Count   int    `json:"count"`
}

// historyItemDTO is one search-history entry (v11 userHistory):
// {keyword, mid, lang, created_at}.
type historyItemDTO struct {
	Keyword   string  `json:"keyword"`
	Mid       int     `json:"mid"`
	Lang      string  `json:"lang"`
	CreatedAt *string `json:"created_at"`
}

// recommendItemDTO is one recommend item. The recommendflow slice returns
// {id, type_id, name, pic, score}; the per-module extras v11 formatItem adds
// (vod year/area/remarks/duration, art/manga author/serial/remarks) are not
// produced by the slice and are left unwired here.
type recommendItemDTO struct {
	ID     int32   `json:"id"`
	TypeID int16   `json:"type_id"`
	Name   string  `json:"name"`
	Pic    string  `json:"pic"`
	Score  float64 `json:"score"`
}

const timeLayout = "2006-01-02 15:04:05"

// ——— handlers ———

// Search handles GET /api/search: bind the raw query map plus identity inputs,
// delegate to SearchService.Search (guard + 三级降级 + validation), and render
// the paginated envelope. Error codes map 1:1 from the service.
func (a *Api) Search(c *gin.Context) {
	tid := traceID(c)

	uid, ok := a.userID(c, tid)
	if !ok {
		return
	}

	lang := a.lang(c)

	if a.search == nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, 0, tid)
		return
	}

	res, err := a.search.Search(c.Request.Context(), searchsvc.Input{
		Raw:         queryMap(c),
		UserID:      uid,
		IP:          clientIP(c),
		Lang:        lang,
		VerifyToken: c.GetHeader("X-Verify-Token"),
	})
	if err != nil {
		code, retry := mapSearchError(err)
		a.writeError(c, statusFor(code), code, retry, tid)
		return
	}

	if lang != "" {
		c.Header("Content-Language", lang)
	}
	items := res.Items
	if items == nil {
		items = []searchsvc.Item{}
	}
	a.writePaginated(c, items, res.Page, res.PerPage, res.Total, tid)
}

// Suggest handles GET /api/search/suggest. The checks run in the v11 order —
// module allow-list (controller SearchSuggestValidate) → request-key whitelist
// → empty-wd 422 → search.enabled 403 — before delegating to
// suggestflow.Suggest (min-length / rate limit → empty list) and rendering
// {items}.
func (a *Api) Suggest(c *gin.Context) {
	tid := traceID(c)

	// 1. module allow-list (v11 SearchSuggestValidate `in:` rule, runs in the
	//    controller before the service): a present-but-unknown module (including
	//    the empty string) is validation_failed, not silently "all".
	if module, present := c.GetQuery("module"); present {
		if _, ok := suggestAllowedModules[module]; !ok {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, 0, tid)
			return
		}
	}

	// 2. request-key whitelist (wd/module/lang; unknown key → 422).
	for k := range c.Request.URL.Query() {
		if _, ok := suggestAllowedKeys[k]; !ok {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, 0, tid)
			return
		}
	}

	// 3. empty wd → 422 BEFORE the search.enabled switch (v11 suggest() runs
	//    assertKeyword before assertEnabled, so a disabled search with an empty
	//    keyword is still a validation failure, not a 403).
	if strings.Trim(c.Query("wd"), phpTrimChars) == "" {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, 0, tid)
		return
	}

	// 4. search.enabled switch (fail-closed when no checker is wired).
	if !a.searchEnabled(c.Request.Context()) {
		a.writeError(c, http.StatusForbidden, codeSearchDisabled, 0, tid)
		return
	}

	uid, ok := a.userID(c, tid)
	if !ok {
		return
	}

	lang := a.lang(c)

	if a.suggest == nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, 0, tid)
		return
	}

	res, err := a.suggest.Suggest(c.Request.Context(), suggestflow.Input{
		Wd:        c.Query("wd"),
		Module:    c.Query("module"),
		Lang:      lang,
		IP:        clientIP(c),
		VisitorID: visitorID(uid, c.GetHeader("user-agent")),
	})
	if err != nil {
		if suggestflow.Code(err) != "" {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, 0, tid)
			return
		}
		a.writeError(c, http.StatusInternalServerError, codeInternalError, 0, tid)
		return
	}

	if lang != "" {
		c.Header("Content-Language", lang)
	}
	a.writeOK(c, gin.H{"items": toSuggestDTOs(res.Items)}, tid)
}

// Hot handles GET /api/search/hot: validate limit 1..50 / days 1..365, then
// delegate to hotflow.Hot (search.enabled gate inside) and render
// {items, config_items}.
func (a *Api) Hot(c *gin.Context) {
	tid := traceID(c)

	limit, ok := intQuery(c, "limit", hot.DefaultLimit, hot.MinLimit, 50)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, 0, tid)
		return
	}
	days, ok := intQuery(c, "days", hot.DefaultDays, hot.MinDays, 365)
	if !ok {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, 0, tid)
		return
	}

	if a.hot == nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, 0, tid)
		return
	}

	res, err := a.hot.Hot(c.Request.Context(), limit, days)
	if err != nil {
		if code := hotflow.Code(err); code != "" {
			a.writeError(c, statusFor(code), code, 0, tid)
			return
		}
		a.writeError(c, http.StatusInternalServerError, codeInternalError, 0, tid)
		return
	}

	a.writeOK(c, gin.H{
		"items":        toHotWordDTOs(res.Items),
		"config_items": toHotWordDTOs(res.ConfigItems),
	}, tid)
}

// History handles GET /api/search/history: enforce the search.enabled switch,
// then delegate to history.UserHistory (guest → empty list) and render {items}.
func (a *Api) History(c *gin.Context) {
	tid := traceID(c)

	if !a.searchEnabled(c.Request.Context()) {
		a.writeError(c, http.StatusForbidden, codeSearchDisabled, 0, tid)
		return
	}

	uid, ok := a.userID(c, tid)
	if !ok {
		return
	}

	if a.history == nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, 0, tid)
		return
	}

	items, err := a.history.UserHistory(c.Request.Context(), uid, history.DefaultLimit)
	if err != nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, 0, tid)
		return
	}

	a.writeOK(c, gin.H{"items": toHistoryDTOs(items)}, tid)
}

// ClearHistory handles DELETE /api/search/history: enforce the search.enabled
// switch, then delegate to history.ClearUserHistory. A guest (userID<=0) is a
// no-op and the endpoint still returns 204.
func (a *Api) ClearHistory(c *gin.Context) {
	tid := traceID(c)

	if !a.searchEnabled(c.Request.Context()) {
		a.writeError(c, http.StatusForbidden, codeSearchDisabled, 0, tid)
		return
	}

	uid, ok := a.userID(c, tid)
	if !ok {
		return
	}

	if a.history == nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, 0, tid)
		return
	}

	if err := a.history.ClearUserHistory(c.Request.Context(), uid); err != nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, 0, tid)
		return
	}

	a.writeNoContent(c, tid)
}

// Recommend handles GET /api/recommend: enforce the request-key whitelist
// (limit/mid), shape-validate limit (integer) and mid (integer + in:1,2,12),
// then delegate to recommendflow.List (mid → 422, rate limit → 429, limit
// clamp <1→12 / >30→30) and render the {items: [...]} object — v11
// RecommendService::list() returns ['items' => $items] and the controller
// wraps it verbatim (data.items, not a bare array).
func (a *Api) Recommend(c *gin.Context) {
	tid := traceID(c)

	for k := range c.Request.URL.Query() {
		if _, ok := recommendAllowedKeys[k]; !ok {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, 0, tid)
			return
		}
	}

	limit := recommend.DefaultLimit
	if v, present := c.GetQuery("limit"); present {
		n, err := strconv.Atoi(v)
		if err != nil {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, 0, tid)
			return
		}
		limit = n
	}

	mid := recommend.MIDVod
	if v, present := c.GetQuery("mid"); present {
		n, err := strconv.Atoi(v)
		if err != nil {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, 0, tid)
			return
		}
		mid = n
	}
	if !recommend.ValidMid(mid) {
		a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, 0, tid)
		return
	}

	uid, ok := a.userID(c, tid)
	if !ok {
		return
	}
	var userID *int64
	if uid > 0 {
		userID = &uid
	}

	if a.recommend == nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, 0, tid)
		return
	}

	items, err := a.recommend.List(c.Request.Context(), rateLimitBucket(clientIP(c)), userID, limit, mid)
	if err != nil {
		switch {
		case recommend.Code(err) != "":
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, 0, tid)
		case recommendflow.Code(err) != "":
			a.writeError(c, http.StatusTooManyRequests, codeTooManyRequests, recommendflow.RetryAfterSeconds(err), tid)
		default:
			a.writeError(c, http.StatusInternalServerError, codeInternalError, 0, tid)
		}
		return
	}

	a.writeOK(c, gin.H{"items": toRecommendDTOs(items)}, tid)
}

// ——— DTO projections ———

func toSuggestDTOs(items []suggestflow.Item) []suggestItemDTO {
	out := make([]suggestItemDTO, 0, len(items))
	for _, it := range items {
		out = append(out, suggestItemDTO{
			ID:     it.ID,
			Module: rebuild.ModuleForMid(it.Mid),
		})
	}
	return out
}

func toHotWordDTOs(items []hot.HotWord) []hotWordDTO {
	out := make([]hotWordDTO, 0, len(items))
	for _, it := range items {
		out = append(out, hotWordDTO{Keyword: it.Keyword, Count: it.Count})
	}
	return out
}

func toHistoryDTOs(items []history.Item) []historyItemDTO {
	out := make([]historyItemDTO, 0, len(items))
	for _, it := range items {
		var createdAt *string
		if it.CreatedAt != nil {
			s := it.CreatedAt.Format(timeLayout)
			createdAt = &s
		}
		out = append(out, historyItemDTO{
			Keyword:   it.Keyword,
			Mid:       it.Mid,
			Lang:      it.Lang,
			CreatedAt: createdAt,
		})
	}
	return out
}

func toRecommendDTOs(items []recommend.Item) []recommendItemDTO {
	out := make([]recommendItemDTO, 0, len(items))
	for _, it := range items {
		out = append(out, recommendItemDTO{
			ID:     it.ID,
			TypeID: it.TypeID,
			Name:   it.Name,
			Pic:    it.Pic,
			Score:  it.Score,
		})
	}
	return out
}
