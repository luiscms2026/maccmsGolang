package themedisplaysyncannex

import (
	"context"
	"sort"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// ConfigSource is the boundary for the merged 34-group theme display config
// (v11 ThemeDisplayConfigService::getForAnnexSync: defaults ⊕ stored values).
// The wiring adapts themedisplay.Service.GetPublic (same 34-group shape); tests
// inject synthetic config maps.
type ConfigSource interface {
	Config(ctx context.Context) (map[string]any, error)
}

// ConfigFunc adapts a plain function to ConfigSource, so the integrator can wire
// a themedisplay.Service with a one-liner (ConfigFunc(svc.GetPublic)).
type ConfigFunc func(ctx context.Context) (map[string]any, error)

// Config implements ConfigSource.
func (f ConfigFunc) Config(ctx context.Context) (map[string]any, error) { return f(ctx) }

// Service implements the theme-display attachment reconcile (v11
// ThemeDisplayAnnexRefService::reconcile). It reads the config through the
// injected ConfigSource and writes the ledger through the injected Store; it is
// otherwise side-effect free, so tests run against the memory store with
// synthetic data.
type Service struct {
	config  ConfigSource
	store   Store
	disk    string
	diskURL annex.DiskBaseURL
}

// Option configures a Service.
type Option func(*Service)

// WithDisk sets the default storage disk name (v11 filesystem.default). The
// zero value falls back to annex.DefaultDisk ("s3"), matching v11's always-s3
// writes.
func WithDisk(disk string) Option {
	return func(s *Service) { s.disk = disk }
}

// WithDiskURL injects the disk public-prefix resolver used by ownDiskPath (v11
// filesystem.disks.<disk>.url). It is required: a Service whose resolver is not
// wired fails closed with errMissingDiskURL rather than silently treating every
// URL as non-local (which would release all theme-display references while the
// command still reported success). A nil fn leaves it unset — the same
// fail-closed behaviour.
func WithDiskURL(fn annex.DiskBaseURL) Option {
	return func(s *Service) { s.diskURL = fn }
}

// New returns a Service backed by config and store. The disk defaults to
// annex.DefaultDisk; the disk public-prefix resolver is nil until wired via
// WithDiskURL, so Reconcile fails closed until the integrator supplies it.
// A nil config or nil store fails closed on the path that needs it (Reconcile).
func New(config ConfigSource, store Store, opts ...Option) *Service {
	s := &Service{
		config: config,
		store:  store,
		disk:   annex.DefaultDisk,
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Reconcile aligns the annex ledger's theme-display references with the current
// config. It fails closed: a mis-wiring, a config/ledger read or write error,
// or a safety-cap breach returns an error and aborts the whole pass — never a
// partial "success". Claims and releases run inside one store transaction, so
// a mid-pass failure rolls the whole pass back.
func (s *Service) Reconcile(ctx context.Context) (Result, error) {
	if s.config == nil {
		return Result{}, errMissingConfig
	}
	if s.store == nil {
		return Result{}, errMissingStore
	}
	if s.diskURL == nil {
		return Result{}, errMissingDiskURL
	}

	cfg, err := s.config.Config(ctx)
	if err != nil {
		return Result{}, err
	}
	paths, err := s.collectPaths(cfg)
	if err != nil {
		return Result{}, err
	}

	var res Result
	err = s.store.WithinTx(ctx, func(st Store) error {
		refs, err := st.ListByMID(ctx, annex.MidThemeDisplay)
		if err != nil {
			return err
		}
		if len(refs) > MaxReferences {
			return errTooManyLedger
		}

		// Claim: register every annex row whose (disk, path) the config
		// references. The path order is deterministic (sorted) for stable
		// observation; each claim is an independent conditional write.
		for _, path := range sortedKeys(paths) {
			row, err := st.FindByDiskPath(ctx, s.disk, path)
			if err != nil {
				return err
			}
			if row == nil {
				// The config references a URL whose ledger row does not exist
				// (e.g. an upload registered elsewhere or not yet ledgered):
				// nothing to claim, matching v11's skip.
				continue
			}
			claimed, err := st.ClaimReference(ctx, row.ID, annex.MidThemeDisplay, 0)
			if err != nil {
				return err
			}
			if claimed {
				res.Claimed++
			}
		}

		// Release: drop the reference of every theme-display row the config no
		// longer holds (disk switched or path removed).
		for _, ref := range refs {
			if ref.Disk != s.disk || !contains(paths, ref.Path) {
				released, err := st.ReleaseReference(ctx, ref.ID, annex.MidThemeDisplay, ref.RID)
				if err != nil {
					return err
				}
				if released {
					res.Released++
				}
			}
		}
		return nil
	})
	if err != nil {
		return Result{}, err
	}
	return res, nil
}

// collectPaths walks every imagePaths field over cfg, converts each URL to a
// disk path via ownDiskPath, and dedups. A non-local URL (no matching public
// prefix, or an empty prefix) is dropped, matching v11 ownDiskPath returning
// null for external links. It returns the set of disk paths the config currently
// references, or an error when a safety cap is breached. The caller (Reconcile)
// must have verified s.diskURL is non-nil.
func (s *Service) collectPaths(cfg map[string]any) (map[string]struct{}, error) {
	paths := make(map[string]struct{})
	for _, field := range imagePaths {
		urls, err := valuesAt(cfg, strings.Split(field, "."))
		if err != nil {
			return nil, err
		}
		for _, url := range urls {
			p := ownDiskPath(s.diskURL(s.disk), url)
			if p == "" {
				continue
			}
			paths[p] = struct{}{}
			if len(paths) > MaxReferences {
				return nil, errTooManyReferences
			}
		}
	}
	return paths, nil
}

// valuesAt mirrors v11 ThemeDisplayAnnexRefService::valuesAt: walk value along
// parts, treating "*" as "every value of the array/object at this level", and
// collecting the string leaves. A "*" over more than MaxReferences entries is a
// safety-cap breach (errTooManyImages). A non-"*" part descends into the object
// at that key (v11 $value[$part] ?? null); a missing key, a scalar, or a list
// indexed by a string key yields nothing.
func valuesAt(value any, parts []string) ([]string, error) {
	if len(parts) == 0 {
		if s, ok := value.(string); ok {
			return []string{s}, nil
		}
		return nil, nil
	}
	part := parts[0]
	rest := parts[1:]

	if part == "*" {
		var items []any
		switch v := value.(type) {
		case []any:
			items = v
		case map[string]any:
			// v11 foreach over an object iterates its values in insertion order;
			// Go maps are unordered, so iterate keys sorted for determinism.
			keys := make([]string, 0, len(v))
			for k := range v {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			items = make([]any, 0, len(keys))
			for _, k := range keys {
				items = append(items, v[k])
			}
		default:
			return nil, nil
		}
		if len(items) > MaxReferences {
			return nil, errTooManyImages
		}
		var out []string
		for _, item := range items {
			urls, err := valuesAt(item, rest)
			if err != nil {
				return nil, err
			}
			out = append(out, urls...)
		}
		return out, nil
	}

	m, ok := value.(map[string]any)
	if !ok {
		return nil, nil
	}
	return valuesAt(m[part], rest)
}

// ownDiskPath mirrors v11 DiskImageCleaner::ownDiskPath: it returns the disk
// path when url starts with the disk's public URL prefix (and the prefix is
// non-empty), or "" otherwise (external/relative link — not registered).
func ownDiskPath(prefix, url string) string {
	if prefix == "" || !strings.HasPrefix(url, prefix) {
		return ""
	}
	return strings.TrimLeft(strings.TrimPrefix(url, prefix), "/")
}

// sortedKeys returns the keys of a string set in ascending order.
func sortedKeys(m map[string]struct{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// contains reports whether k is a key of the string set.
func contains(m map[string]struct{}, k string) bool {
	_, ok := m[k]
	return ok
}
