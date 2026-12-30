package pwapage

import (
	"context"
	"testing"
)

func TestNilService(t *testing.T) {
	s := New(nil)
	if _, _, err := s.Manifest(context.Background(), nil, ""); err == nil {
		t.Fatalf("nil service -> nil error, want errNoService")
	}
	if _, _, err := s.ServiceWorker(""); err == nil {
		t.Fatalf("nil service -> nil error")
	}
	if _, _, err := s.OfflineHtml(""); err == nil {
		t.Fatalf("nil service -> nil error")
	}
}
