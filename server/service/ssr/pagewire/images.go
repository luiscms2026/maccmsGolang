package pagewire

import (
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/global"
	"github.com/flipped-aurora/gin-vue-admin/server/service/imageurl"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/metadata"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

// Only the active upload disk's public prefix is relevant. Never infer a
// browser URL from the private S3 endpoint or the theme artifact bucket.
func uploadPrefix() string {
	c := &global.GVA_CONFIG
	switch c.System.OssType {
	case "local":
		if p := strings.Trim(c.Local.Path, "/"); p != "" {
			return "/" + p
		}
	case "minio":
		return c.Minio.BucketUrl
	case "aws-s3":
		return c.AwsS3.BaseURL
	case "cloudflare-r2":
		return c.CloudflareR2.BaseURL
	case "tencent-cos":
		return c.TencentCOS.BaseURL
	case "aliyun-oss":
		return c.AliyunOSS.BucketUrl
	case "qiniu":
		return c.Qiniu.ImgPath
	}
	return ""
}

// Resolve only permission-filtered fields. Theme adapters receive final URLs
// and an allowlisted body, never storage configuration or proxy settings.
func projectImages(r imageurl.Resolver, data *resolve.PageData, t *metadata.Theme) {
	t.Item.Pic = r.Image(t.Item.Pic)
	t.Canonical = r.Prefix(t.Canonical) // social copy only, not the layout canonical
	if data.Arts != nil {
		for index := range data.Arts.Hot {
			data.Arts.Hot[index].Pic = r.Image(data.Arts.Hot[index].Pic)
		}
	}
	if plugin := data.Plugin; plugin != nil {
		for index := range plugin.Cases {
			example := &plugin.Cases[index]
			example.Original = r.Image(example.Original)
			example.Result = r.Image(example.Result)
			example.Thumb = r.Image(example.Thumb)
		}
	}
	for i := range data.Items {
		data.Items[i].Pic = r.Image(data.Items[i].Pic)
	}
	if t.Item.ID > 0 && data.Actors == nil {
		data.Cover = t.Item.Pic
		data.BodyHTML = r.Content(t.Item.Content)
		t.Item.Content = data.BodyHTML
	}
	if a := data.Actors; a != nil {
		if a.Actor != nil {
			a.Actor.Pic = t.Item.Pic
			a.Actor.PicThumb = r.Image(a.Actor.PicThumb)
			data.BodyHTML = r.Content(a.Actor.Content)
			t.Item.Content = data.BodyHTML
			a.Actor.Content = imageurl.Text(data.BodyHTML)
		}
		for _, cards := range [][]resolve.ActorCard{a.Items, a.RelatedVods, a.Roles} {
			for i := range cards {
				cards[i].Pic = r.Image(cards[i].Pic)
				cards[i].PicThumb = r.Image(cards[i].PicThumb)
			}
		}
	}
}
