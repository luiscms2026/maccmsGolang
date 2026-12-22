package paging

import (
	"embed"
	"html/template"
	"io"
	"strconv"
)

//go:embed template.html
var templateFS embed.FS

var tmpl = template.Must(template.ParseFS(templateFS, "template.html"))

// numView is one numbered-page link or ellipsis.
type numView struct {
	Label    string
	Href     template.URL
	Active   bool
	Ellipsis bool
}

// view is the template data model.
type view struct {
	WrapperClass string
	PageURL      string
	PageSP       string
	Cur          int
	Total        int
	Prev         int
	Next         int
	PrevDisabled bool
	NextDisabled bool
	PrevHref     template.URL
	NextHref     template.URL
	FirstHref    template.URL
	LastHref     template.URL
	Nums         []numView
	UID          string
}

// Resolvers bundles the SSR/shared concerns the template delegates to.
type Resolvers struct {
	// URLPage mirrors mac_url_page(page_url, page) → page href.
	URLPage func(pageURL string, page int) string
}

// Config is the full render input for paging.
type Config struct {
	Props     Props      `json:"props"`
	Pg        Pg         `json:"pg"`
	Resolvers *Resolvers `json:"-"`
}

// DefaultConfig returns the kit defaults.
func DefaultConfig() Config {
	return Config{Props: DefaultProps()}
}

// Render executes the paging template into w for cfg. It mirrors the v11
// template: the nav is emitted only when record_total > 0 and page_total > 1;
// page URLs resolve through mac_url_page (nil → empty href). The chevron icons
// are inlined. It performs no I/O beyond writing to w.
func Render(w io.Writer, cfg Config) error {
	p := cfg.Props.Normalize()
	pg := cfg.Pg

	if pg.RecordTotal <= 0 || pg.PageTotal <= 1 {
		return nil
	}

	cur := pg.PageCurrent
	if cur < 1 {
		cur = 1
	}
	total := pg.PageTotal
	prev := pg.PagePrev
	if prev < 1 {
		prev = 1
	}
	next := pg.PageNext
	if next < 1 {
		next = total
	}
	numMin := pg.PageNumMin
	if numMin < 1 {
		numMin = 1
	}
	numMax := pg.PageNumMax
	if numMax < 1 {
		numMax = total
	}
	pageURL := pg.PageURL

	urlPage := func(page int) string { return "" }
	if cfg.Resolvers != nil && cfg.Resolvers.URLPage != nil {
		urlPage = func(page int) string { return cfg.Resolvers.URLPage(pageURL, page) }
	}

	prevDisabled := cur <= 1
	nextDisabled := cur >= total
	prevHref := template.URL("javascript:;")
	if !prevDisabled {
		prevHref = template.URL(urlPage(prev))
	}
	nextHref := template.URL("javascript:;")
	if !nextDisabled {
		nextHref = template.URL(urlPage(next))
	}
	firstHref := template.URL("javascript:;")
	if !prevDisabled {
		firstHref = template.URL(urlPage(1))
	}
	lastHref := template.URL("javascript:;")
	if !nextDisabled {
		lastHref = template.URL(urlPage(total))
	}

	nums := buildNums(pg, total, cur, urlPage)

	return tmpl.Execute(w, view{
		WrapperClass: p.Class,
		PageURL:      pageURL,
		PageSP:       pg.PageSP,
		Cur:          cur,
		Total:        total,
		Prev:         prev,
		Next:         next,
		PrevDisabled: prevDisabled,
		NextDisabled: nextDisabled,
		PrevHref:     prevHref,
		NextHref:     nextHref,
		FirstHref:    firstHref,
		LastHref:     lastHref,
		Nums:         nums,
		UID:          "pg-" + strconv.Itoa(cur) + "-" + strconv.Itoa(total),
	})
}

// buildNums mirrors the template's numbered-page list (leading 1 + ellipsis,
// the page_num list, trailing ellipsis + total).
func buildNums(pg Pg, total, cur int, urlPage func(int) string) []numView {
	numMin := pg.PageNumMin
	if numMin < 1 {
		numMin = 1
	}
	numMax := pg.PageNumMax
	if numMax < 1 {
		numMax = total
	}

	var nums []numView
	if numMin > 1 {
		nums = append(nums, numView{Label: "1", Href: template.URL(urlPage(1))})
		if numMin > 2 {
			nums = append(nums, numView{Label: "…", Ellipsis: true})
		}
	}
	for _, num := range pg.PageNum {
		nums = append(nums, numView{Label: strconv.Itoa(num), Href: template.URL(urlPage(num)), Active: cur == num})
	}
	if numMax < total {
		if numMax < total-1 {
			nums = append(nums, numView{Label: "…", Ellipsis: true})
		}
		nums = append(nums, numView{Label: strconv.Itoa(total), Href: template.URL(urlPage(total))})
	}
	return nums
}
