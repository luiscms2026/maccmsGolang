// Package templatepruneversions implements the domain-06 `template:prune-versions`
// command (v11 app/common/command/TemplatePruneVersions.php delegating to
// app/common/service/template/TemplateVersionPruner.php, issue #97).
//
// The command reclaims the historical versions of dynamic template packages in
// object storage. Every save/delete/rollback/publish of a dynamic package writes
// a brand-new immutable version (manifest/{version}.json + files/{version}/...),
// and without reclamation those versions grow unbounded. For each package the
// pruner keeps the newest `template.storage_keep_versions` versions (default 10,
// clamped to 3~100; read failure falls back to 10) PLUS the version named by
// current.json, which is always kept and does not count toward the limit. The
// keep set is therefore "newest N versions ∪ current version".
//
// Deletion order matters (v11): manifest/{version}.json is deleted FIRST — after
// that the version can no longer be materialised — then the files/{version}/
// prefix. A mid-way failure leaves "files with no manifest" (an orphan), never a
// "manifest with missing files" (a broken version). Orphan `files/{version}/`
// directories without a manifest and older than one hour are cleaned up too;
// within one hour they are left alone because a concurrent write may be
// in-progress (the write order is files → manifest → current.json). The
// history/ (online-edit snapshots), draft.json and published.json objects are
// never touched.
//
// Fail-closed contract: a pack whose current.json exists but cannot be read or
// does not carry a valid version is skipped whole (its version set is unknown, so
// deleting could remove the active version) and counted as a failure; the
// command then exits non-zero rather than reporting a fake success. There is no
// distributed lock — deletes are idempotent, so two nodes racing merely re-delete
// already-absent objects.
//
// The package consumes the D16a object-storage contract (templatepkg/storage's
// ObjectStore) and must not implement S3/RustFS primitives itself. Schedule
// registration (key template_prune_versions, daily at 06:40) and the
// settings-service wiring for storage_keep_versions are the integrator's serial
// wiring, out of scope here.
package templatepruneversions

import (
	"errors"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Keep bounds for template.storage_keep_versions (v11 TemplateVersionPruner's
// DEFAULT_KEEP / MIN_KEEP / MAX_KEEP). The keep count is read from config only —
// the command has no CLI argument that could pass a history-clearing value.
const (
	DefaultKeep = 10
	MinKeep     = 3
	MaxKeep     = 100
)

// OrphanGraceSeconds is the grace window for a `files/{version}/` directory that
// has no manifest: a version whose timestamp is younger than this many seconds is
// treated as an in-progress write and left alone (v11 ORPHAN_GRACE_SECONDS).
const OrphanGraceSeconds = 3600

// versionTimeLayout is the YmdHis (14-digit) time prefix of a version.
const versionTimeLayout = "20060102150405"

// versionPattern mirrors v11 TemplateVersionPruner::VERSION_PATTERN
// `/^\d{14}-[0-9a-f]{8}$/`.
var versionPattern = regexp.MustCompile(`^[0-9]{14}-[0-9a-f]{8}$`)

var (
	// errMissingDependency marks a mis-wired pruner/command (nil store or nil
	// keep reader): it fails closed instead of panicking or reporting a fake
	// success.
	errMissingDependency = errors.New("templatepruneversions: missing dependency")
	// errUnexpectedArgs marks a command invocation with arguments. The command
	// takes no options (the keep count is config-only, mirroring v11's "没有命令行
	// 参数"), so any argument is rejected rather than ignored.
	errUnexpectedArgs = errors.New("templatepruneversions: 命令不接受参数")
	// errInvalidCurrent marks a current.json whose version field is missing or
	// malformed: the pack is skipped whole and counted as a failure.
	errInvalidCurrent = errors.New("templatepruneversions: current.json 内容不合法")
	// errPruneFailures marks a pass that completed with one or more failures.
	// The summary is still returned; the non-nil error maps to exit code 1.
	errPruneFailures = errors.New("templatepruneversions: 回收存在失败")
)

// validVersion reports whether s matches the version shape `YmdHis-8-hex`
// (v11 VERSION_PATTERN).
func validVersion(s string) bool {
	return versionPattern.MatchString(s)
}

// versionTimestamp returns the unix timestamp of a version's YmdHis prefix. A
// version whose prefix cannot be parsed yields math.MaxInt64 so it is never
// treated as an expired orphan (mirroring v11's PHP_INT_MAX fallback).
func versionTimestamp(version string) int64 {
	if len(version) < 14 {
		return math.MaxInt64
	}
	t, err := time.Parse(versionTimeLayout, version[:14])
	if err != nil {
		return math.MaxInt64
	}
	return t.Unix()
}

// clampKeep clamps v into [MinKeep, MaxKeep] (v11 max(MIN, min(MAX, value))).
func clampKeep(v int) int {
	if v < MinKeep {
		return MinKeep
	}
	if v > MaxKeep {
		return MaxKeep
	}
	return v
}

// dirName extracts the first path segment after prefix ("templates/foo/..." →
// "foo"). ok is false when key does not start with prefix or carries no dir
// segment (a bare "templates/" key or a "//" segment).
func dirName(key, prefix string) (string, bool) {
	if !strings.HasPrefix(key, prefix) {
		return "", false
	}
	rest := strings.TrimPrefix(key, prefix)
	if rest == "" {
		return "", false
	}
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		if i == 0 {
			return "", false
		}
		return rest[:i], true
	}
	return rest, true
}

// isValidName mirrors v11 TemplateListService::isValidName
// (`^[A-Za-z0-9_-]{1,60}\z`), the same whitelist templatepkg/storage enforces.
// The name is ASCII-only, so len(name) counts characters.
func isValidName(name string) bool {
	if name == "" || len(name) > 60 {
		return false
	}
	for _, r := range name {
		switch {
		case r >= 'A' && r <= 'Z':
		case r >= 'a' && r <= 'z':
		case r >= '0' && r <= '9':
		case r == '_' || r == '-':
		default:
			return false
		}
	}
	return true
}

// contains reports whether list contains s.
func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// diff returns the elements of list not present in remove, preserving list
// order (mirroring v11 array_diff).
func diff(list, remove []string) []string {
	rm := make(map[string]struct{}, len(remove))
	for _, v := range remove {
		rm[v] = struct{}{}
	}
	out := make([]string, 0, len(list))
	for _, v := range list {
		if _, ok := rm[v]; !ok {
			out = append(out, v)
		}
	}
	return out
}

// sortedDescending sorts versions in place newest-first (mirroring v11
// rsort($versions)). The version shape YmdHis-8hex sorts lexicographically by
// occurrence time.
func sortedDescending(versions []string) {
	sort.Sort(sort.Reverse(sort.StringSlice(versions)))
}
