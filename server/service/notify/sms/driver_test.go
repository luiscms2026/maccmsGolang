package sms

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeHTTP is the HTTPClient test double: it records every GET/POST and returns
// scripted responses. It is the "SafeHttpClient 测试替身" the three drivers are
// wired against, so zero real outbound requests happen in these tests.
type fakeHTTP struct {
	mu    sync.Mutex
	gets  []fakeCall
	posts []fakeCall

	getResp  *HTTPResponse
	getErr   error
	postResp *HTTPResponse
	postErr  error
}

type fakeCall struct {
	url     string
	headers map[string]string
	body    string
}

func newFakeHTTP() *fakeHTTP { return &fakeHTTP{} }

func (f *fakeHTTP) Get(_ context.Context, url string, headers map[string]string) (*HTTPResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gets = append(f.gets, fakeCall{url: url, headers: headers})
	return f.getResp, f.getErr
}

func (f *fakeHTTP) Post(_ context.Context, url, body string, headers map[string]string) (*HTTPResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.posts = append(f.posts, fakeCall{url: url, headers: headers, body: body})
	return f.postResp, f.postErr
}

func (f *fakeHTTP) lastGet() (fakeCall, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.gets) == 0 {
		return fakeCall{}, false
	}
	return f.gets[len(f.gets)-1], true
}

func (f *fakeHTTP) lastPost() (fakeCall, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.posts) == 0 {
		return fakeCall{}, false
	}
	return f.posts[len(f.posts)-1], true
}

func jsonBody(t *testing.T, status int, body string) *HTTPResponse {
	t.Helper()
	return &HTTPResponse{Status: status, Body: body}
}

func TestRawurlencodeMatchesPHP(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"/", "%2F"},
		{" ", "%20"},
		{"*", "%2A"},
		{"~", "~"},
		{"a-b_c.d~", "a-b_c.d~"},
		{"13800138000", "13800138000"},
		{"中", "%E4%B8%AD"},
	}
	for _, c := range cases {
		if got := rawurlencode(c.in); got != c.want {
			t.Errorf("rawurlencode(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSha256HexKnownVectors(t *testing.T) {
	if got := sha256hex(""); got != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatalf("sha256hex(empty) = %s", got)
	}
	if got := sha256hex("appkey=k&random=123456&time=1700000000&mobile=13800138000"); got != "5074c33d21eb73167e1173f2b3bf14f4c5b3a4650896496cdf226172e8caa0e8" {
		t.Fatalf("sha256hex(appkey) = %s", got)
	}
}

func TestAliyunCanonicalizeAndSign(t *testing.T) {
	params := map[string]string{"b": "2", "a": "1"}
	if got := aliyunCanonicalize(params); got != "a=1&b=2" {
		t.Fatalf("canonicalize = %q, want a=1&b=2", got)
	}
	if got := aliyunSign(params, "s"); got != "FPbEhXW1hWzM4rHbWYfPCwhcWBQ=" {
		t.Fatalf("aliyunSign = %q, want FPbEhXW1hWzM4rHbWYfPCwhcWBQ=", got)
	}
}

func TestAliyunDriverSendOKAndFailure(t *testing.T) {
	ctx := context.Background()
	http := newFakeHTTP()
	d := NewAliyunDriver(http)
	d.now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }
	d.nonce = func() string { return "abc123" }

	cfg := SmsConfig{AccessKeyID: "ak", AccessKeySecret: "sk", SignName: "sign"}
	msg := Message{To: "13800138000", TemplateCode: "SMS_001", Params: map[string]string{"code": "123456"}}

	// Success: Code == "OK".
	http.getResp = jsonBody(t, 200, `{"Code":"OK"}`)
	if err := d.Send(ctx, cfg, msg); err != nil {
		t.Fatalf("Send(OK) = %v", err)
	}
	call, ok := http.lastGet()
	if !ok {
		t.Fatal("no GET issued")
	}
	if !strings.HasPrefix(call.url, aliyunEndpoint+"?") {
		t.Fatalf("url = %q, want aliyun endpoint", call.url)
	}
	if !strings.Contains(call.url, "Signature=") {
		t.Fatalf("url missing Signature: %q", call.url)
	}
	if !strings.Contains(call.url, "SignatureNonce=abc123") {
		t.Fatalf("url missing nonce: %q", call.url)
	}

	// Failure: Code != "OK" -> NetworkError(ClientError), not a success.
	http.getResp = jsonBody(t, 200, `{"Code":"isv.BUSINESS_LIMIT_CONTROL","Message":"limited"}`)
	err := d.Send(ctx, cfg, msg)
	var ne *NetworkError
	if !errors.As(err, &ne) || ne.Kind != KindClientError {
		t.Fatalf("Send(non-OK) = %v, want NetworkError(ClientError)", err)
	}
}

func TestTencentDriverSendOKAndFailure(t *testing.T) {
	ctx := context.Background()
	http := newFakeHTTP()
	d := NewTencentDriver(http)
	d.now = func() time.Time { return time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC) }

	cfg := SmsConfig{AccessKeyID: "ak", AccessKeySecret: "sk", SignName: "sign", AppID: "1400000000"}
	msg := Message{To: "13800138000", TemplateCode: "1234", Params: map[string]string{"code": "123456"}}

	http.getResp = jsonBody(t, 200, `{"Response":{"SendStatusSet":[{"Code":"Ok"}]}}`)
	if err := d.Send(ctx, cfg, msg); err != nil {
		t.Fatalf("Send(Ok) = %v", err)
	}
	call, ok := http.lastGet()
	if !ok {
		t.Fatal("no GET issued")
	}
	if call.headers["Authorization"] == "" || !strings.HasPrefix(call.headers["Authorization"], "TC3-HMAC-SHA256 ") {
		t.Fatalf("Authorization header missing: %v", call.headers)
	}
	if call.headers["Host"] != tencentHost {
		t.Fatalf("Host header = %q", call.headers["Host"])
	}

	// Error envelope -> ClientError.
	http.getResp = jsonBody(t, 200, `{"Response":{"Error":{"Code":"FailedOperation","Message":"boom"}}}`)
	err := d.Send(ctx, cfg, msg)
	var ne *NetworkError
	if !errors.As(err, &ne) || ne.Kind != KindClientError {
		t.Fatalf("Send(Error) = %v, want NetworkError(ClientError)", err)
	}

	// SendStatus Code != "Ok" -> ClientError.
	http.getResp = jsonBody(t, 200, `{"Response":{"SendStatusSet":[{"Code":"FailedOperation.SignatureIncorrectOrExpired"}]}}`)
	err = d.Send(ctx, cfg, msg)
	if !errors.As(err, &ne) || ne.Kind != KindClientError {
		t.Fatalf("Send(bad status) = %v, want NetworkError(ClientError)", err)
	}
}

func TestTencentV5DriverJudgesResultZero(t *testing.T) {
	ctx := context.Background()
	http := newFakeHTTP()
	d := NewTencentV5Driver(http)
	d.now = func() time.Time { return time.Unix(1700000000, 0) }
	d.rand = func() int { return 123456 }

	cfg := SmsConfig{AppID: "1400000000", AppKey: "k", SignName: "sign"}
	msg := Message{To: "13800138000", TemplateCode: "999", Params: map[string]string{"code": "123456"}}

	// The v10 bug checked ErrorCode; the v5 response carries only result. Here
	// result==0 must succeed even though no ErrorCode key exists.
	http.postResp = jsonBody(t, 200, `{"result":0,"errmsg":"OK"}`)
	if err := d.Send(ctx, cfg, msg); err != nil {
		t.Fatalf("Send(result=0) = %v, want nil", err)
	}
	call, ok := http.lastPost()
	if !ok {
		t.Fatal("no POST issued")
	}
	if !strings.HasPrefix(call.url, tencentV5URL+"?sdkappid=1400000000&random=123456") {
		t.Fatalf("url = %q", call.url)
	}
	if call.headers["Content-Type"] != "application/json" {
		t.Fatalf("Content-Type = %q", call.headers["Content-Type"])
	}
	var body tencentV5Body
	if err := json.Unmarshal([]byte(call.body), &body); err != nil {
		t.Fatalf("unmarshal body: %v", err)
	}
	if body.Sig != "5074c33d21eb73167e1173f2b3bf14f4c5b3a4650896496cdf226172e8caa0e8" {
		t.Fatalf("sig = %q, want known sha256", body.Sig)
	}
	if body.Tel.NationCode != "86" || body.Tel.Mobile != "13800138000" {
		t.Fatalf("tel = %+v", body.Tel)
	}
	if len(body.Params) != 1 || body.Params[0] != "123456" {
		t.Fatalf("params = %v, want [123456]", body.Params)
	}

	// result != 0 -> ClientError, even when ErrorCode is absent (the exact
	// distinction from the v10 bug).
	http.postResp = jsonBody(t, 200, `{"result":1016,"errmsg":"bad mobile"}`)
	err := d.Send(ctx, cfg, msg)
	var ne *NetworkError
	if !errors.As(err, &ne) || ne.Kind != KindClientError {
		t.Fatalf("Send(result=1016) = %v, want NetworkError(ClientError)", err)
	}

	// result present-but-null (malformed) -> ClientError, never success.
	http.postResp = jsonBody(t, 200, `{"errmsg":"no result"}`)
	err = d.Send(ctx, cfg, msg)
	if !errors.As(err, &ne) || ne.Kind != KindClientError {
		t.Fatalf("Send(no result) = %v, want NetworkError(ClientError)", err)
	}
}

func TestDriverPropagatesTransportError(t *testing.T) {
	ctx := context.Background()
	http := newFakeHTTP()
	http.getErr = &NetworkError{Kind: KindTimeout, Message: "timeout"}
	d := NewAliyunDriver(http)

	err := d.Send(ctx, SmsConfig{AccessKeyID: "ak"}, Message{To: "1"})
	var ne *NetworkError
	if !errors.As(err, &ne) || ne.Kind != KindTimeout {
		t.Fatalf("Send = %v, want NetworkError(Timeout)", err)
	}

	// SSRF intercept propagates as BlockedURLError (used by TestConnection).
	http.getErr = &BlockedURLError{URL: "https://127.0.0.1/"}
	err = d.Send(ctx, SmsConfig{AccessKeyID: "ak"}, Message{To: "1"})
	var blocked *BlockedURLError
	if !errors.As(err, &blocked) {
		t.Fatalf("Send = %v, want BlockedURLError", err)
	}
}
