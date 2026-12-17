package datareplace

// The generic table/field whitelist (v11 DataFieldWhitelist::GENERIC). It is a
// compile-time constant, NOT a runtime table-structure scan: the sensitive
// surface is explicitly registered, so a new column never becomes replaceable
// automatically. Text columns only — numeric/date/JSON columns are excluded
// (substring-replacing them yields garbage or corrupts JSON). 超级管理员仍可
// 替换白名单外的任意文本列（issue #835，见 Service.assertTarget）。
var genericWhitelist = map[string][]string{
	"vod": {
		"name", "sub", "en", "audit_remark", "color",
		"pic", "pic_thumb", "pic_slide", "pic_original",
		"blurb", "seo_title", "seo_des", "remarks", "pubdate", "serial", "tv", "weekday",
		"area", "lang", "version", "state", "author", "jump_url",
		"tpl", "tpl_play", "tpl_down", "duration", "reurl",
		"pwd", "pwd_url", "pwd_play", "pwd_play_url", "pwd_down", "pwd_down_url",
		"content",
	},
	"art": {
		"name", "sub", "en", "color", "source_name", "author",
		"pic", "pic_thumb", "pic_slide",
		"blurb", "seo_title", "seo_des", "remarks", "jump_url", "tpl",
		"pwd", "pwd_url", "title", "note", "content",
	},
	"manga": {
		"name", "sub", "en", "color", "source_name", "author",
		"pic", "pic_thumb", "pic_slide",
		"blurb", "seo_title", "seo_des", "remarks", "jump_url", "tpl",
		"pwd", "pwd_url", "content", "serial", "chapter_from", "copyright_info",
	},
	"vod_play_url": {"name", "url"},
	"vod_down_url": {"name", "url"},
	"website":      {"pic", "logo", "jump_url"},
	"link":         {"url", "logo"},
}

// Player (batch-player) dedicated surface — a separate endpoint from the
// generic replace: fixed tables, whole-value exact match, field limited to
// flag/server (v11 DataFieldWhitelist PLAYER_FIELDS / playerTargetTables).
var playerFields = []string{"flag", "server"}

const (
	playerTable   = "vod_play_source"
	downloadTable = "vod_down_source"
)

// playerTargetTables maps target → tables in fixed order (先播放源后下载源),
// or nil for an invalid target.
func playerTargetTables(target string) []string {
	switch target {
	case "all":
		return []string{playerTable, downloadTable}
	case "play":
		return []string{playerTable}
	case "down":
		return []string{downloadTable}
	default:
		return nil
	}
}

// textTypes is the v11 TEXT_TYPES set for the super-admin arbitrary-table path
// (numeric/date columns have no meaningful substring replace).
var textTypes = map[string]bool{
	"char": true, "varchar": true, "tinytext": true, "text": true,
	"mediumtext": true, "longtext": true,
}

// isGenericAllowed reports whether (table, field) is on the generic whitelist.
func isGenericAllowed(table, field string) bool {
	fields, ok := genericWhitelist[table]
	if !ok {
		return false
	}
	for _, f := range fields {
		if f == field {
			return true
		}
	}
	return false
}

// isPlayerFieldAllowed reports whether field is one of the batch-player fields.
func isPlayerFieldAllowed(field string) bool {
	for _, f := range playerFields {
		if f == field {
			return true
		}
	}
	return false
}

// isSelfTable guards against a super-admin replace targeting the task tables.
func isSelfTable(table string) bool {
	return table == taskTable || table == rowTable
}

// genericTables returns the whitelist tables in registration order (for
// ListFields).
func genericTables() []string {
	return []string{"vod", "art", "manga", "vod_play_url", "vod_down_url", "website", "link"}
}
