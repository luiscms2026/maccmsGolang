package templatemarket

import "testing"

func TestRejectFileWhitelist(t *testing.T) {
	ok := map[string]string{
		"html/index.twig":              "<h1>hi</h1>",
		"html/vod/detail.twig":         "{{ theme \"logo\" }}",
		"asset/app.css":                "body{}",
		"asset/js/app.js":              "console.log(1)",
		"asset/img/logo.png":           "PNG",
		"asset/font/a.woff2":           "font",
		"asset/lang/en.json":           "{}",
		"asset/lang/en.properties":     "a=b",
		"info.ini":                     "name = x",
		"config.defaults.json":         "{}",
		"config.defaults.json.example": "{}",
		"sitemap.xml":                  `<?xml version="1.0"?><sitemap/>`,
	}
	for relpath, content := range ok {
		if reason := rejectFile(relpath, content); reason != "" {
			t.Errorf("rejectFile(%q) = %q, want allow", relpath, reason)
		}
	}
}

func TestRejectFileDenies(t *testing.T) {
	cases := []struct {
		relpath string
		content string
		needle  string
	}{
		{"../x.twig", "", "unsafe_path"},
		{".hidden.twig", "", "hidden_file"},
		{"web.config", "", "server_config_file"},
		{"x.php.png", "", "dangerous_extension"},
		{"foo.phtml", "", "dangerous_extension"},
		{"asset/app.exe", "", "extension_not_allowed"},
		{"outside.js", "", "extension_not_allowed"},
		{"asset/badge.svg", "<script>alert(1)</script>", "svg_active_content"},
		{"asset/badge.svg", `<svg onload="x()">`, "svg_active_content"},
		{"sitemap.xml", `<?php echo 1; ?>`, "xml_server_code"},
	}
	for _, tc := range cases {
		if reason := rejectFile(tc.relpath, tc.content); reason != tc.needle {
			t.Errorf("rejectFile(%q) = %q, want %q", tc.relpath, reason, tc.needle)
		}
	}
	// A plain .twig outside asset/ is allowed (not an extension_not_allowed).
	if reason := rejectFile("html/index.twig", "hello"); reason != "" {
		t.Errorf("rejectFile(html/index.twig) = %q, want allow", reason)
	}
}

func TestRejectPackageRequiresHTML(t *testing.T) {
	if reason := rejectPackage(map[string]string{"asset/app.css": "x"}); reason != "missing_html" {
		t.Errorf("rejectPackage(no html) = %q, want missing_html", reason)
	}
	if reason := rejectPackage(map[string]string{"html/index.twig": "x", "asset/app.css": "y"}); reason != "" {
		t.Errorf("rejectPackage(valid) = %q, want pass", reason)
	}
	// First offending file reported with relpath prefix.
	if reason := rejectPackage(map[string]string{"html/index.twig": "x", "evil.php": "x"}); reason != "evil.php: dangerous_extension" {
		t.Errorf("rejectPackage(evil) = %q, want evil.php: dangerous_extension", reason)
	}
}

func TestUnwrap(t *testing.T) {
	// single wrapper dir is stripped.
	in := map[string]string{"mytheme/html/index.twig": "a", "mytheme/asset/app.css": "b"}
	out := unwrap(in)
	if len(out) != 2 || out["html/index.twig"] != "a" || out["asset/app.css"] != "b" {
		t.Fatalf("unwrap = %v", out)
	}
	// top-level file blocks unwrap.
	if out := unwrap(map[string]string{"manifest.json": "{}", "x/html/index.twig": "a"}); out["manifest.json"] != "{}" {
		t.Fatalf("unwrap with manifest = %v", out)
	}
	// html/ and asset/ are not unwrapped.
	if out := unwrap(map[string]string{"html/index.twig": "a"}); out["html/index.twig"] != "a" {
		t.Fatalf("unwrap(html) = %v", out)
	}
	// multiple top segments block unwrap.
	if out := unwrap(map[string]string{"a/x.twig": "1", "b/y.twig": "2"}); len(out) == 2 && out["a/x.twig"] == "1" {
		// unchanged
	} else {
		t.Fatalf("unwrap(multi-top) = %v", out)
	}
}
