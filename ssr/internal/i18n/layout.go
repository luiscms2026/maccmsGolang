package i18n

import (
	"bytes"
	"encoding/json"
	"errors"
	"html/template"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

// Routing is the language policy from pages/resolve. Enabled is a list of
// site languages, not the (usually smaller) set of available translations.
type Routing struct {
	Lang    string   `json:"lang"`
	Default string   `json:"default"`
	Enabled []string `json:"enabled"`
	Theme   string   `json:"theme"`
	Routed  bool     `json:"routed"`
}

// Prefix returns the content URL prefix, not the language of a fallback record.
func (r *Routing) Prefix(lang string) string {
	def := Default
	if r != nil && Supported(r.Default) {
		def = r.Default
	}
	if !Supported(lang) || lang == def {
		return ""
	}
	return "/" + lang
}

func (r Routing) Normalize() Routing {
	if !Supported(r.Default) {
		r.Default = Default
	}
	if !Supported(r.Lang) {
		r.Lang = r.Default
	}
	var enabled []string
	for _, lang := range r.Enabled {
		if Supported(lang) && !slices.Contains(enabled, lang) {
			enabled = append(enabled, lang)
		}
	}
	if !slices.Contains(enabled, r.Default) {
		enabled = append([]string{r.Default}, enabled...)
	}
	if len(r.Enabled) == 0 && !slices.Contains(enabled, r.Lang) {
		enabled = append(enabled, r.Lang)
	}
	if !slices.Contains(enabled, r.Lang) {
		r.Lang = r.Default
	}
	r.Enabled = enabled
	if r.Theme != "kanju" && r.Theme != "lulu" {
		r.Theme = "default"
	}
	return r
}

var root = template.Must(template.New("layout").Parse(`<html lang="{{.Lang}}"{{if eq .Theme "default"}}{{if .Routed}} data-lang-routed="1"{{end}}{{else if ne .Lang .Default}} data-k-url-lang="{{.Lang}}"{{end}}>`))
var assets = template.Must(template.New("assets").Parse(`{{if ne .Theme "default"}}<script>window.{{if eq .Theme "kanju"}}__kanjuI18nRouting{{else}}__luluI18nRouting{{end}} = {default: {{.Default}}, enabled: {{.Enabled}}};</script>
<script src="/theme/{{.Theme}}/asset/js/app-i18n-{{.Lang}}.js?v={{if eq .Theme "kanju"}}1797611200{{else}}1797620100{{end}}" defer></script>
{{end}}`))

// Document composes only the trusted document shell. Never run text
// substitutions over rendered titles, attributes, scripts or user content.
func Document(w io.Writer, r Routing, render func(io.Writer) error) error {
	var b bytes.Buffer
	if err := render(&b); err != nil {
		return err
	}
	before, rest, ok := bytes.Cut(b.Bytes(), []byte("<html lang="))
	if !ok {
		return errors.New("i18n: missing document root")
	}
	_, rest, ok = bytes.Cut(rest, []byte(">"))
	if !ok {
		return errors.New("i18n: invalid document root")
	}
	head, body, ok := bytes.Cut(rest, []byte("</head>"))
	if !ok {
		return errors.New("i18n: missing document head")
	}
	r = r.Normalize()
	if _, err := w.Write(before); err != nil {
		return err
	}
	if err := root.Execute(w, r); err != nil {
		return err
	}
	if _, err := w.Write(head); err != nil {
		return err
	}
	if err := assets.Execute(w, r); err != nil {
		return err
	}
	if _, err := io.WriteString(w, "</head>"); err != nil {
		return err
	}
	_, err := w.Write(body)
	return err
}

var scripts = func() map[string][]byte {
	packs := load[map[string]json.RawMessage]("client.json")
	out := make(map[string][]byte)
	for key, data := range packs {
		theme, lang, ok := strings.Cut(key, "/")
		if !ok || !Supported(lang) {
			continue
		}
		// Re-encode trusted message data so no JavaScript from source assets is run.
		msg, err := json.Marshal(map[string]json.RawMessage{lang: data})
		if err != nil {
			panic(err)
		}
		js := "window.__kanjuMsg=" + string(msg) + ";\n"
		if theme == "kanju" {
			ext, err := json.Marshal(packs["l10n"])
			if err != nil {
				panic(err)
			}
			js += "window.__kanjuMsgL10N=" + string(ext) + ";\n"
		}
		out["/theme/"+theme+"/asset/js/app-i18n-"+lang+".js"] = []byte(js)
	}
	return out
}()

// ServeAsset is deliberately an exact allowlist, not a filesystem handler.
func ServeAsset(w http.ResponseWriter, r *http.Request) bool {
	body, ok := scripts[r.URL.Path]
	if !ok {
		return false
	}
	if r.Method != "GET" && r.Method != "HEAD" {
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusMethodNotAllowed)
		return true
	}
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	if r.Method == "GET" {
		_, _ = w.Write(body)
	}
	return true
}
