package adpage

import (
	"context"
	"testing"
)

func TestNilService(t *testing.T) {
	s := New(nil)
	if got := s.Handle(context.Background(), "t", "ip", "ua", nil, nil, 0); got != "" {
		t.Fatalf("nil service -> %q, want empty (reject)", got)
	}
}
