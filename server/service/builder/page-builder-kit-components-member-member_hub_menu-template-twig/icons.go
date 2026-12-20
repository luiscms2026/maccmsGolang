package memberhubmenu

// Inline SVG bodies reproduced verbatim from the v11 icon fragments
// page-builder-kit/components/member/member_hub_menu/icons/*.inline.twig. The
// owning block template renders each icon through the shared
// component_icon.twig wrapper in mode "inline" (component: 'member_hub_menu',
// class: 'member-hub-menu__svg' / 'member-hub-menu__arrow'), so each fragment
// is a fixed <svg> body using currentColor with no aria attribute (the wrapper
// <span class="ts-icon ..."> owns role/aria). These are compile-time constants
// (designer-inert assets): they carry no user input and no interpolation, so
// emitting them as template.HTML is safe.

const (
	iconWalletSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M19 7V4a1 1 0 0 0-1-1H5a2 2 0 0 0 0 4h15a1 1 0 0 1 1 1v4h-3a2 2 0 0 0 0 4h3a1 1 0 0 0 1-1v-2.3"/>
  <path d="M3 5v14a2 2 0 0 0 2 2h15a1 1 0 0 0 1-1v-4"/>
</svg>`

	iconReceiptSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M4 2v20l2-1 2 1 2-1 2 1 2-1 2 1 2-1 2 1V2l-2 1-2-1-2 1-2-1-2 1-2-1-2 1Z"/>
  <path d="M8 10h8"/>
  <path d="M8 14h5"/>
</svg>`

	iconBagSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M6 2 3 6v14a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2V6l-3-4Z"/>
  <path d="M3 6h18"/>
  <path d="M16 10a4 4 0 0 1-8 0"/>
</svg>`

	iconCalendarSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M8 2v4"/>
  <path d="M16 2v4"/>
  <rect width="18" height="18" x="3" y="4" rx="2"/>
  <path d="M3 10h18"/>
  <path d="m9 16 2 2 4-4"/>
</svg>`

	iconBellSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M6 8a6 6 0 0 1 12 0c0 7 3 9 3 9H3s3-2 3-9"/>
  <path d="M10.3 21a1.94 1.94 0 0 0 3.4 0"/>
</svg>`

	iconFavSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M19 21l-7-5-7 5V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2z"/>
</svg>`

	iconHistorySVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/>
  <path d="M3 3v5h5"/>
  <path d="M12 7v5l4 2"/>
</svg>`

	iconIDCardSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M16 10h2"/>
  <path d="M16 14h2"/>
  <path d="M6.17 15a3 3 0 0 1 5.66 0"/>
  <circle cx="9" cy="11" r="2"/>
  <rect x="2" y="5" width="20" height="14" rx="2"/>
</svg>`

	iconUserPlusSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/>
  <circle cx="9" cy="7" r="4"/>
  <line x1="19" x2="19" y1="8" y2="14"/>
  <line x1="22" x2="16" y1="11" y2="11"/>
</svg>`

	chevronRightSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M9 18l6-6-6-6"/>
</svg>`
)

// iconSVGBy maps a component_icon name (the template.twig `icon` field and the
// chevron-right arrow) to its inline SVG body. An unknown name yields "" (the
// shared wrapper would render nothing in v11 for a missing icon).
var iconSVGBy = map[string]string{
	"icon-wallet":    iconWalletSVG,
	"icon-receipt":   iconReceiptSVG,
	"icon-bag":       iconBagSVG,
	"icon-calendar":  iconCalendarSVG,
	"icon-bell":      iconBellSVG,
	"icon-fav":       iconFavSVG,
	"icon-history":   iconHistorySVG,
	"icon-id-card":   iconIDCardSVG,
	"icon-user-plus": iconUserPlusSVG,
	"chevron-right":  chevronRightSVG,
}
