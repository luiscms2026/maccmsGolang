package pagebuilder

import (
	"io"

	topicdetail "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-detail-topic_detail-template-twig"
)

// This file is the pagebuilder runtime entry for the topic_detail component
// (PB36). topic_detail is a detail block (palette: false) placed by the scaffold
// for topic detail pages; it reads the current topic object (obj.*) and the
// related-vod/art lists, and delegates the sort-tab re-fetch + cards + i18n to
// the SSR bridge. This entry bridges the JSON-shaped block
// ({"component":"topic_detail","props":{...}}) to the typed topicdetail
// component and passes the resolved runtime context as runtime values.

// TopicDetailRuntime carries the resolved runtime context and SSR resolvers the
// topic_detail template delegates to.
type TopicDetailRuntime struct {
	// Context is the current topic detail object (obj.*); TopicID 0 renders
	// nothing.
	Context topicdetail.Context
	// Path is maccms.path (home breadcrumb href); empty -> "/".
	Path string
	// TopicIndexURL is mac_url('topic/index'); empty -> "/topic".
	TopicIndexURL string
	// ImgURL resolves mac_url_img; nil returns the path unchanged.
	ImgURL func(string) string
	// LangKnown reports whether the title i18n key is known (mac_i18n_key).
	LangKnown func(title, lang string) bool
	// FavID resolves mac_user_fav_id(topic_id, 3); nil -> 0.
	FavID func(topicID int) int
	// Card renders one related-vod card via the shared vod_card partial.
	Card topicdetail.Card
	// ArtRow renders one related-art row via the shared art_row partial.
	ArtRow topicdetail.ArtRow
	// Ads renders the theme_ads banner1 slot.
	Ads topicdetail.Ads
	// VodFeed resolves the re-fetched related-vod lists (mac_vod).
	VodFeed topicdetail.VodFeed
	// ArtFeed resolves the re-fetched related-art list (mac_art).
	ArtFeed topicdetail.ArtFeed
}

// TopicDetailProps extracts the topic_detail designer props from a JSON-shaped
// block. It is the page-tree -> typed-props bridge; it starts from the
// component defaults (ShowIntro/VodSort true, headings, etc.) and overrides the
// present keys, matching the component's contract.
func TopicDetailProps(block map[string]any) topicdetail.Props {
	props, _ := block["props"].(map[string]any)
	return topicDetailPropsFromMap(props)
}

func topicDetailPropsFromMap(props map[string]any) topicdetail.Props {
	p := topicdetail.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["show_intro"]; ok {
		p.ShowIntro = phpBool(v)
	}
	if v, ok := props["num"]; ok {
		p.Num = phpIntCast(v)
	}
	if v, ok := props["vod_title"]; ok {
		p.VodTitle = stringOf(v)
	}
	if v, ok := props["vod_title_lang"]; ok {
		p.VodTitleLang = stringOf(v)
	}
	if v, ok := props["art_title"]; ok {
		p.ArtTitle = stringOf(v)
	}
	if v, ok := props["art_title_lang"]; ok {
		p.ArtTitleLang = stringOf(v)
	}
	if v, ok := props["vod_sort"]; ok {
		p.VodSort = phpBool(v)
	}
	if v, ok := props["vod_sort_default"]; ok {
		p.VodSortDefault = stringOf(v)
	}
	return p
}

// RenderTopicDetail renders one topic_detail block (JSON-shaped) into w using
// the topicdetail component. Props are read from block["props"]; rt supplies
// the resolved context and resolvers. It performs no I/O beyond writing to w.
func RenderTopicDetail(w io.Writer, block map[string]any, rt TopicDetailRuntime) error {
	return topicdetail.Render(w, topicdetail.Config{
		Props:         TopicDetailProps(block),
		Context:       rt.Context,
		Path:          rt.Path,
		TopicIndexURL: rt.TopicIndexURL,
		ImgURL:        rt.ImgURL,
		LangKnown:     rt.LangKnown,
		FavID:         rt.FavID,
		Card:          rt.Card,
		ArtRow:        rt.ArtRow,
		Ads:           rt.Ads,
		VodFeed:       rt.VodFeed,
		ArtFeed:       rt.ArtFeed,
	})
}

// FindTopicDetailBlock returns the first topic_detail block in a page tree
// across all six regions (the scaffold places it in the topic detail content).
// It returns nil when the page carries no topic_detail block.
func FindTopicDetailBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "topic_detail" {
				return b
			}
		}
	}
	return nil
}

// RenderTopicDetailPage renders the topic_detail block of a page tree (the
// preset/page-tree -> HTML entry). The bool reports whether the page carried a
// topic_detail block; false means nothing was written (and err is nil), which
// is a valid outcome for pages without a topic detail, not an error.
func RenderTopicDetailPage(w io.Writer, page map[string]any, rt TopicDetailRuntime) (bool, error) {
	block := FindTopicDetailBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderTopicDetail(w, block, rt)
}
