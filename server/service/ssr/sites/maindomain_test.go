package sites

import (
	"context"
	"testing"
)

func TestMainDomainProvider(t *testing.T) {
	tests := []struct {
		name    string
		url     string
		want    string
		wantErr bool
	}{
		{name: "https host", url: "https://example.com", want: "example.com"},
		{name: "http host uppercase", url: "http://EXAMPLE.COM", want: "example.com"},
		{name: "host with port", url: "https://example.com:8080", want: "example.com"},
		{name: "idn host", url: "https://münchen.de", want: "xn--mnchen-3ya.de"},
		{name: "empty url", url: "", want: ""},
		{name: "no scheme", url: "example.com", want: ""},
		{name: "malformed", url: "https://", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := NewMainDomainProvider(&fakeSiteURLSource{url: tt.url})
			got, err := p.MainDomain(context.Background())
			if (err != nil) != tt.wantErr {
				t.Fatalf("MainDomain err = %v, wantErr %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("MainDomain = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMainDomainProviderSourceErrorPropagates(t *testing.T) {
	p := NewMainDomainProvider(&fakeSiteURLSource{err: context.Canceled})
	if _, err := p.MainDomain(context.Background()); err == nil {
		t.Fatalf("expected source error to propagate")
	}
}
