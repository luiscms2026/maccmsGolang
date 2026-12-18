package resourcehub

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"net/url"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/source"
	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/sourcecheck"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/playerconfig"
)

// maxFroms is the single-run cap on distinct player identifiers (v11
// ResourceHubPlayerService::MAX_FROMS): only the first page (ac=detail&pg=1) is
// read and a compromised site must not be able to exhaust the admin request.
const maxFroms = 200

// PlayerJS is the v10 DPlayer iframe template written to options.js of each
// auto-added player (v11 ResourceHubPlayerService::PLAYER_JS).
const PlayerJS = `MacPlayer.Html = '<iframe border="0" src="'+maccms.path+'/static/player/dplayer.html" width="100%" height="100%" marginWidth="0" frameSpacing="0" marginHeight="0" frameBorder="0" scrolling="no" vspale="0" noResize></iframe>';
MacPlayer.Show();
`

// autoSort is the v11 sort written to each auto-added player: v10's fixed 800
// translated through DictionaryField::ascendingSort(800, 800) → 0 (so auto-added
// players sort first under v11's ascending order).
const autoSort = 0

// AutoPlayer mirrors v11 ResourceHubPlayerService::autoAdd through
// ResourceCenter::autoPlayer: resolve the known-URL gate, fetch the detail
// page, extract the play-source identifiers and create the missing player
// dictionary entries via the reused playerconfig service (D02).
func (s *Service) AutoPlayer(ctx context.Context, rawURL string, requestedType int) (*PlayerResult, error) {
	if err := validateURL(rawURL); err != nil {
		return nil, err
	}
	if err := validateType(requestedType); err != nil {
		return nil, err
	}
	return s.autoAdd(ctx, rawURL, requestedType)
}

// autoAdd is the shared loud path (v11 ResourceHubPlayerService::autoAdd).
func (s *Service) autoAdd(ctx context.Context, rawURL string, requestedType int) (*PlayerResult, error) {
	ctx2, err := s.resolve(ctx, rawURL, requestedType)
	if err != nil {
		return nil, err
	}

	body, err := s.fetchDetailBody(ctx, rawURL, ctx2)
	if err != nil {
		return nil, err
	}

	froms := jsonFroms(body)
	if ctx2.Type == source.TypeXML {
		froms = xmlFroms(body)
	}
	if len(froms) == 0 {
		return nil, ErrNoPlayerFound
	}

	added := 0
	for _, from := range froms {
		if !playerconfig.IsValidCode(from) {
			continue
		}
		_, err := s.players.Create(ctx, playerconfig.KindPlayer, map[string]any{
			"code":      from,
			"name":      from,
			"show_name": from + "播放器",
			"status":    1,
			"sort":      autoSort,
			"target":    0,
			"parse_url": "",
			"is_parse":  0,
			"tip":       "自动配置",
			"options":   map[string]any{"description": "自动添加", "js": PlayerJS},
		})
		if err != nil {
			if errors.Is(err, playerconfig.ErrPlayerCodeDuplicate) {
				continue
			}
			return nil, err
		}
		added++
	}
	return &PlayerResult{Players: froms, Added: added}, nil
}

// autoAddSilently is the silent player path (v11 autoAddSilently): any error is
// swallowed and 0 is returned.
func (s *Service) autoAddSilently(ctx context.Context, rawURL string, requestedType int) int {
	if s.players == nil {
		return 0
	}
	res, err := s.autoAdd(ctx, rawURL, requestedType)
	if err != nil {
		return 0
	}
	return res.Added
}

// autoBindSilently is the silent bind path (v11 CollectTypeSyncService::
// autoBindSilently): any failure is swallowed so it never blocks the caller.
// The reused synctypes slice exposes AutoBind (the loud three-round bind); with
// no custom rules configured the custom-rule round is already empty, so the
// silent wrapper degrades to AutoBind with the error swallowed.
func (s *Service) autoBindSilently(ctx context.Context, collectID int64) {
	if s.types == nil {
		return
	}
	_, _ = s.types.AutoBind(ctx, collectID)
}

// fetchDetailBody fetches the raw detail body (v11 fetchDetailBody). The
// reused source package normalizes pages through FetchPage but does not expose
// the raw body the auto-player XML path needs (it reads <video><dt>, a node the
// normalized page model drops), so the detail URL is assembled here and fetched
// through the injected source.Getter.
func (s *Service) fetchDetailBody(ctx context.Context, rawURL string, c sourcecheck.Context) (string, error) {
	resp, err := s.getter.Get(ctx, detailURL(rawURL, c), source.MaxPageBytes)
	if err != nil {
		return "", source.ErrUnreachable
	}
	if resp == nil || resp.Body == "" {
		return "", source.ErrUnreachable
	}
	return resp.Body, nil
}

// detailURL assembles the ac=detail&pg=1 request URL, mirroring source.buildURL
// for the detail action (appid/appkey + the operator-supplied collect.param as
// parsed key-value pairs).
func detailURL(rawURL string, c sourcecheck.Context) string {
	q := url.Values{}
	q.Set("ac", source.ACDetail)
	if c.AppID != "" {
		q.Set("appid", c.AppID)
	}
	if c.AppKey != "" {
		q.Set("appkey", c.AppKey)
	}
	q.Set("pg", "1")
	sep := "?"
	if strings.Contains(rawURL, "?") {
		sep = "&"
	}
	return appendParams(rawURL+sep+q.Encode(), c.Param)
}

// appendParams mirrors source.appendRawParams: parse the raw extra params into
// key-value pairs and re-encode them instead of splicing the raw string.
func appendParams(u, raw string) string {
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

// jsonFroms reads each list[].vod_play_from and splits by $$$ (v11 jsonFroms).
func jsonFroms(body string) []string {
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		return nil
	}
	list, ok := m["list"].([]any)
	if !ok {
		return nil
	}
	raw := make([]string, 0, len(list))
	for _, item := range list {
		im, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if v, ok := im["vod_play_from"].(string); ok && v != "" {
			raw = append(raw, v)
		}
	}
	return collectFroms(raw)
}

type xmlDetailDoc struct {
	List *xmlDetailList `xml:"list"`
}

type xmlDetailList struct {
	Videos []xmlDetailVideo `xml:"video"`
}

type xmlDetailVideo struct {
	DT string `xml:"dt"`
}

// xmlFroms reads each list/video/dt and splits by $$$ (v11 xmlFroms).
func xmlFroms(body string) []string {
	var doc xmlDetailDoc
	if err := xml.Unmarshal([]byte(body), &doc); err != nil {
		return nil
	}
	if doc.List == nil {
		return nil
	}
	raw := make([]string, 0, len(doc.List.Videos))
	for _, v := range doc.List.Videos {
		if v.DT != "" {
			raw = append(raw, v.DT)
		}
	}
	return collectFroms(raw)
}

// collectFroms mirrors v11 ResourceHubPlayerService::collect: split each value
// by $$$, trim, drop empty/"0"/duplicates (hash-dedup, first-seen order), cap
// at maxFroms.
func collectFroms(values []string) []string {
	out := make([]string, 0, len(values))
	seen := make(map[string]bool)
	for _, v := range values {
		for _, from := range strings.Split(v, "$$$") {
			from = strings.TrimSpace(from)
			if from == "" || from == "0" || seen[from] {
				continue
			}
			seen[from] = true
			out = append(out, from)
			if len(out) >= maxFroms {
				return out
			}
		}
	}
	return out
}
