package membernav

// Inline SVG bodies reproduced verbatim from the v11 icon fragments
// page-builder-kit/components/member/member_nav/icons/*.inline.twig. The owning
// block template renders each icon through the shared component_icon.twig
// wrapper in mode "inline" (component: 'member_nav', class: 'member-nav__svg'),
// so each fragment is a fixed <svg> body using currentColor with no aria
// attribute (the wrapper <span class="ts-icon ..."> owns role/aria). These are
// compile-time constants (designer-inert assets): they carry no user input and
// no interpolation, so emitting them as template.HTML is safe.

const (
	iconHomeSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M15 21v-8a1 1 0 0 0-1-1h-4a1 1 0 0 0-1 1v8"/>
  <path d="M3 10a2 2 0 0 1 .709-1.528l7-5.999a2 2 0 0 1 2.582 0l7 5.999A2 2 0 0 1 21 10v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2z"/>
</svg>`

	iconIDCardSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M16 10h2"/>
  <path d="M16 14h2"/>
  <path d="M6.17 15a3 3 0 0 1 5.66 0"/>
  <circle cx="9" cy="11" r="2"/>
  <rect x="2" y="5" width="20" height="14" rx="2"/>
</svg>`

	iconBellSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9"/>
  <path d="M10.3 21a1.94 1.94 0 0 0 3.4 0"/>
</svg>`

	iconUsersSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/>
  <circle cx="9" cy="7" r="4"/>
  <path d="M22 21v-2a4 4 0 0 0-3-3.87"/>
  <path d="M16 3.13a4 4 0 0 1 0 7.75"/>
</svg>`

	iconFavSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M19 21l-7-5-7 5V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2z"/>
</svg>`

	iconHistorySVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/>
  <path d="M3 3v5h5"/>
  <path d="M12 7v5l4 2"/>
</svg>`

	iconWalletSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M19 7V4a1 1 0 0 0-1-1H5a2 2 0 0 0 0 4h15a1 1 0 0 1 1 1v4h-3a2 2 0 0 0 0 4h3a1 1 0 0 0 1-1v-2.3"/>
  <path d="M3 5v14a2 2 0 0 0 2 2h15a1 1 0 0 0 1-1v-4"/>
</svg>`

	iconReceiptSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M4 2v20l2-1 2 1 2-1 2 1 2-1 2 1 2-1 2 1V2l-2 1-2-1-2 1-2-1-2 1-2-1-2 1Z"/>
  <path d="M8 10h8"/>
  <path d="M8 14h5"/>
</svg>`
)

// iconSVGBy maps a component_icon name (the template.twig `icon` field) to its
// inline SVG body. An unknown name yields "" (the shared wrapper would render
// nothing in v11 for a missing icon).
var iconSVGBy = map[string]string{
	"icon-home":    iconHomeSVG,
	"icon-id-card": iconIDCardSVG,
	"icon-bell":    iconBellSVG,
	"icon-users":   iconUsersSVG,
	"icon-fav":     iconFavSVG,
	"icon-history": iconHistorySVG,
	"icon-wallet":  iconWalletSVG,
	"icon-receipt": iconReceiptSVG,
}
