// Package source implements the D10 resource-site protocol client: the remote
// fetch slice of v11 CollectSourceClient
// (app/common/service/collect/CollectSourceClient.php). It pulls
// `ac=list|videolist|detail` responses in JSON or XML, normalizes them into a
// unified structure, and hands the result to the collect run / ingest / type
// binding slices. Every outbound GET goes through the package's SafeHTTPClient
// (private-network / literal-IP interception + 16 MB response cap), and every
// failure — blocked URL, network error, over-size body, or a response that
// cannot be parsed — is unified onto the single machine code
// `collect_source_unreachable` (HTTP 502), exactly as v11
// Collect::fetchFromSource does.
//
// The v10 wire contract (v10 事实 1) reproduced here:
//
//   - JSON top level carries `page`/`pagecount`/`limit`/`total` plus a `list`
//     array; item fields are read per resource-site `mid` as `vod_*`,
//     `art_*`, `manga_*` (with a `vod_*` fallback), and the extended types
//     (actor/role/website) go through LegacyProvideFieldMap.
//   - XML carries the same paging info in `<list page pagecount pagesize
//     recordcount>` attributes, entries in `<video>` nodes, and play/download
//     sources in `<dl><dd flag="...">...</dd></dl>` (the `ct=1` collect.param
//     flag switches `<dl>` to download-source mode).
//
// The package is self-contained: the transport and DNS resolver are injected,
// so tests run against synthetic responses only (no database, no network, no
// real data). Out of scope for this slice and left to the integrator: the
// admin HTTP endpoints (`/admin/collects/{id}/test-connection`,
// `/admin/collects/{id}/remote-items`, `/admin/collects/{id}/categories`,
// `/admin/collects/test` — V26093/V26162/V26228/V26343 are not wired here),
// the health-check recording (CollectService::recordCheckResult), and the
// fetch-detail-raw-body helper used by ResourceHubPlayerService.
package source

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"net/url"
	"strconv"
	"strings"
)

// Protocol types, matching v11 CollectSourceClient::TYPE_JSON / TYPE_XML.
const (
	TypeJSON = 1
	TypeXML  = 2
)

// MaxPageBytes is the collect-page response cap: 16 MB (issue #280). list and
// detail share one limit because a single resource site's two `ac` page bodies
// are the same order of magnitude.
const MaxPageBytes = 16 * 1024 * 1024

// Resource-site content types, matching v11 CollectIngestService::MID_*.
const (
	MidVod     = 1
	MidArt     = 2
	MidManga   = 12
	MidActor   = 8
	MidRole    = 9
	MidWebsite = 11
)

// The three remote-action values (`ac`) this client pulls.
const (
	ACList      = "list"
	ACVideoList = "videolist"
	ACDetail    = "detail"
)

// CodeUnreachable is the v11 machine code every failure maps onto
// (ErrorCode::CollectSourceUnreachable, HTTP 502).
const CodeUnreachable = "collect_source_unreachable"

// ErrUnreachable is returned by FetchPage / FetchBrowsePage / FetchCategories
// for blocked URLs, network failures, over-size responses and — via the
// ParseError wrapper — unparsable responses. It carries no diagnosis detail:
// v11 deliberately does not distinguish the cause so that internal-network
// probe details are never exposed to the caller.
var ErrUnreachable = errors.New("source: collect_source_unreachable")

// Code returns the v11 machine code for err, or "" when err is not one of this
// package's known errors. It is the assertion hook for tests and HTTP adapters.
func Code(err error) string {
	if errors.Is(err, ErrUnreachable) {
		return CodeUnreachable
	}
	return ""
}

// ParseError is a response-parse failure. It is the only failure kind that may
// carry diagnosis detail (issue #226): the credential-masked request URL and
// the sanitized response prefix. It always unwraps to ErrUnreachable so the
// HTTP adapter maps it to 502 without special-casing.
type ParseError struct {
	// Reason is a fixed, caller-safe word (json_err / xml_no_list /
	// invalid_xml / list_item_not_object / unsupported_ext_type), never the
	// raw upstream message.
	Reason string
	// URL is the request URL with credential query values already masked.
	URL string
	// Snippet is the control-char-stripped response prefix (<=15 runes).
	Snippet string
	// Status and ContentType are the HTTP status and (stripped) content-type
	// of the response that failed to parse; zero/empty for non-HTTP failures.
	Status      int
	ContentType string
}

// Error renders the diagnosis. The URL field is already masked, so the message
// never leaks appkey/secret material.
func (e *ParseError) Error() string {
	var b strings.Builder
	b.WriteString("source: collect response parse failed")
	if e.Reason != "" {
		b.WriteString(" (" + e.Reason + ")")
	}
	if e.URL != "" {
		b.WriteString(", url: " + e.URL)
	}
	if e.Snippet != "" {
		b.WriteString(", response: " + e.Snippet)
	}
	if e.Status != 0 {
		b.WriteString(", status: " + strconv.Itoa(e.Status))
	}
	if e.ContentType != "" {
		b.WriteString(", content-type: " + e.ContentType)
	}
	return b.String()
}

// Unwrap makes ParseError satisfy errors.Is(err, ErrUnreachable).
func (e *ParseError) Unwrap() error { return ErrUnreachable }

// Collect is the `collect` row subset the client needs: the endpoint and the
// outbound auth/extra params. It mirrors the array shape v11 passes around.
type Collect struct {
	URL    string
	Type   int // TypeJSON or TypeXML
	AppID  string
	AppKey string
	Param  string
	Mid    int
}

// PageParams are the extra query parameters of FetchPage (ac=t/h/ids/wd).
type PageParams struct {
	AC  string // ACList | ACVideoList | ACDetail
	T   string
	H   string
	IDs []string
	WD  string
}

// BrowseParams are the extra query parameters of FetchBrowsePage (t/wd).
type BrowseParams struct {
	T  string
	WD string
}

// Item is one normalized entry. Field names mirror the v11 associative-array
// keys (remote_id, name, play_from, ...); absent fields are the empty string.
type Item map[string]string

// Page is the normalized fetchPage result.
type Page struct {
	Page      int
	PageCount int
	Total     int
	List      []Item
}

// Category is one remote category (id -> name).
type Category struct {
	ID   string
	Name string
}

// BrowseItem is one display-only remote entry (fetchBrowsePage), not normalized
// for ingestion.
type BrowseItem struct {
	RemoteID       string
	Name           string
	RemoteTypeID   string
	RemoteTypeName string
	Extra          string
	Time           string
}

// BrowsePage is the normalized fetchBrowsePage result.
type BrowsePage struct {
	Page       int
	PageCount  int
	Total      int
	Categories []Category
	Items      []BrowseItem
}

// CollectSourceClient pulls pages from a resource site through an injected
// Getter (the production implementation is SafeHTTPClient). It is safe for
// concurrent use as long as the Getter is.
type CollectSourceClient struct {
	http Getter
}

// New returns a CollectSourceClient backed by the given Getter.
func New(http Getter) *CollectSourceClient {
	return &CollectSourceClient{http: http}
}

// FetchPage pulls one `ac` page (list | videolist | detail) and normalizes the
// entries. It mirrors v11 CollectSourceClient::fetchPage.
func (c *CollectSourceClient) FetchPage(ctx context.Context, col Collect, params PageParams, page int) (Page, error) {
	urlStr := buildURL(col, params.AC, params.T, params.H, params.IDs, params.WD, page)
	resp, err := c.http.Get(ctx, urlStr, MaxPageBytes)
	if err != nil {
		return Page{}, ErrUnreachable
	}
	if col.Type == TypeXML {
		return parseXMLPage(urlStr, resp, xmlDownloadMode(col.Param))
	}
	return parseJSONPage(urlStr, resp, col.Mid)
}

// FetchBrowsePage pulls one `ac=list` page with t/wd filters and returns the
// display fields plus the remote categories. It mirrors v11
// CollectSourceClient::fetchBrowsePage.
func (c *CollectSourceClient) FetchBrowsePage(ctx context.Context, col Collect, params BrowseParams, page int) (BrowsePage, error) {
	urlStr := buildURL(col, ACList, params.T, "", nil, params.WD, page)
	resp, err := c.http.Get(ctx, urlStr, MaxPageBytes)
	if err != nil {
		return BrowsePage{}, ErrUnreachable
	}
	if col.Type == TypeXML {
		return parseXMLBrowse(urlStr, resp)
	}
	return parseJSONBrowse(urlStr, resp, col.Mid)
}

// FetchCategories pulls the remote category list (`ac=list`, no t/wd filters).
// A reachable site without a category list yields an empty slice (the caller
// then prompts the operator to bind by numeric remote type_id). It mirrors v11
// CollectSourceClient::fetchCategories.
func (c *CollectSourceClient) FetchCategories(ctx context.Context, col Collect) ([]Category, error) {
	urlStr := buildURL(col, ACList, "", "", nil, "", 1)
	resp, err := c.http.Get(ctx, urlStr, MaxPageBytes)
	if err != nil {
		return nil, ErrUnreachable
	}
	if col.Type == TypeXML {
		root, err := loadXML(urlStr, resp)
		if err != nil {
			return nil, err
		}
		return parseXMLCategories(root), nil
	}
	return parseJSONCategories(urlStr, resp)
}

// buildURL ports CollectSourceClient::buildUrl: assemble the ordered query
// (ac, appid, appkey, t, h, ids, wd, pg) over the collect URL, then append the
// operator-supplied collect.param as parsed key-value pairs (never raw string
// concatenation, v11 取舍 4). Empty optional params are omitted.
func buildURL(col Collect, ac, t, h string, ids []string, wd string, page int) string {
	q := url.Values{}
	q.Set("ac", ac)
	if col.AppID != "" {
		q.Set("appid", col.AppID)
	}
	if col.AppKey != "" {
		q.Set("appkey", col.AppKey)
	}
	if t != "" {
		q.Set("t", t)
	}
	if h != "" {
		q.Set("h", h)
	}
	if len(ids) > 0 {
		q.Set("ids", strings.Join(ids, ","))
	}
	if wd != "" {
		q.Set("wd", wd)
	}
	q.Set("pg", strconv.Itoa(page))

	sep := "?"
	if strings.Contains(col.URL, "?") {
		sep = "&"
	}
	return appendRawParams(col.URL+sep+q.Encode(), col.Param)
}

// appendRawParams ports SafeHttpClient::appendRawParams: parse the raw extra
// params into key-value pairs and re-encode them, instead of splicing the raw
// string into the URL (which would let `&`/`#` break or override parameters).
func appendRawParams(u, raw string) string {
	if strings.TrimSpace(raw) == "" {
		return u
	}
	vals, err := url.ParseQuery(raw)
	if err != nil && len(vals) == 0 {
		return u
	}
	extra := vals.Encode()
	if extra == "" {
		return u
	}
	sep := "&"
	if !strings.Contains(u, "?") {
		sep = "?"
	}
	return u + sep + extra
}

// xmlDownloadMode ports the `param` contains `ct=1` check: with ct=1 the `<dl>`
// node is a download-source list rather than a play-source list.
func xmlDownloadMode(param string) bool { return strings.Contains(param, "ct=1") }

func parseJSONPage(urlStr string, resp *Response, mid int) (Page, error) {
	decoded, err := decodeJSON(resp.Body)
	if err != nil {
		return Page{}, jsonParseError(urlStr, resp)
	}
	m, ok := decoded.(map[string]any)
	if !ok {
		return Page{}, jsonParseError(urlStr, resp)
	}
	rawList, ok := m["list"].([]any)
	if !ok {
		return Page{}, jsonParseError(urlStr, resp)
	}

	list := make([]Item, 0, len(rawList))
	for _, raw := range rawList {
		item, ok := raw.(map[string]any)
		if !ok {
			return Page{}, parseErrorFor(urlStr, resp, "list_item_not_object")
		}
		if _, isExtended := extendedFieldMap[mid]; isExtended {
			normalized, err := normalizeExtendedItem(item, mid)
			if err != nil {
				return Page{}, parseErrorFor(urlStr, resp, "unsupported_ext_type")
			}
			list = append(list, normalized)
			continue
		}
		list = append(list, normalizeJSONItem(item, mid))
	}

	return Page{
		Page:      intVal(m["page"], 1),
		PageCount: intVal(m["pagecount"], 1),
		Total:     intVal(m["total"], len(list)),
		List:      list,
	}, nil
}

func parseJSONBrowse(urlStr string, resp *Response, mid int) (BrowsePage, error) {
	decoded, err := decodeJSON(resp.Body)
	if err != nil {
		return BrowsePage{}, jsonParseError(urlStr, resp)
	}
	m, ok := decoded.(map[string]any)
	if !ok {
		return BrowsePage{}, jsonParseError(urlStr, resp)
	}
	rawList, ok := m["list"].([]any)
	if !ok {
		return BrowsePage{}, jsonParseError(urlStr, resp)
	}

	prefix := browsePrefix(mid)
	items := make([]BrowseItem, 0, len(rawList))
	for _, raw := range rawList {
		item, ok := raw.(map[string]any)
		if !ok {
			return BrowsePage{}, parseErrorFor(urlStr, resp, "list_item_not_object")
		}
		items = append(items, BrowseItem{
			RemoteID:       asString(item[prefix+"_id"]),
			Name:           asString(item[prefix+"_name"]),
			RemoteTypeID:   asString(item["type_id"]),
			RemoteTypeName: asString(item["type_name"]),
			Extra:          browseExtra(prefix, item),
			Time:           asString(item[prefix+"_time"]),
		})
	}

	return BrowsePage{
		Page:       intVal(m["page"], 1),
		PageCount:  intVal(m["pagecount"], 1),
		Total:      intVal(m["total"], len(items)),
		Categories: categoriesFromMap(m),
		Items:      items,
	}, nil
}

func parseJSONCategories(urlStr string, resp *Response) ([]Category, error) {
	decoded, err := decodeJSON(resp.Body)
	if err != nil {
		return nil, jsonParseError(urlStr, resp)
	}
	m, ok := decoded.(map[string]any)
	if !ok {
		return nil, jsonParseError(urlStr, resp)
	}
	return categoriesFromMap(m), nil
}

// categoriesFromMap reads the optional `class` array into a Category slice; a
// missing or non-array `class` yields nil (empty), matching v11.
func categoriesFromMap(m map[string]any) []Category {
	classes, ok := m["class"].([]any)
	if !ok {
		return nil
	}
	out := make([]Category, 0, len(classes))
	for _, raw := range classes {
		cm, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, Category{ID: asString(cm["type_id"]), Name: asString(cm["type_name"])})
	}
	return out
}

// browsePrefix maps mid to the JSON field prefix used by fetchBrowsePage.
func browsePrefix(mid int) string {
	switch mid {
	case MidArt:
		return "art"
	case MidManga:
		return "manga"
	case MidActor:
		return "actor"
	case MidRole:
		return "role"
	case MidWebsite:
		return "website"
	default:
		return "vod"
	}
}

// browseExtra mirrors the v10 per-module extra column: vod play sources, art
// source, actor sex, role "actor / film name", website area; manga has none.
func browseExtra(prefix string, item map[string]any) string {
	switch prefix {
	case "vod":
		return asString(item["vod_play_from"])
	case "art":
		return asString(item["art_from"])
	case "actor":
		return asString(item["actor_sex"])
	case "role":
		return strings.Trim(asString(item["role_actor"])+" / "+asString(item["vod_name"]), " /")
	case "website":
		return asString(item["website_area"])
	default:
		return ""
	}
}

// normalizeJSONItem ports CollectSourceClient::normalizeJsonItem: read the
// item's own mid prefix first, then fall back to `vod_*`.
func normalizeJSONItem(item map[string]any, mid int) Item {
	prefix := "vod_"
	switch mid {
	case MidArt:
		prefix = "art_"
	case MidManga:
		prefix = "manga_"
	}
	get := func(field string) string {
		if v, ok := item[prefix+field]; ok {
			return asString(v)
		}
		if v, ok := item["vod_"+field]; ok {
			return asString(v)
		}
		return ""
	}

	result := Item{
		"remote_id":        get("id"),
		"remote_type_id":   asString(item["type_id"]),
		"remote_type_name": asString(item["type_name"]),
		"name":             get("name"),
		"en":               get("en"),
		"pic":              get("pic"),
		"year":             get("year"),
		"area":             get("area"),
		"lang":             get("lang"),
		"remarks":          get("remarks"),
		"actor":            get("actor"),
		"director":         get("director"),
		"content":          get("content"),
		"play_from":        get("play_from"),
		"play_url":         get("play_url"),
		"serial":           get("serial"),
		"sub":              get("sub"),
		"class":            get("class"),
		"writer":           get("writer"),
		"version":          get("version"),
		"state":            get("state"),
		"blurb":            get("blurb"),
		"tv":               get("tv"),
		"weekday":          get("weekday"),
		"total":            get("total"),
		"isend":            get("isend"),
		"tag":              get("tag"),
		"plot_name":        get("plot_name"),
		"plot_detail":      get("plot_detail"),
		"down_from":        get("down_from"),
		"down_url":         get("down_url"),
		"douban_id":        get("douban_id"),
		"author":           get("author"),
		"from":             get("from"),
	}
	// art per-page title/note: only added when the old source actually carries
	// them, preserving the original response shape for videos/manga.
	if mid == MidArt {
		for _, k := range []string{"title", "note"} {
			if v := get(k); v != "" {
				result[k] = v
			}
		}
	}
	return result
}

// extendedFieldMap ports LegacyProvideFieldMap::FIELDS for the extended
// content types (actor/role/website): legacy wire field -> service field.
var extendedFieldMap = map[int]map[string]string{
	MidActor: {
		"actor_name":      "name",
		"actor_en":        "en",
		"actor_alias":     "alias",
		"actor_sex":       "sex",
		"actor_area":      "area",
		"actor_pic":       "pic",
		"actor_letter":    "letter",
		"actor_color":     "color",
		"actor_blurb":     "blurb",
		"actor_remarks":   "remarks",
		"actor_height":    "height",
		"actor_weight":    "weight",
		"actor_birthday":  "birthday",
		"actor_birtharea": "birth_area",
		"actor_blood":     "blood",
		"actor_starsign":  "starsign",
		"actor_school":    "school",
		"actor_works":     "works",
		"actor_tpl":       "tpl",
		"actor_jumpurl":   "jump_url",
		"actor_content":   "content",
		"actor_lock":      "is_locked",
		"actor_level":     "level",
	},
	MidRole: {
		"role_name":    "name",
		"role_en":      "en",
		"role_actor":   "actor_name",
		"role_pic":     "pic",
		"role_letter":  "letter",
		"role_color":   "color",
		"role_remarks": "remarks",
		"role_tpl":     "tpl",
		"role_jumpurl": "jump_url",
		"role_content": "content",
		"role_sort":    "sort",
		"role_lock":    "is_locked",
		"role_level":   "level",
	},
	MidWebsite: {
		"website_name":    "name",
		"website_en":      "en",
		"website_area":    "area",
		"website_lang":    "lang",
		"website_pic":     "pic",
		"website_sub":     "sub",
		"website_letter":  "letter",
		"website_color":   "color",
		"website_jumpurl": "jump_url",
		"website_logo":    "logo",
		"website_remarks": "remarks",
		"website_tpl":     "tpl",
		"website_blurb":   "blurb",
		"website_content": "content",
		"website_sort":    "sort",
		"website_lock":    "is_locked",
		"website_level":   "level",
	},
}

// normalizeExtendedItem ports CollectSourceClient::normalizeExtendedItem for
// actor(8)/role(9)/website(11): map LegacyProvideFieldMap fields, then add the
// three shared vod fields for role.
func normalizeExtendedItem(item map[string]any, mid int) (Item, error) {
	fields, ok := extendedFieldMap[mid]
	if !ok {
		return nil, &ParseError{Reason: "unsupported_ext_type"}
	}
	prefix := map[int]string{MidActor: "actor", MidRole: "role", MidWebsite: "website"}[mid]

	result := Item{
		"remote_id":        asString(item[prefix+"_id"]),
		"remote_type_id":   asString(item["type_id"]),
		"remote_type_name": asString(item["type_name"]),
	}
	for legacy, service := range fields {
		result[service] = asString(item[legacy])
	}
	if mid == MidRole {
		for _, f := range []string{"vod_name", "douban_id", "vod_director"} {
			result[f] = asString(item[f])
		}
	}
	return result, nil
}

func parseXMLPage(urlStr string, resp *Response, downloadMode bool) (Page, error) {
	root, err := loadXML(urlStr, resp)
	if err != nil {
		return Page{}, err
	}
	if root.List == nil {
		return Page{}, parseErrorFor(urlStr, resp, "xml_no_list")
	}
	list := make([]Item, 0, len(root.List.Videos))
	for i := range root.List.Videos {
		list = append(list, normalizeXMLItem(&root.List.Videos[i], downloadMode))
	}
	return Page{
		Page:      attrInt(root.List.Page, 1),
		PageCount: attrInt(root.List.PageCount, 1),
		Total:     attrInt(root.List.RecordCount, len(list)),
		List:      list,
	}, nil
}

func parseXMLBrowse(urlStr string, resp *Response) (BrowsePage, error) {
	root, err := loadXML(urlStr, resp)
	if err != nil {
		return BrowsePage{}, err
	}
	if root.List == nil {
		return BrowsePage{}, parseErrorFor(urlStr, resp, "xml_no_list")
	}
	items := make([]BrowseItem, 0, len(root.List.Videos))
	for _, v := range root.List.Videos {
		from := make([]string, 0)
		if v.DL != nil {
			for _, dd := range v.DL.DDs {
				if dd.Flag != "" {
					from = append(from, dd.Flag)
				}
			}
		}
		items = append(items, BrowseItem{
			RemoteID:       v.ID,
			Name:           v.Name,
			RemoteTypeID:   v.TID,
			RemoteTypeName: v.Type,
			Extra:          strings.Join(from, ","),
			Time:           v.Last,
		})
	}
	return BrowsePage{
		Page:       attrInt(root.List.Page, 1),
		PageCount:  attrInt(root.List.PageCount, 1),
		Total:      attrInt(root.List.RecordCount, len(items)),
		Categories: parseXMLCategories(root),
		Items:      items,
	}, nil
}

// normalizeXMLItem ports CollectSourceClient::normalizeXmlItem: subname→sub,
// state→serial, isend=1 when state is empty, total always 0, and dl→play or
// download sources depending on the ct=1 flag.
func normalizeXMLItem(v *xmlVideo, downloadMode bool) Item {
	from := make([]string, 0)
	urls := make([]string, 0)
	if v.DL != nil {
		for _, dd := range v.DL.DDs {
			from = append(from, dd.Flag)
			urls = append(urls, dd.Value)
		}
	}
	state := v.State
	playFrom, playURL, downFrom, downURL := "", "", "", ""
	if downloadMode {
		downFrom = strings.Join(from, ",")
		downURL = strings.Join(urls, "$$$")
	} else {
		playFrom = strings.Join(from, ",")
		playURL = strings.Join(urls, "$$$")
	}
	isend := "1"
	if state != "" {
		isend = "0"
	}
	return Item{
		"remote_id":        v.ID,
		"remote_type_id":   v.TID,
		"remote_type_name": v.Type,
		"name":             v.Name,
		"en":               v.En,
		"pic":              v.Pic,
		"year":             v.Year,
		"area":             v.Area,
		"lang":             v.Lang,
		"remarks":          v.Note,
		"actor":            v.Actor,
		"director":         v.Director,
		"content":          v.Des,
		"play_from":        playFrom,
		"play_url":         playURL,
		"serial":           state,
		"sub":              v.Subname,
		"class":            "",
		"writer":           "",
		"version":          "",
		"state":            "",
		"blurb":            "",
		"tv":               "",
		"weekday":          "",
		"total":            "0",
		"isend":            isend,
		"tag":              "",
		"plot_name":        "",
		"plot_detail":      "",
		"down_from":        downFrom,
		"down_url":         downURL,
		"douban_id":        "",
		"author":           "",
		"from":             "",
	}
}

// parseXMLCategories ports CollectSourceClient::parseXmlCategories: read
// `<class><ty id="...">name</ty></class>` (v10 `Collect.php`), also accepting
// the `<ty><id>..</id><name>..</name></ty>` child-element spelling.
func parseXMLCategories(root *xmlRoot) []Category {
	if root.Class == nil {
		return nil
	}
	out := make([]Category, 0, len(root.Class.Tys))
	for _, ty := range root.Class.Tys {
		id := ty.AttrID
		name := strings.TrimSpace(ty.Text)
		if id == "" && ty.ChildID != "" {
			id = ty.ChildID
			name = strings.TrimSpace(ty.ChildName)
		}
		out = append(out, Category{ID: id, Name: name})
	}
	return out
}

// --- XML document shapes ---

type xmlRoot struct {
	List  *xmlList  `xml:"list"`
	Class *xmlClass `xml:"class"`
}

type xmlList struct {
	Page        string     `xml:"page,attr"`
	PageCount   string     `xml:"pagecount,attr"`
	RecordCount string     `xml:"recordcount,attr"`
	Videos      []xmlVideo `xml:"video"`
}

type xmlVideo struct {
	ID       string `xml:"id"`
	Name     string `xml:"name"`
	TID      string `xml:"tid"`
	Type     string `xml:"type"`
	En       string `xml:"en"`
	Pic      string `xml:"pic"`
	Year     string `xml:"year"`
	Area     string `xml:"area"`
	Lang     string `xml:"lang"`
	Note     string `xml:"note"`
	Actor    string `xml:"actor"`
	Director string `xml:"director"`
	Des      string `xml:"des"`
	State    string `xml:"state"`
	Subname  string `xml:"subname"`
	Last     string `xml:"last"`
	DL       *xmlDL `xml:"dl"`
}

type xmlDL struct {
	DDs []xmlDD `xml:"dd"`
}

type xmlDD struct {
	Flag  string `xml:"flag,attr"`
	Value string `xml:",chardata"`
}

type xmlClass struct {
	Tys []xmlTy `xml:"ty"`
}

type xmlTy struct {
	AttrID    string `xml:"id,attr"`
	Text      string `xml:",chardata"`
	ChildID   string `xml:"id"`
	ChildName string `xml:"name"`
}

// loadXML parses the response body as XML (no external entity resolution, the
// Go decoder does not fetch DTDs), returning a parse error otherwise.
func loadXML(urlStr string, resp *Response) (*xmlRoot, error) {
	var root xmlRoot
	if err := xml.Unmarshal([]byte(resp.Body), &root); err != nil {
		return nil, parseErrorFor(urlStr, resp, "invalid_xml")
	}
	return &root, nil
}

// --- helpers ---

// decodeJSON decodes body into a JSON value using json.Number (integer ids
// stay exact), mirroring PHP json_decode($body, true).
func decodeJSON(body string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

// asString ports the `is_scalar ? (string)$value : ”` coercion.
func asString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case json.Number:
		return t.String()
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		if t {
			return "1"
		}
		return ""
	default:
		return ""
	}
}

// intVal reads an integer field with a default when absent/invalid.
func intVal(v any, def int) int {
	switch t := v.(type) {
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return int(i)
		}
	case float64:
		return int(t)
	case string:
		if i, err := strconv.Atoi(t); err == nil {
			return i
		}
	}
	return def
}

// attrInt reads an integer XML attribute with a default when absent/invalid.
func attrInt(s string, def int) int {
	if s == "" {
		return def
	}
	if i, err := strconv.Atoi(s); err == nil {
		return i
	}
	return def
}

// jsonParseError builds the diagnosis-carrying parse error for an HTTP JSON
// response: masked URL + sanitized snippet + status + content-type.
func jsonParseError(urlStr string, resp *Response) *ParseError {
	return parseErrorFor(urlStr, resp, "json_err")
}

// parseErrorFor builds the diagnosis-carrying parse error for any unparsable
// response (JSON or XML): masked URL + sanitized snippet + status +
// content-type. The raw appkey never appears in any diagnostic field.
func parseErrorFor(urlStr string, resp *Response, reason string) *ParseError {
	return &ParseError{
		Reason:      sanitizeSnippet(reason, contentTypeMax),
		URL:         maskCredentials(urlStr),
		Snippet:     sanitizeSnippet(resp.Body, snippetChars),
		Status:      resp.Status,
		ContentType: sanitizeSnippet(resp.Header["content-type"], contentTypeMax),
	}
}
