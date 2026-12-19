package apptopchrome

import (
	"embed"
	"encoding/json"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

// jsonEncode marshals a string to its JSON representation (quoted, escaped),
// used for the data-lang-vars attribute (v11 `_uname|json_encode`).
func jsonEncode(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return `""`
	}
	return string(b)
}

var headerTmpl = template.Must(
	template.New("template.html").Funcs(template.FuncMap{
		"jsonEncode": jsonEncode,
	}).ParseFS(templateFS, "template.html"),
)

// Render executes the app_top_chrome header template into w. The Data fields
// are escaped contextually by html/template (text, attributes and URLs), so
// untrusted brand/logo/label/user values cannot inject markup or unsafe URL
// schemes.
func Render(w io.Writer, d Data) error {
	return headerTmpl.Execute(w, d)
}
