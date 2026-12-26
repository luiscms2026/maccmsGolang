package imageurl

import (
	"html"
	"strings"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Purify preserves unresolved img sources on CMS writes. Never persist a
// proxy, CDN or site prefix: those are request-time presentation settings.
func Purify(body string) string { return fragment(body, nil) }

// Content implements content_img_url at the trusted Page API boundary.
// Migrated rows may not have passed through the current write sanitizer.
func (r Resolver) Content(body string) string { return fragment(r.protocol(body), r.resolve) }

// Text extracts a caption from an already purified fragment without
// including image URLs or markup in the automatically generated blurb.
func Text(clean string) string {
	z := xhtml.NewTokenizer(strings.NewReader(clean))
	var b strings.Builder
	for {
		switch z.Next() {
		case xhtml.ErrorToken:
			return b.String()
		case xhtml.TextToken:
			b.Write(z.Text())
		}
	}
}

func fragment(body string, resolve func(string) string) string {
	if !strings.Contains(body, "<") {
		return html.EscapeString(html.UnescapeString(body))
	}
	nodes, err := xhtml.ParseFragment(strings.NewReader(body), &xhtml.Node{Type: xhtml.ElementNode, Data: "div", DataAtom: atom.Div})
	if err != nil {
		return html.EscapeString(body)
	}
	var out strings.Builder
	var write func(*xhtml.Node)
	write = func(n *xhtml.Node) {
		if n.Type == xhtml.TextNode {
			out.WriteString(html.EscapeString(n.Data))
			return
		}
		if n.Type != xhtml.ElementNode || n.Namespace != "" {
			return
		}
		tag := n.Data
		switch tag {
		case "script", "style", "iframe", "object", "template", "noscript":
			return
		case "p", "br", "b", "strong", "i", "em", "u", "s", "strike", "ul", "ol", "li", "blockquote", "h1", "h2", "h3", "h4", "h5", "h6", "span", "div", "a", "img", "table", "thead", "tbody", "tr", "td", "th", "pre", "code":
		default:
			tag = ""
		}
		if tag != "" {
			var attrs strings.Builder
			hasSrc := false
			for _, a := range n.Attr {
				switch tag + "." + a.Key {
				case "img.src":
					a.Val = strings.TrimSpace(a.Val)
					if resolve != nil {
						a.Val = resolve(a.Val)
					}
					if a.Val == "" || !safeURL(a.Val, resolve == nil) || hasSrc {
						continue
					}
					hasSrc = true
				case "a.href":
					a.Val = strings.TrimSpace(a.Val)
					if !safeURL(a.Val, false) {
						continue
					}
				case "img.alt", "img.title", "img.width", "img.height", "a.title":
				default:
					continue
				}
				attrs.WriteString(` ` + a.Key + `="` + html.EscapeString(a.Val) + `"`)
			}
			if tag == "img" && !hasSrc {
				return
			}
			out.WriteString("<" + tag + attrs.String() + ">")
			if tag == "br" || tag == "img" {
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			write(c)
		}
		if tag != "" {
			out.WriteString("</" + tag + ">")
		}
	}
	for _, n := range nodes {
		write(n)
	}
	return out.String()
}
