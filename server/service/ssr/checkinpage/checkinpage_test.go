package checkinpage

import (
	"context"
	"errors"
	"testing"

	"github.com/flipped-aurora/gin-vue-admin/server/service/points/sign"
)

func TestStatusUnauthorized(t *testing.T) {
	store := sign.NewMemoryStore()
	svc := sign.NewService(store)
	s := New(svc, Config{DefaultLang: "zh-Hans"})
	if _, err := s.Status(context.Background(), "zh-Hans", Guest); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("guest err = %v, want unauthorized", err)
	}
}

func TestStatus(t *testing.T) {
	store := sign.NewMemoryStore()
	store.SeedMilestone(sign.Milestone{ID: 1, Name: "连续7天", Days: 7, Points: 10})
	store.SeedSign(1, "2026-01-01", 1)
	svc := sign.NewService(store)
	s := New(svc, Config{DefaultLang: "zh-Hans"})
	data, err := s.Status(context.Background(), "zh-Hans", Identity{UserID: 1, Authenticated: true})
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if !data.Authenticated || len(data.Milestones) != 1 || data.Milestones[0].Name != "连续7天" {
		t.Fatalf("data = %+v", data)
	}
}
