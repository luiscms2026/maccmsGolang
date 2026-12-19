package pluginpruneversions

// Object-storage key naming for market plugin packages, mirroring v11
// PluginPackageKeys (app/common/service/plugin/market/PluginPackageKeys.php).
//
// The prefix is fixed `plugins` (never configurable) and every segment is a
// validated slug/version. The builders below only join segments and perform no
// validation — callers must ensure {slug} satisfies market.ValidSlug and
// {version} satisfies market.ValidVersion before building a key, exactly the
// precondition the PHP class documents.
//
// Layout (design doc 3.2):
//
//	plugins/{slug}/manifest/{version}.json     file manifest (existence = version installed)
//	plugins/{slug}/files/{version}/{relpath}   the version's package files
//	plugins/{slug}/provenance/{version}.json   install provenance for one version
//	plugins/{slug}/history/{timestamp}.json    install/publish events (never pruned here)
//
// v11 deliberately has no current.json pointer: the `plugin.market_version`
// column is the single zero-cache version pointer (see PluginPackageKeys doc).
const topPrefix = "plugins"

// manifestKey is the per-version file manifest object key.
func manifestKey(slug, version string) string {
	return topPrefix + "/" + slug + "/manifest/" + version + ".json"
}

// dirPrefix is the common object-key prefix of every object belonging to slug.
func dirPrefix(slug string) string {
	return topPrefix + "/" + slug
}

// fileDirKey is the "directory" prefix of every package-file object of one
// version of slug — the unit v11 deletes with Filesystem::deleteDirectory.
func fileDirKey(slug, version string) string {
	return dirPrefix(slug) + "/files/" + version + "/"
}

// provenanceKey is the per-version provenance object key.
func provenanceKey(slug, version string) string {
	return dirPrefix(slug) + "/provenance/" + version + ".json"
}
