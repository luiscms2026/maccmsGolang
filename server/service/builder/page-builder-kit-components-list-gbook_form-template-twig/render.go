package gbookform

import (
	"embed"
	"html/template"
	"io"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// avatarView is the rendered avatar state (portrait img / letter / guest).
type avatarView struct {
	PortraitSrc string
	Letter      string
	Guest       bool
}

// view is the template data model.
type view struct {
	ShowHint      bool
	UID           string
	Avatar        avatarView
	ActionURL     string
	LoginRequired bool
	CSRF          string
	VerifyOn      bool
}

// Render executes the gbook_form template into w for cfg. It mirrors the v11
// template: show_hint (`is not defined` → true), the avatar (portrait / letter
// / guest), the 我要留言 title, the optional hint, and the POST form (csrf,
// gbook_content, optional captcha, submit). Every dynamic value is escaped
// contextually by html/template. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()

	showHint := DefaultHint
	if p.ShowHint != nil {
		showHint = *p.ShowHint
	}

	av := avatarView{Guest: true}
	if cfg.Context.User.UserID > 0 {
		if cfg.Context.User.UserPortrait != "" {
			src := cfg.Context.User.UserPortrait
			if cfg.Resolvers != nil && cfg.Resolvers.ImgURL != nil {
				src = cfg.Resolvers.ImgURL(src)
			}
			av = avatarView{PortraitSrc: src}
		} else {
			av = avatarView{Letter: firstRune(cfg.Context.User.UserName)}
		}
	}

	actionURL := ""
	if cfg.Resolvers != nil && cfg.Resolvers.ActionURL != nil {
		actionURL = cfg.Resolvers.ActionURL()
	}
	verifyOn := false
	if cfg.Resolvers != nil && cfg.Resolvers.VerifyOn != nil {
		verifyOn = cfg.Resolvers.VerifyOn()
	}

	return tmpl.Execute(w, view{
		ShowHint:      showHint,
		UID:           p.UID,
		Avatar:        av,
		ActionURL:     actionURL,
		LoginRequired: cfg.Context.LoginRequired,
		CSRF:          cfg.Context.CSRF,
		VerifyOn:      verifyOn,
	})
}

// firstRune returns the first rune of s, falling back to 会 (the v11
// `user_name|default('会')|slice(0, 1)` placeholder).
func firstRune(s string) string {
	for _, r := range s {
		return string(r)
	}
	return "会"
}
