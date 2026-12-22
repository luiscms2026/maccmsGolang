package authpage

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func render(t *testing.T, cfg Config) string {
	t.Helper()
	var buf bytes.Buffer
	if err := Render(&buf, cfg); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return buf.String()
}

func TestComponentIdentity(t *testing.T) {
	m := Component()
	if m.ID != "auth_page" {
		t.Fatalf("id = %q, want auth_page", m.ID)
	}
	if m.Kind != "member" {
		t.Fatalf("kind = %q, want member", m.Kind)
	}
	if len(m.Props) != 8 {
		t.Fatalf("props len = %d, want 8", len(m.Props))
	}
}

func TestDefaultsAndValidate(t *testing.T) {
	p := DefaultProps()
	if p.Panel != "login" || p.Layout != "split" || p.ShowHero == nil || *p.ShowHero != true {
		t.Fatalf("defaults = %+v", p)
	}
	if err := DefaultProps().Validate(); err != nil {
		t.Fatalf("validate defaults: %v", err)
	}
	if err := (Props{Panel: "bogus", Layout: "split"}).Validate(); err == nil {
		t.Fatal("validate bogus panel: want error")
	}
}

func TestResolvePageTitleDesc(t *testing.T) {
	if title, lang := resolvePageTitle(Props{Panel: "login"}); title != "登录" || lang != "string_login" {
		t.Fatalf("login title = (%q, %q)", title, lang)
	}
	if title, lang := resolvePageTitle(Props{Panel: "findpass"}); title != "找回密码" || lang != "user_ylwtzhmm" {
		t.Fatalf("findpass title = (%q, %q)", title, lang)
	}
	if desc, _ := resolvePageDesc(Props{Panel: "login"}); desc != "登录即可收藏、评论与同步观看记录" {
		t.Fatalf("login desc = %q", desc)
	}
}

func TestResolveBanners(t *testing.T) {
	banner, bannerM := resolveBanners(DefaultProps(), Context{PathTpl: "/theme"}, nil)
	if !strings.Contains(banner, "auth-login-hero.webp") || !strings.Contains(bannerM, "auth-login-banner.webp") {
		t.Fatalf("default banners = (%q, %q)", banner, bannerM)
	}
	banner, _ = resolveBanners(Props{HeroImage: "custom.jpg"}, Context{PathTpl: "/theme"}, &Resolvers{ImgURL: func(p string) string { return "https://cdn/" + p }})
	if banner != "https://cdn/custom.jpg" {
		t.Fatalf("hero image resolve = %q", banner)
	}
}

func TestRenderLogin(t *testing.T) {
	out := render(t, Config{
		Props: DefaultProps(),
		Resolvers: &Resolvers{
			AuthForm: func(w io.Writer, expandInvite bool) error {
				_, err := w.Write([]byte("<authform/>"))
				return err
			},
		},
	})

	if !strings.Contains(out, `data-auth-page`) || !strings.Contains(out, `data-auth-panel="login"`) {
		t.Fatalf("page shell missing: %s", out)
	}
	if !strings.Contains(out, "auth-page--split") {
		t.Fatalf("layout missing: %s", out)
	}
	if !strings.Contains(out, "<authform/>") {
		t.Fatalf("auth form missing: %s", out)
	}
	if !strings.Contains(out, `data-auth-page-panel="findpass" hidden`) {
		t.Fatalf("findpass panel must be hidden: %s", out)
	}
}

func TestRenderFindpass(t *testing.T) {
	out := render(t, Config{
		Props: Props{Panel: "findpass", ShowHero: BoolPtr(true), Layout: "split"},
		Resolvers: &Resolvers{
			FindpassForm: func(w io.Writer) error { _, err := w.Write([]byte("<findpass/>")); return err },
			MsgChannels:  func() MsgChannels { return MsgChannels{Email: true} },
			URL:          func(route string) string { return "/" + route },
		},
	})
	if !strings.Contains(out, "<findpass/>") {
		t.Fatalf("findpass form missing: %s", out)
	}
	if !strings.Contains(out, "邮箱找回") {
		t.Fatalf("email alt link missing: %s", out)
	}
}

func TestEscaping(t *testing.T) {
	out := render(t, Config{
		Props: Props{Panel: "login", ShowHero: BoolPtr(true), Layout: "split", HeroTitle: `<script>alert(1)</script>`},
		Resolvers: &Resolvers{
			Langs: func() []Lang { return []Lang{{Code: `<script>x</script>`, Label: "中文"}} },
		},
	})
	if strings.Contains(out, `<script>`) {
		t.Fatal("values must be HTML-escaped")
	}
}
