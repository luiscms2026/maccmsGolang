package routediff

import "strings"

// routesTSV is the compile-time transcription of docs/reference/raw/routes.tsv
// (1090 lines: 1 header row + 1089 data rows). It is embedded as a Go raw
// string so the checker and its tests never read the docs/ directory at test
// time — the verification containers copy only the server module, and a
// checked-in .tsv file would fall outside the task's allowed write set
// (server/integration/q99/routediff/, .go files only).
//
// The content is byte-identical to the reference file (sha256
// 7ab9a5b1b02008a0d0268ac90538f98282e58093b92082a99ca136f5df61927c, 164798 bytes UTF-8). The parser test pins 1089 rows, the
// 判定 distribution (核对 1057 / 排除旧入口 26 / 仅支付边界 6) and the byte
// length / sha256, so a transcription that drops, mangles or drifts from a
// routes.tsv update is caught, never silent.
const routesTSV = `域	应用	方法	路径	表面处理器	显式权限	局部中间件	路由证据	实现线索	判定
07	admin	GET	/admin/plugin-market	PluginMarket/index	plugin_market.read	AdminAuth,AdminPermission	app/admin/route/route.php:12	app/admin/controller/PluginMarket.php:30	核对
07	admin	POST	/admin/plugin-market/install	PluginMarket/install	plugin_market.install	AdminAuth,AdminPermission	app/admin/route/route.php:14	app/admin/controller/PluginMarket.php:37	核对
07	admin	GET	/admin/plugin-market/:slug/versions	PluginMarket/versions	plugin_market.read	AdminAuth,AdminPermission	app/admin/route/route.php:16	app/admin/controller/PluginMarket.php:51	核对
07	admin	POST	/admin/plugin-market/:slug/rollback	PluginMarket/rollback	plugin_market.install	AdminAuth,AdminPermission	app/admin/route/route.php:18	app/admin/controller/PluginMarket.php:57	核对
07	admin	POST	/admin/plugin-market/refresh	PluginMarket/refresh	plugin_market.read	AdminAuth,AdminPermission	app/admin/route/route.php:20	app/admin/controller/PluginMarket.php:69	核对
01	admin	GET	/admin/	Index/index			app/admin/route/route.php:28	app/admin/controller/Index.php:48	核对
01	admin	POST	/admin/auth/login	Auth/login			app/admin/route/route.php:31	app/admin/controller/Auth.php:38	核对
01	admin	POST	/admin/auth/logout	Auth/logout		AdminAuth	app/admin/route/route.php:32	app/admin/controller/Auth.php:86	核对
01	admin	GET	/admin/auth/me	Auth/me		AdminAuth	app/admin/route/route.php:33	app/admin/controller/Auth.php:97	核对
01	admin	GET	/admin/auth/login-page	Auth/loginPage			app/admin/route/route.php:36	app/admin/controller/Auth.php:72	核对
01	admin	PUT	/admin/auth/password	Auth/updatePassword		AdminAuth	app/admin/route/route.php:39	app/admin/controller/Auth.php:118	核对
01	admin	POST	/admin/auth/unlock	Auth/unlock		AdminAuth	app/admin/route/route.php:41	app/admin/controller/Auth.php:138	核对
01	admin	GET	/admin/admins	Admin/index	admin.read	AdminAuth,AdminPermission	app/admin/route/route.php:48	app/admin/controller/Admin.php:29	核对
01	admin	POST	/admin/admins	Admin/store	admin.update	AdminAuth,AdminPermission	app/admin/route/route.php:50	app/admin/controller/Admin.php:47	核对
01	admin	GET	/admin/admins/:id	Admin/show	admin.read	AdminAuth,AdminPermission	app/admin/route/route.php:52	app/admin/controller/Admin.php:42	核对
01	admin	PUT	/admin/admins/:id	Admin/update	admin.update	AdminAuth,AdminPermission	app/admin/route/route.php:54	app/admin/controller/Admin.php:56	核对
01	admin	DELETE	/admin/admins/:id	Admin/destroy	admin.delete	AdminAuth,AdminPermission	app/admin/route/route.php:56	app/admin/controller/Admin.php:65	核对
01	admin	PUT	/admin/admins/:id/password	Admin/updatePassword	admin.update	AdminAuth,AdminPermission	app/admin/route/route.php:58	app/admin/controller/Admin.php:81	核对
01	admin	PUT	/admin/admins/:id/status	Admin/updateStatus	admin.update	AdminAuth,AdminPermission	app/admin/route/route.php:60	app/admin/controller/Admin.php:72	核对
01	admin	GET	/admin/permissions	Permission/index	admin.read	AdminAuth,AdminPermission	app/admin/route/route.php:63	app/admin/controller/Permission.php:25	核对
03	admin	GET	/admin/types	Type/index	type.read|vod.read|vod.create|vod.update|art.read|art.create|art.update|manga.read|manga.create|manga.update|website.read|website.create|website.update	AdminAuth,AdminPermission	app/admin/route/route.php:78	app/admin/controller/Type.php:43	核对
03	admin	GET	/admin/types/duplicates	Type/duplicates	type.read	AdminAuth,AdminPermission	app/admin/route/route.php:80	app/admin/controller/Type.php:160	核对
03	admin	POST	/admin/types/duplicates/clean	Type/cleanDuplicates	type.delete	AdminAuth,AdminPermission	app/admin/route/route.php:82	app/admin/controller/Type.php:166	核对
03	admin	GET	/admin/types/:id	Type/show	type.read	AdminAuth,AdminPermission	app/admin/route/route.php:84	app/admin/controller/Type.php:53	核对
03	admin	POST	/admin/types	Type/store	type.create	AdminAuth,AdminPermission	app/admin/route/route.php:86	app/admin/controller/Type.php:75	核对
03	admin	PUT	/admin/types/:id	Type/update	type.update	AdminAuth,AdminPermission	app/admin/route/route.php:88	app/admin/controller/Type.php:85	核对
03	admin	DELETE	/admin/types	Type/destroy	type.delete	AdminAuth,AdminPermission	app/admin/route/route.php:90	app/admin/controller/Type.php:95	核对
03	admin	PATCH	/admin/types/batch	Type/batch	type.update	AdminAuth,AdminPermission	app/admin/route/route.php:92	app/admin/controller/Type.php:105	核对
03	admin	PATCH	/admin/types/status	Type/status	type.update	AdminAuth,AdminPermission	app/admin/route/route.php:94	app/admin/controller/Type.php:132	核对
03	admin	POST	/admin/types/move	Type/move	type.update	AdminAuth,AdminPermission	app/admin/route/route.php:97	app/admin/controller/Type.php:122	核对
03	admin	PUT	/admin/types/:id/i18n/:lang	Type/i18n	type.update	AdminAuth,AdminPermission	app/admin/route/route.php:99	app/admin/controller/Type.php:142	核对
03	admin	GET	/admin/types/:id/extend	Type/extend	type.read	AdminAuth,AdminPermission	app/admin/route/route.php:101	app/admin/controller/Type.php:64	核对
01	admin	GET	/admin/config/:scope	Config/show	config.read|config_scope.{scope}	AdminAuth,AdminPermission	app/admin/route/route.php:107	app/admin/controller/Config.php:48	核对
07	admin	POST	/admin/plugin-market/upload	Plugin/uploadUnsigned	plugin_market.install_unsigned	AdminAuth,AdminPermission	app/admin/route/route.php:109	app/admin/controller/Plugin.php:44	核对
01	admin	PUT	/admin/config/:scope	Config/update	config.update|config_scope.{scope}	AdminAuth,AdminPermission	app/admin/route/route.php:111	app/admin/controller/Config.php:76	核对
01	admin	GET	/admin/config-display/theme	ConfigDisplay/theme	theme_display.read	AdminAuth,AdminPermission	app/admin/route/route.php:119	app/admin/controller/ConfigDisplay.php:38	核对
01	admin	PUT	/admin/config-display/theme	ConfigDisplay/updateTheme	theme_display.update	AdminAuth,AdminPermission	app/admin/route/route.php:121	app/admin/controller/ConfigDisplay.php:45	核对
01	admin	GET	/admin/config-display/theme-companions	ConfigDisplay/themeCompanions	theme_display.read	AdminAuth,AdminPermission	app/admin/route/route.php:123	app/admin/controller/ConfigDisplay.php:55	核对
05	admin	PUT	/admin/config/site/images/:field	SiteImage/setImage	config.update|config_scope.site	AdminAuth,AdminPermission	app/admin/route/route.php:134	app/admin/controller/SiteImage.php:33	核对
05	admin	DELETE	/admin/config/site/images/:field	SiteImage/clearImage	config.update|config_scope.site	AdminAuth,AdminPermission	app/admin/route/route.php:136	app/admin/controller/SiteImage.php:41	核对
05	admin	POST	/admin/config/site/banner	SiteImage/addBanner	config.update|config_scope.site	AdminAuth,AdminPermission	app/admin/route/route.php:138	app/admin/controller/SiteImage.php:48	核对
05	admin	DELETE	/admin/config/site/banner	SiteImage/removeBanner	config.update|config_scope.site	AdminAuth,AdminPermission	app/admin/route/route.php:140	app/admin/controller/SiteImage.php:56	核对
01	admin	GET	/admin/options/:key	Options/show	options.read|vod.read|vod.create|vod.update|art.read|art.create|art.update|manga.read|manga.create|manga.update|website.read|website.create|website.update	AdminAuth,AdminPermission	app/admin/route/route.php:143	app/admin/controller/Options.php:28	核对
01	admin	PUT	/admin/options/:key	Options/update	options.update	AdminAuth,AdminPermission	app/admin/route/route.php:145	app/admin/controller/Options.php:35	核对
03	admin	GET	/admin/tags	Tag/index	tag.read|vod.read|vod.create|vod.update|art.read|art.create|art.update|manga.read|manga.create|manga.update|website.read|website.create|website.update	AdminAuth,AdminPermission	app/admin/route/route.php:148	app/admin/controller/Tag.php:27	核对
03	admin	POST	/admin/tags	Tag/store	tag.create	AdminAuth,AdminPermission	app/admin/route/route.php:150	app/admin/controller/Tag.php:38	核对
03	admin	PUT	/admin/tags/:id	Tag/update	tag.update	AdminAuth,AdminPermission	app/admin/route/route.php:152	app/admin/controller/Tag.php:48	核对
03	admin	DELETE	/admin/tags	Tag/destroy	tag.delete	AdminAuth,AdminPermission	app/admin/route/route.php:154	app/admin/controller/Tag.php:58	核对
03	admin	GET	/admin/classes	Klass/index	class.read	AdminAuth,AdminPermission	app/admin/route/route.php:157	app/admin/controller/Klass.php:30	核对
03	admin	POST	/admin/classes	Klass/store	class.create	AdminAuth,AdminPermission	app/admin/route/route.php:159	app/admin/controller/Klass.php:50	核对
03	admin	PUT	/admin/classes/:id	Klass/update	class.update	AdminAuth,AdminPermission	app/admin/route/route.php:161	app/admin/controller/Klass.php:60	核对
03	admin	DELETE	/admin/classes	Klass/destroy	class.delete	AdminAuth,AdminPermission	app/admin/route/route.php:163	app/admin/controller/Klass.php:70	核对
02	admin	GET	/admin/players	Player/index	player.read|vod.read|vod.create|vod.update	AdminAuth,AdminPermission	app/admin/route/route.php:171	app/admin/controller/Player.php:32	核对
02	admin	POST	/admin/players	Player/store	player.create	AdminAuth,AdminPermission	app/admin/route/route.php:173	app/admin/controller/Player.php:50	核对
02	admin	DELETE	/admin/players	Player/destroy	player.delete	AdminAuth,AdminPermission	app/admin/route/route.php:175	app/admin/controller/Player.php:70	核对
02	admin	GET	/admin/players/:code	Player/show	player.read	AdminAuth,AdminPermission	app/admin/route/route.php:177	app/admin/controller/Player.php:43	核对
02	admin	PUT	/admin/players/:code	Player/update	player.update	AdminAuth,AdminPermission	app/admin/route/route.php:179	app/admin/controller/Player.php:60	核对
02	admin	PATCH	/admin/players/batch	Player/batch	player.update	AdminAuth,AdminPermission	app/admin/route/route.php:181	app/admin/controller/Player.php:80	核对
02	admin	POST	/admin/players/import	Player/import	player.create	AdminAuth,AdminPermission	app/admin/route/route.php:183	app/admin/controller/Player.php:127	核对
02	admin	GET	/admin/players/:code/export	Player/export	player.read	AdminAuth,AdminPermission	app/admin/route/route.php:185	app/admin/controller/Player.php:93	核对
02	admin	PATCH	/admin/players/sorts	Player/sorts	player.update	AdminAuth,AdminPermission	app/admin/route/route.php:187	app/admin/controller/Player.php:108	核对
02	admin	POST	/admin/players/batch-delete	Player/batchDelete	player.delete	AdminAuth,AdminPermission	app/admin/route/route.php:189	app/admin/controller/Player.php:119	核对
02	admin	GET	/admin/play-servers	PlayServer/index	play_server.read|vod.read|vod.create|vod.update	AdminAuth,AdminPermission	app/admin/route/route.php:192	app/admin/controller/PlayServer.php:32	核对
02	admin	POST	/admin/play-servers	PlayServer/store	play_server.create	AdminAuth,AdminPermission	app/admin/route/route.php:194	app/admin/controller/PlayServer.php:50	核对
02	admin	DELETE	/admin/play-servers	PlayServer/destroy	play_server.delete	AdminAuth,AdminPermission	app/admin/route/route.php:196	app/admin/controller/PlayServer.php:70	核对
02	admin	GET	/admin/play-servers/:code	PlayServer/show	play_server.read	AdminAuth,AdminPermission	app/admin/route/route.php:198	app/admin/controller/PlayServer.php:43	核对
02	admin	PUT	/admin/play-servers/:code	PlayServer/update	play_server.update	AdminAuth,AdminPermission	app/admin/route/route.php:200	app/admin/controller/PlayServer.php:60	核对
02	admin	PATCH	/admin/play-servers/batch	PlayServer/batch	play_server.update	AdminAuth,AdminPermission	app/admin/route/route.php:202	app/admin/controller/PlayServer.php:80	核对
02	admin	POST	/admin/play-servers/import	PlayServer/import	play_server.create	AdminAuth,AdminPermission	app/admin/route/route.php:204	app/admin/controller/PlayServer.php:127	核对
02	admin	GET	/admin/play-servers/:code/export	PlayServer/export	play_server.read	AdminAuth,AdminPermission	app/admin/route/route.php:206	app/admin/controller/PlayServer.php:93	核对
02	admin	PATCH	/admin/play-servers/sorts	PlayServer/sorts	play_server.update	AdminAuth,AdminPermission	app/admin/route/route.php:208	app/admin/controller/PlayServer.php:108	核对
02	admin	POST	/admin/play-servers/batch-delete	PlayServer/batchDelete	play_server.delete	AdminAuth,AdminPermission	app/admin/route/route.php:210	app/admin/controller/PlayServer.php:119	核对
02	admin	GET	/admin/downloaders	Downloader/index	downloader.read|vod.read|vod.create|vod.update	AdminAuth,AdminPermission	app/admin/route/route.php:213	app/admin/controller/Downloader.php:32	核对
02	admin	POST	/admin/downloaders	Downloader/store	downloader.create	AdminAuth,AdminPermission	app/admin/route/route.php:215	app/admin/controller/Downloader.php:50	核对
02	admin	DELETE	/admin/downloaders	Downloader/destroy	downloader.delete	AdminAuth,AdminPermission	app/admin/route/route.php:217	app/admin/controller/Downloader.php:70	核对
02	admin	GET	/admin/downloaders/:code	Downloader/show	downloader.read	AdminAuth,AdminPermission	app/admin/route/route.php:219	app/admin/controller/Downloader.php:43	核对
02	admin	PUT	/admin/downloaders/:code	Downloader/update	downloader.update	AdminAuth,AdminPermission	app/admin/route/route.php:221	app/admin/controller/Downloader.php:60	核对
02	admin	PATCH	/admin/downloaders/batch	Downloader/batch	downloader.update	AdminAuth,AdminPermission	app/admin/route/route.php:223	app/admin/controller/Downloader.php:80	核对
02	admin	POST	/admin/downloaders/import	Downloader/import	downloader.create	AdminAuth,AdminPermission	app/admin/route/route.php:225	app/admin/controller/Downloader.php:127	核对
02	admin	GET	/admin/downloaders/:code/export	Downloader/export	downloader.read	AdminAuth,AdminPermission	app/admin/route/route.php:227	app/admin/controller/Downloader.php:93	核对
02	admin	PATCH	/admin/downloaders/sorts	Downloader/sorts	downloader.update	AdminAuth,AdminPermission	app/admin/route/route.php:229	app/admin/controller/Downloader.php:108	核对
02	admin	POST	/admin/downloaders/batch-delete	Downloader/batchDelete	downloader.delete	AdminAuth,AdminPermission	app/admin/route/route.php:231	app/admin/controller/Downloader.php:119	核对
02	admin	GET	/admin/vods	Vod/index	vod.read	AdminAuth,AdminPermission	app/admin/route/route.php:238	app/admin/controller/Vod.php:46	核对
02	admin	POST	/admin/vods	Vod/store	vod.create	AdminAuth,AdminPermission	app/admin/route/route.php:240	app/admin/controller/Vod.php:95	核对
02	admin	GET	/admin/vods/:id	Vod/show	vod.read	AdminAuth,AdminPermission	app/admin/route/route.php:242	app/admin/controller/Vod.php:88	核对
02	admin	PUT	/admin/vods/:id	Vod/update	vod.update	AdminAuth,AdminPermission	app/admin/route/route.php:244	app/admin/controller/Vod.php:104	核对
02	admin	DELETE	/admin/vods	Vod/destroy	vod.delete	AdminAuth,AdminPermission	app/admin/route/route.php:246	app/admin/controller/Vod.php:136	核对
02	admin	POST	/admin/vods/recycle	Vod/recycle	vod.update	AdminAuth,AdminPermission	app/admin/route/route.php:248	app/admin/controller/Vod.php:113	核对
02	admin	POST	/admin/vods/restore	Vod/restore	vod.update	AdminAuth,AdminPermission	app/admin/route/route.php:250	app/admin/controller/Vod.php:126	核对
02	admin	POST	/admin/vods/dedupe	Vod/dedupe	vod.delete	AdminAuth,AdminPermission	app/admin/route/route.php:255	app/admin/controller/Vod.php:223	核对
02	admin	POST	/admin/vods/batch	Vod/batch	vod.update	AdminAuth,AdminPermission	app/admin/route/route.php:257	app/admin/controller/Vod.php:151	核对
02	admin	GET	/admin/vods/batch-tasks/:id	Vod/batchTask	vod.update	AdminAuth,AdminPermission	app/admin/route/route.php:260	app/admin/controller/Vod.php:160	核对
02	admin	POST	/admin/vods/generate-tags	Vod/generateTags	vod.update	AdminAuth,AdminPermission	app/admin/route/route.php:262	app/admin/controller/Vod.php:168	核对
02	admin	GET	/admin/vods/posters	Vod/posters	vod.read	AdminAuth,AdminPermission	app/admin/route/route.php:267	app/admin/controller/Vod.php:67	核对
02	admin	GET	/admin/vods/export	Vod/export	vod.export	AdminAuth,AdminPermission	app/admin/route/route.php:269	app/admin/controller/Vod.php:188	核对
02	admin	POST	/admin/vods/import	Vod/import	vod.import	AdminAuth,AdminPermission	app/admin/route/route.php:271	app/admin/controller/Vod.php:207	核对
02	admin	POST	/admin/vods/replace-flag	Vod/replaceFlag	vod.update	AdminAuth,AdminPermission	app/admin/route/route.php:273	app/admin/controller/Vod.php:175	核对
02	admin	GET	/admin/vod-audit-rules	VodAuditRule/index	vod_audit_rule.read	AdminAuth,AdminPermission	app/admin/route/route.php:276	app/admin/controller/VodAuditRule.php:36	核对
02	admin	POST	/admin/vod-audit-rules	VodAuditRule/store	vod_audit_rule.create	AdminAuth,AdminPermission	app/admin/route/route.php:278	app/admin/controller/VodAuditRule.php:64	核对
02	admin	PUT	/admin/vod-audit-rules/:id	VodAuditRule/update	vod_audit_rule.update	AdminAuth,AdminPermission	app/admin/route/route.php:280	app/admin/controller/VodAuditRule.php:73	核对
02	admin	DELETE	/admin/vod-audit-rules/:id	VodAuditRule/destroy	vod_audit_rule.delete	AdminAuth,AdminPermission	app/admin/route/route.php:282	app/admin/controller/VodAuditRule.php:82	核对
02	admin	GET	/admin/vod-audit-rules/:id/hits	VodAuditRule/hits	vod_audit_rule.read	AdminAuth,AdminPermission	app/admin/route/route.php:287	app/admin/controller/VodAuditRule.php:90	核对
15	admin	GET	/admin/audit-hits	AuditHit/index	vod_audit_rule.read	AdminAuth,AdminPermission	app/admin/route/route.php:289	app/admin/controller/AuditHit.php:29	核对
03	admin	GET	/admin/arts	Art/index	art.read	AdminAuth,AdminPermission	app/admin/route/route.php:295	app/admin/controller/Art.php:42	核对
03	admin	POST	/admin/arts	Art/store	art.create	AdminAuth,AdminPermission	app/admin/route/route.php:297	app/admin/controller/Art.php:67	核对
03	admin	GET	/admin/arts/:id	Art/show	art.read	AdminAuth,AdminPermission	app/admin/route/route.php:299	app/admin/controller/Art.php:60	核对
03	admin	PUT	/admin/arts/:id	Art/update	art.update	AdminAuth,AdminPermission	app/admin/route/route.php:301	app/admin/controller/Art.php:76	核对
03	admin	DELETE	/admin/arts	Art/destroy	art.delete	AdminAuth,AdminPermission	app/admin/route/route.php:303	app/admin/controller/Art.php:105	核对
03	admin	POST	/admin/arts/recycle	Art/recycle	art.update	AdminAuth,AdminPermission	app/admin/route/route.php:305	app/admin/controller/Art.php:85	核对
03	admin	POST	/admin/arts/restore	Art/restore	art.update	AdminAuth,AdminPermission	app/admin/route/route.php:307	app/admin/controller/Art.php:95	核对
03	admin	POST	/admin/arts/dedupe	Art/dedupe	art.delete	AdminAuth,AdminPermission	app/admin/route/route.php:312	app/admin/controller/Art.php:183	核对
03	admin	POST	/admin/arts/batch	Art/batch	art.update	AdminAuth,AdminPermission	app/admin/route/route.php:314	app/admin/controller/Art.php:120	核对
03	admin	GET	/admin/arts/batch-tasks/:id	Art/batchTask	art.update	AdminAuth,AdminPermission	app/admin/route/route.php:317	app/admin/controller/Art.php:129	核对
03	admin	POST	/admin/arts/generate-tags	Art/generateTags	art.update	AdminAuth,AdminPermission	app/admin/route/route.php:319	app/admin/controller/Art.php:137	核对
03	admin	GET	/admin/arts/export	Art/export	art.export	AdminAuth,AdminPermission	app/admin/route/route.php:323	app/admin/controller/Art.php:148	核对
03	admin	POST	/admin/arts/import	Art/import	art.import	AdminAuth,AdminPermission	app/admin/route/route.php:325	app/admin/controller/Art.php:167	核对
03	admin	GET	/admin/mangas	Manga/index	manga.read	AdminAuth,AdminPermission	app/admin/route/route.php:331	app/admin/controller/Manga.php:42	核对
03	admin	POST	/admin/mangas	Manga/store	manga.create	AdminAuth,AdminPermission	app/admin/route/route.php:333	app/admin/controller/Manga.php:67	核对
03	admin	GET	/admin/mangas/:id	Manga/show	manga.read	AdminAuth,AdminPermission	app/admin/route/route.php:335	app/admin/controller/Manga.php:60	核对
03	admin	PUT	/admin/mangas/:id	Manga/update	manga.update	AdminAuth,AdminPermission	app/admin/route/route.php:337	app/admin/controller/Manga.php:76	核对
03	admin	DELETE	/admin/mangas	Manga/destroy	manga.delete	AdminAuth,AdminPermission	app/admin/route/route.php:339	app/admin/controller/Manga.php:105	核对
03	admin	POST	/admin/mangas/recycle	Manga/recycle	manga.update	AdminAuth,AdminPermission	app/admin/route/route.php:341	app/admin/controller/Manga.php:85	核对
03	admin	POST	/admin/mangas/restore	Manga/restore	manga.update	AdminAuth,AdminPermission	app/admin/route/route.php:343	app/admin/controller/Manga.php:95	核对
03	admin	POST	/admin/mangas/dedupe	Manga/dedupe	manga.delete	AdminAuth,AdminPermission	app/admin/route/route.php:348	app/admin/controller/Manga.php:183	核对
03	admin	POST	/admin/mangas/batch	Manga/batch	manga.update	AdminAuth,AdminPermission	app/admin/route/route.php:350	app/admin/controller/Manga.php:120	核对
03	admin	GET	/admin/mangas/batch-tasks/:id	Manga/batchTask	manga.update	AdminAuth,AdminPermission	app/admin/route/route.php:353	app/admin/controller/Manga.php:129	核对
03	admin	POST	/admin/mangas/generate-tags	Manga/generateTags	manga.update	AdminAuth,AdminPermission	app/admin/route/route.php:355	app/admin/controller/Manga.php:137	核对
03	admin	GET	/admin/mangas/export	Manga/export	manga.export	AdminAuth,AdminPermission	app/admin/route/route.php:359	app/admin/controller/Manga.php:148	核对
03	admin	POST	/admin/mangas/import	Manga/import	manga.import	AdminAuth,AdminPermission	app/admin/route/route.php:361	app/admin/controller/Manga.php:167	核对
03	admin	GET	/admin/actors	Actor/index	actor.read	AdminAuth,AdminPermission	app/admin/route/route.php:369	app/admin/controller/Actor.php:30	核对
03	admin	POST	/admin/actors	Actor/store	actor.create	AdminAuth,AdminPermission	app/admin/route/route.php:371	app/admin/controller/Actor.php:53	核对
03	admin	GET	/admin/actors/:id	Actor/show	actor.read	AdminAuth,AdminPermission	app/admin/route/route.php:373	app/admin/controller/Actor.php:46	核对
03	admin	PUT	/admin/actors/:id	Actor/update	actor.update	AdminAuth,AdminPermission	app/admin/route/route.php:375	app/admin/controller/Actor.php:62	核对
03	admin	DELETE	/admin/actors	Actor/destroy	actor.delete	AdminAuth,AdminPermission	app/admin/route/route.php:377	app/admin/controller/Actor.php:91	核对
03	admin	POST	/admin/actors/recycle	Actor/recycle	actor.update	AdminAuth,AdminPermission	app/admin/route/route.php:379	app/admin/controller/Actor.php:71	核对
03	admin	POST	/admin/actors/restore	Actor/restore	actor.update	AdminAuth,AdminPermission	app/admin/route/route.php:381	app/admin/controller/Actor.php:81	核对
03	admin	POST	/admin/actors/batch	Actor/batch	actor.update	AdminAuth,AdminPermission	app/admin/route/route.php:383	app/admin/controller/Actor.php:101	核对
03	admin	GET	/admin/roles	Role/index	role.read	AdminAuth,AdminPermission	app/admin/route/route.php:386	app/admin/controller/Role.php:31	核对
03	admin	POST	/admin/roles	Role/store	role.create	AdminAuth,AdminPermission	app/admin/route/route.php:388	app/admin/controller/Role.php:55	核对
03	admin	GET	/admin/roles/:id	Role/show	role.read	AdminAuth,AdminPermission	app/admin/route/route.php:390	app/admin/controller/Role.php:48	核对
03	admin	PUT	/admin/roles/:id	Role/update	role.update	AdminAuth,AdminPermission	app/admin/route/route.php:392	app/admin/controller/Role.php:64	核对
03	admin	DELETE	/admin/roles	Role/destroy	role.delete	AdminAuth,AdminPermission	app/admin/route/route.php:394	app/admin/controller/Role.php:93	核对
03	admin	POST	/admin/roles/recycle	Role/recycle	role.update	AdminAuth,AdminPermission	app/admin/route/route.php:396	app/admin/controller/Role.php:73	核对
03	admin	POST	/admin/roles/restore	Role/restore	role.update	AdminAuth,AdminPermission	app/admin/route/route.php:398	app/admin/controller/Role.php:83	核对
03	admin	POST	/admin/roles/batch	Role/batch	role.update	AdminAuth,AdminPermission	app/admin/route/route.php:400	app/admin/controller/Role.php:103	核对
03	admin	GET	/admin/topics	Topic/index	topic.read	AdminAuth,AdminPermission	app/admin/route/route.php:407	app/admin/controller/Topic.php:30	核对
03	admin	POST	/admin/topics	Topic/store	topic.create	AdminAuth,AdminPermission	app/admin/route/route.php:409	app/admin/controller/Topic.php:53	核对
03	admin	GET	/admin/topics/:id	Topic/show	topic.read	AdminAuth,AdminPermission	app/admin/route/route.php:411	app/admin/controller/Topic.php:46	核对
03	admin	PUT	/admin/topics/:id	Topic/update	topic.update	AdminAuth,AdminPermission	app/admin/route/route.php:413	app/admin/controller/Topic.php:62	核对
03	admin	DELETE	/admin/topics	Topic/destroy	topic.delete	AdminAuth,AdminPermission	app/admin/route/route.php:415	app/admin/controller/Topic.php:91	核对
03	admin	POST	/admin/topics/recycle	Topic/recycle	topic.update	AdminAuth,AdminPermission	app/admin/route/route.php:417	app/admin/controller/Topic.php:71	核对
03	admin	POST	/admin/topics/restore	Topic/restore	topic.update	AdminAuth,AdminPermission	app/admin/route/route.php:419	app/admin/controller/Topic.php:81	核对
03	admin	POST	/admin/topics/batch	Topic/batch	topic.update	AdminAuth,AdminPermission	app/admin/route/route.php:421	app/admin/controller/Topic.php:101	核对
03	admin	GET	/admin/websites	Website/index	website.read	AdminAuth,AdminPermission	app/admin/route/route.php:424	app/admin/controller/Website.php:41	核对
03	admin	POST	/admin/websites	Website/store	website.create	AdminAuth,AdminPermission	app/admin/route/route.php:426	app/admin/controller/Website.php:66	核对
03	admin	GET	/admin/websites/:id	Website/show	website.read	AdminAuth,AdminPermission	app/admin/route/route.php:428	app/admin/controller/Website.php:59	核对
03	admin	PUT	/admin/websites/:id	Website/update	website.update	AdminAuth,AdminPermission	app/admin/route/route.php:430	app/admin/controller/Website.php:75	核对
03	admin	DELETE	/admin/websites	Website/destroy	website.delete	AdminAuth,AdminPermission	app/admin/route/route.php:432	app/admin/controller/Website.php:104	核对
03	admin	POST	/admin/websites/recycle	Website/recycle	website.update	AdminAuth,AdminPermission	app/admin/route/route.php:434	app/admin/controller/Website.php:84	核对
03	admin	POST	/admin/websites/restore	Website/restore	website.update	AdminAuth,AdminPermission	app/admin/route/route.php:436	app/admin/controller/Website.php:94	核对
03	admin	POST	/admin/websites/repeat/delete	Website/deleteRepeats	website.delete	AdminAuth,AdminPermission	app/admin/route/route.php:438	app/admin/controller/Website.php:118	核对
03	admin	POST	/admin/websites/batch	Website/batch	website.update	AdminAuth,AdminPermission	app/admin/route/route.php:440	app/admin/controller/Website.php:128	核对
03	admin	GET	/admin/websites/batch-tasks/:id	Website/batchTask	website.update	AdminAuth,AdminPermission	app/admin/route/route.php:443	app/admin/controller/Website.php:137	核对
03	admin	POST	/admin/websites/check-back-link	Website/checkBackLink	website.update	AdminAuth,AdminPermission	app/admin/route/route.php:446	app/admin/controller/Website.php:147	核对
03	admin	GET	/admin/links	Link/index	link.read	AdminAuth,AdminPermission	app/admin/route/route.php:454	app/admin/controller/Link.php:37	核对
03	admin	GET	/admin/links/:id	Link/show	link.read	AdminAuth,AdminPermission	app/admin/route/route.php:456	app/admin/controller/Link.php:57	核对
03	admin	POST	/admin/links	Link/store	link.update	AdminAuth,AdminPermission	app/admin/route/route.php:458	app/admin/controller/Link.php:64	核对
03	admin	PUT	/admin/links/:id	Link/update	link.update	AdminAuth,AdminPermission	app/admin/route/route.php:460	app/admin/controller/Link.php:73	核对
03	admin	DELETE	/admin/links/:id	Link/destroy	link.delete	AdminAuth,AdminPermission	app/admin/route/route.php:462	app/admin/controller/Link.php:82	核对
03	admin	DELETE	/admin/links	Link/destroyBatch	link.delete	AdminAuth,AdminPermission	app/admin/route/route.php:467	app/admin/controller/Link.php:93	核对
03	admin	POST	/admin/links/check-back-link	Link/checkBackLink	link.update	AdminAuth,AdminPermission	app/admin/route/route.php:473	app/admin/controller/Link.php:130	核对
03	admin	PUT	/admin/links/batch	Link/updateBatch	link.update	AdminAuth,AdminPermission	app/admin/route/route.php:475	app/admin/controller/Link.php:112	核对
02	admin	GET	/admin/play-fails	PlayFail/index	playfail.read	AdminAuth,AdminPermission	app/admin/route/route.php:483	app/admin/controller/PlayFail.php:34	核对
02	admin	PUT	/admin/play-fails/:id/status	PlayFail/updateStatus	playfail.update	AdminAuth,AdminPermission	app/admin/route/route.php:485	app/admin/controller/PlayFail.php:41	核对
02	admin	POST	/admin/play-fails/cleanup	PlayFail/cleanup	playfail.update	AdminAuth,AdminPermission	app/admin/route/route.php:487	app/admin/controller/PlayFail.php:54	核对
02	admin	DELETE	/admin/play-fails	PlayFail/destroy	playfail.update	AdminAuth,AdminPermission	app/admin/route/route.php:490	app/admin/controller/PlayFail.php:70	核对
02	admin	POST	/admin/play-fails/clear	PlayFail/clear	playfail.update	AdminAuth,AdminPermission	app/admin/route/route.php:492	app/admin/controller/PlayFail.php:83	核对
02	admin	POST	/admin/play-fails/batch/preview	PlayFail/preview	playfail.read	AdminAuth,AdminPermission	app/admin/route/route.php:496	app/admin/controller/PlayFail.php:96	核对
02	admin	POST	/admin/play-fails/batch	PlayFail/batch	playfail.update	AdminAuth,AdminPermission	app/admin/route/route.php:498	app/admin/controller/PlayFail.php:107	核对
02	admin	POST	/admin/play-fails/batch/selected	PlayFail/batchSelected	playfail.update	AdminAuth,AdminPermission	app/admin/route/route.php:501	app/admin/controller/PlayFail.php:128	核对
02	admin	GET	/admin/play-fails/batch-tasks/:id	PlayFail/batchTask	playfail.update	AdminAuth,AdminPermission	app/admin/route/route.php:503	app/admin/controller/PlayFail.php:119	核对
10	admin	GET	/admin/resource-check/logs	ResourceCheck/logs	resource_check.read	AdminAuth,AdminPermission	app/admin/route/route.php:507	app/admin/controller/ResourceCheck.php:25	核对
10	admin	GET	/admin/resource-check/meta	ResourceCheck/meta	resource_check.read	AdminAuth,AdminPermission	app/admin/route/route.php:509	app/admin/controller/ResourceCheck.php:32	核对
10	admin	GET	/admin/resource-check/record	ResourceCheck/record	resource_check.read	AdminAuth,AdminPermission	app/admin/route/route.php:511	app/admin/controller/ResourceCheck.php:37	核对
10	admin	POST	/admin/resource-check/enable	ResourceCheck/enable	resource_check.update	AdminAuth,AdminPermission	app/admin/route/route.php:513	app/admin/controller/ResourceCheck.php:45	核对
10	admin	POST	/admin/resource-check/disable	ResourceCheck/disable	resource_check.update	AdminAuth,AdminPermission	app/admin/route/route.php:515	app/admin/controller/ResourceCheck.php:57	核对
05	admin	GET	/admin/domains	Domain/index	domain.read	AdminAuth,AdminPermission	app/admin/route/route.php:525	app/admin/controller/Domain.php:32	核对
05	admin	GET	/admin/domains/:id	Domain/show	domain.read	AdminAuth,AdminPermission	app/admin/route/route.php:527	app/admin/controller/Domain.php:50	核对
05	admin	POST	/admin/domains	Domain/store	domain.update	AdminAuth,AdminPermission	app/admin/route/route.php:529	app/admin/controller/Domain.php:55	核对
05	admin	PUT	/admin/domains/:id	Domain/update	domain.update	AdminAuth,AdminPermission	app/admin/route/route.php:531	app/admin/controller/Domain.php:64	核对
05	admin	DELETE	/admin/domains/:id	Domain/destroy	domain.delete	AdminAuth,AdminPermission	app/admin/route/route.php:533	app/admin/controller/Domain.php:73	核对
05	admin	PUT	/admin/domains/:id/status	Domain/updateStatus	domain.update	AdminAuth,AdminPermission	app/admin/route/route.php:535	app/admin/controller/Domain.php:80	核对
05	admin	GET	/admin/sites	Site/index	site.read	AdminAuth,AdminPermission	app/admin/route/route.php:544	app/admin/controller/Site.php:47	核对
05	admin	GET	/admin/sites/:id	Site/show	site.read	AdminAuth,AdminPermission	app/admin/route/route.php:546	app/admin/controller/Site.php:65	核对
05	admin	POST	/admin/sites	Site/store	site.update	AdminAuth,AdminPermission	app/admin/route/route.php:548	app/admin/controller/Site.php:70	核对
05	admin	PUT	/admin/sites/:id	Site/update	site.update	AdminAuth,AdminPermission	app/admin/route/route.php:550	app/admin/controller/Site.php:79	核对
05	admin	DELETE	/admin/sites/:id	Site/destroy	site.delete	AdminAuth,AdminPermission	app/admin/route/route.php:552	app/admin/controller/Site.php:88	核对
05	admin	PUT	/admin/sites/:id/status	Site/updateStatus	site.update	AdminAuth,AdminPermission	app/admin/route/route.php:554	app/admin/controller/Site.php:95	核对
05	admin	POST	/admin/sites/import/preview	Site/importPreview	site.update	AdminAuth,AdminPermission	app/admin/route/route.php:561	app/admin/controller/Site.php:108	核对
05	admin	POST	/admin/sites/import	Site/import	site.update	AdminAuth,AdminPermission	app/admin/route/route.php:563	app/admin/controller/Site.php:115	核对
05	admin	GET	/admin/sites/export	Site/export	site.read	AdminAuth,AdminPermission	app/admin/route/route.php:565	app/admin/controller/Site.php:122	核对
05	admin	POST	/admin/page-cache/purge	PageCache/purge	page_cache.update	AdminAuth,AdminPermission	app/admin/route/route.php:573	app/admin/controller/PageCache.php:49	核对
16	admin	POST	/admin/cache/clear	CacheClear/clear	cache.clear	AdminAuth,AdminPermission	app/admin/route/route.php:576	app/admin/controller/CacheClear.php:27	核对
12	admin	GET	/admin/unread	Unread/index		AdminAuth	app/admin/route/route.php:580	app/admin/controller/Unread.php:29	核对
12	admin	POST	/admin/unread/read	Unread/read		AdminAuth	app/admin/route/route.php:581	app/admin/controller/Unread.php:39	核对
05	admin	POST	/admin/page-cache/warm	PageCache/warm	page_cache.update	AdminAuth,AdminPermission	app/admin/route/route.php:597	app/admin/controller/PageCache.php:98	核对
05	admin	GET	/admin/page-cache/warms	PageCache/warmIndex	page_cache.read	AdminAuth,AdminPermission	app/admin/route/route.php:599	app/admin/controller/PageCache.php:141	核对
05	admin	GET	/admin/page-cache/warms/:id	PageCache/warmShow	page_cache.read	AdminAuth,AdminPermission	app/admin/route/route.php:601	app/admin/controller/PageCache.php:155	核对
13	admin	GET	/admin/live-categories	LiveCategory/index	live_category.read	AdminAuth,AdminPermission	app/admin/route/route.php:608	app/admin/controller/LiveCategory.php:30	核对
13	admin	POST	/admin/live-categories	LiveCategory/store	live_category.create	AdminAuth,AdminPermission	app/admin/route/route.php:610	app/admin/controller/LiveCategory.php:50	核对
13	admin	GET	/admin/live-categories/:id	LiveCategory/show	live_category.read	AdminAuth,AdminPermission	app/admin/route/route.php:612	app/admin/controller/LiveCategory.php:43	核对
13	admin	PUT	/admin/live-categories/:id	LiveCategory/update	live_category.update	AdminAuth,AdminPermission	app/admin/route/route.php:614	app/admin/controller/LiveCategory.php:59	核对
13	admin	DELETE	/admin/live-categories/:id	LiveCategory/destroy	live_category.delete	AdminAuth,AdminPermission	app/admin/route/route.php:616	app/admin/controller/LiveCategory.php:68	核对
13	admin	GET	/admin/lives	Live/index	live.read	AdminAuth,AdminPermission	app/admin/route/route.php:622	app/admin/controller/Live.php:32	核对
13	admin	POST	/admin/lives	Live/store	live.create	AdminAuth,AdminPermission	app/admin/route/route.php:624	app/admin/controller/Live.php:55	核对
13	admin	GET	/admin/lives/:id	Live/show	live.read	AdminAuth,AdminPermission	app/admin/route/route.php:626	app/admin/controller/Live.php:48	核对
13	admin	PUT	/admin/lives/:id	Live/update	live.update	AdminAuth,AdminPermission	app/admin/route/route.php:628	app/admin/controller/Live.php:64	核对
13	admin	DELETE	/admin/lives	Live/destroy	live.delete	AdminAuth,AdminPermission	app/admin/route/route.php:630	app/admin/controller/Live.php:73	核对
13	admin	POST	/admin/lives/batch	Live/batch	live.update	AdminAuth,AdminPermission	app/admin/route/route.php:632	app/admin/controller/Live.php:83	核对
04	admin	GET	/admin/search-logs	SearchLog/index	search_log.read	AdminAuth,AdminPermission	app/admin/route/route.php:638	app/admin/controller/SearchLog.php:28	核对
04	admin	POST	/admin/search-logs/refresh-hot	SearchLog/refreshHot	search_log.refresh	AdminAuth,AdminPermission	app/admin/route/route.php:641	app/admin/controller/SearchLog.php:49	核对
04	admin	GET	/admin/meili/status	Meili/status	meili.read	AdminAuth,AdminPermission	app/admin/route/route.php:649	app/admin/controller/Meili.php:36	核对
04	admin	POST	/admin/meili/reindex	Meili/reindex	meili.manage|meili.sync	AdminAuth,AdminPermission	app/admin/route/route.php:651	app/admin/controller/Meili.php:41	核对
04	admin	GET	/admin/meili/selfcheck	Meili/selfcheck	meili.read	AdminAuth,AdminPermission	app/admin/route/route.php:654	app/admin/controller/Meili.php:54	核对
04	admin	POST	/admin/meili/setup	Meili/setup	meili.manage|meili.setup	AdminAuth,AdminPermission	app/admin/route/route.php:656	app/admin/controller/Meili.php:64	核对
04	admin	POST	/admin/meili/clear	Meili/clear	meili.manage	AdminAuth,AdminPermission	app/admin/route/route.php:658	app/admin/controller/Meili.php:69	核对
04	admin	GET	/admin/meili/orphan-indexes	Meili/orphanIndexes	meili.read	AdminAuth,AdminPermission	app/admin/route/route.php:660	app/admin/controller/Meili.php:74	核对
04	admin	DELETE	/admin/meili/orphan-indexes	Meili/destroyOrphanIndexes	meili.manage	AdminAuth,AdminPermission	app/admin/route/route.php:662	app/admin/controller/Meili.php:79	核对
08	admin	GET	/admin/user-groups	UserGroup/index	user_group.read	AdminAuth,AdminPermission	app/admin/route/route.php:669	app/admin/controller/UserGroup.php:26	核对
08	admin	POST	/admin/user-groups	UserGroup/store	user_group.manage|user_group.edit	AdminAuth,AdminPermission	app/admin/route/route.php:671	app/admin/controller/UserGroup.php:42	核对
08	admin	GET	/admin/user-groups/:id	UserGroup/show	user_group.read	AdminAuth,AdminPermission	app/admin/route/route.php:673	app/admin/controller/UserGroup.php:37	核对
08	admin	PUT	/admin/user-groups/:id	UserGroup/update	user_group.manage|user_group.edit	AdminAuth,AdminPermission	app/admin/route/route.php:675	app/admin/controller/UserGroup.php:49	核对
08	admin	DELETE	/admin/user-groups/:id	UserGroup/destroy	user_group.manage|user_group.delete	AdminAuth,AdminPermission	app/admin/route/route.php:677	app/admin/controller/UserGroup.php:56	核对
08	admin	GET	/admin/users	User/index	user.read	AdminAuth,AdminPermission	app/admin/route/route.php:684	app/admin/controller/User.php:34	核对
08	admin	POST	/admin/users	User/store	user.manage|user.edit	AdminAuth,AdminPermission	app/admin/route/route.php:688	app/admin/controller/User.php:104	核对
08	admin	GET	/admin/users/:id	User/show	user.read	AdminAuth,AdminPermission	app/admin/route/route.php:690	app/admin/controller/User.php:47	核对
08	admin	PUT	/admin/users/:id/status	User/updateStatus	user.manage|user.status	AdminAuth,AdminPermission	app/admin/route/route.php:692	app/admin/controller/User.php:52	核对
08	admin	PUT	/admin/users/:id/groups	User/updateGroups	user.manage|user.edit	AdminAuth,AdminPermission	app/admin/route/route.php:694	app/admin/controller/User.php:84	核对
08	admin	PUT	/admin/users/:id/password	User/resetPassword	user.manage|user.edit	AdminAuth,AdminPermission	app/admin/route/route.php:696	app/admin/controller/User.php:91	核对
08	admin	PUT	/admin/users/:id	User/update	user.manage|user.edit	AdminAuth,AdminPermission	app/admin/route/route.php:701	app/admin/controller/User.php:115	核对
08	admin	GET	/admin/users/invites	UserInvite/invites	user.read	AdminAuth,AdminPermission	app/admin/route/route.php:705	app/admin/controller/UserInvite.php:28	核对
08	admin	GET	/admin/users/:id/reward	UserInvite/reward	user.read	AdminAuth,AdminPermission	app/admin/route/route.php:707	app/admin/controller/UserInvite.php:39	核对
08	admin	PUT	/admin/users/batch-status	User/batchStatus	user.manage|user.status	AdminAuth,AdminPermission	app/admin/route/route.php:712	app/admin/controller/User.php:64	核对
08	admin	POST	/admin/users/invite-codes	User/generateInviteCodes	user.manage	AdminAuth,AdminPermission	app/admin/route/route.php:715	app/admin/controller/User.php:79	核对
08	admin	DELETE	/admin/users	User/destroy	user.manage|user.delete	AdminAuth,AdminPermission	app/admin/route/route.php:720	app/admin/controller/User.php:127	核对
08	admin	GET	/admin/user-records	UserRecord/index	user_record.read	AdminAuth,AdminPermission	app/admin/route/route.php:729	app/admin/controller/UserRecord.php:33	核对
08	admin	DELETE	/admin/user-records	UserRecord/destroy	user_record.delete	AdminAuth,AdminPermission	app/admin/route/route.php:731	app/admin/controller/UserRecord.php:47	核对
18	admin	GET	/admin/users/:id/points/ledger	Points/userLedger	points.read	AdminAuth,AdminPermission	app/admin/route/route.php:737	app/admin/controller/Points.php:39	核对
18	admin	POST	/admin/users/:id/points/adjust	Points/adjust	points.update	AdminAuth,AdminPermission	app/admin/route/route.php:739	app/admin/controller/Points.php:67	核对
18	admin	GET	/admin/points/ledger	Points/index	points.read	AdminAuth,AdminPermission	app/admin/route/route.php:741	app/admin/controller/Points.php:94	核对
18	admin	GET	/admin/tasks	Task/index	task.read	AdminAuth,AdminPermission	app/admin/route/route.php:747	app/admin/controller/Task.php:29	核对
18	admin	POST	/admin/tasks	Task/store	task.create	AdminAuth,AdminPermission	app/admin/route/route.php:749	app/admin/controller/Task.php:51	核对
18	admin	GET	/admin/tasks/:id	Task/show	task.read	AdminAuth,AdminPermission	app/admin/route/route.php:751	app/admin/controller/Task.php:61	核对
18	admin	PUT	/admin/tasks/:id	Task/update	task.update	AdminAuth,AdminPermission	app/admin/route/route.php:753	app/admin/controller/Task.php:66	核对
18	admin	DELETE	/admin/tasks/:id	Task/destroy	task.delete	AdminAuth,AdminPermission	app/admin/route/route.php:755	app/admin/controller/Task.php:76	核对
18	admin	GET	/admin/task-logs	TaskLog/index	task_log.read	AdminAuth,AdminPermission	app/admin/route/route.php:762	app/admin/controller/TaskLog.php:44	核对
18	admin	DELETE	/admin/task-logs	TaskLog/destroy	task_log.delete	AdminAuth,AdminPermission	app/admin/route/route.php:764	app/admin/controller/TaskLog.php:62	核对
18	admin	GET	/admin/sign/milestones	SignMilestone/index	sign.read	AdminAuth,AdminPermission	app/admin/route/route.php:770	app/admin/controller/SignMilestone.php:31	核对
18	admin	POST	/admin/sign/milestones	SignMilestone/store	sign.create	AdminAuth,AdminPermission	app/admin/route/route.php:772	app/admin/controller/SignMilestone.php:47	核对
18	admin	GET	/admin/sign/milestones/:id	SignMilestone/show	sign.read	AdminAuth,AdminPermission	app/admin/route/route.php:774	app/admin/controller/SignMilestone.php:57	核对
18	admin	PUT	/admin/sign/milestones/:id	SignMilestone/update	sign.update	AdminAuth,AdminPermission	app/admin/route/route.php:776	app/admin/controller/SignMilestone.php:62	核对
18	admin	DELETE	/admin/sign/milestones/:id	SignMilestone/destroy	sign.delete	AdminAuth,AdminPermission	app/admin/route/route.php:778	app/admin/controller/SignMilestone.php:75	核对
18	admin	GET	/admin/coupons	Coupon/index	coupon.read	AdminAuth,AdminPermission	app/admin/route/route.php:784	app/admin/controller/Coupon.php:37	核对
18	admin	POST	/admin/coupons	Coupon/store	coupon.create	AdminAuth,AdminPermission	app/admin/route/route.php:786	app/admin/controller/Coupon.php:65	核对
18	admin	PUT	/admin/coupons/:id	Coupon/update	coupon.update	AdminAuth,AdminPermission	app/admin/route/route.php:788	app/admin/controller/Coupon.php:75	核对
18	admin	DELETE	/admin/coupons/:id	Coupon/destroy	coupon.delete	AdminAuth,AdminPermission	app/admin/route/route.php:790	app/admin/controller/Coupon.php:85	核对
18	admin	DELETE	/admin/coupons	Coupon/destroyBatch	coupon.delete	AdminAuth,AdminPermission	app/admin/route/route.php:794	app/admin/controller/Coupon.php:96	核对
18	admin	GET	/admin/seckills	Seckill/index	seckill.read	AdminAuth,AdminPermission	app/admin/route/route.php:800	app/admin/controller/Seckill.php:37	核对
18	admin	POST	/admin/seckills	Seckill/store	seckill.create	AdminAuth,AdminPermission	app/admin/route/route.php:802	app/admin/controller/Seckill.php:63	核对
18	admin	PUT	/admin/seckills/:id	Seckill/update	seckill.update	AdminAuth,AdminPermission	app/admin/route/route.php:804	app/admin/controller/Seckill.php:73	核对
18	admin	DELETE	/admin/seckills/:id	Seckill/destroy	seckill.delete	AdminAuth,AdminPermission	app/admin/route/route.php:806	app/admin/controller/Seckill.php:83	核对
18	admin	DELETE	/admin/seckills	Seckill/destroyBatch	seckill.delete	AdminAuth,AdminPermission	app/admin/route/route.php:811	app/admin/controller/Seckill.php:94	核对
18	admin	PATCH	/admin/seckills/status	Seckill/status	seckill.update	AdminAuth,AdminPermission	app/admin/route/route.php:814	app/admin/controller/Seckill.php:111	核对
10	admin	GET	/admin/collects	Collect/index	collect.read	AdminAuth,AdminPermission	app/admin/route/route.php:822	app/admin/controller/Collect.php:52	核对
10	admin	POST	/admin/collects	Collect/store	collect.create	AdminAuth,AdminPermission	app/admin/route/route.php:824	app/admin/controller/Collect.php:68	核对
10	admin	GET	/admin/collects/:id	Collect/show	collect.read	AdminAuth,AdminPermission	app/admin/route/route.php:826	app/admin/controller/Collect.php:63	核对
10	admin	PUT	/admin/collects/:id	Collect/update	collect.update	AdminAuth,AdminPermission	app/admin/route/route.php:828	app/admin/controller/Collect.php:75	核对
10	admin	DELETE	/admin/collects/:id	Collect/destroy	collect.delete	AdminAuth,AdminPermission	app/admin/route/route.php:830	app/admin/controller/Collect.php:82	核对
10	admin	POST	/admin/collects/test	Collect/test	collect.read	AdminAuth,AdminPermission	app/admin/route/route.php:833	app/admin/controller/Collect.php:131	核对
10	admin	POST	/admin/collects/:id/test-connection	Collect/testConnection	collect.read	AdminAuth,AdminPermission	app/admin/route/route.php:835	app/admin/controller/Collect.php:103	核对
10	admin	GET	/admin/collects/:id/remote-items	Collect/remoteItems	collect.read	AdminAuth,AdminPermission	app/admin/route/route.php:838	app/admin/controller/Collect.php:161	核对
10	admin	GET	/admin/collects/:id/categories	Collect/categories	collect.read	AdminAuth,AdminPermission	app/admin/route/route.php:840	app/admin/controller/Collect.php:141	核对
10	admin	POST	/admin/collects/:id/categories/sync	Collect/syncCategories	collect.update	AdminAuth,AdminPermission	app/admin/route/route.php:843	app/admin/controller/Collect.php:222	核对
10	admin	POST	/admin/collects/:id/binding/auto	Collect/autoBind	collect.update	AdminAuth,AdminPermission	app/admin/route/route.php:845	app/admin/controller/Collect.php:253	核对
10	admin	PUT	/admin/collects/:id/binding	Collect/bind	collect.update	AdminAuth,AdminPermission	app/admin/route/route.php:847	app/admin/controller/Collect.php:199	核对
10	admin	DELETE	/admin/collects/:id/binding	Collect/unbind	collect.update	AdminAuth,AdminPermission	app/admin/route/route.php:849	app/admin/controller/Collect.php:262	核对
10	admin	GET	/admin/collects/:collectId/runs	CollectRun/index	collect.read	AdminAuth,AdminPermission	app/admin/route/route.php:852	app/admin/controller/CollectRun.php:38	核对
10	admin	POST	/admin/collects/:collectId/runs	CollectRun/store	collect.run	AdminAuth,AdminPermission	app/admin/route/route.php:854	app/admin/controller/CollectRun.php:30	核对
10	admin	GET	/admin/collect-runs/resumable	CollectRun/resumable	collect.read	AdminAuth,AdminPermission	app/admin/route/route.php:857	app/admin/controller/CollectRun.php:52	核对
10	admin	GET	/admin/collect-runs/:runId	CollectRun/show	collect.read	AdminAuth,AdminPermission	app/admin/route/route.php:859	app/admin/controller/CollectRun.php:57	核对
10	admin	POST	/admin/collect-runs/:runId/cancel	CollectRun/cancel	collect.run	AdminAuth,AdminPermission	app/admin/route/route.php:861	app/admin/controller/CollectRun.php:62	核对
10	admin	POST	/admin/collect-runs/:runId/resume	CollectRun/resume	collect.run	AdminAuth,AdminPermission	app/admin/route/route.php:863	app/admin/controller/CollectRun.php:67	核对
10	admin	GET	/admin/cj-nodes	Cj/index	cj.read	AdminAuth,AdminPermission	app/admin/route/route.php:871	app/admin/controller/Cj.php:48	核对
10	admin	POST	/admin/cj-nodes	Cj/store	cj.create	AdminAuth,AdminPermission	app/admin/route/route.php:873	app/admin/controller/Cj.php:64	核对
10	admin	GET	/admin/cj-nodes/:id	Cj/show	cj.read	AdminAuth,AdminPermission	app/admin/route/route.php:875	app/admin/controller/Cj.php:59	核对
10	admin	GET	/admin/cj-nodes/:id/export	Cj/export	cj.read	AdminAuth,AdminPermission	app/admin/route/route.php:878	app/admin/controller/Cj.php:74	核对
10	admin	POST	/admin/cj-nodes/import	Cj/import	cj.create	AdminAuth,AdminPermission	app/admin/route/route.php:880	app/admin/controller/Cj.php:83	核对
10	admin	POST	/admin/cj-nodes/preview-url-list	Cj/previewUrlList	cj.read	AdminAuth,AdminPermission	app/admin/route/route.php:882	app/admin/controller/Cj.php:103	核对
10	admin	PUT	/admin/cj-nodes/:id	Cj/update	cj.update	AdminAuth,AdminPermission	app/admin/route/route.php:884	app/admin/controller/Cj.php:110	核对
10	admin	DELETE	/admin/cj-nodes/:id	Cj/destroy	cj.delete	AdminAuth,AdminPermission	app/admin/route/route.php:886	app/admin/controller/Cj.php:117	核对
10	admin	POST	/admin/cj-nodes/:id/test-url-list	Cj/testUrlList	cj.read	AdminAuth,AdminPermission	app/admin/route/route.php:888	app/admin/controller/Cj.php:128	核对
10	admin	POST	/admin/cj-nodes/:id/test-detail	Cj/testDetail	cj.read	AdminAuth,AdminPermission	app/admin/route/route.php:890	app/admin/controller/Cj.php:142	核对
10	admin	POST	/admin/cj-nodes/:id/fetch-urls	Cj/fetchUrls	cj.run	AdminAuth,AdminPermission	app/admin/route/route.php:892	app/admin/controller/Cj.php:155	核对
10	admin	POST	/admin/cj-nodes/:id/fetch-content	Cj/fetchContent	cj.run	AdminAuth,AdminPermission	app/admin/route/route.php:894	app/admin/controller/Cj.php:165	核对
10	admin	POST	/admin/cj-nodes/:id/publish	Cj/publish	cj.run	AdminAuth,AdminPermission	app/admin/route/route.php:896	app/admin/controller/Cj.php:184	核对
10	admin	GET	/admin/cj-nodes/:nodeId/contents	CjContent/index	cj.read	AdminAuth,AdminPermission	app/admin/route/route.php:899	app/admin/controller/CjContent.php:33	核对
10	admin	GET	/admin/cj-contents/:id	CjContent/show	cj.read	AdminAuth,AdminPermission	app/admin/route/route.php:901	app/admin/controller/CjContent.php:58	核对
10	admin	DELETE	/admin/cj-contents	CjContent/destroy	cj.delete	AdminAuth,AdminPermission	app/admin/route/route.php:903	app/admin/controller/CjContent.php:67	核对
10	admin	GET	/admin/ext-providers	ExtProvider/index	ext.read	AdminAuth,AdminPermission	app/admin/route/route.php:910	app/admin/controller/ExtProvider.php:27	核对
10	admin	POST	/admin/ext-providers	ExtProvider/store	ext.create	AdminAuth,AdminPermission	app/admin/route/route.php:912	app/admin/controller/ExtProvider.php:43	核对
10	admin	GET	/admin/ext-providers/:id	ExtProvider/show	ext.read	AdminAuth,AdminPermission	app/admin/route/route.php:914	app/admin/controller/ExtProvider.php:38	核对
10	admin	PUT	/admin/ext-providers/:id	ExtProvider/update	ext.update	AdminAuth,AdminPermission	app/admin/route/route.php:916	app/admin/controller/ExtProvider.php:50	核对
10	admin	DELETE	/admin/ext-providers/:id	ExtProvider/destroy	ext.delete	AdminAuth,AdminPermission	app/admin/route/route.php:918	app/admin/controller/ExtProvider.php:57	核对
10	admin	GET	/admin/ext-sync-jobs	ExtSyncJob/index	ext.read	AdminAuth,AdminPermission	app/admin/route/route.php:921	app/admin/controller/ExtSyncJob.php:27	核对
10	admin	POST	/admin/ext-sync-jobs	ExtSyncJob/store	ext.create	AdminAuth,AdminPermission	app/admin/route/route.php:923	app/admin/controller/ExtSyncJob.php:43	核对
10	admin	GET	/admin/ext-sync-jobs/:id	ExtSyncJob/show	ext.read	AdminAuth,AdminPermission	app/admin/route/route.php:925	app/admin/controller/ExtSyncJob.php:38	核对
10	admin	PUT	/admin/ext-sync-jobs/:id	ExtSyncJob/update	ext.update	AdminAuth,AdminPermission	app/admin/route/route.php:927	app/admin/controller/ExtSyncJob.php:50	核对
10	admin	DELETE	/admin/ext-sync-jobs/:id	ExtSyncJob/destroy	ext.delete	AdminAuth,AdminPermission	app/admin/route/route.php:929	app/admin/controller/ExtSyncJob.php:57	核对
10	admin	GET	/admin/resource-center/providers	ResourceCenter/providers	ext.read	AdminAuth,AdminPermission	app/admin/route/route.php:932	app/admin/controller/ResourceCenter.php:57	核对
10	admin	POST	/admin/resource-center/providers/:id/add-to-collect	ResourceCenter/addToCollect	ext.create	AdminAuth,AdminPermission	app/admin/route/route.php:934	app/admin/controller/ResourceCenter.php:68	核对
10	admin	GET	/admin/resource-center/catalog	ResourceCenter/catalog	ext.read	AdminAuth,AdminPermission	app/admin/route/route.php:938	app/admin/controller/ResourceCenter.php:79	核对
10	admin	POST	/admin/resource-center/check	ResourceCenter/check	ext.read	AdminAuth,AdminPermission	app/admin/route/route.php:940	app/admin/controller/ResourceCenter.php:96	核对
10	admin	POST	/admin/resource-center/catalog/add-to-collect	ResourceCenter/catalogAddToCollect	ext.create	AdminAuth,AdminPermission	app/admin/route/route.php:942	app/admin/controller/ResourceCenter.php:142	核对
10	admin	POST	/admin/resource-center/auto-player	ResourceCenter/autoPlayer	player.create	AdminAuth,AdminPermission	app/admin/route/route.php:944	app/admin/controller/ResourceCenter.php:156	核对
10	admin	POST	/admin/resource-center/sync-types	ResourceCenter/syncTypes	ext.create,collect.update	AdminAuth,AdminPermission,AdminPermission	app/admin/route/route.php:947	app/admin/controller/ResourceCenter.php:171	核对
10	admin	POST	/admin/resource-center/auto-config	ResourceCenter/autoConfig	ext.create,collect.update,player.create	AdminAuth,AdminPermission,AdminPermission,AdminPermission	app/admin/route/route.php:949	app/admin/controller/ResourceCenter.php:176	核对
10	admin	POST	/admin/resource-center/add-timing	ResourceCenter/addTiming	ext.create,custom_schedule_task.create	AdminAuth,AdminPermission,AdminPermission	app/admin/route/route.php:952	app/admin/controller/ResourceCenter.php:181	核对
10	admin	POST	/admin/resource-center/quick-collect	ResourceCenter/quickCollect	ext.create,collect.update,player.create	AdminAuth,AdminPermission,AdminPermission,AdminPermission	app/admin/route/route.php:954	app/admin/controller/ResourceCenter.php:198	核对
11	admin	GET	/admin/comments	Comment/index	comment.read	AdminAuth,AdminPermission	app/admin/route/route.php:961	app/admin/controller/Comment.php:31	核对
11	admin	GET	/admin/comments/:id	Comment/show	comment.read	AdminAuth,AdminPermission	app/admin/route/route.php:964	app/admin/controller/Comment.php:46	核对
11	admin	PUT	/admin/comments/:id	Comment/update	comment.update	AdminAuth,AdminPermission	app/admin/route/route.php:966	app/admin/controller/Comment.php:52	核对
11	admin	POST	/admin/comments/audit	Comment/audit	comment.update	AdminAuth,AdminPermission	app/admin/route/route.php:968	app/admin/controller/Comment.php:59	核对
11	admin	POST	/admin/comments/block	Comment/block	comment.update	AdminAuth,AdminPermission	app/admin/route/route.php:970	app/admin/controller/Comment.php:69	核对
11	admin	DELETE	/admin/comments	Comment/destroy	comment.delete	AdminAuth,AdminPermission	app/admin/route/route.php:972	app/admin/controller/Comment.php:79	核对
15	admin	GET	/admin/visits	Visit/index	visit.read	AdminAuth,AdminPermission	app/admin/route/route.php:977	app/admin/controller/Visit.php:28	核对
15	admin	DELETE	/admin/visits	Visit/destroy	visit.delete	AdminAuth,AdminPermission	app/admin/route/route.php:979	app/admin/controller/Visit.php:42	核对
11	admin	GET	/admin/follows	Follow/index	social.read	AdminAuth,AdminPermission	app/admin/route/route.php:985	app/admin/controller/Follow.php:30	核对
11	admin	GET	/admin/pm	Pm/index	social.read	AdminAuth,AdminPermission	app/admin/route/route.php:987	app/admin/controller/Pm.php:31	核对
11	admin	DELETE	/admin/pm	Pm/destroy	social.delete	AdminAuth,AdminPermission	app/admin/route/route.php:990	app/admin/controller/Pm.php:49	核对
11	admin	PATCH	/admin/pm/status	Pm/status	social.update	AdminAuth,AdminPermission	app/admin/route/route.php:992	app/admin/controller/Pm.php:71	核对
11	admin	GET	/admin/feed	Feed/index	social.read	AdminAuth,AdminPermission	app/admin/route/route.php:994	app/admin/controller/Feed.php:30	核对
11	admin	DELETE	/admin/follows	Follow/destroy	social.delete	AdminAuth,AdminPermission	app/admin/route/route.php:1001	app/admin/controller/Follow.php:50	核对
11	admin	DELETE	/admin/feed	Feed/destroy	social.delete	AdminAuth,AdminPermission	app/admin/route/route.php:1003	app/admin/controller/Feed.php:48	核对
11	admin	PATCH	/admin/follows/status	Follow/status	social.update	AdminAuth,AdminPermission	app/admin/route/route.php:1007	app/admin/controller/Follow.php:68	核对
11	admin	GET	/admin/gbook	Gbook/index	gbook.read	AdminAuth,AdminPermission	app/admin/route/route.php:1011	app/admin/controller/Gbook.php:37	核对
11	admin	GET	/admin/gbook/:id	Gbook/show	gbook.read	AdminAuth,AdminPermission	app/admin/route/route.php:1013	app/admin/controller/Gbook.php:51	核对
11	admin	PUT	/admin/gbook/:id	Gbook/update	gbook.update	AdminAuth,AdminPermission	app/admin/route/route.php:1015	app/admin/controller/Gbook.php:56	核对
11	admin	POST	/admin/gbook/:id/reply	Gbook/reply	gbook.update	AdminAuth,AdminPermission	app/admin/route/route.php:1017	app/admin/controller/Gbook.php:63	核对
11	admin	POST	/admin/gbook/approve	Gbook/approve	gbook.update	AdminAuth,AdminPermission	app/admin/route/route.php:1019	app/admin/controller/Gbook.php:73	核对
11	admin	POST	/admin/gbook/reject	Gbook/reject	gbook.update	AdminAuth,AdminPermission	app/admin/route/route.php:1021	app/admin/controller/Gbook.php:83	核对
11	admin	DELETE	/admin/gbook	Gbook/destroy	gbook.delete	AdminAuth,AdminPermission	app/admin/route/route.php:1023	app/admin/controller/Gbook.php:93	核对
11	admin	GET	/admin/share-logs	ShareLog/index	share.read	AdminAuth,AdminPermission	app/admin/route/route.php:1028	app/admin/controller/ShareLog.php:35	核对
11	admin	DELETE	/admin/share-logs	ShareLog/destroy	share.delete	AdminAuth,AdminPermission	app/admin/route/route.php:1030	app/admin/controller/ShareLog.php:49	核对
11	admin	GET	/admin/danmaku	Danmaku/index	danmaku.read	AdminAuth,AdminPermission	app/admin/route/route.php:1035	app/admin/controller/Danmaku.php:31	核对
11	admin	POST	/admin/danmaku/audit	Danmaku/audit	danmaku.update	AdminAuth,AdminPermission	app/admin/route/route.php:1037	app/admin/controller/Danmaku.php:45	核对
11	admin	POST	/admin/danmaku/block	Danmaku/block	danmaku.update	AdminAuth,AdminPermission	app/admin/route/route.php:1039	app/admin/controller/Danmaku.php:55	核对
11	admin	DELETE	/admin/danmaku	Danmaku/destroy	danmaku.delete	AdminAuth,AdminPermission	app/admin/route/route.php:1041	app/admin/controller/Danmaku.php:65	核对
11	admin	GET	/admin/chatroom/messages	Chatroom/index	chatroom.read	AdminAuth,AdminPermission	app/admin/route/route.php:1048	app/admin/controller/Chatroom.php:36	核对
11	admin	POST	/admin/chatroom/audit	Chatroom/audit	chatroom.update	AdminAuth,AdminPermission	app/admin/route/route.php:1050	app/admin/controller/Chatroom.php:50	核对
11	admin	POST	/admin/chatroom/block	Chatroom/block	chatroom.update	AdminAuth,AdminPermission	app/admin/route/route.php:1052	app/admin/controller/Chatroom.php:60	核对
11	admin	DELETE	/admin/chatroom/messages	Chatroom/destroy	chatroom.delete	AdminAuth,AdminPermission	app/admin/route/route.php:1054	app/admin/controller/Chatroom.php:70	核对
11	admin	POST	/admin/chatroom/mute	Chatroom/mute	chatroom.update	AdminAuth,AdminPermission	app/admin/route/route.php:1056	app/admin/controller/Chatroom.php:78	核对
11	admin	DELETE	/admin/chatroom/mutes/:userId	Chatroom/unmute	chatroom.update	AdminAuth,AdminPermission	app/admin/route/route.php:1061	app/admin/controller/Chatroom.php:99	核对
12	admin	GET	/admin/notifications	Notification/index	notify.read	AdminAuth,AdminPermission	app/admin/route/route.php:1068	app/admin/controller/Notification.php:32	核对
12	admin	POST	/admin/notifications	Notification/store	notify.create	AdminAuth,AdminPermission	app/admin/route/route.php:1070	app/admin/controller/Notification.php:46	核对
12	admin	DELETE	/admin/notifications/:id	Notification/destroy	notify.delete	AdminAuth,AdminPermission	app/admin/route/route.php:1072	app/admin/controller/Notification.php:56	核对
12	admin	DELETE	/admin/notifications	Notification/batchDestroy	notify.delete	AdminAuth,AdminPermission	app/admin/route/route.php:1075	app/admin/controller/Notification.php:66	核对
12	admin	PATCH	/admin/notifications/:id	Notification/update	notify.update	AdminAuth,AdminPermission	app/admin/route/route.php:1077	app/admin/controller/Notification.php:76	核对
01	admin	POST	/admin/config/mail/test	Config/testMail	config.update|config_scope.mail	AdminAuth,AdminPermission	app/admin/route/route.php:1086	app/admin/controller/Config.php:143	核对
12	admin	GET	/admin/mail-logs	MailLog/index	mail.read	AdminAuth,AdminPermission	app/admin/route/route.php:1088	app/admin/controller/MailLog.php:43	核对
01	admin	POST	/admin/config/sms/test	Config/testSms	config.update|config_scope.sms	AdminAuth,AdminPermission	app/admin/route/route.php:1095	app/admin/controller/Config.php:166	核对
12	admin	POST	/admin/config/webpush/vapid-keys	WebpushVapid/generate	config.update|config_scope.webpush	AdminAuth,AdminPermission	app/admin/route/route.php:1098	app/admin/controller/WebpushVapid.php:23	核对
16	admin	POST	/admin/system/cache-ping	SystemCache/ping	config.update|config_scope.site	AdminAuth,AdminPermission	app/admin/route/route.php:1100	app/admin/controller/SystemCache.php:23	核对
12	admin	GET	/admin/push-queues	PushQueue/index	push.read	AdminAuth,AdminPermission	app/admin/route/route.php:1105	app/admin/controller/PushQueue.php:29	核对
12	admin	POST	/admin/push-queues	PushQueue/store	push.create	AdminAuth,AdminPermission	app/admin/route/route.php:1107	app/admin/controller/PushQueue.php:40	核对
12	admin	GET	/admin/push-queues/:id	PushQueue/show	push.read	AdminAuth,AdminPermission	app/admin/route/route.php:1109	app/admin/controller/PushQueue.php:50	核对
09	admin	POST	/admin/cards/batch	Card/batch	card.manage	AdminAuth,AdminPermission	app/admin/route/route.php:1114	app/admin/controller/Card.php:40	核对
09	admin	GET	/admin/cards	Card/index	card.read	AdminAuth,AdminPermission	app/admin/route/route.php:1116	app/admin/controller/Card.php:79	核对
09	admin	GET	/admin/cards/export	Card/export	card.read	AdminAuth,AdminPermission	app/admin/route/route.php:1122	app/admin/controller/Card.php:102	核对
09	admin	DELETE	/admin/cards	Card/destroyBatch	card.delete	AdminAuth,AdminPermission	app/admin/route/route.php:1124	app/admin/controller/Card.php:138	核对
09	admin	GET	/admin/mall/goods	MallGoods/index	mall.read	AdminAuth,AdminPermission	app/admin/route/route.php:1130	app/admin/controller/MallGoods.php:35	核对
09	admin	POST	/admin/mall/goods	MallGoods/store	mall.create	AdminAuth,AdminPermission	app/admin/route/route.php:1132	app/admin/controller/MallGoods.php:60	核对
09	admin	PUT	/admin/mall/goods/:id	MallGoods/update	mall.update	AdminAuth,AdminPermission	app/admin/route/route.php:1134	app/admin/controller/MallGoods.php:70	核对
09	admin	DELETE	/admin/mall/goods	MallGoods/batchDestroy	mall.delete	AdminAuth,AdminPermission	app/admin/route/route.php:1137	app/admin/controller/MallGoods.php:83	核对
09	admin	DELETE	/admin/mall/goods/:id	MallGoods/destroy	mall.delete	AdminAuth,AdminPermission	app/admin/route/route.php:1139	app/admin/controller/MallGoods.php:96	核对
09	admin	GET	/admin/mall/orders	MallOrder/index	mall.order.read	AdminAuth,AdminPermission	app/admin/route/route.php:1144	app/admin/controller/MallOrder.php:30	核对
09	admin	POST	/admin/mall/orders/:id/complete	MallOrder/complete	mall.order.manage	AdminAuth,AdminPermission	app/admin/route/route.php:1146	app/admin/controller/MallOrder.php:57	核对
09	admin	GET	/admin/cash	Cash/index	cash.read	AdminAuth,AdminPermission	app/admin/route/route.php:1152	app/admin/controller/Cash.php:37	核对
09	admin	POST	/admin/cash/approve	Cash/approveBatch	cash.manage	AdminAuth,AdminPermission	app/admin/route/route.php:1155	app/admin/controller/Cash.php:67	核对
09	admin	POST	/admin/cash/:id/approve	Cash/approve	cash.manage	AdminAuth,AdminPermission	app/admin/route/route.php:1157	app/admin/controller/Cash.php:84	核对
09	admin	POST	/admin/cash/:id/reject	Cash/reject	cash.manage	AdminAuth,AdminPermission	app/admin/route/route.php:1159	app/admin/controller/Cash.php:97	核对
16	admin	GET	/admin/schedules	Schedule/index	schedule.read	AdminAuth,AdminPermission	app/admin/route/route.php:1167	app/admin/controller/Schedule.php:31	核对
16	admin	POST	/admin/schedules/:key/run	Schedule/run	schedule.run	AdminAuth,AdminPermission	app/admin/route/route.php:1169	app/admin/controller/Schedule.php:36	核对
16	admin	GET	/admin/schedules/:key/runs	Schedule/runs	schedule.read	AdminAuth,AdminPermission	app/admin/route/route.php:1171	app/admin/controller/Schedule.php:61	核对
16	admin	PUT	/admin/schedules/:key/enabled	Schedule/setEnabled	schedule.toggle	AdminAuth,AdminPermission	app/admin/route/route.php:1174	app/admin/controller/Schedule.php:50	核对
16	admin	GET	/admin/database/tables	Database/tables	database.read	AdminAuth,AdminPermission	app/admin/route/route.php:1182	app/admin/controller/Database.php:54	核对
16	admin	GET	/admin/database/columns	Database/columns	database.read	AdminAuth,AdminPermission	app/admin/route/route.php:1184	app/admin/controller/Database.php:62	核对
16	admin	POST	/admin/database/maintain	Database/maintain	database.maintain|database.optimize|database.repair	AdminAuth,AdminPermission	app/admin/route/route.php:1186	app/admin/controller/Database.php:77	核对
16	admin	POST	/admin/database/backups	Database/createBackup	database.backup|database.export	AdminAuth,AdminPermission	app/admin/route/route.php:1188	app/admin/controller/Database.php:99	核对
16	admin	GET	/admin/database/backups	Database/listBackups	database.read	AdminAuth,AdminPermission	app/admin/route/route.php:1190	app/admin/controller/Database.php:114	核对
16	admin	GET	/admin/database/backups/:id	Database/show	database.read	AdminAuth,AdminPermission	app/admin/route/route.php:1192	app/admin/controller/Database.php:130	核对
16	admin	DELETE	/admin/database/backups/:id	Database/destroy	database.backup|database.backup_delete	AdminAuth,AdminPermission	app/admin/route/route.php:1194	app/admin/controller/Database.php:139	核对
16	admin	POST	/admin/database/backups/:id/restore	Database/restore	database.restore	AdminAuth,AdminPermission	app/admin/route/route.php:1196	app/admin/controller/Database.php:151	核对
16	admin	POST	/admin/database/sql	Database/sql		AdminAuth	app/admin/route/route.php:1200	app/admin/controller/Database.php:165	核对
16	admin	GET	/admin/database/sql-logs	Database/sqlLogs		AdminAuth	app/admin/route/route.php:1202	app/admin/controller/Database.php:188	核对
06	admin	GET	/admin/template-market	TemplateMarket/index	template_market.read	AdminAuth,AdminPermission	app/admin/route/route.php:1211	app/admin/controller/TemplateMarket.php:33	核对
06	admin	POST	/admin/template-market/refresh	TemplateMarket/refresh	template_market.read	AdminAuth,AdminPermission	app/admin/route/route.php:1213	app/admin/controller/TemplateMarket.php:39	核对
06	admin	POST	/admin/template-market/install	TemplateMarket/install	template_market.install	AdminAuth,AdminPermission	app/admin/route/route.php:1215	app/admin/controller/TemplateMarket.php:45	核对
06	admin	POST	/admin/template-market/activate	TemplateMarket/activate	template_market.activate	AdminAuth,AdminPermission	app/admin/route/route.php:1217	app/admin/controller/TemplateMarket.php:59	核对
06	admin	GET	/admin/templates	Template/index	template.read	AdminAuth,AdminPermission	app/admin/route/route.php:1219	app/admin/controller/Template.php:37	核对
06	admin	DELETE	/admin/templates/:dir	Template/destroy	template.delete	AdminAuth,AdminPermission	app/admin/route/route.php:1222	app/admin/controller/Template.php:43	核对
06	admin	POST	/admin/templates/:dir/restore-builtin	Template/restoreBuiltin	template.file.write	AdminAuth,AdminPermission	app/admin/route/route.php:1225	app/admin/controller/Template.php:49	核对
06	admin	GET	/admin/templates/:dir/files	TemplateFile/tree	template.file.read	AdminAuth,AdminPermission	app/admin/route/route.php:1236	app/admin/controller/TemplateFile.php:39	核对
06	admin	GET	/admin/templates/:dir/file-history	TemplateFile/history	template.file.read	AdminAuth,AdminPermission	app/admin/route/route.php:1238	app/admin/controller/TemplateFile.php:72	核对
06	admin	POST	/admin/templates/:dir/file-history/rollback	TemplateFile/rollback	template.file.write	AdminAuth,AdminPermission	app/admin/route/route.php:1240	app/admin/controller/TemplateFile.php:84	核对
06	admin	GET	/admin/templates/:dir/files/<relpath>	TemplateFile/show	template.file.read	AdminAuth,AdminPermission	app/admin/route/route.php:1242	app/admin/controller/TemplateFile.php:46	核对
06	admin	PUT	/admin/templates/:dir/files/<relpath>	TemplateFile/save	template.file.write	AdminAuth,AdminPermission	app/admin/route/route.php:1244	app/admin/controller/TemplateFile.php:53	核对
06	admin	DELETE	/admin/templates/:dir/files/<relpath>	TemplateFile/destroy	template.file.write	AdminAuth,AdminPermission	app/admin/route/route.php:1246	app/admin/controller/TemplateFile.php:65	核对
06	admin	GET	/admin/templates/:dir/ads	TemplateAds/index	template.ads.read	AdminAuth,AdminPermission	app/admin/route/route.php:1249	app/admin/controller/TemplateAds.php:33	核对
06	admin	PUT	/admin/templates/:dir/ads/:name	TemplateAds/save	template.ads.write	AdminAuth,AdminPermission	app/admin/route/route.php:1251	app/admin/controller/TemplateAds.php:40	核对
06	admin	DELETE	/admin/templates/:dir/ads/:name	TemplateAds/destroy	template.ads.write	AdminAuth,AdminPermission	app/admin/route/route.php:1253	app/admin/controller/TemplateAds.php:52	核对
06	admin	GET	/admin/theme-design/:dir/draft	ThemeDesign/draft	theme_design.read	AdminAuth,AdminPermission	app/admin/route/route.php:1259	app/admin/controller/ThemeDesign.php:35	核对
06	admin	PUT	/admin/theme-design/:dir/draft	ThemeDesign/saveDraft	theme_design.write	AdminAuth,AdminPermission	app/admin/route/route.php:1261	app/admin/controller/ThemeDesign.php:40	核对
06	admin	POST	/admin/theme-design/create-from-preset	ThemeDesign/createFromPreset	theme_design.publish	AdminAuth,AdminPermission	app/admin/route/route.php:1263	app/admin/controller/ThemeDesign.php:53	核对
06	admin	POST	/admin/theme-design/:dir/publish	ThemeDesign/publish	theme_design.publish	AdminAuth,AdminPermission	app/admin/route/route.php:1265	app/admin/controller/ThemeDesign.php:69	核对
06	admin	GET	/admin/theme-design/:dir/history	ThemeDesign/history	theme_design.read	AdminAuth,AdminPermission	app/admin/route/route.php:1267	app/admin/controller/ThemeDesign.php:85	核对
06	admin	POST	/admin/theme-design/:dir/rollback	ThemeDesign/rollback	theme_design.write	AdminAuth,AdminPermission	app/admin/route/route.php:1269	app/admin/controller/ThemeDesign.php:90	核对
06	admin	POST	/admin/theme-design/:dir/activate	ThemeDesign/activate	theme_design.publish	AdminAuth,AdminPermission	app/admin/route/route.php:1271	app/admin/controller/ThemeDesign.php:100	核对
06	admin	GET	/admin/theme-design/:dir/preview	ThemeDesign/preview	theme_design.read	AdminAuth,AdminPermission	app/admin/route/route.php:1273	app/admin/controller/ThemeDesign.php:105	核对
06	admin	GET	/admin/theme-design/:dir/page-builder/catalog	ThemeDesign/pageBuilderCatalog	theme_design.read	AdminAuth,AdminPermission	app/admin/route/route.php:1275	app/admin/controller/ThemeDesign.php:112	核对
06	admin	POST	/admin/theme-design/:dir/page-builder/init-page	ThemeDesign/pageBuilderInitPage	theme_design.write	AdminAuth,AdminPermission	app/admin/route/route.php:1277	app/admin/controller/ThemeDesign.php:117	核对
15	admin	GET	/admin/dashboard/summary	Dashboard/summary	dashboard.read	AdminAuth,AdminPermission	app/admin/route/route.php:1284	app/admin/controller/Dashboard.php:38	核对
14	admin	POST	/admin/theme-ai/generate-design	ThemeAi/generateDesign	theme_ai.generate,theme_design.write,theme_design.publish	AdminAuth,AdminPermission,AdminPermission,AdminPermission	app/admin/route/route.php:1291	app/admin/controller/ThemeAi.php:38	核对
14	admin	POST	/admin/theme-ai/detect	ThemeAi/detect	theme_ai.generate	AdminAuth,AdminPermission	app/admin/route/route.php:1294	app/admin/controller/ThemeAi.php:56	核对
14	admin	POST	/admin/theme-ai/generate-apply	ThemeAi/generateApply	theme_ai.generate,theme_design.write,theme_design.publish	AdminAuth,AdminPermission,AdminPermission,AdminPermission	app/admin/route/route.php:1296	app/admin/controller/ThemeAi.php:76	核对
14	admin	POST	/admin/theme-ai/generate-image	ThemeAi/generateImage	theme_ai.generate	AdminAuth,AdminPermission	app/admin/route/route.php:1299	app/admin/controller/ThemeAi.php:94	核对
14	admin	GET	/admin/theme-ai/tasks/:id	ThemeAi/task	theme_ai.generate	AdminAuth,AdminPermission	app/admin/route/route.php:1301	app/admin/controller/ThemeAi.php:114	核对
15	admin	GET	/admin/dashboard/trends	Dashboard/trends		AdminAuth	app/admin/route/route.php:1307	app/admin/controller/Dashboard.php:44	核对
15	admin	GET	/admin/dashboard/welcome	Dashboard/welcome		AdminAuth	app/admin/route/route.php:1309	app/admin/controller/Dashboard.php:61	核对
16	admin	GET	/admin/system/about	SystemAbout/show		AdminAuth	app/admin/route/route.php:1311	app/admin/controller/SystemAbout.php:22	核对
16	admin	GET	/admin/system/update-check	SystemUpdateCheck/show	dashboard.read	AdminAuth,AdminPermission	app/admin/route/route.php:1314	app/admin/controller/SystemUpdateCheck.php:26	核对
16	admin	GET	/admin/system/update-status	SystemUpdate/status	dashboard.read	AdminAuth,AdminPermission	app/admin/route/route.php:1318	app/admin/controller/SystemUpdate.php:37	核对
16	admin	POST	/admin/system/update-check/refresh	SystemUpdate/refresh	update.check	AdminAuth,AdminPermission	app/admin/route/route.php:1320	app/admin/controller/SystemUpdate.php:44	核对
16	admin	POST	/admin/system/update/stage	SystemUpdate/stage	update.stage	AdminAuth,AdminPermission	app/admin/route/route.php:1322	app/admin/controller/SystemUpdate.php:51	核对
16	admin	POST	/admin/system/update/install	SystemUpdate/install	update.install	AdminAuth,AdminPermission	app/admin/route/route.php:1324	app/admin/controller/SystemUpdate.php:59	核对
16	admin	POST	/admin/system/update/cancel	SystemUpdate/cancel	update.install	AdminAuth,AdminPermission	app/admin/route/route.php:1326	app/admin/controller/SystemUpdate.php:72	核对
16	admin	POST	/admin/system/update/policy	SystemUpdate/policy	update.policy	AdminAuth,AdminPermission	app/admin/route/route.php:1328	app/admin/controller/SystemUpdate.php:82	核对
16	admin	GET	/admin/system/migrations	SystemMigration/show		AdminAuth	app/admin/route/route.php:1331	app/admin/controller/SystemMigration.php:27	核对
16	admin	POST	/admin/system/migrations/run	SystemMigration/run		AdminAuth	app/admin/route/route.php:1333	app/admin/controller/SystemMigration.php:37	核对
17	admin	GET	/admin/api-doc/openapi	ApiDoc/openapi	api_doc.read	AdminAuth,AdminPermission	app/admin/route/route.php:1336	app/admin/controller/ApiDoc.php:26	核对
16	admin	GET	/admin/data-replace/fields	DataReplace/fields	data.replace	AdminAuth,AdminPermission	app/admin/route/route.php:1345	app/admin/controller/DataReplace.php:60	核对
16	admin	POST	/admin/data-replace/preview	DataReplace/preview	data.replace	AdminAuth,AdminPermission	app/admin/route/route.php:1347	app/admin/controller/DataReplace.php:42	核对
16	admin	POST	/admin/data-replace	DataReplace/store	data.replace	AdminAuth,AdminPermission	app/admin/route/route.php:1349	app/admin/controller/DataReplace.php:76	核对
16	admin	GET	/admin/data-replace/:id	DataReplace/show	data.replace	AdminAuth,AdminPermission	app/admin/route/route.php:1351	app/admin/controller/DataReplace.php:123	核对
02	admin	POST	/admin/batch-player/preview	BatchPlayer/preview	data.batch_player	AdminAuth,AdminPermission	app/admin/route/route.php:1353	app/admin/controller/BatchPlayer.php:43	核对
02	admin	POST	/admin/batch-player	BatchPlayer/store	data.batch_player	AdminAuth,AdminPermission	app/admin/route/route.php:1355	app/admin/controller/BatchPlayer.php:53	核对
16	admin	GET	/admin/uploads/limits	Upload/limits	upload.create|config.read|config_scope.upload|vod.read|vod.create|vod.update|art.read|art.create|art.update|manga.read|manga.create|manga.update|website.read|website.create|website.update	AdminAuth,AdminPermission	app/admin/route/route.php:1368	app/admin/controller/Upload.php:50	核对
16	admin	POST	/admin/uploads	Upload/store	upload.create	AdminAuth,AdminPermission	app/admin/route/route.php:1370	app/admin/controller/Upload.php:59	核对
16	admin	POST	/admin/uploads/presign	Upload/presign	upload.create	AdminAuth,AdminPermission	app/admin/route/route.php:1372	app/admin/controller/Upload.php:91	核对
16	admin	POST	/admin/uploads/fetch-remote	Upload/fetchRemote	upload.create	AdminAuth,AdminPermission	app/admin/route/route.php:1377	app/admin/controller/Upload.php:116	核对
16	admin	GET	/admin/annexes	Annex/index	annex.read	AdminAuth,AdminPermission	app/admin/route/route.php:1379	app/admin/controller/Annex.php:39	核对
16	admin	GET	/admin/annexes/:id	Annex/show	annex.read	AdminAuth,AdminPermission	app/admin/route/route.php:1381	app/admin/controller/Annex.php:82	核对
16	admin	DELETE	/admin/annexes/:id	Annex/destroy	annex.manage|annex.delete	AdminAuth,AdminPermission	app/admin/route/route.php:1383	app/admin/controller/Annex.php:89	核对
16	admin	POST	/admin/annexes/delete	Annex/batchDelete	annex.manage|annex.delete	AdminAuth,AdminPermission	app/admin/route/route.php:1386	app/admin/controller/Annex.php:101	核对
16	admin	GET	/admin/annexes/files	Annex/files	annex.read	AdminAuth,AdminPermission	app/admin/route/route.php:1388	app/admin/controller/Annex.php:119	核对
05	admin	POST	/admin/seo-push	SeoPush/store	seo_push.create	AdminAuth,AdminPermission	app/admin/route/route.php:1395	app/admin/controller/SeoPush.php:37	核对
05	admin	GET	/admin/seo-push	SeoPush/index	seo_push.read	AdminAuth,AdminPermission	app/admin/route/route.php:1397	app/admin/controller/SeoPush.php:79	核对
05	admin	GET	/admin/seo-push/:id	SeoPush/show	seo_push.read	AdminAuth,AdminPermission	app/admin/route/route.php:1399	app/admin/controller/SeoPush.php:70	核对
05	admin	POST	/admin/seo-push/batch	SeoPush/batch	seo_push.create	AdminAuth,AdminPermission	app/admin/route/route.php:1406	app/admin/controller/SeoPush.php:54	核对
05	admin	GET	/admin/sitemaps	Sitemap/index	sitemap.read	AdminAuth,AdminPermission	app/admin/route/route.php:1414	app/admin/controller/Sitemap.php:43	核对
05	admin	POST	/admin/sitemaps/build	Sitemap/build	sitemap.update	AdminAuth,AdminPermission	app/admin/route/route.php:1416	app/admin/controller/Sitemap.php:53	核对
17	admin	GET	/admin/open-apps	OpenApp/index	open_app.read	AdminAuth,AdminPermission	app/admin/route/route.php:1424	app/admin/controller/OpenApp.php:36	核对
17	admin	POST	/admin/open-apps	OpenApp/store	open_app.update	AdminAuth,AdminPermission	app/admin/route/route.php:1426	app/admin/controller/OpenApp.php:53	核对
17	admin	GET	/admin/open-apps/:id	OpenApp/show	open_app.read	AdminAuth,AdminPermission	app/admin/route/route.php:1428	app/admin/controller/OpenApp.php:48	核对
17	admin	PUT	/admin/open-apps/:id	OpenApp/update	open_app.update	AdminAuth,AdminPermission	app/admin/route/route.php:1430	app/admin/controller/OpenApp.php:60	核对
17	admin	DELETE	/admin/open-apps/:id	OpenApp/destroy	open_app.delete	AdminAuth,AdminPermission	app/admin/route/route.php:1432	app/admin/controller/OpenApp.php:67	核对
17	admin	POST	/admin/open-apps/:id/reset-secret	OpenApp/resetSecret	open_app.update	AdminAuth,AdminPermission	app/admin/route/route.php:1434	app/admin/controller/OpenApp.php:74	核对
17	admin	PUT	/admin/open-apps/:id/status	OpenApp/updateStatus	open_app.update	AdminAuth,AdminPermission	app/admin/route/route.php:1436	app/admin/controller/OpenApp.php:79	核对
17	admin	GET	/admin/open-apps/:id/usage	OpenApp/usage	open_app.read	AdminAuth,AdminPermission	app/admin/route/route.php:1441	app/admin/controller/OpenApp.php:91	核对
09	admin	GET	/admin/orders	Order/index	order.read	AdminAuth,AdminPermission	app/admin/route/route.php:1449	app/admin/controller/Order.php:35	核对
09	admin	GET	/admin/orders/:id	Order/show	order.read	AdminAuth,AdminPermission	app/admin/route/route.php:1451	app/admin/controller/Order.php:68	核对
09	admin	DELETE	/admin/orders	Order/destroy	order.delete	AdminAuth,AdminPermission	app/admin/route/route.php:1455	app/admin/controller/Order.php:78	核对
18	admin	DELETE	/admin/points/ledger	Points/destroy	points.delete	AdminAuth,AdminPermission	app/admin/route/route.php:1457	app/admin/controller/Points.php:122	核对
09	admin	DELETE	/admin/cash	Cash/destroy	cash.delete	AdminAuth,AdminPermission	app/admin/route/route.php:1459	app/admin/controller/Cash.php:111	核对
09	admin	GET	/admin/payment-callbacks	PaymentCallback/index	order.read	AdminAuth,AdminPermission	app/admin/route/route.php:1461	app/admin/controller/PaymentCallback.php:37	仅支付边界
09	admin	GET	/admin/payment-callbacks/:id	PaymentCallback/show	order.read	AdminAuth,AdminPermission	app/admin/route/route.php:1463	app/admin/controller/PaymentCallback.php:65	仅支付边界
09	admin	POST	/admin/payment-callbacks/:id/replay	PaymentCallback/replay	order.replay	AdminAuth,AdminPermission	app/admin/route/route.php:1465	app/admin/controller/PaymentCallback.php:79	仅支付边界
02	admin	GET	/admin/content-quality	ContentQuality/index	content_quality.read	AdminAuth,AdminPermission	app/admin/route/route.php:1472	app/admin/controller/ContentQuality.php:34	核对
02	admin	GET	/admin/content-quality/:mid/:rid	ContentQuality/show	content_quality.read	AdminAuth,AdminPermission	app/admin/route/route.php:1474	app/admin/controller/ContentQuality.php:82	核对
02	admin	POST	/admin/content-quality/:mid/:rid/recommend	ContentQuality/recommend	content_quality.read	AdminAuth,AdminPermission	app/admin/route/route.php:1477	app/admin/controller/ContentQuality.php:74	核对
15	admin	GET	/admin/analytics/overview	Analytics/overview	analytics.read	AdminAuth,AdminPermission	app/admin/route/route.php:1484	app/admin/controller/Analytics.php:50	核对
15	admin	GET	/admin/analytics/timeseries	Analytics/timeseries	analytics.read	AdminAuth,AdminPermission	app/admin/route/route.php:1486	app/admin/controller/Analytics.php:62	核对
15	admin	GET	/admin/analytics/events	Analytics/events	analytics.read	AdminAuth,AdminPermission	app/admin/route/route.php:1488	app/admin/controller/Analytics.php:78	核对
15	admin	GET	/admin/analytics/retention	Analytics/retention	analytics.read	AdminAuth,AdminPermission	app/admin/route/route.php:1490	app/admin/controller/Analytics.php:99	核对
15	admin	GET	/admin/analytics/dimensions	Analytics/dimensions	analytics.read	AdminAuth,AdminPermission	app/admin/route/route.php:1492	app/admin/controller/Analytics.php:132	核对
15	admin	GET	/admin/analytics/report	Analytics/report	analytics.read	AdminAuth,AdminPermission	app/admin/route/route.php:1494	app/admin/controller/Analytics.php:120	核对
15	admin	GET	/admin/analytics/export	Analytics/export	analytics.read	AdminAuth,AdminPermission	app/admin/route/route.php:1496	app/admin/controller/Analytics.php:151	核对
15	admin	GET	/admin/analytics/events-detail	Analytics/eventsDetail	analytics.read	AdminAuth,AdminPermission	app/admin/route/route.php:1501	app/admin/controller/Analytics.php:180	核对
15	admin	GET	/admin/stat-pv	StatPv/index	analytics.read	AdminAuth,AdminPermission	app/admin/route/route.php:1508	app/admin/controller/StatPv.php:29	核对
15	admin	GET	/admin/metrics/timeseries	Metric/timeseries	metric.read	AdminAuth,AdminPermission	app/admin/route/route.php:1515	app/admin/controller/Metric.php:37	核对
15	admin	GET	/admin/metrics/series	Metric/series	metric.read	AdminAuth,AdminPermission	app/admin/route/route.php:1518	app/admin/controller/Metric.php:58	核对
15	admin	GET	/admin/metrics/snapshot	Metric/snapshot	metric.read	AdminAuth,AdminPermission	app/admin/route/route.php:1520	app/admin/controller/Metric.php:72	核对
16	admin	GET	/admin/system/resources	SystemResources/resources	metric.read	AdminAuth,AdminPermission	app/admin/route/route.php:1522	app/admin/controller/SystemResources.php:22	核对
15	admin	GET	/admin/monitor/heartbeat	Monitor/heartbeat	monitor.read	AdminAuth,AdminPermission	app/admin/route/route.php:1530	app/admin/controller/Monitor.php:44	核对
15	admin	GET	/admin/monitor/access	Monitor/access	monitor.read	AdminAuth,AdminPermission	app/admin/route/route.php:1533	app/admin/controller/Monitor.php:52	核对
15	admin	GET	/admin/monitor/capabilities	Monitor/capabilities	monitor.read	AdminAuth,AdminPermission	app/admin/route/route.php:1537	app/admin/controller/Monitor.php:72	核对
15	admin	GET	/admin/monitor/live	Monitor/live	metric.read	AdminAuth,AdminPermission	app/admin/route/route.php:1541	app/admin/controller/Monitor.php:80	核对
15	admin	GET	/admin/monitor/cron-status	Monitor/cronStatus	monitor.read	AdminAuth,AdminPermission	app/admin/route/route.php:1543	app/admin/controller/Monitor.php:88	核对
15	admin	POST	/admin/monitor/cron-token/reset	Monitor/cronTokenReset	config.update|config_scope.legacy	AdminAuth,AdminPermission	app/admin/route/route.php:1545	app/admin/controller/Monitor.php:96	核对
14	admin	GET	/admin/ai-feedback	AiFeedback/index	ai_feedback.read	AdminAuth,AdminPermission	app/admin/route/route.php:1549	app/admin/controller/AiFeedback.php:23	核对
14	admin	POST	/admin/ai/suggestions	AiSuggestion/store	ai_suggestion.create	AdminAuth,AdminPermission	app/admin/route/route.php:1559	app/admin/controller/AiSuggestion.php:40	核对
14	admin	GET	/admin/ai/content/:mid/:id/seo	ContentAi/seo	ai_suggestion.read	AdminAuth,AdminPermission	app/admin/route/route.php:1561	app/admin/controller/ContentAi.php:28	核对
14	admin	POST	/admin/ai/content/:mid/:id/seo	ContentAi/generateSeo	ai_suggestion.create	AdminAuth,AdminPermission	app/admin/route/route.php:1563	app/admin/controller/ContentAi.php:37	核对
14	admin	POST	/admin/ai/vods/:id/cover	ContentAi/generateCover	vod.update	AdminAuth,AdminPermission	app/admin/route/route.php:1565	app/admin/controller/ContentAi.php:50	核对
14	admin	DELETE	/admin/ai/vods/:id/cover	ContentAi/revertCover	vod.update	AdminAuth,AdminPermission	app/admin/route/route.php:1567	app/admin/controller/ContentAi.php:65	核对
14	admin	GET	/admin/ai/content/models	AiContentProvider/models	config.read|config_scope.ai_content	AdminAuth,AdminPermission	app/admin/route/route.php:1570	app/admin/controller/AiContentProvider.php:25	核对
14	admin	POST	/admin/ai/content/test	AiContentProvider/test	config.update|config_scope.ai_content	AdminAuth,AdminPermission	app/admin/route/route.php:1572	app/admin/controller/AiContentProvider.php:31	核对
14	admin	POST	/admin/ai/content/generate	AiContentGenerate/generate	ai_suggestion.create	AdminAuth,AdminPermission	app/admin/route/route.php:1575	app/admin/controller/AiContentGenerate.php:29	核对
14	admin	POST	/admin/ai/content/batch	AiContentGenerate/batch	ai_suggestion.create	AdminAuth,AdminPermission	app/admin/route/route.php:1577	app/admin/controller/AiContentGenerate.php:51	核对
14	admin	GET	/admin/ai/content/tasks/:id	ContentAi/task	ai_suggestion.read	AdminAuth,AdminPermission	app/admin/route/route.php:1579	app/admin/controller/ContentAi.php:70	核对
14	admin	GET	/admin/ai/tasks	AiTask/index	ai_suggestion.read	AdminAuth,AdminPermission	app/admin/route/route.php:1582	app/admin/controller/AiTask.php:28	核对
14	admin	DELETE	/admin/ai/tasks	AiTask/batchDestroy	ai_suggestion.review	AdminAuth,AdminPermission	app/admin/route/route.php:1584	app/admin/controller/AiTask.php:70	核对
14	admin	GET	/admin/ai/tasks/:id	AiTask/show	ai_suggestion.read	AdminAuth,AdminPermission	app/admin/route/route.php:1586	app/admin/controller/AiTask.php:53	核对
14	admin	DELETE	/admin/ai/tasks/:id	AiTask/destroy	ai_suggestion.review	AdminAuth,AdminPermission	app/admin/route/route.php:1588	app/admin/controller/AiTask.php:59	核对
14	admin	GET	/admin/ai/suggestions	AiSuggestion/index	ai_suggestion.read	AdminAuth,AdminPermission	app/admin/route/route.php:1590	app/admin/controller/AiSuggestion.php:79	核对
14	admin	POST	/admin/ai/suggestions/generate	AiSuggestion/generate	ai_suggestion.create	AdminAuth,AdminPermission	app/admin/route/route.php:1593	app/admin/controller/AiSuggestion.php:55	核对
14	admin	POST	/admin/ai/suggestions/:id/regenerate	AiSuggestion/regenerate	ai_suggestion.create	AdminAuth,AdminPermission	app/admin/route/route.php:1595	app/admin/controller/AiSuggestion.php:71	核对
14	admin	POST	/admin/ai/suggestions/batch-accept	AiSuggestion/batchAccept	ai_suggestion.review	AdminAuth,AdminPermission	app/admin/route/route.php:1597	app/admin/controller/AiSuggestion.php:157	核对
14	admin	POST	/admin/ai/suggestions/:id/accept	AiSuggestion/accept	ai_suggestion.review	AdminAuth,AdminPermission	app/admin/route/route.php:1599	app/admin/controller/AiSuggestion.php:114	核对
14	admin	POST	/admin/ai/suggestions/:id/reject	AiSuggestion/reject	ai_suggestion.review	AdminAuth,AdminPermission	app/admin/route/route.php:1601	app/admin/controller/AiSuggestion.php:127	核对
14	admin	POST	/admin/ai/suggestions/:id/revoke	AiSuggestion/revoke	ai_suggestion.review	AdminAuth,AdminPermission	app/admin/route/route.php:1603	app/admin/controller/AiSuggestion.php:143	核对
03	admin	POST	/admin/content-i18n/translate	ContentI18n/translate	content_i18n.translate	AdminAuth,AdminPermission	app/admin/route/route.php:1609	app/admin/controller/ContentI18n.php:43	核对
03	admin	GET	/admin/content-i18n/status	ContentI18n/status	content_i18n.translate	AdminAuth,AdminPermission	app/admin/route/route.php:1612	app/admin/controller/ContentI18n.php:31	核对
14	admin	GET	/admin/ai/assistant/status	Assistant/status		AdminAuth	app/admin/route/route.php:1621	app/admin/controller/Assistant.php:35	核对
14	admin	POST	/admin/ai/assistant/chat	Assistant/chat		AdminAuth	app/admin/route/route.php:1623	app/admin/controller/Assistant.php:48	核对
14	admin	POST	/admin/ai/editor-assist	EditorAssist/generate		AdminAuth	app/admin/route/route.php:1625	app/admin/controller/EditorAssist.php:33	核对
14	admin	GET	/admin/ai/content/enhance	AiContentEnhance/status		AdminAuth	app/admin/route/route.php:1628	app/admin/controller/AiContentEnhance.php:28	核对
14	admin	POST	/admin/ai/content/enhance	AiContentEnhance/enhance		AdminAuth	app/admin/route/route.php:1630	app/admin/controller/AiContentEnhance.php:34	核对
15	admin	GET	/admin/audits	Audit/index	audit.read	AdminAuth,AdminPermission	app/admin/route/route.php:1637	app/admin/controller/Audit.php:48	核对
15	admin	GET	/admin/audits/:id	Audit/show	audit.read	AdminAuth,AdminPermission	app/admin/route/route.php:1639	app/admin/controller/Audit.php:65	核对
15	admin	GET	/admin/access-logs	AccessLog/index	access_log.read	AdminAuth,AdminPermission	app/admin/route/route.php:1645	app/admin/controller/AccessLog.php:43	核对
15	admin	GET	/admin/ip-blocks	IpBlock/index	security.read|security.access	AdminAuth,AdminPermission	app/admin/route/route.php:1651	app/admin/controller/IpBlock.php:43	核对
15	admin	GET	/admin/user-access-logs	UserAccessLog/index	security.read	AdminAuth,AdminPermission	app/admin/route/route.php:1653	app/admin/controller/UserAccessLog.php:24	核对
15	admin	DELETE	/admin/user-access-logs	UserAccessLog/delete	security.update	AdminAuth,AdminPermission	app/admin/route/route.php:1655	app/admin/controller/UserAccessLog.php:36	核对
15	admin	POST	/admin/ip-blocks	IpBlock/store	security.update|security.ban	AdminAuth,AdminPermission	app/admin/route/route.php:1657	app/admin/controller/IpBlock.php:64	核对
15	admin	DELETE	/admin/ip-blocks/:id	IpBlock/destroy	security.update|security.unban	AdminAuth,AdminPermission	app/admin/route/route.php:1659	app/admin/controller/IpBlock.php:109	核对
15	admin	POST	/admin/ip-blocks/unban	IpBlock/unban	security.update|security.unban	AdminAuth,AdminPermission	app/admin/route/route.php:1662	app/admin/controller/IpBlock.php:92	核对
15	admin	GET	/admin/access-anomalies	AccessAnomaly/index	security.read|security.access	AdminAuth,AdminPermission	app/admin/route/route.php:1664	app/admin/controller/AccessAnomaly.php:40	核对
15	admin	GET	/admin/users/:id/access-relations	AccessRelation/show	security.read	AdminAuth,AdminPermission	app/admin/route/route.php:1671	app/admin/controller/AccessRelation.php:28	核对
15	admin	GET	/admin/alert-rules	AlertRule/index	alert.read	AdminAuth,AdminPermission	app/admin/route/route.php:1678	app/admin/controller/AlertRule.php:30	核对
15	admin	POST	/admin/alert-rules	AlertRule/store	alert.update|alert.save	AdminAuth,AdminPermission	app/admin/route/route.php:1680	app/admin/controller/AlertRule.php:63	核对
15	admin	POST	/admin/alert-rules/enable-recommended	AlertRule/enableRecommended	alert.update|alert.recommend	AdminAuth,AdminPermission	app/admin/route/route.php:1682	app/admin/controller/AlertRule.php:47	核对
15	admin	GET	/admin/alert-rules/:id	AlertRule/show	alert.read	AdminAuth,AdminPermission	app/admin/route/route.php:1684	app/admin/controller/AlertRule.php:56	核对
15	admin	PUT	/admin/alert-rules/:id	AlertRule/update	alert.update|alert.save	AdminAuth,AdminPermission	app/admin/route/route.php:1686	app/admin/controller/AlertRule.php:72	核对
15	admin	DELETE	/admin/alert-rules/:id	AlertRule/destroy	alert.delete	AdminAuth,AdminPermission	app/admin/route/route.php:1688	app/admin/controller/AlertRule.php:81	核对
15	admin	PUT	/admin/alert-rules/:id/status	AlertRule/updateStatus	alert.update|alert.status	AdminAuth,AdminPermission	app/admin/route/route.php:1690	app/admin/controller/AlertRule.php:88	核对
15	admin	POST	/admin/alert-channels/:channel/test	AlertChannel/test	alert.update|alert.test	AdminAuth,AdminPermission	app/admin/route/route.php:1693	app/admin/controller/AlertChannel.php:26	核对
15	admin	GET	/admin/alert-events	AlertEvent/index	alert.read	AdminAuth,AdminPermission	app/admin/route/route.php:1695	app/admin/controller/AlertEvent.php:34	核对
15	admin	POST	/admin/alert-events/:id/ack	AlertEvent/acknowledge	alert.update|alert.ack	AdminAuth,AdminPermission	app/admin/route/route.php:1697	app/admin/controller/AlertEvent.php:51	核对
07	admin	GET	/admin/plugins	Plugin/index	plugin.read	AdminAuth,AdminPermission	app/admin/route/route.php:1703	app/admin/controller/Plugin.php:63	核对
07	admin	POST	/admin/plugins/:slug/install	Plugin/install	plugin.update|plugin.install	AdminAuth,AdminPermission	app/admin/route/route.php:1705	app/admin/controller/Plugin.php:91	核对
07	admin	POST	/admin/plugins/:slug/uninstall	Plugin/uninstall	plugin.update|plugin.uninstall	AdminAuth,AdminPermission	app/admin/route/route.php:1707	app/admin/controller/Plugin.php:114	核对
07	admin	POST	/admin/plugins/:slug/enable	Plugin/enable	plugin.update|plugin.state	AdminAuth,AdminPermission	app/admin/route/route.php:1709	app/admin/controller/Plugin.php:129	核对
07	admin	POST	/admin/plugins/:slug/disable	Plugin/disable	plugin.update|plugin.state	AdminAuth,AdminPermission	app/admin/route/route.php:1711	app/admin/controller/Plugin.php:136	核对
07	admin	GET	/admin/plugins/:slug/config	Plugin/config	plugin.read	AdminAuth,AdminPermission	app/admin/route/route.php:1713	app/admin/controller/Plugin.php:149	核对
07	admin	PUT	/admin/plugins/:slug/config	Plugin/updateConfig	plugin.update|plugin.config	AdminAuth,AdminPermission	app/admin/route/route.php:1715	app/admin/controller/Plugin.php:154	核对
07	admin	GET	/admin/admin-login-bg-images	AdminLoginBgImage/index	plugin.read	AdminAuth,AdminPermission,PluginInstalled	app/admin/route/route.php:1724	app/admin/controller/AdminLoginBgImage.php:29	核对
07	admin	POST	/admin/admin-login-bg-images	AdminLoginBgImage/store	plugin.update	AdminAuth,AdminPermission,PluginInstalled	app/admin/route/route.php:1726	app/admin/controller/AdminLoginBgImage.php:42	核对
07	admin	PUT	/admin/admin-login-bg-images/:id	AdminLoginBgImage/update	plugin.update	AdminAuth,AdminPermission,PluginInstalled	app/admin/route/route.php:1728	app/admin/controller/AdminLoginBgImage.php:51	核对
07	admin	DELETE	/admin/admin-login-bg-images/:id	AdminLoginBgImage/destroy	plugin.update	AdminAuth,AdminPermission,PluginInstalled	app/admin/route/route.php:1730	app/admin/controller/AdminLoginBgImage.php:60	核对
07	admin	GET	/admin/plugins/aivideo/vods	PluginAivideo/vods	aivideo.read	AdminAuth,AdminPermission,PluginInstalled	app/admin/route/route.php:1735	app/admin/controller/PluginAivideo.php:30	核对
07	admin	POST	/admin/plugins/aivideo/preview	PluginAivideo/preview	aivideo.create	AdminAuth,AdminPermission,PluginInstalled	app/admin/route/route.php:1737	app/admin/controller/PluginAivideo.php:41	核对
07	admin	GET	/admin/plugins/aivideo/tasks	PluginAivideo/tasks	aivideo.read	AdminAuth,AdminPermission,PluginInstalled	app/admin/route/route.php:1739	app/admin/controller/PluginAivideo.php:48	核对
07	admin	POST	/admin/plugins/aivideo/tasks	PluginAivideo/store	aivideo.create	AdminAuth,AdminPermission,PluginInstalled	app/admin/route/route.php:1741	app/admin/controller/PluginAivideo.php:60	核对
07	admin	POST	/admin/plugins/aivideo/tasks/:id/retry	PluginAivideo/retry	aivideo.create	AdminAuth,AdminPermission,PluginInstalled	app/admin/route/route.php:1743	app/admin/controller/PluginAivideo.php:80	核对
07	admin	DELETE	/admin/plugins/aivideo/tasks/:id	PluginAivideo/destroy	aivideo.delete	AdminAuth,AdminPermission,PluginInstalled	app/admin/route/route.php:1745	app/admin/controller/PluginAivideo.php:85	核对
07	admin	POST	/admin/plugins/aivideo/cleanup	PluginAivideo/cleanup	aivideo.delete	AdminAuth,AdminPermission,PluginInstalled	app/admin/route/route.php:1747	app/admin/controller/PluginAivideo.php:92	核对
07	admin	POST	/admin/plugins/aivideo/advance	PluginAivideo/advance	aivideo.create	AdminAuth,AdminPermission,PluginInstalled	app/admin/route/route.php:1749	app/admin/controller/PluginAivideo.php:104	核对
07	admin	POST	/admin/plugins/aivideo/ping	PluginAivideo/ping	aivideo.test	AdminAuth,AdminPermission,PluginInstalled	app/admin/route/route.php:1751	app/admin/controller/PluginAivideo.php:109	核对
07	admin	GET	/admin/plugins/aivideo/status	PluginAivideo/status	aivideo.read	AdminAuth,AdminPermission,PluginInstalled	app/admin/route/route.php:1753	app/admin/controller/PluginAivideo.php:114	核对
07	admin	GET	/admin/plugins/aivideo/cron-url	PluginAivideo/cronUrl	aivideo.create	AdminAuth,AdminPermission,PluginInstalled	app/admin/route/route.php:1755	app/admin/controller/PluginAivideo.php:119	核对
07	admin	GET	/admin/plugins/mpt/rules	PluginMpt/rules	plugin.read	AdminAuth,AdminPermission,PluginInstalled	app/admin/route/route.php:1762	app/admin/controller/PluginMpt.php:37	核对
07	admin	POST	/admin/plugins/mpt/rules	PluginMpt/storeRule	plugin.update	AdminAuth,AdminPermission,PluginInstalled	app/admin/route/route.php:1764	app/admin/controller/PluginMpt.php:65	核对
07	admin	GET	/admin/plugins/mpt/rules/:id	PluginMpt/showRule	plugin.read	AdminAuth,AdminPermission,PluginInstalled	app/admin/route/route.php:1766	app/admin/controller/PluginMpt.php:58	核对
07	admin	PUT	/admin/plugins/mpt/rules/:id	PluginMpt/updateRule	plugin.update	AdminAuth,AdminPermission,PluginInstalled	app/admin/route/route.php:1768	app/admin/controller/PluginMpt.php:79	核对
07	admin	DELETE	/admin/plugins/mpt/rules/:id	PluginMpt/destroyRule	plugin.update	AdminAuth,AdminPermission,PluginInstalled	app/admin/route/route.php:1770	app/admin/controller/PluginMpt.php:96	核对
07	admin	GET	/admin/plugins/mpt/unlocks	PluginMpt/unlocks	plugin.read	AdminAuth,AdminPermission,PluginInstalled	app/admin/route/route.php:1772	app/admin/controller/PluginMpt.php:109	核对
15	admin	GET	/admin/safety/checkup	Safety/checkup	security.read|security.checkup	AdminAuth,AdminPermission	app/admin/route/route.php:1781	app/admin/controller/Safety.php:50	核对
15	admin	POST	/admin/safety/checkup/fix	Safety/fix	security.update|security.checkup	AdminAuth,AdminPermission	app/admin/route/route.php:1783	app/admin/controller/Safety.php:62	核对
15	admin	POST	/admin/safety/integrity/scan	Safety/integrityScan	security.update|security.file	AdminAuth,AdminPermission	app/admin/route/route.php:1785	app/admin/controller/Safety.php:82	核对
15	admin	GET	/admin/safety/integrity	Safety/integrity	security.read|security.file	AdminAuth,AdminPermission	app/admin/route/route.php:1787	app/admin/controller/Safety.php:97	核对
15	admin	POST	/admin/safety/malware/scan	Malware/scan	security.update|security.data	AdminAuth,AdminPermission	app/admin/route/route.php:1795	app/admin/controller/Malware.php:48	核对
15	admin	GET	/admin/safety/malware/scans	Malware/index	security.read|security.data	AdminAuth,AdminPermission	app/admin/route/route.php:1797	app/admin/controller/Malware.php:61	核对
15	admin	GET	/admin/safety/malware/scans/:id	Malware/show	security.read|security.data	AdminAuth,AdminPermission	app/admin/route/route.php:1799	app/admin/controller/Malware.php:76	核对
15	admin	POST	/admin/safety/malware/clean	Malware/clean	security.update|security.data	AdminAuth,AdminPermission	app/admin/route/route.php:1801	app/admin/controller/Malware.php:86	核对
15	admin	GET	/admin/safety/malware/cleans/:id	Malware/cleanShow	security.read|security.data	AdminAuth,AdminPermission	app/admin/route/route.php:1803	app/admin/controller/Malware.php:106	核对
16	admin	POST	/admin/images/localize	Images/localize	image.localize	AdminAuth,AdminPermission	app/admin/route/route.php:1809	app/admin/controller/Images.php:36	核对
16	admin	GET	/admin/images/localize	Images/localizeIndex	image.localize	AdminAuth,AdminPermission	app/admin/route/route.php:1811	app/admin/controller/Images.php:61	核对
16	admin	GET	/admin/images/localize/:id	Images/localizeShow	image.localize	AdminAuth,AdminPermission	app/admin/route/route.php:1813	app/admin/controller/Images.php:75	核对
16	admin	POST	/admin/annexes/verify	AnnexTool/verify	annex.manage|annex.check	AdminAuth,AdminPermission	app/admin/route/route.php:1820	app/admin/controller/AnnexTool.php:35	核对
16	admin	GET	/admin/annexes/verify/executions/:id	AnnexTool/verifyExecutionShow	annex.manage|annex.check	AdminAuth,AdminPermission	app/admin/route/route.php:1822	app/admin/controller/AnnexTool.php:50	核对
16	admin	POST	/admin/annexes/verify/execute	AnnexTool/verifyExecute	annex.manage|annex.check	AdminAuth,AdminPermission	app/admin/route/route.php:1824	app/admin/controller/AnnexTool.php:45	核对
16	admin	GET	/admin/annexes/verify/:id	AnnexTool/verifyShow	annex.manage|annex.check	AdminAuth,AdminPermission	app/admin/route/route.php:1826	app/admin/controller/AnnexTool.php:40	核对
16	admin	POST	/admin/annexes/init	AnnexTool/init	annex.manage|annex.init	AdminAuth,AdminPermission	app/admin/route/route.php:1829	app/admin/controller/AnnexTool.php:57	核对
16	admin	GET	/admin/annexes/init/executions/:id	AnnexTool/initExecutionShow	annex.manage|annex.init	AdminAuth,AdminPermission	app/admin/route/route.php:1831	app/admin/controller/AnnexTool.php:72	核对
16	admin	POST	/admin/annexes/init/execute	AnnexTool/initExecute	annex.manage|annex.init	AdminAuth,AdminPermission	app/admin/route/route.php:1833	app/admin/controller/AnnexTool.php:67	核对
16	admin	GET	/admin/annexes/init/:id	AnnexTool/initShow	annex.manage|annex.init	AdminAuth,AdminPermission	app/admin/route/route.php:1835	app/admin/controller/AnnexTool.php:62	核对
16	admin	POST	/admin/annexes/scan	AnnexTool/scan	annex.manage|annex.init	AdminAuth,AdminPermission	app/admin/route/route.php:1838	app/admin/controller/AnnexTool.php:79	核对
16	admin	GET	/admin/annexes/scan/executions/:id	AnnexTool/scanExecutionShow	annex.manage|annex.init	AdminAuth,AdminPermission	app/admin/route/route.php:1840	app/admin/controller/AnnexTool.php:94	核对
16	admin	POST	/admin/annexes/scan/execute	AnnexTool/scanExecute	annex.manage|annex.init	AdminAuth,AdminPermission	app/admin/route/route.php:1842	app/admin/controller/AnnexTool.php:89	核对
16	admin	GET	/admin/annexes/scan/:id	AnnexTool/scanShow	annex.manage|annex.init	AdminAuth,AdminPermission	app/admin/route/route.php:1844	app/admin/controller/AnnexTool.php:84	核对
16	admin	GET	/admin/custom-schedule-tasks	CustomScheduleTask/index	custom_schedule_task.read	AdminAuth,AdminPermission	app/admin/route/route.php:1852	app/admin/controller/CustomScheduleTask.php:37	核对
16	admin	POST	/admin/custom-schedule-tasks	CustomScheduleTask/store	custom_schedule_task.create	AdminAuth,AdminPermission	app/admin/route/route.php:1854	app/admin/controller/CustomScheduleTask.php:76	核对
16	admin	GET	/admin/custom-schedule-tasks/:id	CustomScheduleTask/show	custom_schedule_task.read	AdminAuth,AdminPermission	app/admin/route/route.php:1856	app/admin/controller/CustomScheduleTask.php:71	核对
16	admin	PUT	/admin/custom-schedule-tasks/batch-status	CustomScheduleTask/batchStatus	custom_schedule_task.update	AdminAuth,AdminPermission	app/admin/route/route.php:1858	app/admin/controller/CustomScheduleTask.php:98	核对
16	admin	PUT	/admin/custom-schedule-tasks/:id	CustomScheduleTask/update	custom_schedule_task.update	AdminAuth,AdminPermission	app/admin/route/route.php:1860	app/admin/controller/CustomScheduleTask.php:88	核对
16	admin	DELETE	/admin/custom-schedule-tasks/:id	CustomScheduleTask/destroy	custom_schedule_task.delete	AdminAuth,AdminPermission	app/admin/route/route.php:1862	app/admin/controller/CustomScheduleTask.php:111	核对
16	admin	POST	/admin/custom-schedule-tasks/:id/run	CustomScheduleTask/run	custom_schedule_task.run	AdminAuth,AdminPermission	app/admin/route/route.php:1864	app/admin/controller/CustomScheduleTask.php:122	核对
16	admin	GET	/admin/custom-schedule-action-types	CustomScheduleTask/actionTypes	custom_schedule_task.read	AdminAuth,AdminPermission	app/admin/route/route.php:1866	app/admin/controller/CustomScheduleTask.php:134	核对
14	admin	POST	/admin/ai-search/sync	AiSearchSync/sync	config.update|config_scope.ai_search	AdminAuth,AdminPermission	app/admin/route/route.php:1870	app/admin/controller/AiSearchSync.php:30	核对
17	api	GET	/api/	Index/index			app/api/route/route.php:18	app/api/controller/Index.php:12	核对
17	api	GET	/api/qrcode	Qrcode/show			app/api/route/route.php:19	app/api/controller/Qrcode.php:20	核对
05	api	GET	/api/site/shortcut	SiteShortcut/show			app/api/route/route.php:20	app/api/controller/SiteShortcut.php:20	核对
08	api	POST	/api/auth/register	Auth/register			app/api/route/route.php:26	app/api/controller/Auth.php:52	核对
08	api	POST	/api/auth/login	Auth/login			app/api/route/route.php:27	app/api/controller/Auth.php:116	核对
08	api	POST	/api/auth/logout	Auth/logout		UserAuth	app/api/route/route.php:28	app/api/controller/Auth.php:201	核对
08	api	GET	/api/auth/me	Auth/me		UserAuth	app/api/route/route.php:29	app/api/controller/Auth.php:218	核对
08	api	POST	/api/auth/register/check	Auth/registerCheck			app/api/route/route.php:34	app/api/controller/Auth.php:143	核对
08	api	POST	/api/auth/find-password	Auth/findPassword			app/api/route/route.php:35	app/api/controller/Auth.php:157	核对
08	api	POST	/api/auth/find-password/code	Auth/findPasswordCode			app/api/route/route.php:36	app/api/controller/Auth.php:175	核对
08	api	POST	/api/auth/find-password/reset	Auth/findPasswordReset			app/api/route/route.php:37	app/api/controller/Auth.php:185	核对
08	api	POST	/api/auth/register/code	Auth/registerCode			app/api/route/route.php:42	app/api/controller/Auth.php:106	核对
16	api	RULE	/api/update/wake	Update/wake			app/api/route/route.php:50	app/api/controller/Update.php:32	核对
08	api	GET	/api/captcha	Captcha/show			app/api/route/route.php:54	app/api/controller/Captcha.php:32	核对
08	api	POST	/api/verify/check	Verify/check			app/api/route/route.php:55	app/api/controller/Verify.php:26	核对
03	api	GET	/api/types	Type/index			app/api/route/route.php:59	app/api/controller/Type.php:26	核对
05	api	GET	/api/site	Site/show			app/api/route/route.php:62	app/api/controller/Site.php:25	核对
06	api	GET	/api/theme-display	ThemeDisplay/show			app/api/route/route.php:68	app/api/controller/ThemeDisplay.php:33	核对
07	api	GET	/api/admin-login-bg	AdminLoginBg/show			app/api/route/route.php:74	app/api/controller/AdminLoginBg.php:33	核对
04	api	GET	/api/recommend	Recommend/index			app/api/route/route.php:80	app/api/controller/Recommend.php:41	核对
03	api	GET	/api/links	Link/index			app/api/route/route.php:85	app/api/controller/Link.php:33	核对
02	api	POST	/api/play-fails	PlayFail/report			app/api/route/route.php:92	app/api/controller/PlayFail.php:27	核对
02	api	GET	/api/media-proxy	MediaProxy/show			app/api/route/route.php:96	app/api/controller/MediaProxy.php:27	核对
02	api	GET	/api/vods	Vod/index			app/api/route/route.php:104	app/api/controller/Vod.php:69	核对
02	api	GET	/api/vods/:id	Vod/show			app/api/route/route.php:105	app/api/controller/Vod.php:84	核对
02	api	POST	/api/vods/:id/hit	Vod/hit			app/api/route/route.php:110	app/api/controller/Vod.php:94	核对
02	api	POST	/api/vods/:id/play-fail	Vod/playFail			app/api/route/route.php:111	app/api/controller/Vod.php:99	核对
02	api	POST	/api/vods/:id/password	Vod/verifyPassword			app/api/route/route.php:116	app/api/controller/Vod.php:114	核对
02	api	POST	/api/vods/:id/play-password	Vod/verifyPlayPassword			app/api/route/route.php:117	app/api/controller/Vod.php:119	核对
02	api	POST	/api/vods/:id/down-password	Vod/verifyDownPassword			app/api/route/route.php:118	app/api/controller/Vod.php:124	核对
02	api	POST	/api/vods/:id/digg	Vod/digg			app/api/route/route.php:123	app/api/controller/Vod.php:147	核对
02	api	POST	/api/vods/:id/score	Vod/score			app/api/route/route.php:124	app/api/controller/Vod.php:169	核对
03	api	GET	/api/arts	Art/index			app/api/route/route.php:129	app/api/controller/Art.php:51	核对
03	api	GET	/api/arts/:id	Art/show			app/api/route/route.php:130	app/api/controller/Art.php:66	核对
03	api	GET	/api/arts/:id/pages/:page	Art/page			app/api/route/route.php:131	app/api/controller/Art.php:76	核对
03	api	POST	/api/arts/:id/hit	Art/hit			app/api/route/route.php:132	app/api/controller/Art.php:89	核对
03	api	POST	/api/arts/:id/password	Art/verifyPassword			app/api/route/route.php:136	app/api/controller/Art.php:94	核对
03	api	POST	/api/arts/:id/digg	Art/digg			app/api/route/route.php:140	app/api/controller/Art.php:110	核对
03	api	POST	/api/arts/:id/score	Art/score			app/api/route/route.php:141	app/api/controller/Art.php:131	核对
03	api	GET	/api/mangas	Manga/index			app/api/route/route.php:145	app/api/controller/Manga.php:51	核对
03	api	GET	/api/mangas/:id	Manga/show			app/api/route/route.php:146	app/api/controller/Manga.php:66	核对
03	api	GET	/api/mangas/:id/chapters/:sid/:nid	Manga/chapter			app/api/route/route.php:147	app/api/controller/Manga.php:76	核对
03	api	POST	/api/mangas/:id/hit	Manga/hit			app/api/route/route.php:148	app/api/controller/Manga.php:89	核对
03	api	POST	/api/mangas/:id/password	Manga/verifyPassword			app/api/route/route.php:152	app/api/controller/Manga.php:94	核对
03	api	POST	/api/mangas/:id/digg	Manga/digg			app/api/route/route.php:156	app/api/controller/Manga.php:110	核对
03	api	POST	/api/mangas/:id/score	Manga/score			app/api/route/route.php:157	app/api/controller/Manga.php:131	核对
03	api	GET	/api/actors	Actor/index			app/api/route/route.php:161	app/api/controller/Actor.php:48	核对
03	api	GET	/api/actors/:id	Actor/show			app/api/route/route.php:162	app/api/controller/Actor.php:62	核对
03	api	POST	/api/actors/:id/hit	Actor/hit			app/api/route/route.php:163	app/api/controller/Actor.php:71	核对
03	api	POST	/api/actors/:id/digg	Actor/digg			app/api/route/route.php:167	app/api/controller/Actor.php:76	核对
03	api	POST	/api/actors/:id/score	Actor/score			app/api/route/route.php:168	app/api/controller/Actor.php:97	核对
03	api	GET	/api/roles	Role/index			app/api/route/route.php:172	app/api/controller/Role.php:48	核对
03	api	GET	/api/roles/:id	Role/show			app/api/route/route.php:173	app/api/controller/Role.php:62	核对
03	api	POST	/api/roles/:id/hit	Role/hit			app/api/route/route.php:174	app/api/controller/Role.php:71	核对
03	api	POST	/api/roles/:id/digg	Role/digg			app/api/route/route.php:178	app/api/controller/Role.php:76	核对
03	api	POST	/api/roles/:id/score	Role/score			app/api/route/route.php:179	app/api/controller/Role.php:97	核对
03	api	GET	/api/topics	Topic/index			app/api/route/route.php:183	app/api/controller/Topic.php:51	核对
03	api	GET	/api/topics/recommend	Topic/recommend			app/api/route/route.php:188	app/api/controller/Topic.php:69	核对
03	api	GET	/api/topics/:id	Topic/show			app/api/route/route.php:189	app/api/controller/Topic.php:81	核对
03	api	POST	/api/topics/:id/hit	Topic/hit			app/api/route/route.php:190	app/api/controller/Topic.php:93	核对
03	api	POST	/api/topics/:id/digg	Topic/digg			app/api/route/route.php:194	app/api/controller/Topic.php:98	核对
03	api	POST	/api/topics/:id/score	Topic/score			app/api/route/route.php:195	app/api/controller/Topic.php:119	核对
03	api	GET	/api/websites	Website/index			app/api/route/route.php:200	app/api/controller/Website.php:50	核对
03	api	GET	/api/websites/:id	Website/show			app/api/route/route.php:201	app/api/controller/Website.php:64	核对
03	api	POST	/api/websites/:id/hit	Website/hit			app/api/route/route.php:202	app/api/controller/Website.php:73	核对
03	api	POST	/api/websites/:id/visit	Website/visit			app/api/route/route.php:203	app/api/controller/Website.php:78	核对
03	api	POST	/api/websites/:id/digg	Website/digg			app/api/route/route.php:207	app/api/controller/Website.php:90	核对
03	api	POST	/api/websites/:id/score	Website/score			app/api/route/route.php:208	app/api/controller/Website.php:111	核对
13	api	GET	/api/live-categories	LiveCategory/index			app/api/route/route.php:213	app/api/controller/LiveCategory.php:27	核对
13	api	GET	/api/lives	Live/index			app/api/route/route.php:214	app/api/controller/Live.php:34	核对
13	api	GET	/api/lives/:id	Live/show			app/api/route/route.php:215	app/api/controller/Live.php:44	核对
13	api	POST	/api/lives/:id/hit	Live/hit			app/api/route/route.php:216	app/api/controller/Live.php:51	核对
04	api	GET	/api/search	Search/index		HotspotGlobalRateLimit	app/api/route/route.php:222	app/api/controller/Search.php:47	核对
04	api	GET	/api/search/suggest	Search/suggest		HotspotGlobalRateLimit	app/api/route/route.php:223	app/api/controller/Search.php:63	核对
04	api	GET	/api/search/hot	Search/hot		HotspotGlobalRateLimit	app/api/route/route.php:224	app/api/controller/Search.php:81	核对
04	api	GET	/api/search/history	Search/history			app/api/route/route.php:225	app/api/controller/Search.php:100	核对
04	api	DELETE	/api/search/history	Search/clearHistory			app/api/route/route.php:226	app/api/controller/Search.php:108	核对
14	api	POST	/api/ai/chat	AiChat/chat			app/api/route/route.php:229	app/api/controller/AiChat.php:33	核对
14	api	POST	/api/ai/responses	AiResponses/create			app/api/route/route.php:231	app/api/controller/AiResponses.php:48	核对
14	api	POST	/api/ai/responses/client-tool-results	AiResponses/clientToolResults			app/api/route/route.php:232	app/api/controller/AiResponses.php:67	核对
14	api	POST	/api/ai/responses/:id/feedback	AiResponses/feedback			app/api/route/route.php:233	app/api/controller/AiResponses.php:86	核对
14	api	GET	/api/ai/suggest	AiResponses/suggest			app/api/route/route.php:234	app/api/controller/AiResponses.php:97	核对
14	api	GET	/api/ai/threads	AiThreads/index			app/api/route/route.php:235	app/api/controller/AiThreads.php:33	核对
14	api	GET	/api/ai/threads/:id	AiThreads/show			app/api/route/route.php:236	app/api/controller/AiThreads.php:45	核对
14	api	DELETE	/api/ai/threads/:id	AiThreads/delete			app/api/route/route.php:237	app/api/controller/AiThreads.php:62	核对
14	api	POST	/api/ai/threads/:id/archive	AiThreads/archive			app/api/route/route.php:238	app/api/controller/AiThreads.php:53	核对
14	api	POST	/api/ai/images	MemberAi/createImage			app/api/route/route.php:242	app/api/controller/MemberAi.php:36	核对
14	api	GET	/api/ai/images/statuses	MemberAi/imageStatuses		UserAuth	app/api/route/route.php:243	app/api/controller/MemberAi.php:77	核对
14	api	GET	/api/ai/images/:id	MemberAi/showImage		UserAuth	app/api/route/route.php:244	app/api/controller/MemberAi.php:67	核对
14	api	POST	/api/ai/voice/transcriptions	MemberAi/transcribe			app/api/route/route.php:245	app/api/controller/MemberAi.php:91	核对
08	api	POST	/api/ai/playlists	MemberPlaylist/create			app/api/route/route.php:247	app/api/controller/MemberPlaylist.php:33	核对
08	api	GET	/api/ai/playlists/generations/:id	MemberPlaylist/show		UserAuth	app/api/route/route.php:248	app/api/controller/MemberPlaylist.php:66	核对
08	api	POST	/api/ai/playlists/generations/:id/cancel	MemberPlaylist/cancel		UserAuth	app/api/route/route.php:249	app/api/controller/MemberPlaylist.php:76	核对
08	api	POST	/api/user/records	UserRecord/create		UserAuth	app/api/route/route.php:255	app/api/controller/UserRecord.php:33	核对
08	api	GET	/api/user/records	UserRecord/index		UserAuth	app/api/route/route.php:256	app/api/controller/UserRecord.php:43	核对
08	api	GET	/api/user/play-history-preview	UserRecord/playHistoryPreview		UserAuth	app/api/route/route.php:257	app/api/controller/UserRecord.php:53	核对
08	api	DELETE	/api/user/records/:id	UserRecord/delete		UserAuth	app/api/route/route.php:258	app/api/controller/UserRecord.php:88	核对
08	api	DELETE	/api/user/records	UserRecord/clear		UserAuth	app/api/route/route.php:259	app/api/controller/UserRecord.php:95	核对
08	api	GET	/api/user/read-chapters	UserRecord/readChapters		UserAuth	app/api/route/route.php:261	app/api/controller/UserRecord.php:78	核对
08	api	PUT	/api/user/profile	User/updateProfile		UserAuth	app/api/route/route.php:265	app/api/controller/User.php:34	核对
08	api	PUT	/api/user/password	User/changePassword		UserAuth	app/api/route/route.php:266	app/api/controller/User.php:45	核对
08	api	POST	/api/user/portrait	User/uploadPortrait		UserAuth	app/api/route/route.php:270	app/api/controller/User.php:65	核对
08	api	DELETE	/api/user/portrait	User/removePortrait		UserAuth	app/api/route/route.php:271	app/api/controller/User.php:84	核对
08	api	POST	/api/user/bind/send-code	UserBind/sendCode		UserAuth	app/api/route/route.php:275	app/api/controller/UserBind.php:30	核对
08	api	POST	/api/user/bind	UserBind/bind		UserAuth	app/api/route/route.php:276	app/api/controller/UserBind.php:48	核对
08	api	POST	/api/user/unbind	UserBind/unbind		UserAuth	app/api/route/route.php:277	app/api/controller/UserBind.php:74	核对
08	api	POST	/api/user/invite-code	UserInvite/generateCode		UserAuth	app/api/route/route.php:284	app/api/controller/UserInvite.php:33	核对
08	api	GET	/api/user/invitees	UserInvite/invitees		UserAuth	app/api/route/route.php:285	app/api/controller/UserInvite.php:40	核对
08	api	GET	/api/user/invite/summary	UserInvite/summary		UserAuth	app/api/route/route.php:286	app/api/controller/UserInvite.php:55	核对
18	api	GET	/api/user/points	UserPoints/show		UserAuth	app/api/route/route.php:291	app/api/controller/UserPoints.php:35	核对
18	api	GET	/api/user/points/ledger	UserPoints/ledger		UserAuth	app/api/route/route.php:292	app/api/controller/UserPoints.php:66	核对
18	api	DELETE	/api/user/points/ledger	UserPoints/destroy		UserAuth	app/api/route/route.php:294	app/api/controller/UserPoints.php:107	核对
18	api	POST	/api/sign/checkin	Sign/checkin		UserAuth	app/api/route/route.php:300	app/api/controller/Sign.php:33	核对
18	api	GET	/api/sign/info	Sign/info		UserAuth	app/api/route/route.php:301	app/api/controller/Sign.php:44	核对
18	api	POST	/api/sign/milestones/:id/claim	Sign/claimMilestone		UserAuth	app/api/route/route.php:302	app/api/controller/Sign.php:60	核对
18	api	GET	/api/tasks	Task/index		UserAuth	app/api/route/route.php:304	app/api/controller/Task.php:33	核对
18	api	POST	/api/tasks/:id/claim	Task/claim		UserAuth	app/api/route/route.php:305	app/api/controller/Task.php:49	核对
17	api	GET	/api/provide/:type	Provide/show			app/api/route/route.php:311	app/api/controller/Provide.php:29	核对
17	api	POST	/api/ingest/:type	Ingest/create			app/api/route/route.php:312	app/api/controller/Ingest.php:28	核对
11	api	GET	/api/comments	Comment/index			app/api/route/route.php:319	app/api/controller/Comment.php:36	核对
11	api	POST	/api/comments	Comment/store			app/api/route/route.php:320	app/api/controller/Comment.php:52	核对
11	api	POST	/api/comments/:id/vote	Comment/vote			app/api/route/route.php:321	app/api/controller/Comment.php:75	核对
11	api	POST	/api/comments/:id/report	Comment/report			app/api/route/route.php:322	app/api/controller/Comment.php:91	核对
11	api	GET	/api/sse/stream	Sse/stream			app/api/route/route.php:327	app/api/controller/Sse.php:28	核对
11	api	GET	/api/social/realtime-config	SocialRealtime/config			app/api/route/route.php:329	app/api/controller/SocialRealtime.php:24	核对
11	api	POST	/api/follow/:id	Follow/follow		UserAuth	app/api/route/route.php:333	app/api/controller/Follow.php:34	核对
11	api	DELETE	/api/follow/:id	Follow/unfollow		UserAuth	app/api/route/route.php:334	app/api/controller/Follow.php:41	核对
11	api	GET	/api/follow/following	Follow/following		UserAuth	app/api/route/route.php:335	app/api/controller/Follow.php:48	核对
11	api	GET	/api/follow/followers	Follow/followers		UserAuth	app/api/route/route.php:336	app/api/controller/Follow.php:64	核对
11	api	GET	/api/follow/:id/mutual	Follow/mutual		UserAuth	app/api/route/route.php:337	app/api/controller/Follow.php:80	核对
11	api	GET	/api/follow/:id/status	Follow/status		UserAuth	app/api/route/route.php:338	app/api/controller/Follow.php:87	核对
14	api	GET	/api/users/me/quota	UserAiQuota/show			app/api/route/route.php:340	app/api/controller/UserAiQuota.php:31	核对
11	api	GET	/api/users/:id	UserPublic/profile			app/api/route/route.php:341	app/api/controller/UserPublic.php:27	核对
11	api	GET	/api/users/:id/following	UserPublic/following			app/api/route/route.php:342	app/api/controller/UserPublic.php:35	核对
11	api	GET	/api/users/:id/followers	UserPublic/followers			app/api/route/route.php:343	app/api/controller/UserPublic.php:43	核对
11	api	GET	/api/users/:id/feed	UserPublic/feed			app/api/route/route.php:344	app/api/controller/UserPublic.php:51	核对
11	api	POST	/api/pm/messages	Pm/send		UserAuth	app/api/route/route.php:363	app/api/controller/Pm.php:33	核对
11	api	GET	/api/pm/conversations	Pm/conversations		UserAuth	app/api/route/route.php:364	app/api/controller/Pm.php:48	核对
11	api	GET	/api/pm/unread-count	Pm/unreadCount		UserAuth	app/api/route/route.php:366	app/api/controller/Pm.php:68	核对
11	api	GET	/api/pm/conversations/:peerId/messages	Pm/conversationMessages		UserAuth	app/api/route/route.php:367	app/api/controller/Pm.php:58	核对
11	api	POST	/api/pm/conversations/:peerId/read	Pm/markRead		UserAuth	app/api/route/route.php:368	app/api/controller/Pm.php:73	核对
11	api	DELETE	/api/pm/conversations/:peerId	Pm/deleteConversation		UserAuth	app/api/route/route.php:369	app/api/controller/Pm.php:80	核对
11	api	POST	/api/pm/blocks/:id	Pm/block		UserAuth	app/api/route/route.php:370	app/api/controller/Pm.php:87	核对
11	api	DELETE	/api/pm/blocks/:id	Pm/unblock		UserAuth	app/api/route/route.php:371	app/api/controller/Pm.php:94	核对
11	api	GET	/api/pm/blocks	Pm/listBlocks		UserAuth	app/api/route/route.php:372	app/api/controller/Pm.php:101	核对
11	api	PUT	/api/pm/settings	Pm/updateSettings		UserAuth	app/api/route/route.php:373	app/api/controller/Pm.php:111	核对
11	api	GET	/api/pm/settings	Pm/getSettings		UserAuth	app/api/route/route.php:374	app/api/controller/Pm.php:126	核对
11	api	GET	/api/feed/me	Feed/me		UserAuth	app/api/route/route.php:379	app/api/controller/Feed.php:34	核对
11	api	GET	/api/feed/following	Feed/following		UserAuth	app/api/route/route.php:380	app/api/controller/Feed.php:43	核对
11	api	GET	/api/gbook	Gbook/index			app/api/route/route.php:385	app/api/controller/Gbook.php:34	核对
11	api	POST	/api/gbook	Gbook/store			app/api/route/route.php:386	app/api/controller/Gbook.php:49	核对
11	api	POST	/api/share	Share/store			app/api/route/route.php:387	app/api/controller/Share.php:34	核对
11	api	GET	/api/danmaku	Danmaku/index			app/api/route/route.php:392	app/api/controller/Danmaku.php:36	核对
11	api	GET	/api/danmaku/dplayer	Danmaku/dplayer			app/api/route/route.php:393	app/api/controller/Danmaku.php:54	核对
11	api	POST	/api/danmaku	Danmaku/store			app/api/route/route.php:394	app/api/controller/Danmaku.php:76	核对
11	api	POST	/api/danmaku/:id/report	Danmaku/report			app/api/route/route.php:395	app/api/controller/Danmaku.php:98	核对
11	api	GET	/api/chatroom/messages	Chatroom/index			app/api/route/route.php:402	app/api/controller/Chatroom.php:38	核对
11	api	POST	/api/chatroom/messages	Chatroom/store			app/api/route/route.php:403	app/api/controller/Chatroom.php:52	核对
11	api	POST	/api/chatroom/messages/:id/report	Chatroom/report			app/api/route/route.php:404	app/api/controller/Chatroom.php:74	核对
15	api	POST	/api/pv	Analytics/pv			app/api/route/route.php:409	app/api/controller/Analytics.php:36	核对
15	api	POST	/api/heartbeat	Analytics/heartbeat			app/api/route/route.php:410	app/api/controller/Analytics.php:65	核对
15	api	POST	/api/events	Analytics/events		EventsGlobalRateLimit	app/api/route/route.php:412	app/api/controller/Analytics.php:83	核对
12	api	GET	/api/notifications	Notification/index		UserAuth	app/api/route/route.php:418	app/api/controller/Notification.php:30	核对
12	api	GET	/api/notifications/unread-count	Notification/unreadCount		UserAuth	app/api/route/route.php:419	app/api/controller/Notification.php:44	核对
12	api	POST	/api/notifications/:id/read	Notification/read		UserAuth	app/api/route/route.php:420	app/api/controller/Notification.php:51	核对
12	api	POST	/api/notifications/read-all	Notification/readAll		UserAuth	app/api/route/route.php:421	app/api/controller/Notification.php:58	核对
12	api	GET	/api/mail/unsubscribe	MailUnsubscribe/show			app/api/route/route.php:426	app/api/controller/MailUnsubscribe.php:28	核对
12	api	POST	/api/push/subscribe	Push/subscribe			app/api/route/route.php:431	app/api/controller/Push.php:37	核对
12	api	DELETE	/api/push/subscribe	Push/unsubscribe			app/api/route/route.php:432	app/api/controller/Push.php:58	核对
12	api	GET	/api/push/vapid	Push/vapid			app/api/route/route.php:433	app/api/controller/Push.php:70	核对
09	api	GET	/api/trade/pay-config	Trade/payConfig			app/api/route/route.php:441	app/api/controller/Trade.php:51	仅支付边界
09	api	POST	/api/trade/orders	Trade/createOrder		UserAuth	app/api/route/route.php:442	app/api/controller/Trade.php:70	核对
09	api	GET	/api/trade/orders/:code	Trade/showOrder		UserAuth	app/api/route/route.php:443	app/api/controller/Trade.php:98	核对
09	api	GET	/api/trade/pay/notify/:driver	Trade/notify			app/api/route/route.php:444	app/api/controller/Trade.php:111	仅支付边界
09	api	POST	/api/trade/pay/notify/:driver	Trade/notify			app/api/route/route.php:444	app/api/controller/Trade.php:111	仅支付边界
09	api	POST	/api/trade/cards/redeem	Trade/redeemCard		UserAuth	app/api/route/route.php:445	app/api/controller/Trade.php:135	核对
09	api	POST	/api/trade/content/unlock	Trade/unlockContent		UserAuth	app/api/route/route.php:446	app/api/controller/Trade.php:152	核对
09	api	POST	/api/trade/groups/upgrade	Trade/upgradeGroup		UserAuth	app/api/route/route.php:447	app/api/controller/Trade.php:179	核对
07	api	GET	/api/plugins/aivideo/cron	PluginAivideo/cron			app/api/route/route.php:451	app/api/controller/PluginAivideo.php:25	核对
07	api	GET	/api/plugins/kanjutheme/playlists/explore	PluginKanjutheme/playlistsExplore			app/api/route/route.php:453	app/api/controller/PluginKanjutheme.php:67	核对
07	api	GET	/api/plugins/kanjutheme/playlists/by-code/:code	PluginKanjutheme/playlistsByCode			app/api/route/route.php:454	app/api/controller/PluginKanjutheme.php:167	核对
07	api	GET	/api/plugins/kanjutheme/playlists/favorites	PluginKanjutheme/playlistsFavorites		UserAuth	app/api/route/route.php:455	app/api/controller/PluginKanjutheme.php:145	核对
07	api	GET	/api/plugins/kanjutheme/playlists	PluginKanjutheme/playlistsIndex		UserAuth	app/api/route/route.php:456	app/api/controller/PluginKanjutheme.php:58	核对
07	api	POST	/api/plugins/kanjutheme/playlists	PluginKanjutheme/playlistsStore		UserAuth	app/api/route/route.php:457	app/api/controller/PluginKanjutheme.php:91	核对
07	api	GET	/api/plugins/kanjutheme/playlists/:id	PluginKanjutheme/playlistsShow			app/api/route/route.php:458	app/api/controller/PluginKanjutheme.php:83	核对
07	api	PATCH	/api/plugins/kanjutheme/playlists/:id	PluginKanjutheme/playlistsUpdate		UserAuth	app/api/route/route.php:459	app/api/controller/PluginKanjutheme.php:102	核对
07	api	DELETE	/api/plugins/kanjutheme/playlists/:id	PluginKanjutheme/playlistsDestroy		UserAuth	app/api/route/route.php:460	app/api/controller/PluginKanjutheme.php:116	核对
07	api	POST	/api/plugins/kanjutheme/playlists/:id/items	PluginKanjutheme/playlistsAddItem		UserAuth	app/api/route/route.php:461	app/api/controller/PluginKanjutheme.php:123	核对
07	api	DELETE	/api/plugins/kanjutheme/playlists/:id/items/:vod_id	PluginKanjutheme/playlistsRemoveItem		UserAuth	app/api/route/route.php:462	app/api/controller/PluginKanjutheme.php:131	核对
07	api	POST	/api/plugins/kanjutheme/playlists/:id/share	PluginKanjutheme/playlistsShare		UserAuth	app/api/route/route.php:463	app/api/controller/PluginKanjutheme.php:138	核对
07	api	POST	/api/plugins/kanjutheme/playlists/:id/favorite	PluginKanjutheme/playlistsFavorite		UserAuth	app/api/route/route.php:464	app/api/controller/PluginKanjutheme.php:153	核对
07	api	DELETE	/api/plugins/kanjutheme/playlists/:id/favorite	PluginKanjutheme/playlistsUnfavorite		UserAuth	app/api/route/route.php:465	app/api/controller/PluginKanjutheme.php:160	核对
07	api	GET	/api/plugins/kanjutheme/watch-calendar/summary	PluginKanjutheme/watchCalendarSummary			app/api/route/route.php:466	app/api/controller/PluginKanjutheme.php:174	核对
07	api	GET	/api/plugins/kanjutheme/watch-calendar	PluginKanjutheme/watchCalendarIndex			app/api/route/route.php:467	app/api/controller/PluginKanjutheme.php:182	核对
07	api	GET	/api/plugins/kanjutheme/short-drama/feed	PluginKanjutheme/shortDramaFeed			app/api/route/route.php:468	app/api/controller/PluginKanjutheme.php:189	核对
07	api	GET	/api/plugins/lulutheme/short-drama/feed	PluginLulutheme/shortDramaFeed			app/api/route/route.php:469	app/api/controller/PluginLulutheme.php:28	核对
07	api	GET	/api/plugins/lulutheme/short-drama/like-counts	PluginLulutheme/shortDramaLikeCounts			app/api/route/route.php:470	app/api/controller/PluginLulutheme.php:39	核对
07	api	GET	/api/plugins/kanjutheme/midnight/feed	PluginKanjutheme/midnightFeed			app/api/route/route.php:471	app/api/controller/PluginKanjutheme.php:198	核对
07	api	GET	/api/plugins/kanjutheme/midnight/gen-covers	PluginKanjutheme/midnightGenCovers			app/api/route/route.php:472	app/api/controller/PluginKanjutheme.php:208	核对
07	api	POST	/api/plugins/kanjutheme/midnight/playlists/top/play	PluginKanjutheme/midnightPlaylistsTopPlay		UserAuth	app/api/route/route.php:473	app/api/controller/PluginKanjutheme.php:216	核对
07	api	POST	/api/plugins/kanjutheme/midnight/playlists/random/play	PluginKanjutheme/midnightPlaylistsRandomPlay		UserAuth	app/api/route/route.php:474	app/api/controller/PluginKanjutheme.php:223	核对
07	api	POST	/api/plugins/kanjutheme/midnight/playlists/similar/play	PluginKanjutheme/midnightPlaylistsSimilarPlay		UserAuth	app/api/route/route.php:475	app/api/controller/PluginKanjutheme.php:230	核对
07	api	POST	/api/plugins/kanjutheme/midnight/playlists/smart/play	PluginKanjutheme/midnightPlaylistsSmartPlay		UserAuth	app/api/route/route.php:476	app/api/controller/PluginKanjutheme.php:239	核对
07	api	GET	/api/plugins/kanjutheme/suggest	PluginKanjutheme/suggestIndex			app/api/route/route.php:477	app/api/controller/PluginKanjutheme.php:263	核对
07	api	POST	/api/plugins/kanjutheme/reports/batch	PluginKanjutheme/reportsBatch			app/api/route/route.php:478	app/api/controller/PluginKanjutheme.php:277	核对
07	api	GET	/api/plugins/kanjutheme/announcements/manifest	PluginKanjutheme/announcementsManifest			app/api/route/route.php:479	app/api/controller/PluginKanjutheme.php:290	核对
07	api	POST	/api/plugins/kanjutheme/playback/skip-settings/report	PluginKanjutheme/skipSettingsReport		UserAuth	app/api/route/route.php:480	app/api/controller/PluginKanjutheme.php:295	核对
07	api	GET	/api/plugins/kanjutheme/playback/skip-settings	PluginKanjutheme/skipSettingsShow		UserAuth	app/api/route/route.php:481	app/api/controller/PluginKanjutheme.php:307	核对
07	api	GET	/api/plugins/kanjutheme/preferences	PluginKanjutheme/preferencesIndex			app/api/route/route.php:482	app/api/controller/PluginKanjutheme.php:314	核对
07	api	POST	/api/plugins/kanjutheme/users/me/preferences/labels	PluginKanjutheme/preferencesLabelsStore		UserAuth	app/api/route/route.php:483	app/api/controller/PluginKanjutheme.php:322	核对
07	api	DELETE	/api/plugins/kanjutheme/users/me/preferences/labels/:id	PluginKanjutheme/preferencesLabelsDestroy		UserAuth	app/api/route/route.php:484	app/api/controller/PluginKanjutheme.php:329	核对
07	api	GET	/api/plugins/kanjutheme/collections/today	PluginKanjutheme/collectionsToday			app/api/route/route.php:485	app/api/controller/PluginKanjutheme.php:336	核对
07	api	GET	/api/plugins/kanjutheme/users/me/library/status	PluginKanjutheme/libraryStatus		UserAuth	app/api/route/route.php:486	app/api/controller/PluginKanjutheme.php:344	核对
07	api	POST	/api/plugins/kanjutheme/users/me/library/sync	PluginKanjutheme/librarySync		UserAuth	app/api/route/route.php:487	app/api/controller/PluginKanjutheme.php:357	核对
07	api	POST	/api/mpt/rules/unlock	Mpt/unlockRule		UserAuth	app/api/route/route.php:494	app/api/controller/Mpt.php:32	核对
18	api	GET	/api/coupons	Coupon/index		UserAuth	app/api/route/route.php:501	app/api/controller/Coupon.php:30	核对
18	api	GET	/api/coupons/mine	Coupon/mine		UserAuth	app/api/route/route.php:502	app/api/controller/Coupon.php:44	核对
18	api	POST	/api/coupons/:id/claim	Coupon/claim		UserAuth	app/api/route/route.php:503	app/api/controller/Coupon.php:58	核对
18	api	GET	/api/seckills	Seckill/index		UserAuth	app/api/route/route.php:507	app/api/controller/Seckill.php:30	核对
18	api	POST	/api/seckills/:id/purchase	Seckill/purchase		UserAuth	app/api/route/route.php:508	app/api/controller/Seckill.php:44	核对
09	api	GET	/api/mall/goods	Mall/goods			app/api/route/route.php:512	app/api/controller/Mall.php:38	核对
09	api	POST	/api/mall/orders	Mall/createOrder		UserAuth	app/api/route/route.php:513	app/api/controller/Mall.php:58	核对
09	api	GET	/api/mall/orders	Mall/orders		UserAuth	app/api/route/route.php:514	app/api/controller/Mall.php:77	核对
09	api	GET	/api/mall/orders/:id	Mall/showOrder		UserAuth	app/api/route/route.php:515	app/api/controller/Mall.php:97	核对
09	api	POST	/api/cash/apply	Cash/apply		UserAuth	app/api/route/route.php:519	app/api/controller/Cash.php:33	核对
09	api	GET	/api/cash	Cash/index		UserAuth	app/api/route/route.php:520	app/api/controller/Cash.php:68	核对
09	api	GET	/api/cash/:id	Cash/show		UserAuth	app/api/route/route.php:521	app/api/controller/Cash.php:88	核对
09	api	POST	/api/cash/:id/cancel	Cash/cancel		UserAuth	app/api/route/route.php:523	app/api/controller/Cash.php:99	核对
08	api	GET	/api/oauth/providers	OAuth/providers			app/api/route/route.php:534	app/api/controller/OAuth.php:35	核对
08	api	GET	/api/oauth/:provider/authorize	OAuth/authorize			app/api/route/route.php:535	app/api/controller/OAuth.php:40	核对
08	api	GET	/api/oauth/:provider/callback	OAuth/callback			app/api/route/route.php:536	app/api/controller/OAuth.php:52	核对
08	api	POST	/api/user/oauth-bindings	UserOAuth/create		UserAuth	app/api/route/route.php:537	app/api/controller/UserOAuth.php:35	核对
08	api	GET	/api/user/oauth-bindings	UserOAuth/index		UserAuth	app/api/route/route.php:538	app/api/controller/UserOAuth.php:28	核对
08	api	DELETE	/api/user/oauth-bindings/:id	UserOAuth/delete		UserAuth	app/api/route/route.php:539	app/api/controller/UserOAuth.php:54	核对
05	api	GET	/api/seo/meta	Seo/meta			app/api/route/route.php:545	app/api/controller/Seo.php:44	核对
05	api	GET	/api/robots	Robots/show			app/api/route/route.php:546	app/api/controller/Robots.php:35	核对
12	api	GET	/api/wechat	Wechat/verify			app/api/route/route.php:555	app/api/controller/Wechat.php:64	核对
12	api	POST	/api/wechat	Wechat/receive			app/api/route/route.php:556	app/api/controller/Wechat.php:96	核对
05	web	GET	/	Index/index			app/web/route/route.php:16	app/web/controller/Index.php:102	核对
05	web	GET	/rss	Rss/index			app/web/route/route.php:18	app/web/controller/Rss.php:17	核对
05	web	GET	/rss/:variant	Rss/index			app/web/route/route.php:19	app/web/controller/Rss.php:17	核对
05	web	GET	/rss/:map/:variant	Rss/index			app/web/route/route.php:20	app/web/controller/Rss.php:17	核对
16	web	GET	/healthz	Healthz/index			app/web/route/route.php:27	app/web/controller/Healthz.php:25	核对
06	web	GET	/ad/click	Ad/click			app/web/route/route.php:31	app/web/controller/Ad.php:32	核对
06	web	GET	/td-pkg-asset/:dir/<relpath>	ThemePackAsset/serve			app/web/route/route.php:34	app/web/controller/ThemePackAsset.php:34	核对
05	web	GET	/pwa/manifest.json	Pwa/manifest			app/web/route/route.php:40	app/web/controller/Pwa.php:26	核对
05	web	GET	/pwa/sw.js	Pwa/sw			app/web/route/route.php:41	app/web/controller/Pwa.php:35	核对
05	web	GET	/pwa/offline	Pwa/offline			app/web/route/route.php:42	app/web/controller/Pwa.php:46	核对
08	web	GET	/verify/index	Verify/index			app/web/route/route.php:45	app/web/controller/Verify.php:33	核对
03	web	GET	/type/:en	Type/show			app/web/route/route.php:49	app/web/controller/Type.php:139	核对
03	web	GET	/:lang/type/:en	Type/show			app/web/route/route.php:50	app/web/controller/Type.php:139	核对
02	web	GET	/player/:file	Player/js			app/web/route/route.php:56	app/web/controller/Player.php:27	核对
02	web	GET	/static/player/doudou.js	Player/js			app/web/route/route.php:57	app/web/controller/Player.php:27	核对
02	web	GET	/vod	Vod/index			app/web/route/route.php:63	app/web/controller/Vod.php:111	核对
02	web	GET	/:lang/vod	Vod/index			app/web/route/route.php:64	app/web/controller/Vod.php:111	核对
03	web	GET	/vod/show	ModuleShow/vod			app/web/route/route.php:66	app/web/controller/ModuleShow.php:83	核对
03	web	GET	/:lang/vod/show	ModuleShow/vod			app/web/route/route.php:67	app/web/controller/ModuleShow.php:83	核对
02	web	GET	/vod/:id	Vod/show			app/web/route/route.php:71	app/web/controller/Vod.php:243	核对
02	web	GET	/:lang/vod/:id	Vod/show			app/web/route/route.php:72	app/web/controller/Vod.php:243	核对
05	web	GET	/map	Map/index			app/web/route/route.php:82	app/web/controller/Map.php:46	核对
05	web	GET	/:lang/map	Map/index			app/web/route/route.php:83	app/web/controller/Map.php:46	核对
02	web	GET	/plot	Plot/index			app/web/route/route.php:84	app/web/controller/Plot.php:58	核对
02	web	GET	/:lang/plot	Plot/index			app/web/route/route.php:85	app/web/controller/Plot.php:58	核对
02	web	GET	/plot/search	Plot/search			app/web/route/route.php:86	app/web/controller/Plot.php:80	核对
02	web	GET	/:lang/plot/search	Plot/search			app/web/route/route.php:87	app/web/controller/Plot.php:80	核对
02	web	GET	/plot/:id	Plot/show			app/web/route/route.php:88	app/web/controller/Plot.php:108	核对
02	web	GET	/:lang/plot/:id	Plot/show			app/web/route/route.php:89	app/web/controller/Plot.php:108	核对
02	web	GET	/vod/role/:id	VodRole/show			app/web/route/route.php:90	app/web/controller/VodRole.php:43	核对
02	web	GET	/:lang/vod/role/:id	VodRole/show			app/web/route/route.php:91	app/web/controller/VodRole.php:43	核对
02	web	GET	/vod/copyright/:id	Vod/copyright			app/web/route/route.php:93	app/web/controller/Vod.php:208	核对
02	web	GET	/:lang/vod/copyright/:id	Vod/copyright			app/web/route/route.php:94	app/web/controller/Vod.php:208	核对
02	web	GET	/vod/player/:id/:sid/:nid	Play/player			app/web/route/route.php:96	app/web/controller/Play.php:165	核对
02	web	GET	/:lang/vod/player/:id/:sid/:nid	Play/player			app/web/route/route.php:97	app/web/controller/Play.php:165	核对
02	web	GET	/vod/downer/:id/:sid/:nid	Down/downer			app/web/route/route.php:98	app/web/controller/Down.php:104	核对
02	web	GET	/:lang/vod/downer/:id/:sid/:nid	Down/downer			app/web/route/route.php:99	app/web/controller/Down.php:104	核对
05	web	GET	/vod/rss/:id	ContentRss/show			app/web/route/route.php:103	app/web/controller/ContentRss.php:38	核对
05	web	GET	/art/rss/:id	ContentRss/show			app/web/route/route.php:103	app/web/controller/ContentRss.php:38	核对
05	web	GET	/actor/rss/:id	ContentRss/show			app/web/route/route.php:103	app/web/controller/ContentRss.php:38	核对
05	web	GET	/role/rss/:id	ContentRss/show			app/web/route/route.php:103	app/web/controller/ContentRss.php:38	核对
05	web	GET	/topic/rss/:id	ContentRss/show			app/web/route/route.php:103	app/web/controller/ContentRss.php:38	核对
05	web	GET	/website/rss/:id	ContentRss/show			app/web/route/route.php:103	app/web/controller/ContentRss.php:38	核对
05	web	GET	/plot/rss/:id	ContentRss/show			app/web/route/route.php:103	app/web/controller/ContentRss.php:38	核对
05	web	GET	/:lang/vod/rss/:id	ContentRss/show			app/web/route/route.php:104	app/web/controller/ContentRss.php:38	核对
05	web	GET	/:lang/art/rss/:id	ContentRss/show			app/web/route/route.php:104	app/web/controller/ContentRss.php:38	核对
05	web	GET	/:lang/actor/rss/:id	ContentRss/show			app/web/route/route.php:104	app/web/controller/ContentRss.php:38	核对
05	web	GET	/:lang/role/rss/:id	ContentRss/show			app/web/route/route.php:104	app/web/controller/ContentRss.php:38	核对
05	web	GET	/:lang/topic/rss/:id	ContentRss/show			app/web/route/route.php:104	app/web/controller/ContentRss.php:38	核对
05	web	GET	/:lang/website/rss/:id	ContentRss/show			app/web/route/route.php:104	app/web/controller/ContentRss.php:38	核对
05	web	GET	/:lang/plot/rss/:id	ContentRss/show			app/web/route/route.php:104	app/web/controller/ContentRss.php:38	核对
02	web	GET	/vod/last	Vod/last			app/web/route/route.php:106	app/web/controller/Vod.php:407	核对
02	web	GET	/:lang/vod/last	Vod/last			app/web/route/route.php:107	app/web/controller/Vod.php:407	核对
02	web	GET	/play/:id/:sid/:nid	Play/show			app/web/route/route.php:110	app/web/controller/Play.php:64	核对
02	web	GET	/:lang/play/:id/:sid/:nid	Play/show			app/web/route/route.php:111	app/web/controller/Play.php:64	核对
02	web	GET	/down/:id/:sid/:nid	Down/show			app/web/route/route.php:115	app/web/controller/Down.php:64	核对
02	web	GET	/:lang/down/:id/:sid/:nid	Down/show			app/web/route/route.php:116	app/web/controller/Down.php:64	核对
03	web	GET	/art	Art/index			app/web/route/route.php:121	app/web/controller/Art.php:77	核对
03	web	GET	/:lang/art	Art/index			app/web/route/route.php:122	app/web/controller/Art.php:77	核对
03	web	GET	/art/show	ModuleShow/art			app/web/route/route.php:123	app/web/controller/ModuleShow.php:88	核对
03	web	GET	/:lang/art/show	ModuleShow/art			app/web/route/route.php:124	app/web/controller/ModuleShow.php:88	核对
03	web	GET	/manga	Manga/index			app/web/route/route.php:125	app/web/controller/Manga.php:69	核对
03	web	GET	/:lang/manga	Manga/index			app/web/route/route.php:126	app/web/controller/Manga.php:69	核对
03	web	GET	/manga/show	ModuleShow/manga			app/web/route/route.php:127	app/web/controller/ModuleShow.php:93	核对
03	web	GET	/:lang/manga/show	ModuleShow/manga			app/web/route/route.php:128	app/web/controller/ModuleShow.php:93	核对
03	web	GET	/art/:id	Art/show			app/web/route/route.php:137	app/web/controller/Art.php:161	核对
03	web	GET	/:lang/art/:id	Art/show			app/web/route/route.php:138	app/web/controller/Art.php:161	核对
03	web	GET	/art/:id/:page	Art/page			app/web/route/route.php:140	app/web/controller/Art.php:234	核对
03	web	GET	/:lang/art/:id/:page	Art/page			app/web/route/route.php:141	app/web/controller/Art.php:234	核对
03	web	GET	/manga/:id	Manga/show			app/web/route/route.php:145	app/web/controller/Manga.php:142	核对
03	web	GET	/:lang/manga/:id	Manga/show			app/web/route/route.php:146	app/web/controller/Manga.php:142	核对
03	web	GET	/manga/:id/:sid/:nid	Manga/chapter			app/web/route/route.php:147	app/web/controller/Manga.php:207	核对
03	web	GET	/:lang/manga/:id/:sid/:nid	Manga/chapter			app/web/route/route.php:148	app/web/controller/Manga.php:207	核对
03	web	GET	/actor	Actor/index			app/web/route/route.php:158	app/web/controller/Actor.php:164	核对
03	web	GET	/:lang/actor	Actor/index			app/web/route/route.php:159	app/web/controller/Actor.php:164	核对
03	web	GET	/role	Role/index			app/web/route/route.php:161	app/web/controller/Role.php:119	核对
03	web	GET	/:lang/role	Role/index			app/web/route/route.php:162	app/web/controller/Role.php:119	核对
03	web	GET	/topic	Topic/index			app/web/route/route.php:164	app/web/controller/Topic.php:134	核对
03	web	GET	/:lang/topic	Topic/index			app/web/route/route.php:165	app/web/controller/Topic.php:134	核对
03	web	GET	/website	Website/index			app/web/route/route.php:167	app/web/controller/Website.php:130	核对
03	web	GET	/:lang/website	Website/index			app/web/route/route.php:168	app/web/controller/Website.php:130	核对
13	web	GET	/live	Live/index			app/web/route/route.php:170	app/web/controller/Live.php:150	核对
13	web	GET	/:lang/live	Live/index			app/web/route/route.php:171	app/web/controller/Live.php:150	核对
05	web	GET	/label/rank	Label/rank			app/web/route/route.php:183	app/web/controller/Label.php:36	核对
05	web	GET	/:lang/label/rank	Label/rank			app/web/route/route.php:184	app/web/controller/Label.php:36	核对
05	web	GET	/label/:file	Label/show			app/web/route/route.php:185	app/web/controller/Label.php:41	核对
05	web	GET	/:lang/label/:file	Label/show			app/web/route/route.php:186	app/web/controller/Label.php:41	核对
03	web	GET	/actor/:id	Actor/show			app/web/route/route.php:193	app/web/controller/Actor.php:96	核对
03	web	GET	/:lang/actor/:id	Actor/show			app/web/route/route.php:194	app/web/controller/Actor.php:96	核对
03	web	GET	/role/:id	Role/show			app/web/route/route.php:196	app/web/controller/Role.php:68	核对
03	web	GET	/:lang/role/:id	Role/show			app/web/route/route.php:197	app/web/controller/Role.php:68	核对
03	web	GET	/topic/:id	Topic/show			app/web/route/route.php:199	app/web/controller/Topic.php:79	核对
03	web	GET	/:lang/topic/:id	Topic/show			app/web/route/route.php:200	app/web/controller/Topic.php:79	核对
03	web	GET	/website/:id	Website/show			app/web/route/route.php:202	app/web/controller/Website.php:70	核对
03	web	GET	/:lang/website/:id	Website/show			app/web/route/route.php:203	app/web/controller/Website.php:70	核对
13	web	GET	/live/:id	Live/show			app/web/route/route.php:205	app/web/controller/Live.php:83	核对
13	web	GET	/:lang/live/:id	Live/show			app/web/route/route.php:206	app/web/controller/Live.php:83	核对
04	web	GET	/search/hub	Search/hub			app/web/route/route.php:210	app/web/controller/Search.php:145	核对
04	web	GET	/:lang/search/hub	Search/hub			app/web/route/route.php:211	app/web/controller/Search.php:145	核对
04	web	GET	/search	Search/show			app/web/route/route.php:212	app/web/controller/Search.php:53	核对
04	web	GET	/:lang/search	Search/show			app/web/route/route.php:213	app/web/controller/Search.php:53	核对
08	web	GET	/user/invite-visit	User/inviteVisit			app/web/route/route.php:218	app/web/controller/User.php:35	核对
08	web	GET	/user/visit	User/visit			app/web/route/route.php:220	app/web/controller/User.php:55	核对
08	web	GET	/user/login	UserAuthPage/login			app/web/route/route.php:234	app/web/controller/UserAuthPage.php:52	核对
08	web	GET	/user/ajax_login	UserAuthPage/ajaxLogin			app/web/route/route.php:235	app/web/controller/UserAuthPage.php:81	核对
08	web	GET	/user/reg	UserAuthPage/reg			app/web/route/route.php:236	app/web/controller/UserAuthPage.php:93	核对
08	web	GET	/user/logout	UserAuthPage/logout			app/web/route/route.php:237	app/web/controller/UserAuthPage.php:170	核对
08	web	GET	/user/findpass	UserAuthPage/findpass			app/web/route/route.php:238	app/web/controller/UserAuthPage.php:144	核对
08	web	GET	/user/findpass-msg	UserAuthPage/findpassMsg			app/web/route/route.php:239	app/web/controller/UserAuthPage.php:154	核对
08	web	GET	/user	UserInfo/index			app/web/route/route.php:245	app/web/controller/UserInfo.php:39	核对
08	web	GET	/user/index	UserInfo/index			app/web/route/route.php:246	app/web/controller/UserInfo.php:39	核对
08	web	GET	/user/info	UserInfo/info			app/web/route/route.php:247	app/web/controller/UserInfo.php:54	核对
08	web	GET	/user/favs	UserRecords/favs			app/web/route/route.php:249	app/web/controller/UserRecords.php:47	核对
08	web	GET	/user/plays	UserRecords/plays			app/web/route/route.php:250	app/web/controller/UserRecords.php:53	核对
08	web	GET	/user/downs	UserRecords/downs			app/web/route/route.php:251	app/web/controller/UserRecords.php:59	核对
08	web	GET	/user/plog	UserCenterPages/plog			app/web/route/route.php:254	app/web/controller/UserCenterPages.php:45	核对
08	web	GET	/user/ulog	UserCenterPages/ulog			app/web/route/route.php:255	app/web/controller/UserCenterPages.php:76	核对
08	web	ANY	/user/ulog_del	UserCenterPages/ulogDel			app/web/route/route.php:258	app/web/controller/UserCenterPages.php:104	核对
08	web	ANY	/index.php/user/ulog_del	UserCenterPages/ulogDel			app/web/route/route.php:259	app/web/controller/UserCenterPages.php:104	排除旧入口
08	web	GET	/user/portrait	UserCenterPages/portrait			app/web/route/route.php:260	app/web/controller/UserCenterPages.php:115	核对
18	web	GET	/user/checkin	UserCheckin/checkin			app/web/route/route.php:262	app/web/controller/UserCheckin.php:33	核对
12	web	GET	/user/notify	UserNotify/notify			app/web/route/route.php:263	app/web/controller/UserNotify.php:36	核对
11	web	GET	/user/dynamics	UserDynamics/dynamics			app/web/route/route.php:264	app/web/controller/UserDynamics.php:32	核对
08	web	GET	/user/popedom	UserGroupPage/popedom			app/web/route/route.php:266	app/web/controller/UserGroupPage.php:55	核对
08	web	GET	/user/benefits	UserGroupPage/benefits			app/web/route/route.php:267	app/web/controller/UserGroupPage.php:86	核对
08	web	GET	/user/upgrade	UserGroupPage/upgrade			app/web/route/route.php:268	app/web/controller/UserGroupPage.php:113	核对
09	web	GET	/user/mall	UserMall/mall			app/web/route/route.php:271	app/web/controller/UserMall.php:48	核对
09	web	GET	/user/mall-orders	UserMall/mallOrders			app/web/route/route.php:272	app/web/controller/UserMall.php:63	核对
09	web	GET	/user/ajax_mall_goods	UserMall/ajaxMallGoods			app/web/route/route.php:274	app/web/controller/UserMall.php:83	核对
09	web	GET	/index.php/user/ajax_mall_goods	UserMall/ajaxMallGoods			app/web/route/route.php:275	app/web/controller/UserMall.php:83	排除旧入口
09	web	GET	/user/ajax_mall_orders	UserMall/ajaxMallOrders			app/web/route/route.php:276	app/web/controller/UserMall.php:93	核对
09	web	GET	/index.php/user/ajax_mall_orders	UserMall/ajaxMallOrders			app/web/route/route.php:277	app/web/controller/UserMall.php:93	排除旧入口
08	web	ANY	/user/ajax_info	UserInfo/ajaxInfo			app/web/route/route.php:280	app/web/controller/UserInfo.php:60	核对
08	web	ANY	/index.php/user/ajax_info	UserInfo/ajaxInfo			app/web/route/route.php:281	app/web/controller/UserInfo.php:60	排除旧入口
08	web	ANY	/user/ajax_upgrade	UserGroupPage/ajaxUpgrade			app/web/route/route.php:282	app/web/controller/UserGroupPage.php:126	核对
08	web	ANY	/index.php/user/ajax_upgrade	UserGroupPage/ajaxUpgrade			app/web/route/route.php:283	app/web/controller/UserGroupPage.php:126	排除旧入口
08	web	ANY	/user/ajax_ulog	UserLegacyAjax/ajaxUlog			app/web/route/route.php:284	app/web/controller/UserLegacyAjax.php:32	核对
08	web	ANY	/index.php/user/ajax_ulog	UserLegacyAjax/ajaxUlog			app/web/route/route.php:285	app/web/controller/UserLegacyAjax.php:32	排除旧入口
08	web	ANY	/user/ajax_buy_popedom	UserLegacyAjax/ajaxBuyPopedom			app/web/route/route.php:286	app/web/controller/UserLegacyAjax.php:48	核对
08	web	ANY	/index.php/user/ajax_buy_popedom	UserLegacyAjax/ajaxBuyPopedom			app/web/route/route.php:287	app/web/controller/UserLegacyAjax.php:48	排除旧入口
08	web	GET	/user/oauth	UserOAuthPage/oauth			app/web/route/route.php:291	app/web/controller/UserOAuthPage.php:31	核对
08	web	GET	/index.php/user/oauth	UserOAuthPage/oauth			app/web/route/route.php:292	app/web/controller/UserOAuthPage.php:31	排除旧入口
08	web	GET	/user/logincallback/type/:type	UserOAuthPage/loginCallback			app/web/route/route.php:293	app/web/controller/UserOAuthPage.php:45	核对
08	web	GET	/index.php/user/logincallback/type/:type	UserOAuthPage/loginCallback			app/web/route/route.php:294	app/web/controller/UserOAuthPage.php:45	排除旧入口
08	web	GET	/user/logincallback	UserOAuthPage/loginCallback			app/web/route/route.php:295	app/web/controller/UserOAuthPage.php:45	核对
08	web	GET	/index.php/user/logincallback	UserOAuthPage/loginCallback			app/web/route/route.php:296	app/web/controller/UserOAuthPage.php:45	排除旧入口
09	web	GET	/user/orders	UserTrade/orders			app/web/route/route.php:298	app/web/controller/UserTrade.php:45	核对
09	web	GET	/user/order-info	UserTrade/orderInfo			app/web/route/route.php:299	app/web/controller/UserTrade.php:62	核对
09	web	GET	/user/order_info	UserTrade/orderInfoById			app/web/route/route.php:301	app/web/controller/UserTrade.php:90	核对
09	web	GET	/user/cash	UserTrade/cash			app/web/route/route.php:302	app/web/controller/UserTrade.php:106	核对
09	web	GET	/user/buy	UserPayPages/buy			app/web/route/route.php:305	app/web/controller/UserPayPages.php:38	核对
09	web	POST	/user/buy	UserPayPages/buySubmit			app/web/route/route.php:306	app/web/controller/UserPayPages.php:48	核对
09	web	GET	/user/pay	UserPayPages/pay			app/web/route/route.php:307	app/web/controller/UserPayPages.php:62	核对
09	web	POST	/user/gopay	UserPayPages/gopay			app/web/route/route.php:308	app/web/controller/UserPayPages.php:82	核对
09	web	GET	/user/cards	UserCards/cards			app/web/route/route.php:310	app/web/controller/UserCards.php:36	核对
11	web	GET	/user/comment	UserSocialPage/comment			app/web/route/route.php:312	app/web/controller/UserSocialPage.php:40	核对
11	web	GET	/user/gbook	UserSocialPage/gbook			app/web/route/route.php:313	app/web/controller/UserSocialPage.php:56	核对
08	web	GET	/user/invite	UserInvitePage/invite			app/web/route/route.php:315	app/web/controller/UserInvitePage.php:38	核对
08	web	GET	/user/reward	UserInvitePage/reward			app/web/route/route.php:316	app/web/controller/UserInvitePage.php:58	核对
08	web	GET	/user/bind	UserBindPage/bind			app/web/route/route.php:318	app/web/controller/UserBindPage.php:28	核对
08	web	GET	/user/unbind	UserBindPage/unbind			app/web/route/route.php:319	app/web/controller/UserBindPage.php:51	核对
08	web	POST	/user/login	UserLegacyPost/handle			app/web/route/route.php:325	app/web/controller/UserLegacyPost.php:31	核对
08	web	POST	/user/reg	UserLegacyPost/handle			app/web/route/route.php:327	app/web/controller/UserLegacyPost.php:31	核对
08	web	POST	/user/reg_msg	UserLegacyPost/handle			app/web/route/route.php:327	app/web/controller/UserLegacyPost.php:31	核对
08	web	POST	/user/findpass	UserLegacyPost/handle			app/web/route/route.php:327	app/web/controller/UserLegacyPost.php:31	核对
08	web	POST	/user/findpass_msg	UserLegacyPost/handle			app/web/route/route.php:327	app/web/controller/UserLegacyPost.php:31	核对
08	web	POST	/user/findpass_reset	UserLegacyPost/handle			app/web/route/route.php:327	app/web/controller/UserLegacyPost.php:31	核对
08	web	POST	/user/info	UserLegacyPost/handle			app/web/route/route.php:327	app/web/controller/UserLegacyPost.php:31	核对
08	web	POST	/user/bind	UserLegacyPost/handle			app/web/route/route.php:327	app/web/controller/UserLegacyPost.php:31	核对
08	web	POST	/user/bindmsg	UserLegacyPost/handle			app/web/route/route.php:327	app/web/controller/UserLegacyPost.php:31	核对
08	web	POST	/user/unbind	UserLegacyPost/handle			app/web/route/route.php:327	app/web/controller/UserLegacyPost.php:31	核对
08	web	POST	/user/portrait	UserLegacyPost/handle			app/web/route/route.php:327	app/web/controller/UserLegacyPost.php:31	核对
08	web	POST	/user/upgrade	UserLegacyPost/handle			app/web/route/route.php:327	app/web/controller/UserLegacyPost.php:31	核对
08	web	POST	/user/cash	UserLegacyPost/handle			app/web/route/route.php:327	app/web/controller/UserLegacyPost.php:31	核对
08	web	POST	/index.php/user/reg	UserLegacyPost/handle			app/web/route/route.php:328	app/web/controller/UserLegacyPost.php:31	排除旧入口
08	web	POST	/index.php/user/reg_msg	UserLegacyPost/handle			app/web/route/route.php:328	app/web/controller/UserLegacyPost.php:31	排除旧入口
08	web	POST	/index.php/user/findpass	UserLegacyPost/handle			app/web/route/route.php:328	app/web/controller/UserLegacyPost.php:31	排除旧入口
08	web	POST	/index.php/user/findpass_msg	UserLegacyPost/handle			app/web/route/route.php:328	app/web/controller/UserLegacyPost.php:31	排除旧入口
08	web	POST	/index.php/user/findpass_reset	UserLegacyPost/handle			app/web/route/route.php:328	app/web/controller/UserLegacyPost.php:31	排除旧入口
08	web	POST	/index.php/user/info	UserLegacyPost/handle			app/web/route/route.php:328	app/web/controller/UserLegacyPost.php:31	排除旧入口
08	web	POST	/index.php/user/bind	UserLegacyPost/handle			app/web/route/route.php:328	app/web/controller/UserLegacyPost.php:31	排除旧入口
08	web	POST	/index.php/user/bindmsg	UserLegacyPost/handle			app/web/route/route.php:328	app/web/controller/UserLegacyPost.php:31	排除旧入口
08	web	POST	/index.php/user/unbind	UserLegacyPost/handle			app/web/route/route.php:328	app/web/controller/UserLegacyPost.php:31	排除旧入口
08	web	POST	/index.php/user/portrait	UserLegacyPost/handle			app/web/route/route.php:328	app/web/controller/UserLegacyPost.php:31	排除旧入口
08	web	POST	/index.php/user/upgrade	UserLegacyPost/handle			app/web/route/route.php:328	app/web/controller/UserLegacyPost.php:31	排除旧入口
08	web	POST	/index.php/user/cash	UserLegacyPost/handle			app/web/route/route.php:328	app/web/controller/UserLegacyPost.php:31	排除旧入口
08	web	ANY	/user/regcheck	UserLegacyPost/handle			app/web/route/route.php:331	app/web/controller/UserLegacyPost.php:31	核对
08	web	ANY	/user/cash_del	UserLegacyPost/handle			app/web/route/route.php:331	app/web/controller/UserLegacyPost.php:31	核对
08	web	ANY	/user/plog_del	UserLegacyPost/handle			app/web/route/route.php:331	app/web/controller/UserLegacyPost.php:31	核对
08	web	ANY	/user/ajax_mall_exchange	UserLegacyPost/handle			app/web/route/route.php:331	app/web/controller/UserLegacyPost.php:31	核对
08	web	ANY	/index.php/user/regcheck	UserLegacyPost/handle			app/web/route/route.php:332	app/web/controller/UserLegacyPost.php:31	排除旧入口
08	web	ANY	/index.php/user/cash_del	UserLegacyPost/handle			app/web/route/route.php:332	app/web/controller/UserLegacyPost.php:31	排除旧入口
08	web	ANY	/index.php/user/plog_del	UserLegacyPost/handle			app/web/route/route.php:332	app/web/controller/UserLegacyPost.php:31	排除旧入口
08	web	ANY	/index.php/user/ajax_mall_exchange	UserLegacyPost/handle			app/web/route/route.php:332	app/web/controller/UserLegacyPost.php:31	排除旧入口
11	web	GET	/gbook	Gbook/index			app/web/route/route.php:351	app/web/controller/Gbook.php:68	核对
11	web	GET	/:lang/gbook	Gbook/index			app/web/route/route.php:352	app/web/controller/Gbook.php:68	核对
11	web	GET	/comment	CommentPage/index			app/web/route/route.php:356	app/web/controller/CommentPage.php:37	核对
11	web	GET	/:lang/comment	CommentPage/index			app/web/route/route.php:357	app/web/controller/CommentPage.php:37	核对
14	web	GET	/ai-chat	AiChat/show			app/web/route/route.php:360	app/web/controller/AiChat.php:43	核对
14	web	GET	/:lang/ai-chat	AiChat/show			app/web/route/route.php:361	app/web/controller/AiChat.php:43	核对
14	web	GET	/ai-chat/:id	AiChat/thread			app/web/route/route.php:364	app/web/controller/AiChat.php:94	核对
14	web	GET	/:lang/ai-chat/:id	AiChat/thread			app/web/route/route.php:365	app/web/controller/AiChat.php:94	核对
05	web	GET	/site-publish/enter	Index/enter			app/web/route/route.php:373	app/web/controller/Index.php:236	核对
05	web	GET	/lang/switch	Index/switchLang			app/web/route/route.php:374	app/web/controller/Index.php:243	核对
05	web	GET	/site-publish/group/:id	Index/publishGroup			app/web/route/route.php:375	app/web/controller/Index.php:288	核对
05	web	GET	/:lang	Index/index			app/web/route/route.php:433	app/web/controller/Index.php:102	核对
17	openapi	GET	/openapi/v1/ping	Ping/index		OpenApiAuthMiddleware,OpenApiQuotaMiddleware	app/openapi/route/route.php:30	app/openapi/controller/Ping.php:21	核对
17	openapi	GET	/openapi/v1/spec	Spec/index			app/openapi/route/route.php:35	app/openapi/controller/Spec.php:31	核对
17	openapi	GET	/openapi/v1/content/:type	Content/index		OpenApiAuthMiddleware,OpenApiQuotaMiddleware	app/openapi/route/route.php:41	app/openapi/controller/Content.php:61	核对
17	openapi	GET	/openapi/v1/content/:type/:id	Content/show		OpenApiAuthMiddleware,OpenApiQuotaMiddleware	app/openapi/route/route.php:44	app/openapi/controller/Content.php:74	核对
17	openapi	GET	/openapi/v1/provide/:type	Provide/show		OpenApiAuthMiddleware,OpenApiQuotaMiddleware	app/openapi/route/route.php:52	app/openapi/controller/Provide.php:36	核对
17	openapi	POST	/openapi/v1/ingest/:type	Ingest/create		OpenApiAuthMiddleware,OpenApiQuotaMiddleware	app/openapi/route/route.php:55	app/openapi/controller/Ingest.php:33	核对
07	kanjutheme	GET	/short-drama	ShortDrama/index		按插件与主题	plugin/kanjutheme/KanjuThemePlugin.php:173	插件控制器	核对
07	kanjutheme	GET	/short-drama/:id	ShortDrama/show		按插件与主题	plugin/kanjutheme/KanjuThemePlugin.php:174	插件控制器	核对
07	kanjutheme	GET	/playlists/explore	Playlist/explore		按插件与主题	plugin/kanjutheme/KanjuThemePlugin.php:177	插件控制器	核对
07	kanjutheme	GET	/playlists/share-code	Playlist/shareCode		按插件与主题	plugin/kanjutheme/KanjuThemePlugin.php:178	插件控制器	核对
07	kanjutheme	GET	/playlists	Playlist/mine		按插件与主题	plugin/kanjutheme/KanjuThemePlugin.php:179	插件控制器	核对
07	kanjutheme	GET	/playlists/:id	Playlist/show		按插件与主题	plugin/kanjutheme/KanjuThemePlugin.php:180	插件控制器	核对
07	kanjutheme	GET	/updates	Calendar/index		按插件与主题	plugin/kanjutheme/KanjuThemePlugin.php:183	插件控制器	核对
07	kanjutheme	GET	/midnight-theater/catalog	Midnight/catalog		按插件与主题	plugin/kanjutheme/KanjuThemePlugin.php:186	插件控制器	核对
07	kanjutheme	GET	/midnight-theater	Midnight/index		按插件与主题	plugin/kanjutheme/KanjuThemePlugin.php:187	插件控制器	核对
07	kanjutheme	GET	/download	Entry/download		按插件与主题	plugin/kanjutheme/KanjuThemePlugin.php:190	插件控制器	核对
07	kanjutheme	GET	/s	Entry/home		按插件与主题	plugin/kanjutheme/KanjuThemePlugin.php:193	插件控制器	核对
07	kanjutheme	GET	/collections/today	AiSearch/today		按插件与主题	plugin/kanjutheme/KanjuThemePlugin.php:196	插件控制器	核对
07	kanjutheme	GET	/ai-search	AiSearch/index		按插件与主题	plugin/kanjutheme/KanjuThemePlugin.php:200	插件控制器	核对
07	lulutheme	GET	/ai/create/:id	Ai/create		按插件与主题	plugin/lulutheme/LuluThemePlugin.php:113	插件控制器	核对
07	lulutheme	GET	/ai/cases/:id	Ai/cases		按插件与主题	plugin/lulutheme/LuluThemePlugin.php:114	插件控制器	核对
07	lulutheme	GET	/ai	Ai/index		按插件与主题	plugin/lulutheme/LuluThemePlugin.php:115	插件控制器	核对
07	lulutheme	GET	/recommended	Recommended/index		按插件与主题	plugin/lulutheme/LuluThemePlugin.php:118	插件控制器	核对
07	lulutheme	GET	/series	Series/index		按插件与主题	plugin/lulutheme/LuluThemePlugin.php:121	插件控制器	核对
07	lulutheme	GET	/series/:id	Series/show		按插件与主题	plugin/lulutheme/LuluThemePlugin.php:122	插件控制器	核对
`

// DefaultEntries returns the complete 1089-route inventory, parsed from the
// embedded transcription. It returns an error only on a malformed transcription
// (which the parser test would already have caught).
func DefaultEntries() ([]Entry, error) {
	return ParseRoutesTSV(strings.NewReader(routesTSV))
}
