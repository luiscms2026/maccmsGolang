// Package storage implements the D06 template-package object-storage slice:
// the key layout and the version criteria for dynamic template packages (v11
// "模板包本体不在 DB", 06-builder.md B).
//
// A template package is not a database row. Its versions live entirely in
// object storage under a fixed `templates/` prefix, expressed as
//
//	templates/{dir}/files/{version}/{relpath}   one object per file
//	templates/{dir}/manifest/{version}.json     {relpath:{hash,size,mtime}}
//	templates/{dir}/provenance/{version}.json   market install provenance
//	templates/{dir}/current.json                active pointer {version,published_at}
//
// The manifest is written last during an install and its presence is the
// "version installed" criterion: enable, version prune and listMarketInstalls
// all judge a version as installed by whether its manifest object exists.
// installMarketVersion writes files -> provenance -> manifest and, on any
// failure, best-effort deletes every object it wrote in this attempt, so a
// version can never be left "half-installed" (files/provenance without a
// manifest). RebuildPageBuilderTheme is idempotent: when the current version's
// manifest already carries an identical sha256 for every file, it returns nil
// and writes nothing.
//
// This package consumes the D16a object-storage interface (ObjectStore) and
// must not implement S3/RustFS storage primitives itself; those belong to
// server/service/jobs. MemoryObjectStore is a test double only.
package storage
