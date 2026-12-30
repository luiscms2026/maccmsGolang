package pagewire

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/flipped-aurora/gin-vue-admin/server/service/catalog/visibility"
	"github.com/flipped-aurora/gin-vue-admin/server/service/member/access"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/metadata"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/urlrule"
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
	err = scope.ExcludeDisabled(resolver.db.WithContext(ctx).Table("vod"), "type_id").Select("id,type_id,name,pic,blurb,group_id,points,points_play,points_down,pwd,pwd_play,pwd_down,copyright").Where("id=? AND status=1 AND recycled_at IS NULL", id).Take(&video).Error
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
	allowed = allowed && video.GroupID == 0
	status := copyright.Status(resolver.settings.CopyrightStatus)
	if !status.Valid() {
		return reject(503)
	}
	var gate copyright.Gate
	if route.Kind == "play" {
		gate = copyright.PlayPageGate(copyright.PlayInput{
			Copyrighted: video.Copyright != 0, CopyrightStatus: status, PlayAllowedByGroup: allowed,
			Blocked:               !allowed || video.Points != 0 || video.PointsPlay != 0,
			ViewPointsStillLocked: video.Points != 0, ViewPointsPrice: int(video.Points),
			PlayPointsStillLocked: video.PointsPlay != 0, PlayPointsPrice: int(video.PointsPlay),
			DetailPasswordLocked: video.Pwd != "", PlayPasswordLocked: video.PwdPlay != "",
		})
	} else {
		gate = copyright.DownPageGate(copyright.DownInput{
			Copyrighted: video.Copyright != 0, CopyrightStatus: status, DownAllowedByGroup: allowed,
			Blocked:               !allowed || video.Points != 0 || video.PointsDown != 0,
			ViewPointsStillLocked: video.Points != 0, ViewPointsPrice: int(video.Points),
			DownPointsStillLocked: video.PointsDown != 0, DownPointsPrice: int(video.PointsDown),
			DetailPasswordLocked: video.Pwd != "", DownPasswordLocked: video.PwdDown != "",
		})
	}
	if gate.State == copyright.StateEmbed || gate.State == copyright.StateClosed || gate.State != copyright.StateOK && route.Kind == "down" {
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
			page.Data.Items = []resolve.PageItem{{Title: video.Name, URL: prefix + "/vod/" + route.ID}}
			return resolve.Result{Kind: resolve.KindMiss, Page: page, NoStore: true, SEO: &metadata.Theme{Slot: route.Kind, Module: "vod", Item: metadata.Item{Kind: "vod", ID: id, Name: video.Name, Blurb: video.Blurb, Pic: video.Pic}}}, nil
		}
	}
	return reject(404)
}
