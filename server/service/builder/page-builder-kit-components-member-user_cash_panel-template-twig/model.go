package usercashpanel

// Config is the full render input for user_cash_panel: the designer props
// (empty) and the controller/SSR-assigned site base path (maccms.path) used to
// build the data-api-base attribute.
type Config struct {
	Props Props `json:"props"`

	// Path is maccms.path (the site base path). The template renders
	// data-api-base = maccms.path + "api.php" (literal Twig concatenation, no
	// slash inserted). Empty defaults to "/", yielding "/api.php".
	Path string `json:"path,omitempty"`
}

// DefaultConfig returns the kit defaults: the component.json props (empty) and
// the site base path "/".
func DefaultConfig() Config {
	return Config{Props: DefaultProps(), Path: "/"}
}

// defaultPath is the kit fallback for an empty maccms.path (the same "/" the
// other page-builder components use for maccms.path).
const defaultPath = "/"

// normalizePath mirrors the render-time default for maccms.path: empty → "/".
func normalizePath(path string) string {
	if path == "" {
		return defaultPath
	}
	return path
}

// apiBase mirrors the v11 template's data-api-base="{{ maccms.path }}api.php":
// the literal concatenation of maccms.path and "api.php" (Twig concatenates the
// two without inserting a separator, so "/" → "/api.php" and "/sub/" →
// "/sub/api.php").
func apiBase(path string) string {
	return normalizePath(path) + "api.php"
}
