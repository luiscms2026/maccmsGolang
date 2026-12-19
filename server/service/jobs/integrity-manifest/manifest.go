// Package integritymanifest implements the D15 `integrity:manifest` command:
// the file-integrity baseline generator that walks the deployed application
// directory, computes a sha256 for every in-scope regular file, and writes the
// resulting baseline manifest either to object storage (RustFS `s3` disk, key
// integrity/manifest.json) or — with the bundle option — to a repository-root
// integrity-manifest.json file for the release script.
//
// It mirrors v11 app/common/command/IntegrityManifest.php and
// app/common/service/security/IntegrityManifestService.php. The package is
// self-contained: the traversal/hash/exclusion rules are pure functions over a
// root directory, and the write targets are expressed through two small
// injected boundaries — ObjectStore (object storage) and an injectable file
// writer (bundle) — so the integrator wires the real RustFS bucket and the real
// app root without this package changing. Tests run against synthetic temp
// directories and an in-memory store only; no database, network, bucket or real
// data is involved.
//
// Fail-closed: Generate/GenerateBundle never report success unless the manifest
// bytes were actually persisted. A storage-write failure, a bundle-write
// failure, a missing/unreadable root, or any unreadable in-scope file surfaces
// as an error (the v11 command maps that to exit code 1 and prints
// 生成清单失败), never a synthetic "generated" summary.
package integritymanifest

import "encoding/json"

// ManifestKey is the fixed object-storage key for the baseline manifest
// (v11 IntegrityManifestService::MANIFEST_KEY).
const ManifestKey = "integrity/manifest.json"

// BundleFile is the repository-root bundle manifest file name (v11
// IntegrityManifestService::BUNDLE_FILE, issue #838). It is always excluded
// from the scan so the manifest never lists itself.
const BundleFile = "integrity-manifest.json"

// ManifestContentType is the content type recorded when writing the object.
const ManifestContentType = "application/json"

// Manifest is the wire format of the baseline manifest. It matches the v11
// JSON shape exactly (snake_case keys, files as path => sha256-hex), so the
// safety package's ManifestStore adapter can decode it 1:1.
type Manifest struct {
	GeneratedAt   string            `json:"generated_at"`
	IncludeVendor bool              `json:"include_vendor"`
	FileCount     int               `json:"file_count"`
	Files         map[string]string `json:"files"`
}

// Summary is the command's return value (v11 generate/generateBundle return
// array{generated_at, include_vendor, file_count}).
type Summary struct {
	GeneratedAt   string `json:"generated_at"`
	IncludeVendor bool   `json:"include_vendor"`
	FileCount     int    `json:"file_count"`
}

// marshalManifest encodes the manifest with the same observable JSON as v11
// json_encode(JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES): Go's
// encoding/json already leaves slashes and non-ASCII unescaped by default.
func marshalManifest(m *Manifest) ([]byte, error) {
	return json.Marshal(m)
}

// decodeManifest parses stored manifest bytes back into a Manifest. It is used
// by tests to assert round-trip fidelity against the v11 wire shape; the
// production read path lives in the safety package's ManifestStore adapter.
func decodeManifest(raw []byte) (*Manifest, error) {
	var m Manifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	return &m, nil
}
