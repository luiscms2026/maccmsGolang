package templatepkg

import "testing"

func TestIsEditable(t *testing.T) {
	valid := []string{
		"index.twig", "sub/dir/file.twig", "asset/app.css", "asset/app.js",
		"asset/ads/foo.js", "sitemap.xml", "sub/file.xml",
	}
	for _, p := range valid {
		if !isEditable(p) {
			t.Errorf("isEditable(%q) = false, want true", p)
		}
	}
	invalid := []string{
		"", "../x.twig", "a/../x.twig", "/abs.twig", "trail/",
		"index.php", "index.html", "index.js", "asset/app.php",
		"x.php.twig", "foo.phtml", "foo.inc", "foo.phar", "foo.php5",
		`a\b.twig`, "nul\x00.twig", "info.ini",
	}
	for _, p := range invalid {
		if isEditable(p) {
			t.Errorf("isEditable(%q) = true, want false", p)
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
		"", "/abs.twig", "trail/", "../x.twig", "a/../b.twig",
		"./x.twig", "a//b.twig", `a\b.twig`, "nul\x00byte.twig",
	}
	for _, p := range invalid {
		if isSafeRelpath(p) {
			t.Errorf("isSafeRelpath(%q) = true, want false", p)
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
	invalid := []string{"", "a/b", "a b", "a.b", "中文", stringsOfLenN(61)}
	for _, n := range invalid {
		if isValidName(n) {
			t.Errorf("isValidName(%q) = true, want false", n)
		}
	}
}

func TestIsHistoryTimestamp(t *testing.T) {
	valid := []string{"20261215203905123", "00000000000000000"}
	for _, ts := range valid {
		if !isHistoryTimestamp(ts) {
			t.Errorf("isHistoryTimestamp(%q) = false, want true", ts)
		}
	}
	invalid := []string{"", "123", "2026121520390512", "202612152039051234", "2026121520390512a", "not-a-timestamp"}
	for _, ts := range invalid {
		if isHistoryTimestamp(ts) {
			t.Errorf("isHistoryTimestamp(%q) = true, want false", ts)
		}
	}
}

func TestHasServerCode(t *testing.T) {
	positive := []string{
		"<?php echo 1;", "<?= $x ?>", "<? echo 1; ?>", "<% x %>",
		`<script language="php">`, "<script language=php>", "{php}echo{/php}",
	}
	for _, c := range positive {
		if !hasServerCode(c) {
			t.Errorf("hasServerCode(%q) = false, want true", c)
		}
	}
	negative := []string{
		`<?xml version="1.0"?>`, `<?xml-stylesheet href="x"?>`,
		"function(){$(this)}", "body{color:red}", "<div>x</div>",
	}
	for _, c := range negative {
		if hasServerCode(c) {
			t.Errorf("hasServerCode(%q) = true, want false", c)
		}
	}
}

func stringsOfLenN(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = 'a'
	}
	return string(b)
}
