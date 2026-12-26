package render_test

import (
	"io"
	"strings"
	"testing"
	"unicode"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/i18n"
	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
	"github.com/luiscms2026/maccmsGolang/ssr/internal/render"
	da "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/html-art-read-twig"
	dm "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/default/html-manga-chapter-twig"
	ka "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/html-art-read-twig"
	km "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/kanju/html-manga-chapter-twig"
	la "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/html-art-read-twig"
	lm "github.com/luiscms2026/maccmsGolang/ssr/internal/render/templates/lulu/html-manga-chapter-twig"
)

func TestLocalizedShell(t *testing.T) {
	for _, theme := range []string{"default", "kanju", "lulu"} {
		for _, path := range []string{"actor/index", "actor/detail", "public/verify"} {
			t.Run(theme+"/"+path, func(t *testing.T) {
				t.Parallel()
				p := page.Model{Template: theme + "/" + path, Language: &i18n.Routing{Lang: "en", Default: "en", Enabled: []string{"en", "fr"}, Routed: true}, Data: page.Data{Actors: &page.ActorData{Actor: &page.ActorCard{Name: "Alex", Birthday: "2000"}}, Verify: &page.VerifyData{SiteName: "Cinema"}}}
				var b strings.Builder
				if err := render.Render(&b, p); err != nil {
					t.Fatal(err)
				}
				got := b.String()
				if strings.Contains(got, "data-k-url-lang") || strings.Contains(got, `href="/en"`) || strings.Contains(got, `href="/en/actor"`) {
					t.Error("default language given a prefix")
				}
				noHan(t, got)
			})
		}
	}
}

func noHan(t *testing.T, s string) {
	t.Helper()
	for _, line := range strings.Split(s, "\n") {
		if strings.IndexFunc(line, func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0 {
			t.Errorf("untranslated: %.240s", line)
		}
	}
}

func TestChapterFirstScreen(t *testing.T) {
	for name, run := range map[string]func(io.Writer) error{
		"default/art": func(w io.Writer) error {
			return da.Render(w, da.ReadPage{Lang: "en", Read: da.Read{Page: 7, Restricted: true}})
		},
		"kanju/art": func(w io.Writer) error {
			return ka.Render(w, ka.Page{Lang: "en", ReadPage: ka.ReadPage{Page: 7, Restricted: true}})
		},
		"lulu/art": func(w io.Writer) error {
			return la.Render(w, la.ReadPage{Lang: "en", Read: la.Read{Page: 7, Restricted: true}})
		},
		"default/manga": func(w io.Writer) error { return dm.Render(w, dm.Page{Lang: "en", Chapter: dm.Chapter{Nid: 7}}) },
		"kanju/manga":   func(w io.Writer) error { return km.Render(w, km.ChapterPage{Lang: "en", Chapter: km.Chapter{NID: 7}}) },
		"lulu/manga":    func(w io.Writer) error { return lm.Render(w, lm.ChapterPage{Lang: "en", Chapter: lm.Chapter{NID: 7}}) },
	} {
		t.Run(name, func(t *testing.T) {
			var b strings.Builder
			if err := run(&b); err != nil {
				t.Fatal(err)
			}
			s := b.String()
			noHan(t, s)
			if !strings.Contains(s, "<title>Chapter 7") || strings.Count(s, "Chapter 7") < 2 {
				t.Errorf("chapter label missing: %.550s", s)
			}
		})
	}
}
