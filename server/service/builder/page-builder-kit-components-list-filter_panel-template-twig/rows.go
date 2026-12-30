package filterpanel

// DefaultRows returns the preset's default row configuration (the template's
// `{% if p.preset == ... %}` branches). Options/items are left empty here; the
// dynamic item lists (mac_type / mac_class / ...) are resolved at render time
// through Resolvers. The returned slice is always freshly allocated so callers
// may append (e.g. the letter row) without aliasing.
func DefaultRows(preset string, showLetter bool) []Row {
	rows := presetRows(preset)
	if showLetter && (preset == "vod_show" || preset == "art_show" || preset == "manga_show") {
		rows = append(rows, Row{
			Type:      RowField,
			Field:     "letter",
			Label:     "字母",
			LabelLang: "string_show_zm",
		})
	}
	return rows
}

func presetRows(preset string) []Row {
	switch preset {
	case "vod_show":
		return []Row{
			{Type: RowSubtype, Flag: "show"},
			{Type: RowField, Field: "class", Label: "类型", LabelLang: "string_show_leixing"},
			{Type: RowField, Field: "area", Label: "地区", LabelLang: "string_show_dq"},
			{Type: RowField, Field: "lang", Label: "语言", LabelLang: "string_show_yy"},
			{Type: RowField, Field: "year", Label: "年份", LabelLang: "string_show_nf"},
		}
	case "art_show":
		return []Row{
			{Type: RowSubtype, Flag: "show"},
		}
	case "manga_show":
		return []Row{
			{Type: RowSubtype, Flag: "show"},
			{Type: RowField, Field: "class", Label: "类型", LabelLang: "string_show_leixing"},
		}
	case "vod_type":
		return []Row{
			{Type: RowSubtype, Flag: "show"},
		}
	case "map_index":
		return []Row{
			{Type: RowSort, Field: "by", Label: "排序", LabelLang: "string_px", Default: "time", URLMode: "route", Route: "map/index", Options: []Option{
				{Value: "time", Label: "按最新", LabelLang: "string_search_zx"},
				{Value: "hits", Label: "按最热", LabelLang: "string_search_zr"},
				{Value: "score", Label: "按评分", LabelLang: "string_search_pf"},
			}},
			{Type: RowTopTypes, Field: "type", Label: "分类", LabelLang: "string_show_zfl", URLMode: "route", Route: "map/index"},
			{Type: RowField, Field: "area", Label: "地区", LabelLang: "string_show_dq", URLMode: "route", Route: "map/index"},
			{Type: RowField, Field: "year", Label: "年份", LabelLang: "string_show_nf", URLMode: "route", Route: "map/index"},
			{Type: RowField, Field: "class", Label: "类型", LabelLang: "string_show_leixing", URLMode: "route", Route: "map/index"},
		}
	case "vod_search":
		return []Row{
			{Type: RowSort, Field: "by", Label: "排序", LabelLang: "string_px", Default: "time", URLMode: "search", Options: []Option{
				{Value: "time", Label: "按最新", LabelLang: "string_search_zx"},
				{Value: "hits", Label: "按最热", LabelLang: "string_search_zr"},
				{Value: "duration", Label: "按时长", LabelLang: "string_search_sc"},
			}},
		}
	default:
		return []Row{}
	}
}
