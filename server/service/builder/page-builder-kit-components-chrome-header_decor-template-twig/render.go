package headerdecor

import (
	"embed"
	"html/template"
	"io"
	"strconv"
	"strings"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// Data is the fully-resolved render context for the header_decor strip.
// Resolve builds it from Props + the banner1 slot HTML; every field is
// pre-computed so the template stays restricted (no custom funcs).
type Data struct {
	// Banner1HTML is the already-rendered, contextually-escaped output of the
	// theme_ads component for slot "banner1" — the Go equivalent of the v11
	// `{% include "page-builder-components/theme_ads/template.twig" with
	// {props:{slot:'banner1'}} %}` capture, which Twig marks safe. It is
	// emitted verbatim as trusted markup: the caller (SSR/theme layer) must
	// hand over the theme_ads render's escaped HTML, never raw user input.
	// Empty/whitespace means banner1 is off or not configured.
	Banner1HTML template.HTML
	// WidthSafe is the validated width ("100%", "60%", "480px", "2rem");
	// invalid widths have already been coerced to "100%" by Resolve.
	WidthSafe string
	// Full reports whether the strip spans the full width (WidthSafe=="100%").
	Full bool
	// Height is the clamped strip height in px ([0,800]).
	Height float64
	// ImageSrc is the resolved background-image URL; empty renders a blank
	// strip (no --image class, no background-image).
	ImageSrc string
}

// HasImage reports whether a background image is present.
func (d Data) HasImage() bool { return d.ImageSrc != "" }

// Banner1On mirrors the Twig `_b1_on = _b1_html|trim != empty`: banner1 is "on"
// only when its rendered HTML is non-whitespace.
func (d Data) Banner1On() bool { return strings.TrimSpace(string(d.Banner1HTML)) != "" }

// HeightPx mirrors the Twig `_h ~ 'px'`: the clamped height with trailing
// zeros dropped (72 -> "72", 72.5 -> "72.5").
func (d Data) HeightPx() string { return formatPx(d.Height) }

// HeightZero mirrors the Twig `_h == 0` guard.
func (d Data) HeightZero() bool { return d.Height == 0 }

// Resolve turns props + the banner1 slot HTML into the render model, mirroring
// the template.twig `{% set %}` chain. imgURL is the mac_url_img equivalent
// (the SSR/theme layer resolves a relative image path to a full URL); pass nil
// to return a non-prefixed value unchanged. It never mutates p.
func Resolve(p Props, banner1 template.HTML, imgURL func(string) string) Data {
	p = NormalizeProps(p)
	w := SafeWidth(p.Width)
	return Data{
		Banner1HTML: banner1,
		WidthSafe:   w,
		Full:        w == DefaultWidth,
		Height:      ClampHeight(*p.Height),
		ImageSrc:    ResolveImageSrc(p.Image, imgURL),
	}
}

// ResolveImageSrc mirrors the Twig `_src` derivation: trim, empty -> "", a
// http:// / https:// / // / / prefix passes through verbatim, otherwise the
// value is handed to mac_url_img (imgURL); a nil imgURL returns the raw value.
func ResolveImageSrc(img string, imgURL func(string) string) string {
	img = strings.TrimSpace(img)
	if img == "" {
		return ""
	}
	if hasURLPrefix(img) {
		return img
	}
	if imgURL != nil {
		return imgURL(img)
	}
	return img
}

// hasURLPrefix mirrors the v11 `starts with 'http://' / 'https://' / '//' / '/'`.
func hasURLPrefix(s string) bool {
	return strings.HasPrefix(s, "http://") ||
		strings.HasPrefix(s, "https://") ||
		strings.HasPrefix(s, "//") ||
		strings.HasPrefix(s, "/")
}

// formatPx mirrors PHP's float-to-string for the `_h ~ 'px'` concatenation:
// trailing zeros are dropped (72.0 -> "72").
func formatPx(f float64) string {
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// Render executes the header_decor template into w. Every field except the
// trusted Banner1HTML is escaped contextually by html/template (attributes and
// CSS url()), so an untrusted image/width value cannot inject markup or an
// unsafe scheme.
func Render(w io.Writer, d Data) error {
	return tmpl.Execute(w, d)
}
