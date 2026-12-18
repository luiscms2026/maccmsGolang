package public

import (
	"net/http"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/links"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/publicapi"
	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/topicrecommend"
	"github.com/gin-gonic/gin"
)

// ——— DTO projections (v11 controller output shapes, snake_case keys) ———

// listItemDTO is one public list item, projecting publicapi.Item minus the
// cross-domain fields (i18n fallbacks, pic/author/remarks/blurb/letter/type_id_1
// are not modelled by the service slice). Up/Down/ScoreNum are carried because
// the service exposes them on the shared Item shape.
type listItemDTO struct {
	ID        int32   `json:"id"`
	TypeID    int32   `json:"type_id"`
	Name      string  `json:"name"`
	Sub       string  `json:"sub"`
	En        string  `json:"en"`
	Hits      int32   `json:"hits"`
	HitsDay   int32   `json:"hits_day"`
	HitsWeek  int32   `json:"hits_week"`
	HitsMonth int32   `json:"hits_month"`
	Up        int32   `json:"up"`
	Down      int32   `json:"down"`
	Score     float64 `json:"score"`
	ScoreNum  int32   `json:"score_num"`
	PageCount int32   `json:"page_count"`
	UpdatedAt string  `json:"updated_at"`
}

// pageMetaDTO is one article page descriptor.
type pageMetaDTO struct {
	Page  int    `json:"page"`
	Title string `json:"title"`
}

// detailDTO is the public detail view: the list-item fields plus the password
// lock (PwdSet/Restricted) and, for art, the per-page descriptors.
type detailDTO struct {
	listItemDTO
	PwdSet     bool          `json:"pwd_set"`
	Restricted bool          `json:"restricted"`
	Pages      []pageMetaDTO `json:"pages"`
}

// articlePageDTO is the single article page (publicapi.ArticlePage).
type articlePageDTO struct {
	Page       int    `json:"page"`
	PageCount  int    `json:"page_count"`
	Title      string `json:"title"`
	Note       string `json:"note"`
	Content    string `json:"content"`
	Restricted bool   `json:"restricted"`
	Prev       *int   `json:"prev"`
	Next       *int   `json:"next"`
}

// hitDTO is the post-increment hit snapshot (v11 ArtCounterService::hit).
type hitDTO struct {
	Hits      int32 `json:"hits"`
	HitsDay   int32 `json:"hits_day"`
	HitsWeek  int32 `json:"hits_week"`
	HitsMonth int32 `json:"hits_month"`
}

// linkDTO is one public friend-link item (v11 formatPublicItem).
type linkDTO struct {
	ID           int32  `json:"id"`
	Type         int8   `json:"type"`
	Name         string `json:"name"`
	NameFallback bool   `json:"name_fallback"`
	URL          string `json:"url"`
	Logo         string `json:"logo"`
	Sort         int16  `json:"sort"`
}

// recommendItemDTO mirrors topicrecommend.Item with the v11 datetime string
// for updated_at (null for a placeholder).
type recommendItemDTO struct {
	ID            int32   `json:"id"`
	Name          string  `json:"name"`
	NameFallback  bool    `json:"name_fallback"`
	En            string  `json:"en"`
	Sub           string  `json:"sub"`
	SubFallback   bool    `json:"sub_fallback"`
	Letter        string  `json:"letter"`
	Color         string  `json:"color"`
	Blurb         string  `json:"blurb"`
	BlurbFallback bool    `json:"blurb_fallback"`
	Remarks       string  `json:"remarks"`
	Pic           string  `json:"pic"`
	PicThumb      string  `json:"pic_thumb"`
	Score         float64 `json:"score"`
	Hits          int64   `json:"hits"`
	HitsDay       int64   `json:"hits_day"`
	HitsWeek      int64   `json:"hits_week"`
	HitsMonth     int64   `json:"hits_month"`
	UpdatedAt     *string `json:"updated_at"`
	Empty         bool    `json:"empty"`
}

// ——— handlers ———

// handleList handles GET /api/{kind}s: parse the whitelisted query into
// ListFilter/ListQuery, delegate to CatalogService.List, and render the
// paginated envelope.
func (a *Api) handleList(kind publicapi.Kind) gin.HandlerFunc {
	return func(c *gin.Context) {
		tid := traceID(c)

		for k := range c.Request.URL.Query() {
			if !listAllowedKey(k) {
				a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
				return
			}
		}

		var f publicapi.ListFilter
		if v, present, ok := a.intQuery32(c, "type_id", tid); !ok {
			return
		} else if present {
			f.TypeID = &v
		}
		if lv, present, ok := a.intQuery8(c, "level", tid); !ok {
			return
		} else if present {
			f.Level = &lv
		}
		if wd, present := c.GetQuery("wd"); present {
			f.Wd = &wd
		}

		q := publicapi.ListQuery{Page: 1, PerPage: 20}
		if v, present, ok := a.intQuery32(c, "page", tid); !ok {
			return
		} else if present {
			q.Page = int(v)
		}
		if v, present, ok := a.intQuery32(c, "per_page", tid); !ok {
			return
		} else if present {
			q.PerPage = int(v)
		}
		q.Order = c.Query("order")
		q.Sort = c.Query("sort")

		if a.catalog == nil {
			a.writeError(c, http.StatusInternalServerError, codeInternalError, tid)
			return
		}

		res, err := a.catalog.List(c.Request.Context(), kind, f, q)
		if err != nil {
			a.writeServiceError(c, publicapi.Code(err), tid)
			return
		}

		a.langHeader(c)
		a.writePaginated(c, toListItems(res.Items), res.Page, res.PerPage, res.Total, tid)
	}
}

// handleDetail handles GET /api/{kind}s/:id: delegate to CatalogService.Detail
// and render the detail envelope; invisible/missing -> not_found.
func (a *Api) handleDetail(kind publicapi.Kind) gin.HandlerFunc {
	return func(c *gin.Context) {
		tid := traceID(c)

		id, ok := a.pathID(c, tid)
		if !ok {
			return
		}
		identity, ok := a.identity(c, tid)
		if !ok {
			return
		}

		if a.catalog == nil {
			a.writeError(c, http.StatusInternalServerError, codeInternalError, tid)
			return
		}

		d, err := a.catalog.Detail(c.Request.Context(), kind, id, identity)
		if err != nil {
			a.writeServiceError(c, publicapi.Code(err), tid)
			return
		}

		a.langHeader(c)
		a.writeOK(c, toDetailDTO(d), tid)
	}
}

// handleArticlePage handles GET /api/arts/:id/pages/:page (art only).
func (a *Api) handleArticlePage(c *gin.Context) {
	tid := traceID(c)

	id, ok := a.pathID(c, tid)
	if !ok {
		return
	}
	page, ok := a.pathPage(c, tid)
	if !ok {
		return
	}
	identity, ok := a.identity(c, tid)
	if !ok {
		return
	}

	if a.catalog == nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, tid)
		return
	}

	p, err := a.catalog.ArticlePage(c.Request.Context(), id, page, identity)
	if err != nil {
		a.writeServiceError(c, publicapi.Code(err), tid)
		return
	}

	a.langHeader(c)
	a.writeOK(c, toArticlePageDTO(p), tid)
}

// handleHit handles POST /api/{kind}s/:id/hit: delegate to CatalogService.Hit
// and render the four-counter snapshot; invisible/missing -> not_found.
func (a *Api) handleHit(kind publicapi.Kind) gin.HandlerFunc {
	return func(c *gin.Context) {
		tid := traceID(c)

		id, ok := a.pathID(c, tid)
		if !ok {
			return
		}

		if a.catalog == nil {
			a.writeError(c, http.StatusInternalServerError, codeInternalError, tid)
			return
		}

		snap, err := a.catalog.Hit(c.Request.Context(), kind, id)
		if err != nil {
			a.writeServiceError(c, publicapi.Code(err), tid)
			return
		}

		a.writeOK(c, hitDTO{Hits: snap.Hits, HitsDay: snap.HitsDay, HitsWeek: snap.HitsWeek, HitsMonth: snap.HitsMonth}, tid)
	}
}

// handleDigg handles POST /api/{kind}s/:id/digg: validate {direction} (up/down/
// cancel, no unknown keys), delegate to CatalogService.Digg, and respond 204
// (with the v11 digg cookie when the vote actually changed).
func (a *Api) handleDigg(kind publicapi.Kind) gin.HandlerFunc {
	return func(c *gin.Context) {
		tid := traceID(c)

		id, ok := a.pathID(c, tid)
		if !ok {
			return
		}

		raw, ok := a.strictBody(c, tid)
		if !ok {
			return
		}
		if !a.rejectUnknownBodyKeys(c, raw, tid, "direction") {
			return
		}
		dirRaw, present := raw["direction"]
		if !present {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
			return
		}
		dir, ok := stringBodyField(dirRaw)
		if !ok {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
			return
		}
		direction := publicapi.Direction(dir)
		if direction != publicapi.DirectionUp && direction != publicapi.DirectionDown && direction != publicapi.DirectionCancel {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
			return
		}

		identity, ok := a.identity(c, tid)
		if !ok {
			return
		}

		if a.catalog == nil {
			a.writeError(c, http.StatusInternalServerError, codeInternalError, tid)
			return
		}

		delta, err := a.catalog.Digg(c.Request.Context(), kind, id, direction, identity)
		if err != nil {
			a.writeServiceError(c, publicapi.Code(err), tid)
			return
		}

		if delta.Up != 0 || delta.Down != 0 {
			a.attachDiggCookie(c, kind, id)
		}
		a.writeNoContent(c, tid)
	}
}

// handleScore handles POST /api/{kind}s/:id/score: validate {score} (positive
// integer 1..maxScoreValue, no unknown keys), delegate to CatalogService.Score,
// and respond 204.
func (a *Api) handleScore(kind publicapi.Kind) gin.HandlerFunc {
	return func(c *gin.Context) {
		tid := traceID(c)

		id, ok := a.pathID(c, tid)
		if !ok {
			return
		}

		raw, ok := a.strictBody(c, tid)
		if !ok {
			return
		}
		if !a.rejectUnknownBodyKeys(c, raw, tid, "score") {
			return
		}
		scoreRaw, present := raw["score"]
		if !present {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
			return
		}
		value, ok := int32BodyField(scoreRaw)
		if !ok || value < 1 {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
			return
		}

		identity, ok := a.identity(c, tid)
		if !ok {
			return
		}

		if a.catalog == nil {
			a.writeError(c, http.StatusInternalServerError, codeInternalError, tid)
			return
		}

		if _, err := a.catalog.Score(c.Request.Context(), kind, id, value, identity); err != nil {
			a.writeServiceError(c, publicapi.Code(err), tid)
			return
		}

		a.writeNoContent(c, tid)
	}
}

// handleVerifyPassword handles POST /api/{kind}s/:id/password (art/manga):
// validate {pwd} (non-empty string ≤10 runes, no unknown keys), delegate to
// CatalogService.VerifyPassword, and render {unlocked:true} on success.
func (a *Api) handleVerifyPassword(kind publicapi.Kind) gin.HandlerFunc {
	return func(c *gin.Context) {
		tid := traceID(c)

		id, ok := a.pathID(c, tid)
		if !ok {
			return
		}

		raw, ok := a.strictBody(c, tid)
		if !ok {
			return
		}
		if !a.rejectUnknownBodyKeys(c, raw, tid, "pwd") {
			return
		}
		pwdRaw, present := raw["pwd"]
		if !present {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
			return
		}
		pwd, ok := stringBodyField(pwdRaw)
		if !ok || pwd == "" || len([]rune(pwd)) > 10 {
			a.writeError(c, http.StatusUnprocessableEntity, codeValidationFailed, tid)
			return
		}

		identity, ok := a.identity(c, tid)
		if !ok {
			return
		}

		if a.catalog == nil {
			a.writeError(c, http.StatusInternalServerError, codeInternalError, tid)
			return
		}

		if err := a.catalog.VerifyPassword(c.Request.Context(), kind, id, pwd, identity); err != nil {
			a.writeServiceError(c, publicapi.Code(err), tid)
			return
		}

		a.writeOK(c, gin.H{"unlocked": true}, tid)
	}
}

// handleRecommend handles GET /api/topics/recommend: parse num/ids/start/by via
// topicrecommend.ParseQuery (unknown key / over-long ids → 422), delegate to
// RecommendService.Recommend, and render {items,total}.
func (a *Api) handleRecommend(c *gin.Context) {
	tid := traceID(c)

	q, err := topicrecommend.ParseQuery(withoutLang(queryMap(c)))
	if err != nil {
		a.writeServiceError(c, topicrecommend.Code(err), tid)
		return
	}

	if a.recommend == nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, tid)
		return
	}

	res, err := a.recommend.Recommend(c.Request.Context(), q, a.lang(c), a.defaultLang(c))
	if err != nil {
		a.writeServiceError(c, topicrecommend.Code(err), tid)
		return
	}

	a.langHeader(c)
	a.writeOK(c, gin.H{"items": toRecommendItems(res.Items), "total": res.Total}, tid)
}

// handleLinks handles GET /api/links: parse the optional `type` filter (0/1,
// else 422), delegate to LinkService.PublicList, and render {items}.
func (a *Api) handleLinks(c *gin.Context) {
	tid := traceID(c)

	typeFilter, err := links.ParseTypeFilter(c.Query("type"))
	if err != nil {
		a.writeServiceError(c, links.Code(err), tid)
		return
	}

	if a.links == nil {
		a.writeError(c, http.StatusInternalServerError, codeInternalError, tid)
		return
	}

	items, err := a.links.PublicList(c.Request.Context(), typeFilter, a.lang(c), a.defaultLang(c))
	if err != nil {
		a.writeServiceError(c, links.Code(err), tid)
		return
	}

	a.langHeader(c)
	a.writeOK(c, gin.H{"items": toLinkItems(items)}, tid)
}

// attachDiggCookie writes the v11 v10 digg cookie `{kind}-digg-{id}=t` (30s,
// script-readable) so the detail SSR `user_has_up` can stay consistent.
func (a *Api) attachDiggCookie(c *gin.Context, kind publicapi.Kind, id int32) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     kind.String() + "-digg-" + strconv.FormatInt(int64(id), 10),
		Value:    "t",
		Path:     "/",
		MaxAge:   30,
		Secure:   c.Request.TLS != nil,
		HttpOnly: false,
		SameSite: http.SameSiteLaxMode,
	})
}

// ——— DTO projections ———

func toListItems(items []publicapi.Item) []listItemDTO {
	out := make([]listItemDTO, 0, len(items))
	for _, it := range items {
		out = append(out, listItemDTO{
			ID:        it.ID,
			TypeID:    it.TypeID,
			Name:      it.Name,
			Sub:       it.Sub,
			En:        it.En,
			Hits:      it.Hits,
			HitsDay:   it.HitsDay,
			HitsWeek:  it.HitsWeek,
			HitsMonth: it.HitsMonth,
			Up:        it.Up,
			Down:      it.Down,
			Score:     it.Score,
			ScoreNum:  it.ScoreNum,
			PageCount: it.PageCount,
			UpdatedAt: it.UpdatedAt.Format(timeLayout),
		})
	}
	return out
}

func toDetailDTO(d *publicapi.Detail) detailDTO {
	pages := make([]pageMetaDTO, 0, len(d.Pages))
	for _, p := range d.Pages {
		pages = append(pages, pageMetaDTO{Page: p.Page, Title: p.Title})
	}
	return detailDTO{
		listItemDTO: listItemDTO{
			ID:        d.ID,
			TypeID:    d.TypeID,
			Name:      d.Name,
			Sub:       d.Sub,
			En:        d.En,
			Hits:      d.Hits,
			HitsDay:   d.HitsDay,
			HitsWeek:  d.HitsWeek,
			HitsMonth: d.HitsMonth,
			Up:        d.Up,
			Down:      d.Down,
			Score:     d.Score,
			ScoreNum:  d.ScoreNum,
			PageCount: d.PageCount,
			UpdatedAt: d.UpdatedAt.Format(timeLayout),
		},
		PwdSet:     d.PwdSet,
		Restricted: d.Restricted,
		Pages:      pages,
	}
}

func toArticlePageDTO(p *publicapi.ArticlePage) articlePageDTO {
	return articlePageDTO{
		Page:       p.Page,
		PageCount:  p.PageCount,
		Title:      p.Title,
		Note:       p.Note,
		Content:    p.Content,
		Restricted: p.Restricted,
		Prev:       p.Prev,
		Next:       p.Next,
	}
}

func toLinkItems(items []links.LinkPublic) []linkDTO {
	out := make([]linkDTO, 0, len(items))
	for _, it := range items {
		out = append(out, linkDTO{
			ID:           it.ID,
			Type:         it.Type,
			Name:         it.Name,
			NameFallback: it.NameFallback,
			URL:          it.URL,
			Logo:         it.Logo,
			Sort:         it.Sort,
		})
	}
	return out
}

func toRecommendItems(items []topicrecommend.Item) []recommendItemDTO {
	out := make([]recommendItemDTO, 0, len(items))
	for _, it := range items {
		var updatedAt *string
		if it.UpdatedAt != nil {
			s := it.UpdatedAt.Format(timeLayout)
			updatedAt = &s
		}
		out = append(out, recommendItemDTO{
			ID:            it.ID,
			Name:          it.Name,
			NameFallback:  it.NameFallback,
			En:            it.En,
			Sub:           it.Sub,
			SubFallback:   it.SubFallback,
			Letter:        it.Letter,
			Color:         it.Color,
			Blurb:         it.Blurb,
			BlurbFallback: it.BlurbFallback,
			Remarks:       it.Remarks,
			Pic:           it.Pic,
			PicThumb:      it.PicThumb,
			Score:         it.Score,
			Hits:          it.Hits,
			HitsDay:       it.HitsDay,
			HitsWeek:      it.HitsWeek,
			HitsMonth:     it.HitsMonth,
			UpdatedAt:     updatedAt,
			Empty:         it.Empty,
		})
	}
	return out
}
