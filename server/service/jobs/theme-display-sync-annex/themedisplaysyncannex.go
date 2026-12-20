// Package themedisplaysyncannex implements the domain-06 `theme-display:sync-annex`
// command (v11 app/common/command/ThemeDisplaySyncAnnex.php delegating to
// app/common/service/ThemeDisplayAnnexRefService.php, issue #41): reconcile the
// `annex` attachment ledger's theme-display references (mid=36) against the
// current theme presentation config, so that the uploaded images the 34-group
// config references are never swept as orphans by annex:prune.
//
// The command body is a pure, testable handler. It reads the merged 34-group
// config (defaults ⊕ stored values), walks the v11 IMAGE_PATHS field list
// (dot-joined paths whose `*` segments walk every value of the array/object at
// that level), converts each URL to a disk path via the disk's public URL
// prefix (v11 DiskImageCleaner::ownDiskPath — external and relative links are
// dropped), and then:
//
//   - claims (mid=36, rid=0) every annex row whose (disk, path) appears in the
//     config, but only while that row is still unreferenced (v11
//     claimReference's "一个附件只记一处域引用，已被其它域持有的行不抢占");
//   - releases (mid/rid → NULL) every existing theme-display row whose disk
//     changed or whose path is no longer in the config (v11 releaseReference's
//     exact-(mid, rid) match).
//
// The claim/release writes run inside a single store transaction (v11
// Db::transaction), so a mid-pass failure rolls the whole pass back rather than
// leaving a partial claim/release state.
//
// It fails closed: a mis-wired command, an unexpected argument, a config or
// ledger read/write failure, or a safety-cap breach (more than MaxReferences
// image paths or theme-display ledger rows) returns a non-nil error (mapped to
// a non-zero exit code), so it never reports a fake success. In particular the
// disk public-prefix resolver is required: without it every URL would be
// treated as non-local and every existing theme-display reference would be
// released while the command still printed the success line — so a missing
// resolver is a fail-closed error (errMissingDiskURL), not a silent "success".
//
// Schedule registration (key theme_display_sync_annex) and the CLI option
// parsing / exit-code mapping are the integrator's serial wiring — this package
// is the command processor plus its persistence adapter. The integrator must
// wire the config source (ConfigFunc(themedisplay.Service.GetPublic)), the
// GORM store (NewGormStore(db)) and the disk public-prefix resolver
// (WithDiskURL), in addition to the schedule entry.
//
// Persistence is expressed through a small Store interface (FindByDiskPath /
// ListByMID / ClaimReference / ReleaseReference / WithinTx over the `annex`
// table) with a GORM adapter (gorm_store.go) and a memory implementation
// (store.go) for tests. The config is read through the ConfigSource interface.
// The `annex` table itself is created by the annex package's versioned
// migration (server/service/jobs/annex); this package only reads and writes it.
// All tests use synthetic data only — no database, network, bucket or real
// content.
package themedisplaysyncannex

import "errors"

// MaxReferences mirrors v11 ThemeDisplayAnnexRefService::MAX_REFERENCES: the
// safety cap on the number of distinct image paths and the number of
// theme-display ledger rows, beyond which the reconcile fails closed instead of
// sweeping a runaway list.
const MaxReferences = 512

// imagePaths mirrors v11 ThemeDisplayAnnexRefService::IMAGE_PATHS verbatim: the
// dot-joined field paths, within the 34-group config, whose string leaves are
// image URLs that must keep their annex ledger row referenced. A `*` segment
// walks every value of the array/object at that level (v11 valuesAt), covering
// both JSON lists (type.hom, hotvod.tabs, allmenu, bnav, homemenu, ad_data) and
// the ad_slots object keyed by slot name.
var imagePaths = []string{
	"logo.bpic", "logo.wpic", "logo.foot_bpic", "logo.foot_wpic", "logo.icon", "logo.webapp", "lazy",
	"app_dl.applogo_light", "app_dl.applogo_dark", "app_dl.applogo",
	"type.hom.*.icon_l", "type.hom.*.icon_b",
	"hotvod.tabs.*.icon_l", "hotvod.tabs.*.icon_b",
	"allmenu.*.icon",
	"bnav.*.icon_light_nor", "bnav.*.icon_light_sel", "bnav.*.icon_dark_nor", "bnav.*.icon_dark_sel",
	"ads.play.pic", "ads.play.pic_mobile",
	"ads.search_v.pic", "ads.search_v.pic_mobile",
	"ads.artlist.pic", "ads.artlist.pic_mobile",
	"ads.all.pic", "ads.all.pic_mobile",
	"ads.vod_w.pic", "ads.vod_w.pic_mobile",
	"ads.vod_r.pic", "ads.vod_r.pic_mobile",
	"ads.art_w.pic", "ads.art_w.pic_mobile",
	"ads.art_r.pic", "ads.art_r.pic_mobile",
	"ads.double.pic", "ads.double.pic_mobile",
	"ads.double.pic_left", "ads.double.pic_left_mobile",
	"ads.double.pic_right", "ads.double.pic_right_mobile",
	"ads.hero.pic", "ads.hero.pic_mobile",
	"ads.hero.pic_left", "ads.hero.pic_left_mobile",
	"ads.hero.pic_right", "ads.hero.pic_right_mobile",
	"ad_slots.*.ad_data.*.image", "ad_slots.*.ad_data.*.image_mobile",
	"homemenu.*.icon",
}

// Result summarizes one reconcile pass. Claimed/Released count the ledger rows
// actually claimed (unreferenced → mid=36) and released (mid=36 → unreferenced);
// they are the observable effect of the pass, distinct from the fixed v11 output
// message.
type Result struct {
	Claimed  int
	Released int
}

// Output renders the v11 ThemeDisplaySyncAnnex command output (the <info> line
// without the Symfony console tags). The schedule.run worker records this text
// into run.output.
func (r Result) Output() string {
	return "主题呈现配置附件引用已同步"
}

// Sentinel errors. They are returned directly (unwrapped where possible) so
// callers can use errors.Is; each safety-cap breach and each mis-wiring is a
// distinct error. The command maps any non-nil error to a non-zero exit code.
var (
	// errTooManyImages mirrors v11 "主题呈现图片列表超过安全上限": a `*` walk
	// hit an array/object with more than MaxReferences entries.
	errTooManyImages = errors.New("themedisplaysyncannex: 主题呈现图片列表超过安全上限")
	// errTooManyReferences mirrors v11 "主题呈现图片引用超过安全上限": the
	// deduped image paths exceeded MaxReferences.
	errTooManyReferences = errors.New("themedisplaysyncannex: 主题呈现图片引用超过安全上限")
	// errTooManyLedger mirrors v11 "主题呈现附件台账超过安全上限": the
	// theme-display ledger held more than MaxReferences rows.
	errTooManyLedger = errors.New("themedisplaysyncannex: 主题呈现附件台账超过安全上限")
	// errMissingService marks a mis-wired command (nil service): fail closed.
	errMissingService = errors.New("themedisplaysyncannex: service not wired (missing dependency)")
	// errMissingConfig marks a mis-wired service (nil config source): fail closed.
	errMissingConfig = errors.New("themedisplaysyncannex: config source not wired (missing dependency)")
	// errMissingStore marks a mis-wired service (nil annex store): fail closed.
	errMissingStore = errors.New("themedisplaysyncannex: annex store not wired (missing dependency)")
	// errMissingDiskURL marks a mis-wired service (nil disk public-prefix
	// resolver): fail closed. Without the resolver every URL would be treated as
	// non-local and the pass would release all theme-display references while
	// still reporting success — exactly the fake-success this command forbids.
	errMissingDiskURL = errors.New("themedisplaysyncannex: disk url resolver not wired (missing dependency)")
	// errUnexpectedArgs marks a command invocation with arguments. The command
	// takes no options (mirroring v11's "没有命令行参数"), so any argument is
	// rejected rather than ignored.
	errUnexpectedArgs = errors.New("themedisplaysyncannex: 命令不接受参数")
)
