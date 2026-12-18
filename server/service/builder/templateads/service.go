package templateads

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg"
)

// AdScript is one entry of ListAds (v11 listAds()'s per-item shape). URL is
// nil (JSON null) when the package has no public object-store URL — a builtin
// package, a missing current pointer, or an absent public base URL — exactly as
// v11 TemplatePackageService::publicUrl returns null.
type AdScript struct {
	Name   string  `json:"name"`
	Path   string  `json:"path"`
	Size   int     `json:"size"`
	Mtime  string  `json:"mtime"`
	URL    *string `json:"url"`
	Script string  `json:"script"`
}

// AdsDirResolver resolves the configured ad-script directory (v11
// SitePresentationResolver::adsDirectory → config template.ads_dir). The
// production wiring reads scope "template" key "ads_dir" through the 01-admin
// ConfigService; tests supply a synthetic value. The resolver returns the raw
// configured value; an empty or invalid name is resolved by the service to the
// "ads" fallback (v11 validAdsDir), never by the resolver. A resolver error
// (config store unavailable) propagates, mirroring v11 configService->get().
type AdsDirResolver interface {
	AdsDir(ctx context.Context) (string, error)
}

// PublicURLResolver optionally resolves the public object-store URL for one
// ad-script (v11 TemplatePackageService::publicUrl). When nil — or when it
// returns "" or errors — the URL field is omitted (null). The production wiring
// composes the public base URL with the current version's file key.
type PublicURLResolver interface {
	PublicURL(ctx context.Context, dir, relpath string) (string, error)
}

// Service implements the D06 ad-script management slice (ListAds/SaveAds/
// DeleteAds). It is a thin orchestration over templatepkg's immutable-version
// write: the name and ads_dir are validated here, the relpath is fixed to
// asset/{ads_dir}/{name}.js, and the actual versioned write is delegated to
// templatepkg.Service.SaveFile/DeleteFile, so SaveAds/DeleteAds reuse the exact
// same writeVersion → new version + manifest + current.json semantics, the same
// server-code guard, and the same "rejection writes zero objects" atomicity as
// the online file editor.
type Service struct {
	pkg       *templatepkg.Service
	adsDir    AdsDirResolver
	publicURL PublicURLResolver
}

// New returns a Service backed by pkg (the templatepkg online-edit service over
// the shared object store) and adsDir (the injected config reader). publicURL
// may be nil. A nil pkg panics immediately — the slice is unusable without the
// versioned write.
func New(pkg *templatepkg.Service, adsDir AdsDirResolver, publicURL PublicURLResolver) *Service {
	if pkg == nil {
		panic("templateads: nil templatepkg service")
	}
	return &Service{pkg: pkg, adsDir: adsDir, publicURL: publicURL}
}

// ListAds lists the current version's ad scripts under asset/{ads_dir}/ (v11
// listAds): every manifest entry whose parent directory is exactly
// asset/{ads_dir} and whose path ends in .js, sorted by name. It returns the
// items plus the resolved ads_dir (v11 controller's {items, ads_dir} envelope).
// A missing/invalid dir surfaces templatepkg's template_invalid /
// validation_failed; an ads_dir resolver failure propagates unchanged.
func (s *Service) ListAds(ctx context.Context, dir string) ([]AdScript, string, error) {
	entries, err := s.pkg.Tree(ctx, dir)
	if err != nil {
		return nil, "", err
	}
	adsDir, err := s.adsDirValue(ctx)
	if err != nil {
		return nil, "", err
	}

	prefix := "asset/" + adsDir
	items := make([]AdScript, 0)
	for _, e := range entries {
		// v11 listAds filter: isSafeRelpath && dirname === asset/{ads_dir} &&
		// ends with .js. dirname equality rejects subdirectories (a flat list).
		if !isSafeRelpath(e.Path) || path.Dir(e.Path) != prefix || !strings.HasSuffix(e.Path, ".js") {
			continue
		}
		name := strings.TrimSuffix(path.Base(e.Path), ".js")
		items = append(items, AdScript{
			Name:   name,
			Path:   e.Path,
			Size:   e.Size,
			Mtime:  e.Mtime,
			URL:    s.resolveURL(ctx, dir, e.Path),
			Script: fmt.Sprintf(`<script src="{$maccms.path_ads}%s.js"></script>`, name),
		})
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items, adsDir, nil
}

// SaveAds writes (or overwrites) one ad script (v11 saveAds): the name
// whitelist, then the server-code guard, then a new immutable version via
// templatepkg's writeVersion. The .js body is stored byte-for-byte and is never
// template-parsed or executed. A rejected save (invalid name, server code) or a
// missing/invalid dir writes zero objects.
func (s *Service) SaveAds(ctx context.Context, dir, name, content string) error {
	if !isValidAdsName(name) {
		return templatepkg.ErrValidation
	}
	adsDir, err := s.adsDirValue(ctx)
	if err != nil {
		return err
	}
	// SaveFile re-checks the relpath whitelist (assertEditable → isSafeRelpath
	// + .js) and runs the server-code guard (hasServerCode →
	// template_file_rejected) before writeVersion, so a rejected save writes
	// nothing.
	_, err = s.pkg.SaveFile(ctx, dir, adsRelpath(name, adsDir), content)
	return err
}

// DeleteAds deletes one ad script (v11 deleteAds): the name whitelist, then the
// file-existence check (missing → not_found), then a new immutable version that
// omits the file via templatepkg's writeVersion.
func (s *Service) DeleteAds(ctx context.Context, dir, name string) error {
	if !isValidAdsName(name) {
		return templatepkg.ErrValidation
	}
	adsDir, err := s.adsDirValue(ctx)
	if err != nil {
		return err
	}
	// DeleteFile re-checks the relpath whitelist, maps a missing file to
	// not_found, and writes the new version that omits the file.
	_, err = s.pkg.DeleteFile(ctx, dir, adsRelpath(name, adsDir))
	return err
}

// adsDirValue resolves the configured ad-script directory and applies the
// "ads" fallback for an empty/invalid name (v11 validAdsDir). A nil resolver
// behaves as "not configured" (→ "ads"); a resolver error propagates.
func (s *Service) adsDirValue(ctx context.Context) (string, error) {
	raw := ""
	if s.adsDir != nil {
		v, err := s.adsDir.AdsDir(ctx)
		if err != nil {
			return "", err
		}
		raw = v
	}
	if !isValidName(raw) {
		return "ads", nil
	}
	return raw, nil
}

// resolveURL returns the optional public URL for one entry, or nil when no
// resolver is wired or it fails (v11 publicUrl returns null on any failure).
func (s *Service) resolveURL(ctx context.Context, dir, relpath string) *string {
	if s.publicURL == nil {
		return nil
	}
	u, err := s.publicURL.PublicURL(ctx, dir, relpath)
	if err != nil || u == "" {
		return nil
	}
	return &u
}
