package render

import (
	"bytes"
	"fmt"
	"io"

	"github.com/luiscms2026/maccmsGolang/ssr/internal/page"
)

func pictures(items []page.Item) []string {
	var urls []string
	for _, item := range items {
		if item.Pic != "" {
			urls = append(urls, item.Pic)
		}
	}
	return urls
}

func renderPublic(out io.Writer, theme, name string, model page.Model) error {
	var render func(io.Writer, string, page.Model) error
	switch theme {
	case "default":
		render = renderDefault
	case "kanju":
		render = renderKanju
	case "lulu":
		render = renderLulu
	default:
		return fmt.Errorf("%w: %s", ErrUnknownTemplate, model.Template)
	}
	if name == "vod_copyright" {
		return templates.ExecuteTemplate(out, "vod-copyright", model)
	}
	var document bytes.Buffer
	if err := render(&document, name, model); err != nil {
		return err
	}
	_, body, ok := bytes.Cut(document.Bytes(), []byte("</head>"))
	if !ok {
		return fmt.Errorf("missing head: %s", model.Template)
	}
	opening, content, ok := bytes.Cut(body, []byte(">"))
	if !ok || !bytes.HasPrefix(bytes.TrimSpace(opening), []byte("<body")) {
		return fmt.Errorf("missing body: %s", model.Template)
	}
	if err := templates.ExecuteTemplate(out, "public-head", model); err != nil {
		return err
	}
	if _, err := out.Write(opening); err != nil {
		return err
	}
	if err := templates.ExecuteTemplate(out, "public-links", model); err != nil {
		return err
	}
	_, err := out.Write(content)
	return err
}
