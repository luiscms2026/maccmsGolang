package heartbeatping

import (
	"context"
	"errors"
	"strconv"
	"testing"
)

func newTestClient(transport *fakeTransport, resolver Resolver) *SafeClient {
	return NewSafeClient(transport, resolver)
}

// TestClientStatusBoundaries pins the v11 E2 status mapping: 2xx/3xx → success
// (204/399/302 included), 400 → client_error, 500 → server_error.
func TestClientStatusBoundaries(t *testing.T) {
	ctx := context.Background()
	tr := &fakeTransport{resp: &Response{Status: 200}}
	c := newTestClient(tr, publicResolver())

	cases := []struct {
		status int
		wantOK bool
		kind   FailureKind
	}{
		{204, true, ""},
		{200, true, ""},
		{399, true, ""},
		{302, true, ""}, // 3xx not followed → success
		{400, false, KindClientError},
		{404, false, KindClientError},
		{500, false, KindServerError},
		{503, false, KindServerError},
	}
	for _, tc := range cases {
		tr.resp = &Response{Status: tc.status}
		resp, err := c.Get(ctx, "http://public.example.test/status/"+strconv.Itoa(tc.status), false)
		if tc.wantOK {
			if err != nil || resp == nil || resp.Status != tc.status {
				t.Errorf("status %d = (%v, %v), want success", tc.status, resp, err)
			}
			continue
		}
		var f *Failure
		if !errors.As(err, &f) {
			t.Fatalf("status %d err = %v, want *Failure", tc.status, err)
		}
		if f.Kind != tc.kind || f.StatusCode != tc.status {
			t.Errorf("status %d = %+v, want kind=%s code=%d", tc.status, f, tc.kind, tc.status)
		}
	}
}

// TestClient302DoesNotFollow pins v11 E1: a 302 is a success and no second
// request is issued (the transport is called exactly once).
func TestClient302DoesNotFollow(t *testing.T) {
	ctx := context.Background()
	tr := &fakeTransport{resp: &Response{Status: 302}}
	c := newTestClient(tr, publicResolver())

	resp, err := c.Get(ctx, "http://public.example.test/redirect", false)
	if err != nil || resp.Status != 302 {
		t.Fatalf("302 = (%v, %v), want success", resp, err)
	}
	if tr.hitCount() != 1 {
		t.Fatalf("302 issued %d requests, want exactly 1", tr.hitCount())
	}
}

// TestClientSSRFBlocked pins v11 E4: a domain resolving to a private IP is
// blocked before any request (transport sees zero hits).
func TestClientSSRFBlocked(t *testing.T) {
	ctx := context.Background()
	tr := &fakeTransport{resp: &Response{Status: 200}}
	c := newTestClient(tr, publicResolver())

	_, err := c.Get(ctx, "http://internal.example.test/ping", false)
	var f *Failure
	if !errors.As(err, &f) || f.Kind != KindBlocked {
		t.Fatalf("private domain err = %v, want KindBlocked", err)
	}
	if tr.hitCount() != 0 {
		t.Fatalf("blocked target issued %d requests, want 0", tr.hitCount())
	}
}

// TestClientAllowPrivatePins the webhook_allow_private pass-through: the same
// private target is dialed when allowPrivate is true.
func TestClientAllowPrivate(t *testing.T) {
	ctx := context.Background()
	tr := &fakeTransport{resp: &Response{Status: 200}}
	c := newTestClient(tr, publicResolver())

	resp, err := c.Get(ctx, "http://internal.example.test/ping", true)
	if err != nil || resp.Status != 200 {
		t.Fatalf("allowPrivate = (%v, %v), want success", resp, err)
	}
	if tr.hitCount() != 1 {
		t.Fatalf("allowPrivate issued %d requests, want 1", tr.hitCount())
	}
}

// TestClientTooLarge pins v11 ResponseTooLargeException: a truncated body is a
// KindTooLarge failure.
func TestClientTooLarge(t *testing.T) {
	ctx := context.Background()
	tr := &fakeTransport{resp: &Response{Status: 200, Truncated: true}}
	c := newTestClient(tr, publicResolver())

	_, err := c.Get(ctx, "http://public.example.test/big", false)
	var f *Failure
	if !errors.As(err, &f) || f.Kind != KindTooLarge {
		t.Fatalf("truncated err = %v, want KindTooLarge", err)
	}
}

// TestClientNetworkAndTimeout pins the failure classification: a plain error
// → connection_failed; a timeout → timeout.
func TestClientNetworkAndTimeout(t *testing.T) {
	ctx := context.Background()

	tr := &fakeTransport{err: errors.New("connection refused")}
	c := newTestClient(tr, publicResolver())
	_, err := c.Get(ctx, "http://public.example.test/x", false)
	var f *Failure
	if !errors.As(err, &f) || f.Kind != KindConnectionFailed {
		t.Fatalf("plain err = %v, want KindConnectionFailed", err)
	}

	tr2 := &fakeTransport{err: context.DeadlineExceeded}
	c2 := newTestClient(tr2, publicResolver())
	_, err = c2.Get(ctx, "http://public.example.test/x", false)
	if !errors.As(err, &f) || f.Kind != KindTimeout {
		t.Fatalf("deadline err = %v, want KindTimeout", err)
	}
}
