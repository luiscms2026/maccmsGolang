package pagewire

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/access"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/metadata"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
	"github.com/flipped-aurora/gin-vue-admin/server/service/trade/unlock"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/copyright"
	"github.com/flipped-aurora/gin-vue-admin/server/service/vod/entity"
	"gorm.io/gorm"
)

func (resolver *contentResolver) episodeLinks(ctx context.Context, id int64, kind, prefix string, data *resolve.PageData) error {
	table := "vod_play_url"
	if kind == "down" {
		table = "vod_down_url"
	}
	var rows []struct {
		Sid, Nid int
		Name     string
	}
	err := resolver.db.WithContext(ctx).Table(table).Select("sid,nid,name").Where("vod_id=?", id).Order("sid,nid").Find(&rows).Error
	if err != nil {
		return err
	}
	for _, row := range rows {
		link, err := resolver.urls.Build(ctx, urlrule.Kind(kind), urlrule.Params{"id": id, "sid": row.Sid, "nid": row.Nid})
		if err != nil {
			return err
		}
		if row.Name == "" {
			row.Name = fmt.Sprintf("第%d集", row.Nid)
		}
		data.Links = append(data.Links, resolve.PageItem{ID: int64(row.Nid), Title: row.Name, URL: prefix + link})
	}
	return nil
}

func (resolver *contentResolver) media(ctx context.Context, site *resolve.Site, route resolve.Route) (resolve.Result, error) {
	id, err := strconv.ParseInt(route.ID, 10, 32)
	if err != nil || id < 1 {
		return reject(404)
	}
	scope := visibility.From(ctx)
	var video entity.Vod
	err = scope.ExcludeDisabled(resolver.db.WithContext(ctx).Table("vod"), "type_id").Select("id,type_id,name,pic,blurb,group_id,points,points_play,points_down,pwd,pwd_play,pwd_down,copyright,try_see").Where("id=? AND status=1 AND recycled_at IS NULL", id).Take(&video).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return reject(404)
	}
	if err != nil {
		return resolve.Result{}, err
	}
	allowed := true
	if scope.MemberEnabled {
		action := access.ActionPlay
		if route.Kind == "down" {
			action = access.ActionDown
		}
		allowed, err = resolver.access.IsAllowed(ctx, scope.UserID, int(video.TypeID), action)
		if err != nil {
			return resolve.Result{}, err
		}
	}
	trialMinutes := 0
	if !allowed && route.Kind == "play" && video.GroupID == 0 {
		preview, err := resolver.access.IsAllowed(ctx, scope.UserID, int(video.TypeID), access.ActionTrysee)
		if err != nil {
			return resolve.Result{}, err
		}
		if preview {
			trialMinutes = int(video.TrySee)
			if trialMinutes == 0 {
				var setting struct{ Value string }
				if err := resolver.db.WithContext(ctx).Table("config").Select("value").Where("scope='user' AND name='trysee'").Limit(1).Find(&setting).Error; err != nil {
					return resolve.Result{}, err
				}
				trialMinutes, _ = intValue(setting.Value)
			}
		}
	}
	trial := trialMinutes > 0 && trialMinutes <= 1440
	allowed = (allowed || trial) && video.GroupID == 0
	viewLocked := video.Points != 0
	whole, err := unlock.Pricing(ctx, resolver.db, "vod")
	if err != nil {
		return resolve.Result{}, err
	}
	actionLocked := !whole && (route.Kind == "play" && video.PointsPlay != 0 || route.Kind == "down" && video.PointsDown != 0)
	if allowed && viewLocked {
		purchased, err := resolver.purchased(ctx, int64(scope.UserID), "vod", "view", id, 0, 0)
		if err != nil {
			return resolve.Result{}, err
		}
		viewLocked = !purchased
	}
	if allowed && actionLocked {
		purchased, err := resolver.purchased(ctx, int64(scope.UserID), "vod", route.Kind, id, route.SID, route.NID)
		if err != nil {
			return resolve.Result{}, err
		}
		actionLocked = !purchased
	}
	mediaUnlocked, err := resolver.mpt.IsVodUnlocked(ctx, int64(scope.UserID), int64(video.TypeID), id)
	if err != nil {
		return resolve.Result{}, err
	}
	blocked := !allowed || viewLocked || actionLocked || !mediaUnlocked
	status := copyright.Status(resolver.settings.CopyrightStatus)
	if !status.Valid() {
		return reject(503)
	}
	for _, check := range []struct{ dimension, password string }{{"view", video.Pwd}, {"play", video.PwdPlay}, {"down", video.PwdDown}} {
		if check.password == "" || (check.dimension != "view" && check.dimension != route.Kind) {
			continue
		}
		unlocked, err := resolver.passwords.allowed(ctx, "vod", check.dimension, id)
		if err != nil {
			return resolve.Result{}, err
		}
		if !unlocked {
			return passwordWall("vod", check.dimension, id)
		}
	}
	var gate copyright.Gate
	if route.Kind == "play" {
		gate = copyright.PlayPageGate(copyright.PlayInput{
			Copyrighted: video.Copyright != 0, CopyrightStatus: status, PlayAllowedByGroup: allowed, PlayTrysee: trial, TryseeMinutes: trialMinutes,
			Blocked:               blocked,
			ViewPointsStillLocked: viewLocked, ViewPointsPrice: int(video.Points),
			PlayPointsStillLocked: actionLocked, PlayPointsPrice: int(video.PointsPlay),
		})
	} else {
		gate = copyright.DownPageGate(copyright.DownInput{
			Copyrighted: video.Copyright != 0, CopyrightStatus: status, DownAllowedByGroup: allowed,
			Blocked:               blocked,
			ViewPointsStillLocked: viewLocked, ViewPointsPrice: int(video.Points),
			DownPointsStillLocked: actionLocked, DownPointsPrice: int(video.PointsDown),
		})
	}
	if gate.State == copyright.StateEmbed && !trial || gate.State == copyright.StateClosed || gate.State != copyright.StateOK && route.Kind == "down" && gate.Reason != copyright.ReasonPoints {
		return reject(403)
	}
	prefix := langPrefix(site, route)
	current, err := resolver.urls.Build(ctx, urlrule.Kind(route.Kind), urlrule.Params{"id": id, "sid": route.SID, "nid": route.NID})
	if err != nil {
		return resolve.Result{}, err
	}
	page := &resolve.Page{Template: site.Template + "/" + route.Kind, Canonical: prefix + current, Title: video.Name, Data: resolve.PageData{SiteName: resolver.siteName, SID: route.SID, NID: route.NID, GateState: string(gate.State), GateReason: string(gate.Reason), GatePoints: gate.Points}}
	if err := resolver.episodeLinks(ctx, id, route.Kind, prefix, &page.Data); err != nil {
		return resolve.Result{}, err
	}
	for _, link := range page.Data.Links {
		if link.URL == page.Canonical {
			page.Title += " - " + link.Title
			if gate.Reason == copyright.ReasonPoints {
				page.Data.PurchaseDimension = route.Kind
				if viewLocked {
					page.Data.PurchaseDimension = "view"
				}
			}
			playable := gate.State == copyright.StateOK || gate.Reason == copyright.ReasonTrysee
			if gate.Reason == copyright.ReasonTrysee {
				page.Data.TrialSeconds = 60 * trialMinutes
			}
			if route.Standalone && !playable {
				return reject(403)
			}
			if playable {
				page.Data.MediaHref = fmt.Sprintf("%s/vod/%ser/%d/%d/%d", prefix, route.Kind, id, route.SID, route.NID)
				page.Data.MediaKind = route.Kind
				if route.Standalone {
					address, frame, err := resolver.directMedia(ctx, route, id)
					if err != nil {
						return resolve.Result{}, err
					}
					if address == "" {
						return reject(404)
					}
					if frame && trial {
						return reject(403)
					}
					page.Data.PlayerFrame = frame
					page.Data.MediaURL = address
					page.Template = "media.html"
					page.Robots = "noindex,nofollow"
				}
			}
			page.Data.Items = []resolve.PageItem{{Title: video.Name, URL: prefix + "/vod/" + route.ID}}
			return resolve.Result{Kind: resolve.KindMiss, Page: page, NoStore: true, SEO: &metadata.Theme{Slot: route.Kind, Module: "vod", Item: metadata.Item{Kind: "vod", ID: id, Name: video.Name, Blurb: video.Blurb, Pic: video.Pic}}}, nil
		}
	}
	return reject(404)
}

func (resolver *contentResolver) directMedia(ctx context.Context, route resolve.Route, id int64) (string, bool, error) {
	query := resolver.db.WithContext(ctx)
	fields := "u.url"
	if route.Kind == "play" {
		fields = "u.url,p.is_parse,p.parse_url"
		query = query.Table("vod_play_url u").Joins("JOIN vod_play_source s ON s.id=u.source_id AND s.vod_id=u.vod_id AND s.sid=u.sid").Joins("JOIN player p ON p.code=s.flag AND p.status=1").Where("s.server='' OR EXISTS (SELECT 1 FROM play_server WHERE code=s.server AND status=1)")
	} else {
		query = query.Table("vod_down_url u").Joins("JOIN vod_down_source s ON s.id=u.source_id AND s.vod_id=u.vod_id AND s.sid=u.sid").Joins("JOIN downloader d ON d.code=s.flag AND d.status=1")
	}
	var source struct {
		URL      string
		IsParse  int
		ParseURL string
	}
	if err := query.Select(fields).Where("u.vod_id=? AND u.sid=? AND u.nid=?", id, route.SID, route.NID).Scan(&source).Error; err != nil {
		return "", false, err
	}
	address := strings.TrimSpace(source.URL)
	if strings.HasPrefix(address, "upload/") {
		address = "/" + address
	}
	parsed, err := url.Parse(address)
	if err != nil || parsed.User != nil || strings.ContainsAny(address, "\\\r\n") || strings.HasPrefix(address, "//") {
		return "", false, nil
	}
	if !(parsed.Scheme == "https" && parsed.Hostname() != "" || strings.HasPrefix(address, "/upload/")) {
		return "", false, nil
	}
	if source.IsParse == 0 {
		return address, false, nil
	}
	endpoint, err := url.Parse(source.ParseURL)
	if err != nil || endpoint.Scheme != "https" || endpoint.Hostname() == "" || endpoint.User != nil || endpoint.Fragment != "" || source.IsParse != 1 {
		return "", false, nil
	}
	return endpoint.String() + url.QueryEscape(address), true, nil
}
