package metadata

import "strings"

// Fields are independent: a partial override never clears another source.
type Fields struct {
	Title, Description, Keywords string
}

// Item is an already authorized, localized public projection, never a raw
// record. In particular a locked body must not be passed as Content.
type Item struct {
	Kind                               string
	ID                                 int64
	Name, Blurb, Content, Remarks, Pic string
	Tags                               []string
	SEO                                Fields
}

// Theme is the Twig context of layout/base and widget/seo_meta. Module
// is seo_module (not every detail template declares one); Slot is seo_seos.
type Theme struct {
	Pack, SiteURL, Canonical, Slot, Module string
	Site, Type, ModuleSEO, AI              Fields
	Seos                                   map[string]string
	Item                                   Item
}

type Head struct {
	Fields
	Social string
}

func first(values ...string) string {
	for _, s := range values {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}

func join(a, sep, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + sep + b
}

// ThemeSlot selects the seos key prefix shared by the loader and renderer.
func (t Theme) ThemeSlot() string {
	if t.Slot != "" {
		return t.Slot
	}
	if t.Item.ID > 0 {
		switch t.Item.Kind {
		case "vod":
			return "detail"
		case "art":
			return "artd"
		case "topic":
			return "topicd"
		}
	}
	if t.Module == "art" {
		return "arti"
	}
	return ""
}

// Build keeps the default theme's per-page meta blocks distinct from the
// two seo_meta widgets. Only lulu prepends detail seos to widget values.
func (t Theme) Build() Head {
	item := t.Item
	slot := t.ThemeSlot()
	var style Fields
	if slot != "" && t.Pack != "kanju" {
		style = Fields{t.Seos[slot+"_name"], t.Seos[slot+"_des"], t.Seos[slot+"_key"]}
	}
	var h Head
	socialTitle := item.Name
	tags := strings.Join(item.Tags, ",")
	if item.ID > 0 {
		title := item.Name
		if item.Kind == "topic" && t.Pack == "default" {
			title = first(item.SEO.Title, title)
			socialTitle = title
		}
		h.Title = join(join(title, "_", style.Title), " - ", t.Site.Title)
		if t.Pack == "default" || (t.Pack == "lulu" && (item.Kind == "vod" || item.Kind == "art")) {
			h.Title = first(t.AI.Title, h.Title)
		}
	} else if slot == "index" {
		h.Title = first(style.Title, t.Site.Title)
	}
	if t.Pack == "kanju" || t.Pack == "lulu" {
		if item.ID > 0 {
			h.Description = first(t.AI.Description, item.SEO.Description, item.Blurb)
			switch item.Kind {
			case "vod", "actor", "role":
				h.Description = first(h.Description, item.Content)
			case "website":
				h.Description = first(h.Description, item.Remarks)
			}
			h.Keywords = first(t.AI.Keywords, item.SEO.Keywords, tags)
		}
		h.Description = first(h.Description, t.Type.Description)
		h.Keywords = first(h.Keywords, t.Type.Keywords)
		switch t.Module {
		case "vod", "art", "actor", "role", "plot":
			h.Description = first(h.Description, t.ModuleSEO.Description)
			h.Keywords = first(h.Keywords, t.ModuleSEO.Keywords)
		}
		switch slot {
		case "detail", "play", "down", "artd", "topicd":
			h.Description = style.Description + h.Description
			h.Keywords = join(style.Keywords, ",", h.Keywords)
		default:
			h.Description = first(h.Description, style.Description)
			h.Keywords = first(h.Keywords, style.Keywords)
		}
		h.Description = Plain(first(h.Description, t.Site.Description))
		h.Keywords = plainN(first(h.Keywords, t.Site.Keywords), 200)
	} else {
		switch item.Kind {
		case "actor", "role":
			h.Description = first(Plain(item.Content), Plain(item.Blurb))
		case "vod":
			h.Description = first(t.AI.Description, style.Description+first(item.Blurb, Plain(item.Content)))
			h.Keywords = first(t.AI.Keywords, join(style.Keywords, ",", tags))
		case "art":
			h.Description = first(t.AI.Description, join(style.Description, ",", Plain(item.Blurb)))
			h.Keywords = first(t.AI.Keywords, join(style.Keywords, ",", tags))
		case "manga":
			h.Description = first(t.AI.Description, Plain(item.Blurb))
			h.Keywords = first(t.AI.Keywords, tags)
		case "topic":
			h.Description = first(item.SEO.Description, style.Description)
			h.Keywords = first(item.SEO.Keywords, style.Keywords)
		default:
			h.Description = first(t.ModuleSEO.Description, style.Description, t.Site.Description)
			h.Keywords = first(t.ModuleSEO.Keywords, style.Keywords, t.Site.Keywords)
		}
	}
	if item.ID > 0 && t.Pack != "kanju" {
		var url, pic string
		if base := SiteBase(t.SiteURL); base != "" {
			url = Absolute(t.Canonical, base)
			pic = Absolute(item.Pic, base)
		}
		h.Social = Render(item.Kind, socialTitle, first(h.Description, item.Blurb), url, pic)
	}
	return h
}
