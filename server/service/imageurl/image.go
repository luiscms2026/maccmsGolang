// Package imageurl resolves public image references without fetching them.
package imageurl

import (
	"net/url"
	"regexp"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/jobs/annex"
)

// Config is server-only. In particular the proxy pattern is not a Page field.
type Config struct {
	SiteURL, InstallDir, DiskURL              string
	Protocol, Mode, RemoteURL, ImgKey, ImgAPI string
}

func Defaults() Config {
	return Config{Protocol: "http", Mode: "local", RemoteURL: "http://img.test.com/", ImgKey: "baidu|douban|tvmao", ImgAPI: "/img.php?url="}
}

type Resolver struct {
	cfg   Config
	proxy *regexp.Regexp
}

var (
	invalidPrefix = regexp.MustCompile(`[\s"'<>\\\x00-\x1f\x7f]`)
	nested        = regexp.MustCompile(`\((?:[^()\\]|\\.)*[+*}](?:[^()\\]|\\.)*\)[+*{?]`)
	segment       = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)
)

func New(c Config) Resolver {
	if c.Protocol != "https" {
		c.Protocol = "http"
	}
	c.InstallDir = installDir(c.InstallDir)
	c.SiteURL = strings.TrimRight(c.SiteURL, "/")
	if !validPrefix(c.SiteURL) {
		c.SiteURL = ""
	}
	if !validPrefix(c.DiskURL) {
		c.DiskURL = ""
	}
	if !validPrefix(c.RemoteURL) || len(c.RemoteURL) > 200 {
		c.RemoteURL = ""
	}
	r := Resolver{cfg: c}
	if c.ImgKey != "" && len(c.ImgKey) <= 200 && !nested.MatchString(c.ImgKey) && len(c.ImgAPI) <= 200 && validPrefix(c.ImgAPI) {
		// RE2: invalid or unsupported expressions disable proxying.
		r.proxy, _ = regexp.Compile(c.ImgKey)
	}
	return r
}

func validPrefix(s string) bool {
	return (strings.HasPrefix(s, "/") || strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://")) && !invalidPrefix.MatchString(s)
}

func installDir(raw string) string {
	raw = strings.TrimSpace(raw)
	if len(raw) > 100 || strings.Contains(raw, "//") {
		return ""
	}
	parts := strings.Split(strings.Trim(raw, "/"), "/")
	for _, p := range parts {
		if !segment.MatchString(p) || p == "." || p == ".." {
			return ""
		}
	}
	const reserved = " admin api web index.php api.php admin.php static static_new theme storage upload favicon.ico robots.txt actor ai-chat art down gbook healthz label lang live manga map play player plot pwa role rss search site-publish topic type user vod website sitemap.xml zh-hans zh-hant en ja ko de es fr pt "
	if strings.Contains(reserved, " "+strings.ToLower(parts[0])+" ") {
		return ""
	}
	return "/" + strings.Join(parts, "/")
}

// Prefix is the outbound InstallDir step, not part of the object key.
func (r Resolver) Prefix(s string) string {
	d := r.cfg.InstallDir
	if d == "" || !strings.HasPrefix(s, "/") || strings.HasPrefix(s, "//") || s == d || strings.HasPrefix(s, d+"/") || strings.HasPrefix(s, d+"?") || strings.HasPrefix(s, d+"#") {
		return s
	}
	return d + s
}

func builtin(s string) string {
	path, ok := strings.CutPrefix(strings.TrimPrefix(s, "/"), "template/")
	pack, rest, found := strings.Cut(path, "/")
	if !ok || !found || pack == "" || rest == "" {
		return s
	}
	switch rest {
	case "asset/img/ios_fav.jpg":
		rest = "images/ios_fav.png"
	case "load.gif":
		rest = "images/load.gif"
	default:
		if rel, ok := strings.CutPrefix(rest, "asset/img/"); ok {
			rest = "images/" + rel
		}
	}
	return "/theme/" + pack + "/" + rest
}

// annex.PublicURL checks every segment. PHP rawurlencode additionally
// escapes these characters that Go PathEscape permits inside a segment.
var rawEscape = strings.NewReplacer("$", "%24", "&", "%26", "+", "%2B", ":", "%3A", "=", "%3D", "@", "%40")

func (r Resolver) legacy(s string) string {
	if r.cfg.DiskURL == "" || r.cfg.Mode == "remote" {
		return ""
	}
	key := s
	if rest, ok := strings.CutPrefix(s, "/storage/"); ok {
		key = strings.TrimLeft(rest, "/")
	} else if strings.HasPrefix(s, "/") {
		if strings.HasPrefix(s, "//") {
			return ""
		}
		if d := r.cfg.InstallDir; d != "" && strings.HasPrefix(s, d+"/") {
			s = s[len(d):]
		}
		if !strings.HasPrefix(s, "/upload/") {
			return ""
		}
		key = s[1:]
	}
	if !strings.HasPrefix(key, "upload/") && !strings.HasPrefix(key, "uploads/") {
		return ""
	}
	base := strings.TrimRight(r.cfg.DiskURL, "/")
	u := annex.PublicURL(base, key)
	if u == "" {
		return ""
	}
	return base + rawEscape.Replace(u[len(base):])
}

func (r Resolver) protocol(s string) string { return strings.ReplaceAll(s, "mac:", r.cfg.Protocol+":") }

// Image implements img_url followed by the outbound installation prefix.
// A standalone mac: value returns immediately; content replaces mac: first
// and then applies the proxy to each resulting external src.
func (r Resolver) Image(s string) string {
	s = builtin(strings.TrimSpace(s))
	if strings.HasPrefix(s, "mac:") {
		return r.protocol(s)
	}
	return r.resolve(s)
}

func (r Resolver) resolve(s string) string {
	if s == "" || !safeURL(s, false) {
		return ""
	}
	if u := r.legacy(s); u != "" {
		return r.Prefix(u)
	}
	if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "http") {
		if r.proxy != nil && !strings.HasPrefix(s, r.cfg.ImgAPI) && !strings.HasPrefix(s, r.Prefix(r.cfg.ImgAPI)) && r.proxy.MatchString(s) {
			s = r.cfg.ImgAPI + s
		}
	} else if r.cfg.Mode == "remote" {
		s = r.cfg.RemoteURL + s
	} else {
		s = r.cfg.SiteURL + "/" + s
	}
	return r.Prefix(s)
}

func safeURL(s string, mac bool) bool {
	if strings.ContainsAny(s, "\\\x00\r\n\t") {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || u.User != nil {
		return false
	}
	switch u.Scheme {
	case "":
		return true
	case "http", "https":
		return u.Hostname() != ""
	case "mac":
		return mac && u.Hostname() != ""
	}
	return false
}
