package objectstore

import (
	"context"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/builder/templatepkg/storage"
)

// TestStoreNotConfigured locks the misconfigured-store degradation: a nil
// client / empty bucket reads as not-found and writes fail explicitly, never a
// panic or a silent success.
func TestStoreNotConfigured(t *testing.T) {
	ctx := context.Background()
	s := NewStore(nil, "")

	if _, err := s.Get(ctx, "templates/default/published.json"); err != storage.ErrNotFound {
		t.Fatalf("Get(nil client) = %v, want ErrNotFound", err)
	}
	if err := s.Put(ctx, "k", []byte("v")); err == nil {
		t.Fatal("Put(nil client) = nil, want an error")
	}
	if ok, err := s.Exists(ctx, "k"); err != nil || ok {
		t.Fatalf("Exists(nil client) = (%v, %v), want (false, nil)", ok, err)
	}
	if keys, err := s.List(ctx, "prefix/"); err != nil || keys != nil {
		t.Fatalf("List(nil client) = (%v, %v), want (nil, nil)", keys, err)
	}
	if err := s.Delete(ctx, "k"); err != nil {
		t.Fatalf("Delete(nil client) = %v, want nil", err)
	}
}
