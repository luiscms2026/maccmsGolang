// Package page holds the typed page model shared by the internal page API
// client and the html/template renderer.
//
// The SSR process never talks to business storage or the admin backend; the
// page model is the only rendering input and always arrives via the frontend
// internal page API.
package page

import (
	"html/template"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/i18n"
)

// Model is the typed page model returned by the internal page API on a "miss".
type Model struct {
	Language    *i18n.Routing `json:"language,omitempty"`
	Template    string        `json:"template"`
	Title       string        `json:"title"`
	Description string        `json:"description,omitempty"`
	Keywords    string        `json:"keywords,omitempty"`
	Canonical   string        `json:"canonical,omitempty"`
	Robots      string        `json:"robots,omitempty"`
	// NoStore marks a page that must be served with Cache-Control: no-store
	// (v11 VerifyWall::page).
	NoStore bool `json:"no_store,omitempty"`
	Data    Data `json:"data"`
}

// Data is the first-screen content used by the template. It must not require
// JavaScript to be visible or to navigate.
type Data struct {
	Actors *ActorData `json:"actors,omitempty"`
	Items  []Item     `json:"items,omitempty"`
	Prev   string     `json:"prev,omitempty"`
	Next   string     `json:"next,omitempty"`
	// Verify is the verification-wall page model (v11 VerifyWall::page). It is
	// non-nil only for the content-list verify wall miss.
	Verify *VerifyData `json:"verify,omitempty"`
	// ChannelNav is the pre-rendered channel_strip HTML (site chrome nav),
	// produced by the server's ChannelNavRenderer and carried verbatim. It is
	// server-generated markup already escaped by html/template, so it is marked
	// safe here (not user content).
	ChannelNav template.HTML `json:"channel_nav,omitempty"`
}

// VerifyData is the theme verify-wall page model (v11 VerifyWall::page).
type VerifyData struct {
	SiteName     string `json:"site_name,omitempty"`
	Lang         string `json:"lang,omitempty"`
	VerifyType   string `json:"verify_type,omitempty"`
	VerifyCookie string `json:"verify_cookie,omitempty"`
	Title        string `json:"title,omitempty"`
}

// Item is one entry in a list rendered server-side.
type Item struct {
	Title string `json:"title"`
	URL   string `json:"url,omitempty"`
}
