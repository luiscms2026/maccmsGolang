// Package playerconfig implements the D02 「播放器／播放服务器／下载器」 dictionary
// slice: the admin CRUD over the player / play_server / downloader tables plus
// the code unique key, the referenced-delete rejection, and the
// batch / sorts / import / export / batch-delete sub-endpoints. It mirrors v11
// PlayerService / PlayServerService / DownloaderService and their shared
// ConcernsCodeDictionary trait
// (app/common/service/{PlayerService,PlayServerService,DownloaderService,
// ConcernsCodeDictionary}.php).
//
// The three tables differ only in which columns they carry and which tables
// reference them:
//
//	player       code,name,show_name,status,sort,target,parse_url,is_parse,tip,options
//	             referenced by vod_play_source.flag
//	play_server  code,name,status,sort,options
//	             referenced by vod_play_source.server and vod_down_source.server
//	downloader   code,name,show_name,status,sort,options
//	             (options carries tip/target/is_parse/parse_url, no top-level columns)
//	             referenced by vod_down_source.flag
//
// Only the v11 contract is kept here. The v10 import/export entry (the
// `v10_base64` payload conversion, the `format=v10` base64 export and the
// v10 sort-base / content_lang translation) is deliberately not restored, per
// the task decision "只保留 v11 契约，不恢复 v10 入口" — v11 import is a plain
// JSON upsert and v11 export returns the same JSON shape as show.
//
// The package is a pure, self-contained slice with no database, cache or
// network: persistence is expressed through the Store interface so a later GORM
// adapter can plug the three tables (and the vod_play_source / vod_down_source
// reference checks) without touching this package; MemoryStore backs tests and
// local development. The in-memory store matches codes and reference columns
// case-insensitively, mirroring the utf8mb4_0900_ai_ci collation of those
// columns (the display matching in package player is a separate, case-sensitive
// PHP-map-key concern).
//
// Out of scope for this slice (kept for the integrator): HTTP routing and
// permission points (player/play_server/downloader.*), the GORM adapter, cache
// domain bumping (CacheKey player/play_server/downloader/vod), and the
// /player/{code}.js web output (PlayerService::jsFor).
package playerconfig
