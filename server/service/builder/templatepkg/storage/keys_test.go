package storage

import "testing"

// TestKeyLayout pins the exact object-storage key strings to the v11
// TemplatePackageKeys layout, so a drift from the PHP wire format fails loudly.
func TestKeyLayout(t *testing.T) {
	const (
		dir     = "my-theme"
		version = "20261215203905-00000000"
		relpath = "asset/app.css"
	)
	cases := []struct {
		name string
		got  string
		want string
	}{
		{"current", CurrentKey(dir), "templates/my-theme/current.json"},
		{"manifest", ManifestKey(dir, version), "templates/my-theme/manifest/20261215203905-00000000.json"},
		{"provenance", ProvenanceKey(dir, version), "templates/my-theme/provenance/20261215203905-00000000.json"},
		{"file", FileKey(dir, version, relpath), "templates/my-theme/files/20261215203905-00000000/asset/app.css"},
		{"dir prefix", DirPrefix(dir), "templates/my-theme"},
	}
	for _, tc := range cases {
		if tc.got != tc.want {
			t.Errorf("%s key = %q, want %q", tc.name, tc.got, tc.want)
		}
	}
}

func TestIsValidName(t *testing.T) {
	valid := []string{"default", "kanju", "lulu", "np2-starter", "a", "A_1-b", "-leading-ok", "_underscore"}
	for _, n := range valid {
		if !isValidName(n) {
			t.Errorf("isValidName(%q) = false, want true", n)
		}
	}
	invalid := []string{"", "a/b", "a b", "a.b", "中文", stringsOfLen(61)}
	for _, n := range invalid {
		if isValidName(n) {
			t.Errorf("isValidName(%q) = true, want false", n)
		}
	}
}

func TestIsSafeRelpath(t *testing.T) {
	valid := []string{"index.twig", "asset/app.css", "asset/ads/x.js", "sub/dir/file.twig", "info.ini"}
	for _, p := range valid {
		if !isSafeRelpath(p) {
			t.Errorf("isSafeRelpath(%q) = false, want true", p)
		}
	}
	invalid := []string{
		"",
		"/abs.twig",
		"trail/",
		"../x.twig",
		"a/../b.twig",
		"./x.twig",
		"a//b.twig",
		"a\\b.twig",
		"nul\x00byte.twig",
	}
	for _, p := range invalid {
		if isSafeRelpath(p) {
			t.Errorf("isSafeRelpath(%q) = true, want false", p)
		}
	}
}

func stringsOfLen(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = 'a'
	}
	return string(b)
}
