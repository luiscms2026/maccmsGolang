package pagebuilder

import (
	"io"

	memberprofilecard "github.com/flipped-aurora/gin-vue-admin/server/service/builder/page-builder-kit-components-member-member_profile_card-template-twig"
)

// This file is the pagebuilder runtime entry for the member_profile_card
// component (PB74). member_profile_card is a member block (palette: false) that
// renders the member-center profile card (logged-in name + group + avatar, or
// the guest login prompt). Its template package already existed; this entry
// bridges the JSON-shaped block ({"component":"member_profile_card"}) to the
// typed memberprofilecard component and passes the resolved member user +
// resolvers as runtime values. member_profile_card has no designer props.

// MemberProfileCardRuntime carries the resolved member user and SSR resolvers
// the member_profile_card template delegates to.
type MemberProfileCardRuntime struct {
	// User is the resolved member user (user.user_id/user_name/group).
	User memberprofilecard.User
	// URL mirrors mac_url(action).
	URL func(action string) string
	// Avatar renders the shared user_avatar partial for (uid, class, size).
	Avatar func(uid int64, class string, size int) string
}

// RenderMemberProfileCard renders one member_profile_card block (JSON-shaped)
// into w using the memberprofilecard component. The block has no designer
// props; rt supplies the resolved user and resolvers.
func RenderMemberProfileCard(w io.Writer, block map[string]any, rt MemberProfileCardRuntime) error {
	return memberprofilecard.Render(w, memberprofilecard.Config{
		Props: memberprofilecard.DefaultProps(),
		User:  rt.User,
		Resolvers: &memberprofilecard.Resolvers{
			URL:    rt.URL,
			Avatar: rt.Avatar,
		},
	})
}

// FindMemberProfileCardBlock returns the first member_profile_card block in a
// page tree across all six regions.
func FindMemberProfileCardBlock(page map[string]any) map[string]any {
	regions, _ := page["regions"].(map[string]any)
	for _, name := range RegionNames {
		for _, v := range regionBlocks(regions, name) {
			if b, ok := asBlock(v); ok && blockComponent(b) == "member_profile_card" {
				return b
			}
		}
	}
	return nil
}

// RenderMemberProfileCardPage renders the member_profile_card block of a page
// tree (the preset/page-tree -> HTML entry).
func RenderMemberProfileCardPage(w io.Writer, page map[string]any, rt MemberProfileCardRuntime) (bool, error) {
	block := FindMemberProfileCardBlock(page)
	if block == nil {
		return false, nil
	}
	return true, RenderMemberProfileCard(w, block, rt)
}
