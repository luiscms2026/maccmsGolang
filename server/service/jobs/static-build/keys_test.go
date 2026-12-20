package staticbuild

import "testing"

// TestNormalizePrefix pins v11 StaticObjectKeys::normalizePrefix: a valid prefix
// is adopted verbatim (leading/trailing slashes trimmed), an empty or
// character-violating prefix falls back to DefaultPrefix — never a "best-effort"
// escape or truncation.
func TestNormalizePrefix(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"default", "static", "static"},
		{"empty", "", DefaultPrefix},
		{"slash_only", "/", DefaultPrefix},
		{"leading_slash", "/static", "static"},
		{"trailing_slash", "static/", "static"},
		{"both_slashes", "/static/", "static"},
		{"nested", "static/seo", "static/seo"},
		{"alnum_underscore_hyphen", "a1_B-2", "a1_B-2"},
		{"dot_dot", "../etc", DefaultPrefix},
		{"dot_segment", "a.b", DefaultPrefix},
		{"double_slash", "a//b", DefaultPrefix},
		{"space", "a b", DefaultPrefix},
		{"unicode", "静态", DefaultPrefix},
	}
	for _, tt := range tests {
		if got := normalizePrefix(tt.in); got != tt.want {
			t.Fatalf("normalizePrefix(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

// TestArtifactAndManifestKeys pins the object-key shape (v11
// StaticObjectKeys::artifactKey / manifestKey): {prefix}/{domain}/{scope}/
// {id}.json and {prefix}/{domain}/{scope}/manifest.json, with the prefix
// normalized. A hostile prefix degrades to DefaultPrefix inside the key.
func TestArtifactAndManifestKeys(t *testing.T) {
	if got := artifactKey("static", "main.example", "vod", "42"); got != "static/main.example/vod/42.json" {
		t.Fatalf("artifactKey = %q", got)
	}
	if got := artifactKey("", "main.example", "home", "index"); got != "static/main.example/home/index.json" {
		t.Fatalf("artifactKey (empty prefix) = %q", got)
	}
	if got := artifactKey("../etc", "main.example", "type", "5"); got != "static/main.example/type/5.json" {
		t.Fatalf("artifactKey (hostile prefix) = %q", got)
	}
	if got := manifestKey("static", "main.example", "vod"); got != "static/main.example/vod/manifest.json" {
		t.Fatalf("manifestKey = %q", got)
	}
	if got := manifestKey("/x/", "d", "type"); got != "x/d/type/manifest.json" {
		t.Fatalf("manifestKey (trimmed prefix) = %q", got)
	}
}
