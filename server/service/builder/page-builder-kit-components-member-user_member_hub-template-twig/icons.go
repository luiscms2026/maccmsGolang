package usermemberhub

// Inline SVG bodies reproduced verbatim from the v11 icon fragments the owning
// template.twig renders through the shared component_icon.twig wrapper in mode
// "inline". Two icon packs are referenced:
//
//   - user_member_hub (48x48 viewBox, page-builder-kit/components/member/
//     user_member_hub/icons/*.inline.twig): vip / coins / checkin / bell /
//     benefits / profile / points / invite;
//   - member_hub_menu (24x24 viewBox, page-builder-kit/components/member/
//     member_hub_menu/icons/*.inline.twig): chevron-right / icon-history /
//     icon-fav / icon-receipt.
//
// Each fragment is a fixed <svg> body using currentColor with no aria
// attribute (the wrapper <span class="ts-icon ..."> owns role/aria). These are
// compile-time constants (designer-inert assets): they carry no user input and
// no interpolation, so emitting them as template.HTML is safe. The pack
// boundary does not affect the lookup: the two packs share no icon name, so a
// single flat map keyed by icon name is unambiguous (user_member_hub's own
// icon-fav/channel-* fragments are not referenced by this template).

const (
	vipSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48" fill="none">
<path d="m24 5 5.6 11.4L42 18.2l-9 8.8 2.1 12.4L24 33.5 12.9 39.4 15 27l-9-8.8 12.4-1.8L24 5Z" stroke="currentColor" stroke-width="2.8" stroke-linejoin="round"/>
</svg>`

	coinsSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48" fill="none">
<circle cx="16" cy="16" r="12" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"/>
<path d="M36.18 20.74A12 12 0 1 1 20.68 36" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"/>
<path d="M14 12h2v8" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"/>
<path d="m33.42 27.76 1.4 1.42-5.64 5.64" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`

	checkinSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48" fill="none">
<rect x="8" y="10" width="32" height="31" rx="4" stroke="currentColor" stroke-width="3"/>
<path d="M15 6v8M33 6v8M8 19h32M17 29l4 4 10-10" stroke="currentColor" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"/>
</svg>`

	bellSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48" fill="none">
<path d="M12 32h24l-2.5-4V20a9.5 9.5 0 0 0-19 0v8L12 32Z" stroke="currentColor" stroke-width="3" stroke-linejoin="round"/>
<path d="M20 37a4 4 0 0 0 8 0" stroke="currentColor" stroke-width="3" stroke-linecap="round"/>
</svg>`

	benefitsSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48" fill="none">
<path d="M13 7.5h22a3 3 0 0 1 3 3v30L24 33l-14 7.5v-30a3 3 0 0 1 3-3Z" stroke="currentColor" stroke-width="3" stroke-linejoin="round"/>
</svg>`

	profileSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48" fill="none">
<path d="M24 6 28.5 10l6.2-.2 2.1 5.8 5.2 3.2-2.1 5.8 2.1 5.8-5.2 3.2-2.1 5.8-6.2-.2L24 43l-4.5-4.6-6.2.2-2.1-5.8L6 29.6l2.1-5.8L6 18l5.2-3.2 2.1-5.8 6.2.2L24 6Z" stroke="currentColor" stroke-width="3" stroke-linejoin="round"/>
<circle cx="24" cy="24" r="4" stroke="currentColor" stroke-width="3"/>
</svg>`

	pointsSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48" fill="none">
<path d="M10 13h20a4 4 0 0 1 4 4v21H14a4 4 0 0 1-4-4V13Z" stroke="currentColor" stroke-width="3" stroke-linejoin="round"/>
<path d="M34 18h4a4 4 0 0 1 4 4v16H14M18 22h10M18 29h7" stroke="currentColor" stroke-width="3" stroke-linecap="round"/>
</svg>`

	inviteSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 48 48" fill="none">
<path d="M10 12h28a4 4 0 0 1 4 4v17a4 4 0 0 1-4 4H23l-8 6v-6h-5a4 4 0 0 1-4-4V16a4 4 0 0 1 4-4Z" stroke="currentColor" stroke-width="3" stroke-linejoin="round"/>
<path d="M16 23h.01M24 23h.01M32 23h.01" stroke="currentColor" stroke-width="4" stroke-linecap="round"/>
</svg>`

	chevronRightSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M9 18l6-6-6-6"/>
</svg>`

	iconHistorySVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M3 12a9 9 0 1 0 9-9 9.75 9.75 0 0 0-6.74 2.74L3 8"/>
  <path d="M3 3v5h5"/>
  <path d="M12 7v5l4 2"/>
</svg>`

	iconFavSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M19 21l-7-5-7 5V5a2 2 0 0 1 2-2h10a2 2 0 0 1 2 2z"/>
</svg>`

	iconReceiptSVG = `<svg focusable="false" xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round">
  <path d="M4 2v20l2-1 2 1 2-1 2 1 2-1 2 1 2-1 2 1V2l-2 1-2-1-2 1-2-1-2 1-2-1-2 1Z"/>
  <path d="M8 10h8"/>
  <path d="M8 14h5"/>
</svg>`
)

// iconSVGBy maps a component_icon name to its inline SVG body. An unknown name
// yields "" (the shared wrapper would render nothing in v11 for a missing
// icon fragment).
var iconSVGBy = map[string]string{
	"vip":           vipSVG,
	"coins":         coinsSVG,
	"checkin":       checkinSVG,
	"bell":          bellSVG,
	"benefits":      benefitsSVG,
	"profile":       profileSVG,
	"points":        pointsSVG,
	"invite":        inviteSVG,
	"chevron-right": chevronRightSVG,
	"icon-history":  iconHistorySVG,
	"icon-fav":      iconFavSVG,
	"icon-receipt":  iconReceiptSVG,
}
