// Package pagebuilder implements the D06 builder slice that themedesign's
// SaveStep `page` / `preset` / `preset_reset` / `homepage` branches consume:
// the Page Builder page-tree seed, the page/block sanitizers and the theme
// preset application. It mirrors v11
// app/common/service/pagebuilder/{PageScaffolder,PageBuilderHomepageSanitizer,
// PageBuilderBlockSanitizer,PageBuilderPropsSanitizer,PageBuilderFooterNormalizer,
// PageBuilderAuthModalConfig,PageRegistry}.php and
// app/common/util/ThemePreset.php.
//
// Scope of this slice:
//   - the route registry (route -> page_type/module/action and the route
//     classifiers: auth page, immersive, channelless module home, editable);
//   - the theme preset catalog (preset-clean / preset-sidebar / preset-np2),
//     their scaffold flags / swatch / shell mode / default colour scheme, and
//     the embedded homepage seed per preset (falling back to the default);
//   - the component-id whitelist plus the component.json props schema, and the
//     block/props sanitizer that drops unknown components, regenerates invalid
//     ids, escapes label text and coerces props to their declared types —
//     always building fresh maps so an illegal payload never pollutes the
//     draft it was merged against;
//   - the page sanitizer (sanitizeHomepageStep / sanitizePageStep /
//     sanitizePbPage) including the banner1 relocation, the channel/hero ad
//     relocation and the content-block merge semantics used by autosave;
//   - the page scaffolder (buildEditablePagesConfig / defaultPageForRoute),
//     including the embedded single-page route seeds under
//     presets/_shared/<route>.json (v11 ThemePreset::readRouteSeed / routeSeedFile);
//   - the preset-application helpers (mergePbDraftAttributes /
//     applyHomepageSeed / bootstrapPbPagesConfig) and the auth-modal config;
//   - the preset applier (v11 PageBuilderPresetApplier): shell CSS overlay
//     (MergeShellCssContent), the shared starter kit + np2 starter overlay
//     rebase (RebaseChanges / RebasePackageToSkeleton) with stale-file
//     deletion, and the fixed player template backfill
//     (MissingFixedPlayerTemplates), all writing through an injected
//     PackageWriter seam;
//   - the channel_strip runtime entry (PB01, render.go / icons.go): the
//     page-tree -> typed-props -> HTML bridge that renders a JSON-shaped
//     channel_strip block through the reused channelstrip component package
//     (RenderChannelStrip / RenderChannelStripPage / ChannelStripProps) and
//     wires the nine channel_strip icon slices into one ordered catalog
//     (ChannelStripIcons / RenderChannelStripIcon);
//   - the notify_bell runtime entry (PB02, notify_bell.go): the login-gated
//     chrome-widget renderer (RenderNotifyBell / RenderNotifyBellIcon) that
//     reuses the notifybelltemplate / iconbellinline packages; notify_bell is
//     not a palette block and never lives in a page-tree region, so it is
//     rendered from a resolved runtime context, not from a JSON block;
//   - the site_footer runtime entry (PB03, site_footer.go): the page-tree ->
//     typed-props -> HTML bridge for the footer region block
//     (RenderSiteFooter / RenderSiteFooterPage / SiteFooterProps), reusing the
//     sitefooter component package;
//   - the bottom_nav runtime entry (PB04, bottom_nav.go): the page-tree ->
//     typed-props -> HTML bridge for the footer region block
//     (RenderBottomNav / RenderBottomNavPage / BottomNavProps), reusing the
//     bottomnav component package;
//   - the site_nav runtime entry (PB05, site_nav.go): the page-tree ->
//     typed-props -> Resolved bridge for the site_header region block
//     (SiteNavProps / ResolveSiteNav / RenderSiteNav), reusing the sitenav
//     resolver; the actual header markup is delegated to the site_header_bar
//     fragment seam (not owned here);
//   - the header_decor runtime entry (PB06, header_decor.go): the page-tree ->
//     typed-props -> HTML bridge for the hero region block
//     (HeaderDecorProps / ResolveHeaderDecor / RenderHeaderDecor), reusing the
//     headerdecor component;
//   - the app_top_chrome runtime entry (PB07, app_top_chrome.go): the
//     page-tree -> typed-props -> HTML bridge for the np2 site_header block
//     (AppTopChromeProps / ResolveAppTopChrome / RenderAppTopChrome), reusing
//     the apptopchrome component;
//   - the theme_ads runtime entry (PB08, theme_ads.go): the page-tree ->
//     typed-props -> HTML bridge for the multi-region theme_ads slot
//     dispatcher block (ThemeAdsProps / ResolveThemeAds / RenderThemeAds /
//     FindThemeAdsBlock), reusing the themeads component;
//   - the auth_modals runtime entry (PB09, auth_modals.go): the auth-modal
//     config-map -> typed Config -> HTML bridge (AuthModalsConfig /
//     RenderAuthModals), reusing the authmodals component; auth_modals has no
//     designer props and is configured via the __auth_modal__ virtual route;
//   - the ads_grid runtime entry (PB10, ads_grid.go): the page-tree ->
//     typed-props -> HTML bridge for the content-region ads_grid block
//     (AdsGridProps / RenderAdsGrid / RenderAdsGridPage), reusing the adsgrid
//     component;
//   - the friend_links runtime entry (PB11, friend_links.go): the page-tree ->
//     typed-props -> HTML bridge for the palette friend_links block
//     (FriendLinksProps / RenderFriendLinks / RenderFriendLinksPage), reusing
//     the friendlinks component;
//   - the grid runtime entry (PB12, grid.go): the page-tree -> typed-props ->
//     HTML bridge for the layout grid block (GridProps / GridChildren /
//     RenderGrid / RenderGridPage), reusing the grid component;
//   - the section runtime entry (PB13, section.go): the page-tree ->
//     typed-props -> HTML bridge for the layout section block (SectionProps /
//     SectionBody / RenderSection / RenderSectionPage), reusing the section
//     component;
//   - the carousel-compact runtime entry (PB14, carousel_compact.go): the
//     page-tree -> typed-props -> HTML bridge for the palette carousel block
//     (CarouselCompactProps / RenderCarouselCompact /
//     RenderCarouselCompactPage), reusing the carouselcompact component;
//   - the carousel-fullbleed runtime entry (PB15, carousel_fullbleed.go): the
//     page-tree -> typed-props -> HTML bridge for the palette carousel block
//     (CarouselFullbleedProps / RenderCarouselFullbleed /
//     RenderCarouselFullbleedPage), reusing the carouselfullbleed component;
//   - the vod_carousel runtime entry (PB16, vod_carousel.go): the page-tree ->
//     typed-props -> HTML bridge for the palette carousel block
//     (VodCarouselProps / RenderVodCarousel / RenderVodCarouselPage), reusing
//     the vodcarousel component;
//   - the novel_home_banner runtime entry (PB17, novel_home_banner.go): the
//     page-tree -> typed-props -> HTML bridge for the compiler-injected
//     novel banner block (NovelHomeBannerProps / RenderNovelHomeBanner /
//     RenderNovelHomeBannerPage), reusing the novelhomebanner component;
//   - the manga_home_spotlight runtime entry (PB18, manga_home_spotlight.go):
//     the page-tree -> typed-props -> HTML bridge for the scaffold-placed
//     manga spotlight block (MangaHomeSpotlightProps / RenderMangaHomeSpotlight
//     / RenderMangaHomeSpotlightPage), reusing the mangahomespotlight
//     component;
//   - the columns runtime entry (PB19, columns.go): the page-tree ->
//     typed-props -> HTML bridge for the layout columns block (ColumnsProps /
//     ColumnsSlots / RenderColumns / RenderColumnsPage), reusing the columns
//     component;
//   - the filmstrip_layout runtime entry (PB20, filmstrip_layout.go): the
//     page-tree -> typed-props -> HTML bridge for the surround layout block
//     (FilmstripLayoutProps / FilmstripLayoutChildren / RenderFilmstripLayout
//     / RenderFilmstripLayoutPage), reusing the filmstiplayout component;
//   - the page_hero runtime entry (PB21, page_hero.go): the page-tree ->
//     typed-props -> HTML bridge for the heading block (PageHeroProps /
//     RenderPageHero / RenderPageHeroPage), reusing the pagehero component;
//   - the sec_heading runtime entry (PB22, sec_heading.go): the page-tree ->
//     typed-props -> HTML bridge for the section heading block (SecHeadingProps
//     / RenderSecHeading / RenderSecHeadingPage), reusing the secheading
//     component;
//   - the spacer runtime entry (PB23, spacer.go): the page-tree -> typed-props
//     -> HTML bridge for the spacer block (SpacerProps / RenderSpacer /
//     RenderSpacerPage), reusing the spacer component;
//   - the content_feed runtime entry (PB24, content_feed.go): the page-tree ->
//     typed-props -> HTML bridge for the list dispatcher block
//     (ContentFeedProps / RenderContentFeed / RenderContentFeedPage), reusing
//     the contentfeed component (new template package, since only the icon
//     package existed before);
//   - the member_nav runtime entry (PB25, member_nav.go): the page-tree ->
//     typed-props -> HTML bridge for the member-shell nav widget
//     (MemberNavProps / RenderMemberNav), reusing the membernav component;
//   - the manga_mosaic_hero runtime entry (PB26, manga_mosaic_hero.go): the
//     page-tree -> typed-props -> HTML bridge for the scaffold-placed mosaic
//     hero block (MangaMosaicHeroProps / RenderMangaMosaicHero /
//     RenderMangaMosaicHeroPage), reusing the mangamosaichero component;
//   - the actor_detail runtime entry (PB27, actor_detail.go): the page-tree ->
//     typed-props -> HTML bridge for the actor detail block (ActorDetailProps
//     / RenderActorDetail / RenderActorDetailPage), reusing the actordetail
//     component;
//   - the art_detail runtime entry (PB28, art_detail.go): the page-tree ->
//     typed-props -> HTML bridge for the article detail block (ArtDetailProps
//     / RenderArtDetail / RenderArtDetailPage), reusing the artdetailtemplate
//     component;
//   - the art_detail_novel runtime entry (PB29, art_detail_novel.go): the
//     page-tree -> typed-props -> HTML bridge for the novel detail block
//     (ArtDetailNovelProps / RenderArtDetailNovel /
//     RenderArtDetailNovelPage), reusing the artdetailnoveltemplate component;
//   - the cinema_detail_stage runtime entry (PB30, cinema_detail_stage.go): the
//     page-tree -> HTML bridge for the vod detail hero block
//     (RenderCinemaDetailStage / RenderCinemaDetailStagePage), reusing the
//     cinemadetailstage component (no designer props);
//   - the manga_detail runtime entry (PB31, manga_detail.go): the page-tree ->
//     typed-props -> HTML bridge for the manga detail block (MangaDetailProps
//     / RenderMangaDetail / RenderMangaDetailPage), reusing the mangadetail
//     component;
//   - the media_intro_panel runtime entry (PB32, media_intro_panel.go): the
//     page-tree -> typed-props -> HTML bridge for the intro panel block
//     (MediaIntroPanelProps / RenderMediaIntroPanel /
//     RenderMediaIntroPanelPage), reusing the mediaintropanel component;
//   - the media_related_panel runtime entry (PB33, media_related_panel.go): the
//     page-tree -> typed-props -> HTML bridge for the related panel block
//     (MediaRelatedPanelProps / RenderMediaRelatedPanel /
//     RenderMediaRelatedPanelPage), reusing the mediarelatedpanel component;
//   - the plot_detail runtime entry (PB34, plot_detail.go): the page-tree ->
//     HTML bridge for the plot reader block (RenderPlotDetail /
//     RenderPlotDetailPage), reusing the plotdetail component (no designer
//     props);
//   - the role_detail runtime entry (PB35, role_detail.go): the page-tree ->
//     typed-props -> HTML bridge for the role detail block (RoleDetailProps /
//     RenderRoleDetail / RenderRoleDetailPage), reusing the roledetail
//     component;
//   - the topic_detail runtime entry (PB36, topic_detail.go): the page-tree ->
//     typed-props -> HTML bridge for the topic detail block (TopicDetailProps
//     / RenderTopicDetail / RenderTopicDetailPage), reusing the topicdetail
//     component;
//   - the vod_detail runtime entry (PB37, vod_detail.go): the page-tree ->
//     typed-props -> HTML bridge for the vod detail block (VodDetailProps /
//     RenderVodDetail / RenderVodDetailPage), reusing the voddetail component;
//   - the vod_down runtime entry (PB38, vod_down.go): the page-tree ->
//     typed-props -> HTML bridge for the download panel block (VodDownProps /
//     RenderVodDown / RenderVodDownPage), reusing the voddown component;
//   - the website_detail runtime entry (PB39, website_detail.go): the page-tree
//     -> typed-props -> HTML bridge for the website detail block
//     (WebsiteDetailProps / RenderWebsiteDetail / RenderWebsiteDetailPage),
//     reusing the websitedetail component;
//   - the actor_list runtime entry (PB40, actor_list.go): the page-tree ->
//     typed-props -> HTML bridge for the actor list block (ActorListProps /
//     RenderActorList / RenderActorListPage), reusing the actorlist component;
//   - the art_list runtime entry (PB41, art_list.go): the page-tree ->
//     typed-props -> HTML bridge for the article list block (ArtListProps /
//     RenderArtList / RenderArtListPage), reusing the artlist component (new
//     template package, since only the actor_list package existed before);
//   - the breadcrumb runtime entry (PB42, breadcrumb.go): the page-tree ->
//     typed-props -> HTML bridge for the nav block (BreadcrumbProps /
//     RenderBreadcrumb / RenderBreadcrumbPage), reusing the breadcrumb
//     component (new template package);
//   - the comment_feed runtime entry (PB43, comment_feed.go): the page-tree ->
//     typed-props -> HTML bridge for the comment list block (CommentFeedProps
//     / RenderCommentFeed / RenderCommentFeedPage), reusing the commentfeed
//     component (new template package);
//   - the empty_state runtime entry (PB44, empty_state.go): the page-tree ->
//     typed-props -> HTML bridge for the empty-state block (EmptyStateProps /
//     RenderEmptyState / RenderEmptyStatePage), reusing the emptystate
//     component;
//   - the filter_chips runtime entry (PB45, filter_chips.go): the page-tree ->
//     typed-props -> HTML bridge for the sub-category chips strip
//     (FilterChipsProps / RenderFilterChips / RenderFilterChipsPage), reusing
//     the filterchips component (new template package);
//   - the filter_panel runtime entry (PB46, filter_panel.go): the page-tree ->
//     typed-props -> HTML bridge for the unified list/detail filter
//     (FilterPanelProps / RenderFilterPanel / RenderFilterPanelPage), reusing
//     the filterpanel component (new template package);
//   - the gbook_form runtime entry (PB47, gbook_form.go): the page-tree ->
//     typed-props -> HTML bridge for the guestbook compose form
//     (GbookFormProps / RenderGbookForm / RenderGbookFormPage), reusing the
//     gbookform component (new template package);
//   - the gbook_list runtime entry (PB48, gbook_list.go): the page-tree ->
//     typed-props -> HTML bridge for the guestbook message list
//     (GbookListProps / RenderGbookList / RenderGbookListPage), reusing the
//     gbooklist component (new template package);
//   - the live_list runtime entry (PB49, live_list.go): the page-tree ->
//     typed-props -> HTML bridge for the live-stream grid (LiveListProps /
//     RenderLiveList / RenderLiveListPage), reusing the livelist component
//     (new template package);
//   - the manga_genre_nav runtime entry (PB50, manga_genre_nav.go): the
//     page-tree -> typed-props -> HTML bridge for the manga genre capsule strip
//     (MangaGenreNavProps / RenderMangaGenreNav / RenderMangaGenreNavPage),
//     reusing the mangagenrenav component (new template package);
//   - the manga_home_row runtime entry (PB51, manga_home_row.go): the
//     page-tree -> typed-props -> HTML bridge for the horizontal manga content
//     row (MangaHomeRowProps / RenderMangaHomeRow / RenderMangaHomeRowPage),
//     reusing the mangahomerow component (new template package);
//   - the manga_list runtime entry (PB52, manga_list.go): the page-tree ->
//     typed-props -> HTML bridge for the manga cover grid/slider (MangaListProps
//     / RenderMangaList / RenderMangaListPage), reusing the mangalist component
//     (new template package);
//   - the novel_catalog runtime entry (PB53, novel_catalog.go): the page-tree ->
//     typed-props -> HTML bridge for the novel channel home catalog
//     (NovelCatalogProps / RenderNovelCatalog / RenderNovelCatalogPage),
//     reusing the novelcatalog component (new template package);
//   - the novel_genre_nav runtime entry (PB54, novel_genre_nav.go): the
//     page-tree -> typed-props -> HTML bridge for the novel capsule tab strip
//     (NovelGenreNavProps / RenderNovelGenreNav / RenderNovelGenreNavPage),
//     reusing the novelgenrenav component (new template package);
//   - the novel_home_dock runtime entry (PB55, novel_home_dock.go): the
//     page-tree -> typed-props -> HTML bridge for the novel home quick-entry
//     dock (RenderNovelHomeDock / RenderNovelHomeDockPage), reusing the
//     novelhomedock component (new template package);
//   - the novel_home_grid runtime entry (PB56, novel_home_grid.go): the
//     page-tree -> typed-props -> HTML bridge for the 猜你喜欢 novel grid
//     (NovelHomeGridProps / RenderNovelHomeGrid / RenderNovelHomeGridPage),
//     reusing the novelhomegrid component (new template package);
//   - the novel_home_row runtime entry (PB57, novel_home_row.go): the
//     page-tree -> typed-props -> HTML bridge for the horizontal novel row
//     (NovelHomeRowProps / RenderNovelHomeRow / RenderNovelHomeRowPage),
//     reusing the novelhomerow component (new template package);
//   - the novel_home_zone runtime entry (PB58, novel_home_zone.go): the
//     page-tree -> typed-props -> HTML bridge for the home novel category zone
//     (NovelHomeZoneProps / RenderNovelHomeZone / RenderNovelHomeZonePage),
//     reusing the novelhomezone component (new template package);
//   - the paging runtime entry (PB59, paging.go): the page-tree -> typed-props
//     -> HTML bridge for the shared pagination fragment (PagingProps /
//     RenderPaging / RenderPagingPage), reusing the paging component (new
//     template package);
//   - the plot_list runtime entry (PB60, plot_list.go): the page-tree ->
//     typed-props -> HTML bridge for the plot card grid (PlotListProps /
//     RenderPlotList / RenderPlotListPage), reusing the plotlist component (new
//     template package);
//   - the role_list runtime entry (PB61, role_list.go): the page-tree ->
//     typed-props -> HTML bridge for the role cover grid (RoleListProps /
//     RenderRoleList / RenderRoleListPage), reusing the rolelist component (new
//     template package);
//   - the site_map runtime entry (PB62, site_map.go): the page-tree ->
//     typed-props -> HTML bridge for the site map (SiteMapProps / RenderSiteMap
//     / RenderSiteMapPage), reusing the sitemap component (new template
//     package);
//   - the topic_list runtime entry (PB63, topic_list.go): the page-tree ->
//     typed-props -> HTML bridge for the topic cover grid (TopicListProps /
//     RenderTopicList / RenderTopicListPage), reusing the topiclist component
//     (new template package);
//   - the vod_list runtime entry (PB64, vod_list.go): the page-tree ->
//     typed-props -> HTML bridge for the video list (VodListProps / RenderVodList
//     / RenderVodListPage), reusing the vodlist component (new template
//     package);
//   - the vod_list_np2 runtime entry (PB65, vod_list_np2.go): the page-tree ->
//     typed-props -> HTML bridge for the np2 热门推荐 row (VodListNp2Props /
//     RenderVodListNp2 / RenderVodListNp2Page), reusing the vodlistnp2 component
//     (new template package);
//   - the website_list runtime entry (PB66, website_list.go): the page-tree ->
//     typed-props -> HTML bridge for the website row list (WebsiteListProps /
//     RenderWebsiteList / RenderWebsiteListPage), reusing the websitelist
//     component (new template package);
//   - the auth_form runtime entry (PB67, auth_form.go): the page-tree ->
//     typed-props -> HTML bridge for the unified login/register form
//     (AuthFormProps / RenderAuthForm / RenderAuthFormPage), reusing the
//     authform component (new template package);
//   - the auth_page runtime entry (PB68, auth_page.go): the page-tree ->
//     typed-props -> HTML bridge for the unified login/register/find-password
//     page (AuthPageProps / RenderAuthPage / RenderAuthPagePage), reusing the
//     authpage component (new template package);
//   - the benefits_panel runtime entry (PB69, benefits_panel.go): the page-tree
//     -> typed-props -> HTML bridge for the member-benefits hero panel
//     (BenefitsPanelProps / RenderBenefitsPanel / RenderBenefitsPanelPage),
//     reusing the benefitspanel component (existing template package);
//   - the cards_list runtime entry (PB70, cards_list.go): the page-tree ->
//     typed-props -> HTML bridge for the card-key recharge form (RenderCardsList
//     / RenderCardsListPage), reusing the cardslisttemplate component (existing
//     template package);
//   - the favs_list runtime entry (PB71, favs_list.go): the page-tree ->
//     typed-props -> HTML bridge for the member favourites list (RenderFavsList
//     / RenderFavsListPage), reusing the favslisttemplate component (existing
//     template package);
//   - the member_filter_tabs runtime entry (PB72, member_filter_tabs.go): the
//     page-tree -> typed-props -> HTML bridge for the member-center filter tabs
//     (MemberFilterTabsProps / RenderMemberFilterTabs / RenderMemberFilterTabsPage),
//     reusing the memberfiltertabs component (existing template package);
//   - the member_hub_menu runtime entry (PB73, member_hub_menu.go): the
//     page-tree -> typed-props -> HTML bridge for the member-center hub menu
//     (MemberHubMenuProps / RenderMemberHubMenu / RenderMemberHubMenuPage),
//     reusing the memberhubmenu component (existing template package);
//   - the member_profile_card runtime entry (PB74, member_profile_card.go): the
//     page-tree -> typed-props -> HTML bridge for the member-center profile card
//     (RenderMemberProfileCard / RenderMemberProfileCardPage), reusing the
//     memberprofilecard component (existing template package);
//   - the member_shell runtime entry (PB75, member_shell.go): the page-tree ->
//     typed-props -> HTML bridge for the member-center shell (MemberShellProps /
//     RenderMemberShell / RenderMemberShellPage), reusing the membershell
//     component (existing template package);
//   - the member_shell_sheet runtime entry (PB76, member_shell_sheet.go): the
//     page-tree -> typed-props -> HTML bridge for the sheet-style member-center
//     shell (MemberShellSheetProps / RenderMemberShellSheet /
//     RenderMemberShellSheetPage), reusing the membershellsheet component
//     (existing template package);
//   - the order_list runtime entry (PB77, order_list.go): the page-tree ->
//     typed-props -> HTML bridge for the member recharge-order list
//     (RenderOrderList / RenderOrderListPage), reusing the orderlist component
//     (existing template package);
//   - the pay_shell runtime entry (PB78, pay_shell.go): the page-tree ->
//     typed-props -> HTML bridge for the member-center pay shell (PayShellProps
//     / RenderPayShell / RenderPayShellPage), reusing the payshell component
//     (existing template package);
//   - the plays_list runtime entry (PB79, plays_list.go): the page-tree ->
//     typed-props -> HTML bridge for the member play-record list (PlaysListProps
//     / RenderPlaysList / RenderPlaysListPage), reusing the playslist component
//     (existing template package);
//   - the user_bind_panel runtime entry (PB80, user_bind_panel.go): the
//     page-tree -> typed-props -> HTML bridge for the member account-bind panel
//     (RenderUserBindPanel / RenderUserBindPanelPage), reusing the userbindpanel
//     component (existing template package);
//   - the user_cash_panel runtime entry (PB81, user_cash_panel.go): the
//     page-tree -> typed-props -> HTML bridge for the member cash-withdraw panel
//     (RenderUserCashPanel / RenderUserCashPanelPage), reusing the usercashpanel
//     component (existing template package);
//   - the user_checkin_panel runtime entry (PB82, user_checkin_panel.go): the
//     page-tree -> typed-props -> HTML bridge for the member daily-checkin panel
//     (RenderUserCheckinPanel / RenderUserCheckinPanelPage), reusing the
//     usercheckinpanel component (existing template package);
//   - the user_info_panel runtime entry (PB83, user_info_panel.go): the
//     page-tree -> typed-props -> HTML bridge for the member profile-edit panel
//     (RenderUserInfoPanel / RenderUserInfoPanelPage), reusing the userinfopanel
//     component (existing template package);
//   - the user_invite_panel runtime entry (PB84, user_invite_panel.go): the
//     page-tree -> typed-props -> HTML bridge for the member invite panel
//     (RenderUserInvitePanel / RenderUserInvitePanelPage), reusing the
//     userinvitepanel component (existing template package);
//   - the user_mall_panel runtime entry (PB85, user_mall_panel.go): the
//     page-tree -> typed-props -> HTML bridge for the member coin-mall panel
//     (RenderUserMallPanel / RenderUserMallPanelPage), reusing the usermallpanel
//     component (existing template package);
//   - the rank_list runtime entry (PB106, rank_list.go): the page-tree ->
//     typed-props -> HTML bridge for the ranked content list (RankListProps /
//     RenderRankList / RenderRankListPage), reusing the ranklist component (new
//     template package);
//   - the rank_period_board runtime entry (PB107, rank_period_board.go): the
//     page-tree -> typed-props -> HTML bridge for the day/week/month rank tab
//     switcher (RankPeriodBoardProps / RenderRankPeriodBoard /
//     RenderRankPeriodBoardPage), reusing the rankperiodboard component (new
//     template package);
//   - the rank_theme_boards runtime entry (PB108, rank_theme_boards.go): the
//     page-tree -> typed-props -> HTML bridge for the theme-design rank-boards
//     list (RenderRankThemeBoards / RenderRankThemeBoardsPage), reusing the
//     rankthemeboards component (new template package).
//
// Out of scope (integrator / later slices): the actual object-storage write
// back-end behind PackageWriter (themedesign wires it to templatepkg/storage /
// D16a), the themedesign draft.json / published.json / history writes, the
// twig/Go template compilation of pages into html/<route>.*, the
// PageBuilderPackOverlay materialisation, the admin HTTP routes and the
// preview-URL / td_pt token plumbing. This package touches no shared registry,
// menu, route or migration. The mac_* / maccms / obj / param runtime values a
// channel_strip block needs (type rows, routes, module labels, path_tpl) are
// resolved by the SSR/theme-design bridge and passed into ChannelStripRuntime;
// this slice only consumes their final values.
//
// The transformation functions are pure in-memory data transformations
// (deterministic, no network/filesystem/database/cache access), so they run in
// a --network none container with GOPROXY=off; the only I/O is the optional
// PackageWriter seam, which this package never implements itself. The
// channel_strip render entry adds only the channelstrip component package's
// html/template execution (writing to the caller's io.Writer) — still no
// network/filesystem/database/cache access.
package pagebuilder
