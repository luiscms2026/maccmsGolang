package templateads

// This file mirrors the path/name whitelist v11 shares between the online-edit
// entry and the ad-script channel (TemplateFilePathGuard + TemplateListService).
// templatepkg and its storage sub-package keep their own private copies of the
// same checks; this package re-states the minimal set it needs (the ad name
// whitelist, the dir/ads_dir name whitelist and the pure path-safety check)
// rather than widening either package's surface.

// isValidName mirrors v11 TemplateListService::isValidName (and, for the ad
// name, TemplateFilePathGuard::isValidAdsName — the two regexes are the same
// ^[A-Za-z0-9_-]{1,60}\z). ASCII-only, so len(name) counts characters.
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

// isValidAdsName mirrors v11 TemplateFilePathGuard::isValidAdsName
// (^[A-Za-z0-9_-]{1,60}\z): the {name} from the URL must be a bare ASCII name
// with no dot (hence no `.js`/`.php` extension smuggling), no separator and no
// traversal segment.
func isValidAdsName(name string) bool {
	return isValidName(name)
}

// isSafeRelpath mirrors v11 TemplateFilePathGuard::isSafeRelpath: non-empty, no
// NUL byte, no backslash, no leading/trailing '/', and no empty/./.. segment. It
// is re-applied to manifest keys before ListAds exposes them, matching v11
// listAds' own guard.
func isSafeRelpath(relpath string) bool {
	if relpath == "" {
		return false
	}
	for i := 0; i < len(relpath); i++ {
		switch relpath[i] {
		case 0:
			return false
		case '\\':
			return false
		}
	}
	if relpath[0] == '/' || relpath[len(relpath)-1] == '/' {
		return false
	}
	start := 0
	for i := 0; i <= len(relpath); i++ {
		if i == len(relpath) || relpath[i] == '/' {
			seg := relpath[start:i]
			if seg == "" || seg == "." || seg == ".." {
				return false
			}
			start = i + 1
		}
	}
	return true
}

// adsRelpath mirrors v11 TemplateFilePathGuard::adsRelpath: the fixed
// asset/{ads_dir}/{name}.js key for an ad script. The caller must have already
// validated name (isValidAdsName) and adsDir (isValidName), so the result is
// always a safe single-level .js relpath.
func adsRelpath(name, adsDir string) string {
	return "asset/" + adsDir + "/" + name + ".js"
}
