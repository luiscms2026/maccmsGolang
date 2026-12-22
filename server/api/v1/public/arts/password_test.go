package art

import (
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func newCtx(remoteAddr string, hdr map[string]string) *gin.Context {
	gin.SetMode(gin.TestMode)
	req := httptest.NewRequest("POST", "/api/arts/1/password", nil)
	req.RemoteAddr = remoteAddr
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = req
	return c
}

func TestClientIPIgnoresUntrustedXFF(t *testing.T) {
	// v11 ClientIp::resolve with no trusted proxy: a forged X-Forwarded-For
	// must be ignored and the socket remote address used instead.
	c := newCtx("203.0.113.9:4000", map[string]string{
		"X-Forwarded-For": "198.51.100.7, 10.0.0.1",
	})
	if got := clientIP(c); got != "203.0.113.9" {
		t.Fatalf("clientIP = %q, want %q (XFF must be ignored)", got, "203.0.113.9")
	}
}

func TestClientIPIPv6(t *testing.T) {
	c := newCtx("[2001:db8::1]:4000", map[string]string{
		"X-Forwarded-For": "198.51.100.7",
	})
	if got := clientIP(c); got != "2001:db8::1" {
		t.Fatalf("clientIP = %q, want %q", got, "2001:db8::1")
	}
}

func TestBearerToken(t *testing.T) {
	cases := []struct {
		header string
		want   string
	}{
		{"", ""},
		{"Bearer abc", "abc"},
		{"bearer  abc ", "abc"},
		{"Basic abc", ""},
	}
	for _, c := range cases {
		if got := bearerToken(c.header); got != c.want {
			t.Errorf("bearerToken(%q) = %q, want %q", c.header, got, c.want)
		}
	}
}

func TestIdentityGuestUsesIP(t *testing.T) {
	h := &handler{} // authSvc nil -> guest
	c := newCtx("203.0.113.9:4000", map[string]string{
		"X-Forwarded-For": "198.51.100.7",
	})
	if got := h.identity(c); got != "ip:203.0.113.9" {
		t.Fatalf("identity = %q, want %q (guest keyed by socket IP, not XFF)", got, "ip:203.0.113.9")
	}
}
