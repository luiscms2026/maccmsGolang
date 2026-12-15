package source

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

// fakeTransport records every GET and returns a scripted response.
type fakeTransport struct {
	mu       sync.Mutex
	calls    int
	urls     []string
	maxBytes []int
	fn       func(url string, maxBytes int) (*Response, error)
}

func (f *fakeTransport) Get(_ context.Context, url string, maxBytes int) (*Response, error) {
	f.mu.Lock()
	f.calls++
	f.urls = append(f.urls, url)
	f.maxBytes = append(f.maxBytes, maxBytes)
	f.mu.Unlock()
	if f.fn != nil {
		return f.fn(url, maxBytes)
	}
	return &Response{Status: 200, Header: map[string]string{}, Body: ""}, nil
}

func (f *fakeTransport) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

// fakeResolver returns a fixed host -> IPs mapping.
type fakeResolver struct {
	fn func(host string) ([]string, error)
}

func (r *fakeResolver) LookupHost(_ context.Context, host string) ([]string, error) {
	if r.fn != nil {
		return r.fn(host)
	}
	return []string{"93.184.216.34"}, nil // example.com, public
}

func newTestClient(fn func(url string, maxBytes int) (*Response, error), resolver *fakeResolver) (*CollectSourceClient, *fakeTransport) {
	tr := &fakeTransport{fn: fn}
	if resolver == nil {
		resolver = &fakeResolver{}
	}
	return New(NewSafeHTTPClient(tr, resolver)), tr
}

// publicURL is a public literal-IP endpoint so parsing tests need no resolver.
const publicURL = "http://8.8.8.8/api.php"

func TestFetchPageJSON(t *testing.T) {
	body := `{"page":2,"pagecount":5,"total":100,"list":[
		{"vod_id":"1","vod_name":"Test Film","type_id":"3","type_name":"动作","vod_year":"2024","vod_play_from":"qiyi","vod_play_url":"http://a/b.m3u8$$$http://c/d.m3u8"},
		{"vod_id":"2","vod_name":"Second"}
	]}`
	client, _ := newTestClient(func(url string, maxBytes int) (*Response, error) {
		return &Response{Status: 200, Header: map[string]string{"content-type": "application/json"}, Body: body}, nil
	}, nil)

	page, err := client.FetchPage(context.Background(), Collect{URL: publicURL, Type: TypeJSON, Mid: MidVod}, PageParams{AC: ACList}, 1)
	if err != nil {
		t.Fatalf("FetchPage err = %v, want nil", err)
	}
	if page.Page != 2 || page.PageCount != 5 || page.Total != 100 {
		t.Fatalf("paging = %d/%d/%d, want 2/5/100", page.Page, page.PageCount, page.Total)
	}
	if len(page.List) != 2 {
		t.Fatalf("list len = %d, want 2", len(page.List))
	}
	first := page.List[0]
	if first["remote_id"] != "1" || first["name"] != "Test Film" || first["remote_type_id"] != "3" || first["remote_type_name"] != "动作" {
		t.Fatalf("first item = %+v, want id=1 name=\"Test Film\" type=3/动作", first)
	}
	if first["year"] != "2024" || first["play_from"] != "qiyi" || first["play_url"] != "http://a/b.m3u8$$$http://c/d.m3u8" {
		t.Fatalf("first item fields = %+v", first)
	}
}

func TestFetchPageXML(t *testing.T) {
	body := `<?xml version="1.0" encoding="utf-8"?>
<rss version="5.1">
<list page="3" pagecount="7" pagesize="20" recordcount="140">
<video><id>11</id><name>Xml Film</name><tid>5</tid><type>喜剧</type><year>2023</year>
<dl><dd flag="youku">http://a/x.m3u8</dd><dd flag="qq">http://b/y.m3u8</dd></dl></video>
</list>
<class><ty id="5">喜剧</ty></class>
</rss>`
	client, _ := newTestClient(func(url string, maxBytes int) (*Response, error) {
		return &Response{Status: 200, Header: map[string]string{}, Body: body}, nil
	}, nil)

	page, err := client.FetchPage(context.Background(), Collect{URL: publicURL, Type: TypeXML, Mid: MidVod}, PageParams{AC: ACList}, 1)
	if err != nil {
		t.Fatalf("FetchPage err = %v, want nil", err)
	}
	if page.Page != 3 || page.PageCount != 7 || page.Total != 140 {
		t.Fatalf("paging = %d/%d/%d, want 3/7/140", page.Page, page.PageCount, page.Total)
	}
	if len(page.List) != 1 {
		t.Fatalf("list len = %d, want 1", len(page.List))
	}
	item := page.List[0]
	if item["name"] != "Xml Film" || item["remote_id"] != "11" || item["remote_type_id"] != "5" || item["remote_type_name"] != "喜剧" {
		t.Fatalf("item = %+v", item)
	}
	if item["play_from"] != "youku,qq" || item["play_url"] != "http://a/x.m3u8$$$http://b/y.m3u8" {
		t.Fatalf("play sources = %q / %q", item["play_from"], item["play_url"])
	}
	if item["isend"] != "1" || item["serial"] != "" {
		t.Fatalf("isend/serial = %q/%q, want 1/\"\"", item["isend"], item["serial"])
	}
}

func TestFetchPageXMLDownloadMode(t *testing.T) {
	body := `<rss><list page="1" pagecount="1" recordcount="1"><video><id>1</id><name>X</name>
<dl><dd flag="thunder">magnet:?x</dd></dl></video></list></rss>`
	client, _ := newTestClient(func(url string, maxBytes int) (*Response, error) {
		return &Response{Status: 200, Header: map[string]string{}, Body: body}, nil
	}, nil)

	// ct=1 flips <dl> into download-source mode.
	page, err := client.FetchPage(context.Background(), Collect{URL: publicURL, Type: TypeXML, Param: "ct=1", Mid: MidVod}, PageParams{AC: ACDetail}, 1)
	if err != nil {
		t.Fatalf("FetchPage err = %v", err)
	}
	item := page.List[0]
	if item["play_from"] != "" || item["play_url"] != "" {
		t.Fatalf("play_from/play_url = %q/%q, want empty in download mode", item["play_from"], item["play_url"])
	}
	if item["down_from"] != "thunder" || item["down_url"] != "magnet:?x" {
		t.Fatalf("down sources = %q/%q, want thunder/magnet:?x", item["down_from"], item["down_url"])
	}
}

func TestFetchBrowsePageJSON(t *testing.T) {
	body := `{"page":1,"pagecount":1,"total":2,
	"class":[{"type_id":"1","type_name":"电影"},{"type_id":"2","type_name":"剧集"}],
	"list":[{"vod_id":"10","vod_name":"A","type_id":"1","type_name":"电影","vod_play_from":"youku","vod_time":"2024-01-01"}]}`
	client, _ := newTestClient(func(url string, maxBytes int) (*Response, error) {
		return &Response{Status: 200, Header: map[string]string{}, Body: body}, nil
	}, nil)

	page, err := client.FetchBrowsePage(context.Background(), Collect{URL: publicURL, Type: TypeJSON, Mid: MidVod}, BrowseParams{T: "1"}, 1)
	if err != nil {
		t.Fatalf("FetchBrowsePage err = %v", err)
	}
	if len(page.Categories) != 2 || page.Categories[0] != (Category{ID: "1", Name: "电影"}) {
		t.Fatalf("categories = %+v", page.Categories)
	}
	if len(page.Items) != 1 {
		t.Fatalf("items len = %d, want 1", len(page.Items))
	}
	item := page.Items[0]
	if item.RemoteID != "10" || item.Name != "A" || item.Extra != "youku" || item.Time != "2024-01-01" {
		t.Fatalf("item = %+v", item)
	}
}

func TestFetchBrowsePageXML(t *testing.T) {
	body := `<rss><list page="1" pagecount="1" recordcount="1">
<video><id>11</id><name>B</name><tid>7</tid><type>剧集</type><last>2023-02-03</last>
<dl><dd flag="qq">u</dd></dl></video></list><class><ty id="7">剧集</ty></class></rss>`
	client, _ := newTestClient(func(url string, maxBytes int) (*Response, error) {
		return &Response{Status: 200, Header: map[string]string{}, Body: body}, nil
	}, nil)

	page, err := client.FetchBrowsePage(context.Background(), Collect{URL: publicURL, Type: TypeXML, Mid: MidVod}, BrowseParams{}, 1)
	if err != nil {
		t.Fatalf("FetchBrowsePage err = %v", err)
	}
	if len(page.Categories) != 1 || page.Categories[0] != (Category{ID: "7", Name: "剧集"}) {
		t.Fatalf("categories = %+v", page.Categories)
	}
	if len(page.Items) != 1 {
		t.Fatalf("items len = %d", len(page.Items))
	}
	item := page.Items[0]
	if item.RemoteID != "11" || item.Name != "B" || item.Extra != "qq" || item.Time != "2023-02-03" {
		t.Fatalf("item = %+v", item)
	}
}

func TestFetchCategoriesJSON(t *testing.T) {
	body := `{"class":[{"type_id":"1","type_name":"电影"},{"type_id":"2","type_name":"剧集"}]}`
	client, _ := newTestClient(func(url string, maxBytes int) (*Response, error) {
		return &Response{Status: 200, Header: map[string]string{}, Body: body}, nil
	}, nil)

	cats, err := client.FetchCategories(context.Background(), Collect{URL: publicURL, Type: TypeJSON})
	if err != nil {
		t.Fatalf("FetchCategories err = %v", err)
	}
	if len(cats) != 2 || cats[0] != (Category{ID: "1", Name: "电影"}) || cats[1] != (Category{ID: "2", Name: "剧集"}) {
		t.Fatalf("categories = %+v", cats)
	}
}

func TestFetchCategoriesJSONMissingClassIsEmpty(t *testing.T) {
	client, _ := newTestClient(func(url string, maxBytes int) (*Response, error) {
		return &Response{Status: 200, Header: map[string]string{}, Body: `{"total":0}`}, nil
	}, nil)

	cats, err := client.FetchCategories(context.Background(), Collect{URL: publicURL, Type: TypeJSON})
	if err != nil {
		t.Fatalf("FetchCategories err = %v", err)
	}
	if len(cats) != 0 {
		t.Fatalf("categories = %+v, want empty", cats)
	}
}

func TestFetchCategoriesXML(t *testing.T) {
	body := `<rss><class><ty id="1">电影</ty><ty><id>2</id><name>剧集</name></ty></class></rss>`
	client, _ := newTestClient(func(url string, maxBytes int) (*Response, error) {
		return &Response{Status: 200, Header: map[string]string{}, Body: body}, nil
	}, nil)

	cats, err := client.FetchCategories(context.Background(), Collect{URL: publicURL, Type: TypeXML})
	if err != nil {
		t.Fatalf("FetchCategories err = %v", err)
	}
	if len(cats) != 2 || cats[0] != (Category{ID: "1", Name: "电影"}) || cats[1] != (Category{ID: "2", Name: "剧集"}) {
		t.Fatalf("categories = %+v", cats)
	}
}

func TestPrivateLiteralIPDoesNotSendRequest(t *testing.T) {
	client, tr := newTestClient(nil, nil)

	_, err := client.FetchPage(context.Background(), Collect{URL: "http://10.0.0.5/api", Type: TypeJSON, Mid: MidVod}, PageParams{AC: ACList}, 1)
	if err == nil || Code(err) != CodeUnreachable {
		t.Fatalf("err = %v, code = %q, want %q", err, Code(err), CodeUnreachable)
	}
	if tr.callCount() != 0 {
		t.Fatalf("transport called %d times, want 0 (no request for private IP)", tr.callCount())
	}
}

func TestDomainResolvingPrivateDoesNotSendRequest(t *testing.T) {
	client, tr := newTestClient(nil, &fakeResolver{fn: func(host string) ([]string, error) {
		return []string{"10.1.2.3"}, nil
	}})

	_, err := client.FetchPage(context.Background(), Collect{URL: "http://internal.example/api", Type: TypeJSON, Mid: MidVod}, PageParams{AC: ACList}, 1)
	if err == nil || Code(err) != CodeUnreachable {
		t.Fatalf("err = %v, code = %q, want %q", err, Code(err), CodeUnreachable)
	}
	if tr.callCount() != 0 {
		t.Fatalf("transport called %d times, want 0", tr.callCount())
	}
}

func TestNonCanonicalPrivateLiteralDoesNotSendRequest(t *testing.T) {
	client, tr := newTestClient(nil, nil)

	// 2130706433 is the decimal spelling of 127.0.0.1.
	_, err := client.FetchCategories(context.Background(), Collect{URL: "http://2130706433/api", Type: TypeJSON})
	if err == nil || Code(err) != CodeUnreachable {
		t.Fatalf("err = %v, code = %q, want %q", err, Code(err), CodeUnreachable)
	}
	if tr.callCount() != 0 {
		t.Fatalf("transport called %d times, want 0", tr.callCount())
	}
}

func TestRedirectToPrivateBlocked(t *testing.T) {
	client, tr := newTestClient(func(url string, maxBytes int) (*Response, error) {
		return &Response{Status: 302, Header: map[string]string{"location": "http://127.0.0.1/x"}, Body: ""}, nil
	}, nil)

	_, err := client.FetchPage(context.Background(), Collect{URL: publicURL, Type: TypeJSON, Mid: MidVod}, PageParams{AC: ACList}, 1)
	if err == nil || Code(err) != CodeUnreachable {
		t.Fatalf("err = %v, code = %q, want %q", err, Code(err), CodeUnreachable)
	}
	// Exactly one request is made: the redirect target is re-validated and
	// blocked before a second request.
	if tr.callCount() != 1 {
		t.Fatalf("transport called %d times, want 1", tr.callCount())
	}
}

func TestResponseTooLargeIs502(t *testing.T) {
	client, tr := newTestClient(func(url string, maxBytes int) (*Response, error) {
		if maxBytes != MaxPageBytes {
			t.Errorf("maxBytes = %d, want %d", maxBytes, MaxPageBytes)
		}
		return &Response{Status: 200, Header: map[string]string{}, Truncated: true}, nil
	}, nil)

	_, err := client.FetchPage(context.Background(), Collect{URL: publicURL, Type: TypeJSON, Mid: MidVod}, PageParams{AC: ACList}, 1)
	if err == nil || Code(err) != CodeUnreachable {
		t.Fatalf("err = %v, code = %q, want %q", err, Code(err), CodeUnreachable)
	}
	if tr.callCount() != 1 {
		t.Fatalf("transport called %d times, want 1", tr.callCount())
	}
}

func TestHTTPFailureIs502WithoutDetail(t *testing.T) {
	// A 500 from the remote maps to the bare ErrUnreachable, never a ParseError.
	client, _ := newTestClient(func(url string, maxBytes int) (*Response, error) {
		return &Response{Status: 500, Header: map[string]string{}, Body: "boom"}, nil
	}, nil)

	_, err := client.FetchPage(context.Background(), Collect{URL: publicURL, Type: TypeJSON, Mid: MidVod}, PageParams{AC: ACList}, 1)
	if err == nil || Code(err) != CodeUnreachable {
		t.Fatalf("err = %v, code = %q, want %q", err, Code(err), CodeUnreachable)
	}
	var pe *ParseError
	if errors.As(err, &pe) {
		t.Fatalf("err is a ParseError (%v), want bare ErrUnreachable for a 500", pe)
	}
}

func TestParseErrorMasksAppKeyAndKeepsSnippet(t *testing.T) {
	const appKey = "sk-abc123secret"
	body := `<html>not json</html>`
	client, _ := newTestClient(func(url string, maxBytes int) (*Response, error) {
		return &Response{Status: 200, Header: map[string]string{"content-type": "text/html"}, Body: body}, nil
	}, nil)

	_, err := client.FetchPage(context.Background(), Collect{URL: publicURL, Type: TypeJSON, AppKey: appKey, Mid: MidVod}, PageParams{AC: ACList}, 1)
	if err == nil || Code(err) != CodeUnreachable {
		t.Fatalf("err = %v, code = %q, want %q", err, Code(err), CodeUnreachable)
	}

	var pe *ParseError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v (%T), want *ParseError", err, err)
	}
	if !strings.Contains(pe.URL, "appkey=***") {
		t.Fatalf("masked URL = %q, want it to contain appkey=***", pe.URL)
	}
	if strings.Contains(err.Error(), appKey) {
		t.Fatalf("error message leaks the raw appkey: %q", err.Error())
	}
	if strings.Contains(pe.URL, appKey) {
		t.Fatalf("masked URL still contains the raw appkey: %q", pe.URL)
	}
	if want := sanitizeSnippet(body, snippetChars); pe.Snippet != want {
		t.Fatalf("snippet = %q, want %q", pe.Snippet, want)
	}
	if pe.ContentType != "text/html" {
		t.Fatalf("content-type = %q, want text/html", pe.ContentType)
	}
}

func TestParseErrorMissingListStillMasks(t *testing.T) {
	client, _ := newTestClient(func(url string, maxBytes int) (*Response, error) {
		return &Response{Status: 200, Header: map[string]string{}, Body: `{"page":1}`}, nil
	}, nil)

	_, err := client.FetchPage(context.Background(), Collect{URL: publicURL, Type: TypeJSON, AppKey: "k-9", Mid: MidVod}, PageParams{AC: ACList}, 1)
	if err == nil || Code(err) != CodeUnreachable {
		t.Fatalf("err = %v, code = %q", err, Code(err))
	}
	var pe *ParseError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %T, want *ParseError", err)
	}
	if !strings.Contains(pe.URL, "appkey=***") {
		t.Fatalf("masked URL = %q, want appkey=***", pe.URL)
	}
}

func TestExtendedItemMapping(t *testing.T) {
	body := `{"list":[{"actor_id":"8","type_id":"1","type_name":"演员","actor_name":"Alice","actor_sex":"女","actor_area":"香港"}]}`
	client, _ := newTestClient(func(url string, maxBytes int) (*Response, error) {
		return &Response{Status: 200, Header: map[string]string{}, Body: body}, nil
	}, nil)

	page, err := client.FetchPage(context.Background(), Collect{URL: publicURL, Type: TypeJSON, Mid: MidActor}, PageParams{AC: ACList}, 1)
	if err != nil {
		t.Fatalf("FetchPage err = %v", err)
	}
	item := page.List[0]
	if item["remote_id"] != "8" || item["name"] != "Alice" || item["sex"] != "女" || item["area"] != "香港" {
		t.Fatalf("actor item = %+v", item)
	}
}

func TestCodeUnknown(t *testing.T) {
	if Code(nil) != "" {
		t.Fatalf("Code(nil) = %q, want empty", Code(nil))
	}
	if Code(errors.New("other")) != "" {
		t.Fatalf("Code(other) = %q, want empty", Code(errors.New("other")))
	}
}

func TestMaskCredentialsUserInfo(t *testing.T) {
	got := maskCredentials("http://user:pass@host/api?ac=list")
	if strings.Contains(got, "user:pass@") {
		t.Fatalf("mask kept userinfo: %q", got)
	}
	if !strings.Contains(got, "://***@") {
		t.Fatalf("mask did not redact userinfo: %q", got)
	}
}

func TestAppendRawParams(t *testing.T) {
	if got := appendRawParams("http://h/a", "  "); got != "http://h/a" {
		t.Fatalf("blank params = %q, want unchanged", got)
	}
	got := appendRawParams("http://h/a?ac=list", "ct=1&x=y")
	if got != "http://h/a?ac=list&ct=1&x=y" {
		t.Fatalf("appendRawParams = %q", got)
	}
}

func TestResponseBodyOverCapWithoutTransportFlagIs502(t *testing.T) {
	client, _ := newTestClient(func(url string, maxBytes int) (*Response, error) {
		return &Response{
			Status:    200,
			Header:    map[string]string{"content-type": "application/json"},
			Body:      strings.Repeat("x", maxBytes+1),
			Truncated: false,
		}, nil
	}, nil)

	_, err := client.FetchPage(context.Background(), Collect{URL: publicURL, Type: TypeJSON, Mid: MidVod}, PageParams{AC: ACList}, 1)
	if err == nil || Code(err) != CodeUnreachable {
		t.Fatalf("err = %v, code = %q, want %q", err, Code(err), CodeUnreachable)
	}
	var pe *ParseError
	if errors.As(err, &pe) {
		t.Fatalf("over-size response must map to bare ErrUnreachable, got ParseError %v", pe)
	}
}

func TestXMLParseErrorMasksAppKeyAndKeepsSnippet(t *testing.T) {
	const appKey = "xml-secret-77"
	body := "<rss><list><video><name>broken</name></list></rss>"
	client, _ := newTestClient(func(url string, maxBytes int) (*Response, error) {
		return &Response{Status: 200, Header: map[string]string{"content-type": "application/xml"}, Body: body}, nil
	}, nil)

	_, err := client.FetchPage(context.Background(), Collect{URL: publicURL, Type: TypeXML, AppKey: appKey, Mid: MidVod}, PageParams{AC: ACList}, 1)
	if err == nil || Code(err) != CodeUnreachable {
		t.Fatalf("err = %v, code = %q, want %q", err, Code(err), CodeUnreachable)
	}
	var pe *ParseError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %T, want *ParseError", err)
	}
	if pe.Reason != "invalid_xml" {
		t.Fatalf("reason = %q, want invalid_xml", pe.Reason)
	}
	if !strings.Contains(pe.URL, "appkey=***") || strings.Contains(pe.URL, appKey) || strings.Contains(err.Error(), appKey) {
		t.Fatalf("diagnostic leaked appkey: url=%q err=%q", pe.URL, err.Error())
	}
	if want := sanitizeSnippet(body, snippetChars); pe.Snippet != want {
		t.Fatalf("snippet = %q, want %q", pe.Snippet, want)
	}
	if pe.Status != 200 || pe.ContentType != "application/xml" {
		t.Fatalf("status/content-type = %d/%q", pe.Status, pe.ContentType)
	}
}
