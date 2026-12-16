// Package templatepkg implements the D06 builder slice for online template-package
// file editing: the file tree / read / save / delete operations, the ThemeGate
// equivalent safety gate (Go template parsing + a whitelisted function set +
// dangerous-construct rejection — never invoking PHP), and the edit snapshot
// history (history/edits/). It mirrors v11
// app/common/service/template/TemplatePackageService.php's tree/readFile/
// saveFile/deleteFile/fileHistory/rollbackFile methods and its writeVersion
// primitive.
//
// A template package is not a database row; its versions live entirely in object
// storage under the fixed `templates/` prefix (see the storage sub-package for the
// key layout and the "manifest written last = version installed" criterion). Every
// save / delete / rollback writes a brand-new immutable version: unchanged files
// are copied forward (object-store read+write — the ObjectStore contract has no
// server-side copy), the one changed file is written (or omitted for a delete),
// the manifest is written, current.json switches last, and — only when the file
// already had prior content — a "before" snapshot is written under
// history/edits/{17-digit-timestamp}_{relpath-digest}.{ext} for FileHistory /
// RollbackFile to consume.
//
// Scope of this slice: the six online-edit operations above, the Go-template
// ThemeGate equivalent, and the edit snapshot history. Out of scope (integrator /
// later slices): the HTTP routes and permission points (template.file.read /
// template.file.write), the market install / delete-pack / restore-builtin
// operations, the ad-script management (asset/{ads_dir}/*.js, which reads the
// 01-admin ConfigService), the theme-designer state machine, and the real
// object-store / GORM / Valkey adapters. The ObjectStore port is injected so the
// D16a object-storage service plugs in without touching this package.
package templatepkg
