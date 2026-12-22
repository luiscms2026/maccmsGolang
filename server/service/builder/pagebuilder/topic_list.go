package pagebuilder

import (
	"io"

	topiclist "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-list-topic_list-template-twig"
)

// This file is the pagebuilder runtime entry for the topic_list component
// (PB63). topic_list is a list block (palette: false) that renders a topic
// cover grid. This entry bridges the JSON-shaped block ({"component":
// "topic_list","props":{"num":8,...}}) to the typed topiclist component and
// passes the resolved topics + resolvers as runtime values.

// TopicListRuntime carries the resolved topics and SSR resolvers the topic_list
// template delegates to.
type TopicListRuntime struct {
	// Items is the already-fetched topic list (mac_topic).
	Items []topiclist.Item
	// CoverClasses mirrors pb_cover_classes(props).
	CoverClasses func(p topiclist.Props) string
	// CoverStyle mirrors pb_cover_style(props).
	CoverStyle func(p topiclist.Props) string
	// Card renders the shared topic_card partial.
	Card func(w io.Writer, item topiclist.Item) error
	// Footer renders the shared list_footer partial.
	Footer func(w io.Writer, hasItems bool, usePaging bool, emptyPreset, emptyTitle, emptyTitleLang string) error
}

// TopicListProps extracts the topic_list designer props (num / by / order /
// paging / pageurl / card / ratio) from a JSON-shaped block.
func TopicListProps(block map[string]any) topiclist.Props {
	props, _ := block["props"].(map[string]any)
	p := topiclist.DefaultProps()
	if props == nil {
		return p
	}
	if v, ok := props["num"]; ok {
		p.Num = phpIntCast(v)
	}
	if v, ok := props["by"]; ok {
		p.By = stringOf(v)
	}
	if v, ok := props["order"]; ok {
		p.Order = stringOf(v)
	}
	if v, ok := props["paging"]; ok {
		p.Paging = phpBool(v)
	}
	if v, ok := props["pageurl"]; ok {
		p.PageURL = stringOf(v)
	}
	if v, ok := props["card"]; ok {
		p.Card = stringOf(v)
	}
	if v, ok := props["ratio"]; ok {
		p.Ratio = stringOf(v)
	}
	return p
}

// RenderTopicList renders one topic_list block (JSON-shaped) into w using the
// topiclist component. Props are read from block["props"]; rt supplies the
// resolved topics and resolvers.
func RenderTopicList(w io.Writer, block map[string]any, rt TopicListRuntime) error {
	return topiclist.Render(w, topiclist.Config{
		Props: TopicListProps(block),
		Items: rt.Items,
		Resolvers: &topiclist.Resolvers{
			CoverClasses: rt.CoverClasses,
			CoverStyle:   rt.CoverStyle,
			Card:         rt.Card,
			Footer:       rt.Footer,
		},
	})
}

// FindTopicListBlock returns the first topic_list block in a page tree across
// all six regions.
func FindTopicListBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "topic_list" {
				return b
			}
		}
	}
	return nil
}

// RenderTopicListPage renders the topic_list block of a page tree (the
// preset/page-tree -> HTML entry).
func RenderTopicListPage(w io.Writer, page map[string]any, rt TopicListRuntime) (bool, error) {
	block := FindTopicListBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderTopicList(w, block, rt)
}
