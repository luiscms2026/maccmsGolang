package imageurl

import (
	"strings"
	"testing"
)

func TestImage(t *testing.T) {
	c := Defaults()
	c.SiteURL = "https://site.example/base/"
	c.DiskURL = "https://cdn.example/store/"
	c.InstallDir = "cms"
	c.Protocol = "https"
	r := New(c)
	for in, want := range map[string]string{
		"  ": "", " mac://douban.example/a ": "https://douban.example/a", "//images.example/a": "//images.example/a",
		"photo/a": "https://site.example/base/photo/a", "/photo/a": "/cms/photo/a", "/cms/photo/a": "/cms/photo/a",
		"template/default/asset/img/ios_fav.jpg": "/cms/theme/default/images/ios_fav.png", "/template/lulu/load.gif": "/cms/theme/lulu/images/load.gif",
		"https://douban.example/a?x=1&y=2": "/cms/img.php?url=https://douban.example/a?x=1&y=2", "/cms/img.php?url=//tvmao.example/a": "/cms/img.php?url=//tvmao.example/a",
		"upload/a +中.jpg": "https://cdn.example/store/upload/a%20%2B%E4%B8%AD.jpg", "uploads/a": "https://cdn.example/store/uploads/a",
		"/storage/uploads/a": "https://cdn.example/store/uploads/a", "/cms/upload/a": "https://cdn.example/store/upload/a", "/upload/a": "https://cdn.example/store/upload/a",
		"/upload/../a": "/cms/upload/../a", "javascript:bad": "", "data:text/html,abc": "",
	} {
		if got := r.Image(in); got != want {
			t.Errorf("%q: %q want %q", in, got, want)
		}
	}
	c.Mode = "remote"
	c.RemoteURL = "https://remote.example/x="
	c.Protocol = "invalid"
	c.ImgKey = "["
	c.InstallDir = "/api/"
	r = New(c)
	for in, want := range map[string]string{"upload/a": "https://remote.example/x=upload/a", "/upload/a": "/upload/a", "mac://x.example": "http://x.example", "//douban.example/a": "//douban.example/a"} {
		if got := r.Image(in); got != want {
			t.Errorf("remote %q: %q", in, got)
		}
	}
}

func TestContent(t *testing.T) {
	c := Defaults()
	c.ImgKey = `^https?://media\.`
	c.ImgAPI = "/proxy?u="
	c.InstallDir = "/cms/"
	c.SiteURL = "https://media.example"
	c.DiskURL = "https://objects.example"
	r := New(c)
	got := r.Content(`<p>mac:text <img src='mac://media.example/a?x=1&amp;y=2' onerror='bad'><IMG data-src='bad' SRC = "a.png"><img src=/cms/upload/b><a href="/x">link</a></p><script>bad</script><img src='java&#115;cript:bad'>`)
	want := `<p>http:text <img src="/cms/proxy?u=http://media.example/a?x=1&amp;y=2"><img src="https://media.example/a.png"><img src="https://objects.example/upload/b"><a href="/x">link</a></p>`
	if got != want {
		t.Fatalf("%s", got)
	}
	if got := r.Content(`mac:a mac:b`); got != "http:a http:b" {
		t.Fatal(got)
	}
	c.Mode = "remote"
	c.RemoteURL = "/mirrors/"
	r = New(c)
	if got := r.Content(`<img src="upload/a"><img src='/upload/b'>`); got != `<img src="/cms/mirrors/upload/a"><img src="/cms/upload/b">` {
		t.Fatal(got)
	}
	for _, in := range []string{`<img src='javascript:bad'>`, `<svg><script>bad</script></svg>`, `<img src=x onload=bad>`, `<style>bad</style>`, `<iframe src="bad"></iframe>`} {
		if got := Purify(in); strings.Contains(got, "bad") {
			t.Errorf("unsafe %q", got)
		}
	}
}
