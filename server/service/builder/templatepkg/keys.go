package templatepkg

import (
	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
)

// historyEditKey mirrors v11 TemplatePackageKeys::historyEditKey: the online-edit
// "before" snapshot for one save/delete/rollback of a single file, stored under
// history/edits/{17-digit-timestamp}_{relpath-digest}.{ext}. The relpath may
// contain '/', so its short sha1 digest is used in the filename; the extension is
// kept for human browsing. It lives here (not in the storage sub-package) because
// it is specific to this online-edit slice.
func historyEditKey(dir, timestamp, relpath, ext string) string {
	return storage.DirPrefix(dir) + "/history/edits/" + timestamp + "_" + relpathDigest(relpath) + "." + ext
}

// historyEditPrefix is the listing prefix for a package's edit snapshots.
func historyEditPrefix(dir string) string {
	return storage.DirPrefix(dir) + "/history/edits/"
}
