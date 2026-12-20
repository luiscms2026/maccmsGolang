package integritymanifest

import "errors"

// Machine codes carried by this package's errors. The storage-write failure
// reuses the domain-15 `integrity_storage_unreachable` code (the same literal
// the safety package uses for storage-read failures), so the HTTP/CLI adapters
// map both sides of the object-storage boundary to one diagnosis.
const (
	// CodeStorageUnreachable is returned when the object store rejects the
	// manifest write (v11 generate() lets the Flysystem exception surface; the
	// command turns it into exit 1, never a fake success).
	CodeStorageUnreachable = "integrity_storage_unreachable"
	// CodeBundleWriteFailed is returned when the local bundle file cannot be
	// written (v11 generateBundle() throws RuntimeException).
	CodeBundleWriteFailed = "integrity_bundle_write_failed"
)

// Sentinel errors. They are returned (wrapped with the underlying cause where
// useful) so callers can use errors.Is; Code maps them back to their machine
// codes.
var (
	// ErrStorageUnavailable reports that the object-store boundary was not
	// wired at all. Generate fail-closed: it must never report success when the
	// manifest cannot actually be persisted.
	ErrStorageUnavailable = errors.New("integritymanifest: object store unavailable")
	// ErrStorageUnreachable reports a write failure to the object store.
	ErrStorageUnreachable = errors.New("integritymanifest: integrity_storage_unreachable")
	// ErrBundleWriteFailed reports a failure writing the local bundle file.
	ErrBundleWriteFailed = errors.New("integritymanifest: integrity_bundle_write_failed")
)

// Code returns the machine code for err, or "" when err is not one of this
// package's known errors. It is the cheap assertion hook for tests and CLI
// adapters.
func Code(err error) string {
	switch {
	case errors.Is(err, ErrStorageUnavailable):
		return CodeStorageUnreachable
	case errors.Is(err, ErrStorageUnreachable):
		return CodeStorageUnreachable
	case errors.Is(err, ErrBundleWriteFailed):
		return CodeBundleWriteFailed
	default:
		return ""
	}
}
