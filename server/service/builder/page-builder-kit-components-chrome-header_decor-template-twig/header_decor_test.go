package headerdecor

import (
	"encoding/json"
	"html/template"
	"reflect"
	"strings"
	"testing"
)

// render resolves p + banner1 into the render model and executes the template.
// banner1 is wrapped as trusted markup, mirroring the theme_ads render output
// being passed through as safe HTML (v11 `{{ _b1_html }}` of a captured
// include).
func render(t *testing.T, p Props, banner1 string, imgURL func(string) string) string {
	t.Helper()
	var sb strings.Builder
	if err := Render(&sb, Resolve(p, template.HTML(banner1), imgURL)); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return sb.String()
}

func TestRenderDefaultDecor(t *testing.T) {
	got := render(t, Props{}, "", nil)

	if !strings.HasPrefix(got, `<div class="pb-header-decor pb-header-decor--full"`) {
		t.Errorf("default decor open mismatch:\n%s", got)
	}
	if !strings.Contains(got, `style="height: 72px; min-height: 72px;"`) {
		t.Errorf("default style mismatch:\n%s", got)
	}
	if !strings.Contains(got, `role="presentation" aria-hidden="true"`) {
		t.Errorf("presentation attrs missing:\n%s", got)
	}
	if strings.Contains(got, "--image") {
		t.Errorf("default must not carry --image:\n%s", got)
	}
	if strings.Contains(got, "--banner1-host") {
		t.Errorf("default must not render the banner1 host:\n%s", got)
	}
}

func TestRenderBoundedWidth(t *testing.T) {
	got := render(t, Props{Width: "60%"}, "", nil)

	if !strings.Contains(got, `<div class="pb-header-decor" style="width: 60%; height: 72px; min-height: 72px;"`) {
		t.Errorf("bounded width mismatch:\n%s", got)
	}
	if strings.Contains(got, "--full") {
		t.Errorf("bounded width must not be full:\n%s", got)
	}
}

func TestRenderWidthUnits(t *testing.T) {
	for _, w := range []string{"480px", "2rem", "33.33%"} {
		got := render(t, Props{Width: w}, "", nil)
		if !strings.Contains(got, "width: "+w+";") {
			t.Errorf("width %q not preserved:\n%s", w, got)
		}
	}
}

func TestRenderInvalidWidthFallsBack(t *testing.T) {
	for _, w := range []string{"60vh", "auto", "100px;background:red", "abc", "calc(100% - 1px)"} {
		got := render(t, Props{Width: w}, "", nil)
		if strings.Contains(got, "width:") {
			t.Errorf("invalid width %q must fall back to 100%% (no width):\n%s", w, got)
		}
		if !strings.Contains(got, "pb-header-decor--full") {
			t.Errorf("invalid width %q must render full:\n%s", w, got)
		}
	}
}

func TestRenderHeightClamp(t *testing.T) {
	got := render(t, Props{Height: float64Ptr(900)}, "", nil)
	if !strings.Contains(got, "height: 800px; min-height: 800px;") {
		t.Errorf("height >800 must clamp to 800:\n%s", got)
	}

	got = render(t, Props{Height: float64Ptr(-5)}, "", nil)
	// height < 0 clamps to 0, and height=0 with no image renders nothing (the
	// Twig `elseif _h == 0 and _img == ''` empty branch).
	if strings.TrimSpace(got) != "" {
		t.Errorf("height <0 clamps to 0 and renders nothing:\n%s", got)
	}
}

func TestRenderFractionalHeight(t *testing.T) {
	got := render(t, Props{Height: float64Ptr(72.5)}, "", nil)
	if !strings.Contains(got, "height: 72.5px; min-height: 72.5px;") {
		t.Errorf("fractional height mismatch:\n%s", got)
	}
}

func TestRenderImageWithPrefix(t *testing.T) {
	got := render(t, Props{Image: "https://cdn.example.test/decor.webp"}, "", nil)

	if !strings.Contains(got, "pb-header-decor--image") {
		t.Errorf("--image class missing:\n%s", got)
	}
	if !strings.Contains(got, "background-image: url('https://cdn.example.test/decor.webp');") {
		t.Errorf("background-image missing:\n%s", got)
	}
}

func TestRenderImageResolvedByImgURL(t *testing.T) {
	imgURL := func(s string) string { return "https://img.test/" + s }
	got := render(t, Props{Image: "decor.webp"}, "", imgURL)

	if !strings.Contains(got, "background-image: url('https://img.test/decor.webp');") {
		t.Errorf("imgURL-resolved background-image missing:\n%s", got)
	}
}

func TestRenderBanner1Only(t *testing.T) {
	banner := `<div class="pannel ads_all pb-theme-ads-banner1" data-component="theme_ads" data-slot="banner1">` +
		`<div class="ads ads_w"><a href="https://ad.example" rel="nofollow">广告</a></div></div>`
	got := render(t, Props{ShowBanner1: true}, banner, nil)

	if !strings.Contains(got, `<div class="pb-header-decor pb-header-decor--full pb-header-decor--banner1-host" data-component="header_decor">`) {
		t.Errorf("banner1 host open missing:\n%s", got)
	}
	if !strings.Contains(got, banner) {
		t.Errorf("banner1 html not embedded verbatim:\n%s", got)
	}
	// No plain decor strip when banner1 replaces the empty placeholder.
	if strings.Contains(got, `aria-hidden="true"`) {
		t.Errorf("plain decor strip must be absent when banner1 is on and no image:\n%s", got)
	}
}

func TestRenderImagePlusBanner1(t *testing.T) {
	banner := `<div data-component="theme_ads" data-slot="banner1">B1</div>`
	got := render(t, Props{Image: "https://cdn.example.test/decor.webp", ShowBanner1: true}, banner, nil)

	if !strings.Contains(got, "pb-header-decor--image") {
		t.Errorf("decor --image missing:\n%s", got)
	}
	if !strings.Contains(got, "--banner1-host") {
		t.Errorf("banner1 host missing when image is present:\n%s", got)
	}
	// The decor strip must precede the banner1 host (decor first, then banner1).
	if strings.Index(got, "pb-header-decor--image") > strings.Index(got, "--banner1-host") {
		t.Errorf("decor strip must render before the banner1 host:\n%s", got)
	}
}

func TestRenderBanner1WhitespaceOnly(t *testing.T) {
	// banner1 render produced only whitespace -> treated as off (Twig `|trim != empty`).
	got := render(t, Props{ShowBanner1: true}, "  \n\t ", nil)

	if strings.Contains(got, "--banner1-host") {
		t.Errorf("whitespace-only banner1 must not render the host:\n%s", got)
	}
	if !strings.Contains(got, "pb-header-decor--full") {
		t.Errorf("whitespace-only banner1 must fall back to the plain strip:\n%s", got)
	}
}

func TestRenderHeightZeroNoImageIsEmpty(t *testing.T) {
	got := render(t, Props{Height: float64Ptr(0)}, "", nil)
	if strings.TrimSpace(got) != "" {
		t.Errorf("height=0 and no image must render nothing, got:\n%s", got)
	}
}

func TestRenderHeightZeroWithImageRenders(t *testing.T) {
	// height=0 with an image still renders the strip (only the no-image,
	// height-0 case is empty).
	got := render(t, Props{Height: float64Ptr(0), Image: "https://cdn.example.test/x.webp"}, "", nil)
	if !strings.Contains(got, "pb-header-decor--image") {
		t.Errorf("height=0 with image must render:\n%s", got)
	}
}

func TestRenderEscapesImageAndWidth(t *testing.T) {
	got := render(t, Props{Image: `<img src=x onerror=alert(1)>`, Width: `"><script>alert(1)</script>`}, "", nil)

	if strings.Contains(got, "<img src=x") {
		t.Errorf("raw image markup was not escaped:\n%s", got)
	}
	if strings.Contains(got, "<script>") {
		t.Errorf("raw width markup was not escaped:\n%s", got)
	}
}

func TestRenderNeutralizesUnsafeImageScheme(t *testing.T) {
	got := render(t, Props{Image: "javascript:alert(1)"}, "", nil)

	if strings.Contains(got, "javascript:") {
		t.Errorf("javascript: image scheme emitted verbatim:\n%s", got)
	}
	if !strings.Contains(got, "#ZgotmplZ") {
		t.Errorf("unsafe image scheme not neutralized:\n%s", got)
	}
}

func TestNormalizeProps(t *testing.T) {
	got := NormalizeProps(Props{})
	if got.Width != "100%" || got.Height == nil || *got.Height != 72 || got.Image != "" || got.ShowBanner1 {
		t.Errorf("empty props normalize = %+v, want width=100%% height=72", got)
	}

	got = NormalizeProps(Props{Width: "  60%  ", Height: float64Ptr(0), Image: "  /x.webp  ", ShowBanner1: true})
	if got.Width != "60%" || *got.Height != 0 || got.Image != "/x.webp" || !got.ShowBanner1 {
		t.Errorf("trim/keep normalize = %+v", got)
	}

	// nil height -> 72; explicit 0 preserved.
	if h := *NormalizeProps(Props{}).Height; h != 72 {
		t.Errorf("nil height default = %v, want 72", h)
	}
	if h := *NormalizeProps(Props{Height: float64Ptr(0)}).Height; h != 0 {
		t.Errorf("explicit 0 height must be preserved, got %v", h)
	}
}

func TestSafeWidthAndClamp(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"100%", "100%"}, {"60%", "60%"}, {"480px", "480px"}, {"2rem", "2rem"},
		{"", "100%"}, {"  ", "100%"}, {"60vh", "100%"}, {"auto", "100%"}, {"1.5.5%", "1.5.5%"},
	} {
		if got := SafeWidth(c.in); got != c.want {
			t.Errorf("SafeWidth(%q) = %q, want %q", c.in, got, c.want)
		}
	}

	for _, c := range []struct{ in, want float64 }{
		{72, 72}, {0, 0}, {800, 800}, {900, 800}, {-5, 0}, {72.5, 72.5},
	} {
		if got := ClampHeight(c.in); got != c.want {
			t.Errorf("ClampHeight(%v) = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestResolveImageSrc(t *testing.T) {
	imgURL := func(s string) string { return "https://img.test/" + s }

	if got := ResolveImageSrc("", imgURL); got != "" {
		t.Errorf("empty image = %q", got)
	}
	if got := ResolveImageSrc("https://a/b.webp", imgURL); got != "https://a/b.webp" {
		t.Errorf("absolute = %q", got)
	}
	if got := ResolveImageSrc("//a/b.webp", imgURL); got != "//a/b.webp" {
		t.Errorf("protocol-relative = %q", got)
	}
	if got := ResolveImageSrc("/a/b.webp", imgURL); got != "/a/b.webp" {
		t.Errorf("root-relative = %q", got)
	}
	if got := ResolveImageSrc("rel.webp", imgURL); got != "https://img.test/rel.webp" {
		t.Errorf("mac_url_img fallback = %q", got)
	}
	if got := ResolveImageSrc("rel.webp", nil); got != "rel.webp" {
		t.Errorf("nil imgURL must return raw = %q", got)
	}
}

func TestSchema(t *testing.T) {
	s := Schema()
	if len(s) != 4 {
		t.Fatalf("schema has %d props, want 4: %+v", len(s), s)
	}
	w, ok := s["width"]
	if !ok || w.Type != "string" || w.Default != "100%" || w.Trait != "decor_width" {
		t.Errorf("width schema mismatch: %+v", w)
	}
	h, ok := s["height"]
	if !ok || h.Type != "number" || h.Default != 72 || h.Trait != "decor_height" {
		t.Errorf("height schema mismatch: %+v", h)
	}
	if h.Min == nil || *h.Min != 0 || h.Max == nil || *h.Max != 800 {
		t.Errorf("height min/max mismatch: %+v", h)
	}
	i, ok := s["image"]
	if !ok || i.Type != "image" || i.Default != "" {
		t.Errorf("image schema mismatch: %+v", i)
	}
	b, ok := s["show_banner1"]
	if !ok || b.Type != "boolean" || b.Default != false {
		t.Errorf("show_banner1 schema mismatch: %+v", b)
	}
}

func TestComponent(t *testing.T) {
	c := Component()
	if c.ID != "header_decor" || c.LabelKey != "admin/themedesign/pb_block_header_decor" {
		t.Errorf("component id/label_key mismatch: %+v", c)
	}
	if c.Category != "chrome" || c.Kind != "chrome" || c.Palette {
		t.Errorf("component category/kind/palette mismatch: %+v", c)
	}
	if !reflect.DeepEqual(c.Assets, map[string]string{"css": "style.css", "js": "script.js"}) {
		t.Errorf("component assets mismatch: %+v", c.Assets)
	}
	if !reflect.DeepEqual(c.Context.PageTypes, []string{"home", "list", "detail"}) {
		t.Errorf("context pageTypes mismatch: %+v", c.Context.PageTypes)
	}
	if len(c.Context.Requires) != 0 {
		t.Errorf("context requires must be empty: %+v", c.Context.Requires)
	}
	if len(c.Props) != 4 {
		t.Errorf("component props count = %d, want 4", len(c.Props))
	}
}

func TestPropsJSONContract(t *testing.T) {
	p := Props{Width: "100%", Height: float64Ptr(72)}
	b, err := json.Marshal(p)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"width":"100%","height":72}`
	if string(b) != want {
		t.Errorf("props marshal mismatch:\n got: %s\nwant: %s", b, want)
	}

	// show_banner1=true is serialized; false is omitted.
	p2 := Props{Width: "60%", ShowBanner1: true}
	b2, _ := json.Marshal(p2)
	if string(b2) != `{"width":"60%","show_banner1":true}` {
		t.Errorf("show_banner1 marshal mismatch: %s", b2)
	}
}

// TestDataModelDerivations locks the render-model derivations (Banner1On /
// HeightPx / HeightZero), which the template branches on.
func TestDataModelDerivations(t *testing.T) {
	d := Resolve(Props{}, template.HTML(`<div>广告</div>`), nil)
	if !d.Banner1On() {
		t.Errorf("non-empty banner1 must be on")
	}
	if d.HeightPx() != "72" || d.HeightZero() {
		t.Errorf("height derivations wrong: px=%q zero=%v", d.HeightPx(), d.HeightZero())
	}

	d = Resolve(Props{Height: float64Ptr(0)}, template.HTML("   "), nil)
	if d.Banner1On() {
		t.Errorf("whitespace banner1 must be off")
	}
	if !d.HeightZero() {
		t.Errorf("height 0 must be zero")
	}
	if d.HasImage() {
		t.Errorf("empty image must report no image")
	}
}
