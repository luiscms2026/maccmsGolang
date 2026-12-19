package integritymanifest

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Service implements the `integrity:manifest` command processor: scan the
// application directory and persist the baseline manifest to object storage
// (Generate) or to the repository-root bundle file (GenerateBundle).
type Service struct {
	root      string
	store     ObjectStore
	now       func() time.Time
	bundle    string
	writeFile func(name string, data []byte, perm fs.FileMode) error
}

// Option configures a Service.
type Option func(*Service)

// WithClock injects the clock used for generated_at (default time.Now). Tests
// use a fixed clock for deterministic output.
func WithClock(now func() time.Time) Option {
	return func(s *Service) { s.now = now }
}

// WithBundlePath overrides the bundle file path (default: <root>/BundleFile).
// Tests inject an isolated path; the production wiring passes no override and
// writes to the repository root, exactly like v11 generateBundle().
func WithBundlePath(path string) Option {
	return func(s *Service) { s.bundle = path }
}

// WithWriteFile injects the file writer used by GenerateBundle (default
// os.WriteFile). Tests inject a failing writer for the fail-closed path.
func WithWriteFile(f func(name string, data []byte, perm fs.FileMode) error) Option {
	return func(s *Service) { s.writeFile = f }
}

// NewService returns a Service that scans root and writes the manifest to
// store. store may be nil when only GenerateBundle will be used; Generate
// fail-closed when store is nil.
func NewService(root string, store ObjectStore, opts ...Option) *Service {
	s := &Service{
		root:      filepath.Clean(root),
		store:     store,
		now:       time.Now,
		writeFile: os.WriteFile,
	}
	for _, o := range opts {
		o(s)
	}
	return s
}

func (s *Service) clock() time.Time {
	if s.now == nil {
		return time.Now()
	}
	return s.now()
}

func (s *Service) bundlePath() string {
	if s.bundle != "" {
		return s.bundle
	}
	return filepath.Join(s.root, BundleFile)
}

// Generate scans the application directory and writes the baseline manifest to
// object storage at ManifestKey, overwriting any previous baseline. It returns
// the summary only after a successful write; any failure returns an error
// (fail-closed, v11 generate() with the command mapping the exception to exit 1).
func (s *Service) Generate(ctx context.Context, includeVendor bool) (Summary, error) {
	if s.store == nil {
		return Summary{}, ErrStorageUnavailable
	}
	m, data, err := s.build(includeVendor)
	if err != nil {
		return Summary{}, err
	}
	if err := s.store.Put(ctx, ManifestKey, data, ManifestContentType); err != nil {
		return Summary{}, fmt.Errorf("%w: %v", ErrStorageUnreachable, err)
	}
	return Summary{GeneratedAt: m.GeneratedAt, IncludeVendor: m.IncludeVendor, FileCount: m.FileCount}, nil
}

// GenerateBundle scans the application directory and writes the baseline
// manifest to the bundle file (default <root>/BundleFile), for the release
// script's build stage (v11 generateBundle(), issue #838). The bundle file
// itself is always excluded from the scan. Any write failure returns an error.
func (s *Service) GenerateBundle(ctx context.Context, includeVendor bool) (Summary, error) {
	m, data, err := s.build(includeVendor)
	if err != nil {
		return Summary{}, err
	}
	if err := s.writeFile(s.bundlePath(), data, 0o644); err != nil {
		return Summary{}, fmt.Errorf("%w: %v", ErrBundleWriteFailed, err)
	}
	return Summary{GeneratedAt: m.GeneratedAt, IncludeVendor: m.IncludeVendor, FileCount: m.FileCount}, nil
}

// build scans the root and renders the manifest bytes. It is the shared core of
// Generate and GenerateBundle (v11 scanLocalFiles + manifest assembly).
func (s *Service) build(includeVendor bool) (*Manifest, []byte, error) {
	files, err := ScanLocalFiles(s.root, includeVendor)
	if err != nil {
		return nil, nil, fmt.Errorf("integritymanifest: scan %s: %w", s.root, err)
	}

	m := &Manifest{
		GeneratedAt:   s.clock().Format(time.RFC3339),
		IncludeVendor: includeVendor,
		FileCount:     len(files),
		Files:         files,
	}
	data, err := marshalManifest(m)
	if err != nil {
		return nil, nil, fmt.Errorf("integritymanifest: marshal manifest: %w", err)
	}
	return m, data, nil
}
