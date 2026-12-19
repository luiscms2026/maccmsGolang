package heartbeatping

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func newTestPinger(cfg MonitorConfig, client Client, logger Logger) (*Pinger, *MemoryConfigSource) {
	src := NewMemoryConfigSource(cfg)
	return NewPinger(src, client, logger), src
}

// TestPingerNotConfigured pins v11 E5 / the null branch: a blank (or
// whitespace-only) URL is ResultNotConfigured and no request is issued.
func TestPingerNotConfigured(t *testing.T) {
	ctx := context.Background()
	for _, url := range []string{"", "   ", "\t\n"} {
		cli := &fakeClient{resp: &Response{Status: 200}}
		p, _ := newTestPinger(MonitorConfig{HeartbeatURL: url}, cli, nil)
		res, err := p.Ping(ctx)
		if err != nil || res != ResultNotConfigured {
			t.Fatalf("Ping(url=%q) = (%v, %v), want ResultNotConfigured", url, res, err)
		}
		if cli.hitCount() != 0 {
			t.Fatalf("Ping(url=%q) issued %d requests, want 0", url, cli.hitCount())
		}
	}
}

// TestPingerSuccess pins the true branch: a 2xx/3xx reply is ResultOK and the
// request carries allowPrivate from config.
func TestPingerSuccess(t *testing.T) {
	ctx := context.Background()
	cli := &fakeClient{resp: &Response{Status: 200}}
	p, _ := newTestPinger(MonitorConfig{HeartbeatURL: "https://hc-ping.com/keep", WebhookAllowPrivate: true}, cli, nil)

	res, err := p.Ping(ctx)
	if err != nil || res != ResultOK {
		t.Fatalf("Ping = (%v, %v), want ResultOK", res, err)
	}
	if cli.hitCount() != 1 || len(cli.allowPrivates) != 1 || !cli.allowPrivates[0] {
		t.Fatalf("Ping issued %d hits, allowPrivate=%v, want 1 hit with allowPrivate=true", cli.hitCount(), cli.allowPrivates)
	}
}

// TestPingerFailureKinds pins the false branch for every v11 failure kind: the
// result is ResultFailed (never an error) and the kind survives into the log.
func TestPingerFailureKinds(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name   string
		err    error
		reason string
	}{
		{"blocked", &Failure{Kind: KindBlocked}, "blocked"},
		{"timeout", &Failure{Kind: KindTimeout}, "timeout"},
		{"connection_failed", &Failure{Kind: KindConnectionFailed}, "connection_failed"},
		{"server_error", &Failure{Kind: KindServerError, StatusCode: 500}, "server_error 500"},
		{"client_error", &Failure{Kind: KindClientError, StatusCode: 404}, "client_error 404"},
		{"too_large", &Failure{Kind: KindTooLarge}, "response_too_large"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cli := &fakeClient{err: tc.err}
			log := &bufferLogger{}
			p, _ := newTestPinger(MonitorConfig{HeartbeatURL: "https://hc-ping.com/abc"}, cli, log)

			res, err := p.Ping(ctx)
			if err != nil {
				t.Fatalf("Ping = (%v, %v), want (ResultFailed, nil) — pinger never errors on a heartbeat failure", res, err)
			}
			if res != ResultFailed {
				t.Fatalf("Ping = %v, want ResultFailed", res)
			}
			if cli.hitCount() != 1 {
				t.Fatalf("issued %d hits, want 1", cli.hitCount())
			}
			msgs := log.all()
			if len(msgs) != 1 || !strings.Contains(msgs[0], tc.reason) {
				t.Fatalf("log = %v, want exactly one line containing %q", msgs, tc.reason)
			}
		})
	}
}

// TestPingerLogsHostNotURL pins the credential-masking contract: the failure
// log contains the host but never the secret path segment.
func TestPingerLogsHostNotURL(t *testing.T) {
	ctx := context.Background()
	secret := "uuid-supersecret"
	host := "hb.example.test"
	cli := &fakeClient{err: &Failure{Kind: KindServerError, StatusCode: 500}}
	log := &bufferLogger{}
	p, _ := newTestPinger(MonitorConfig{HeartbeatURL: "http://" + host + "/status/500/" + secret}, cli, log)

	res, _ := p.Ping(ctx)
	if res != ResultFailed {
		t.Fatalf("Ping = %v, want ResultFailed", res)
	}
	msgs := log.all()
	if len(msgs) != 1 {
		t.Fatalf("log lines = %d, want 1", len(msgs))
	}
	if !strings.Contains(msgs[0], "host="+host) {
		t.Errorf("log %q missing host=%s", msgs[0], host)
	}
	if strings.Contains(msgs[0], secret) {
		t.Errorf("log %q leaks the secret path segment %q", msgs[0], secret)
	}
}

// TestPingerConfigReadErrorPins the fail-closed config path: an unavailable
// config store is an error (the command layer maps it to exit 1), never a
// silent skip.
func TestPingerConfigReadError(t *testing.T) {
	ctx := context.Background()
	p := NewPinger(&errConfigSource{err: errors.New("db down")}, &fakeClient{}, nil)
	res, err := p.Ping(ctx)
	if err == nil {
		t.Fatalf("Ping = (%v, nil), want an error on config read failure", res)
	}
	if res != ResultFailed {
		t.Fatalf("Ping result = %v, want ResultFailed", res)
	}
}
