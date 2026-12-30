package content_quality_score

import (
	"strings"
	"testing"
)

func TestMigrations(t *testing.T) {
	ms := Migrations()
	if len(ms) != 1 {
		t.Fatalf("Migrations() len = %d, want 1", len(ms))
	}
	if ms[0].Version <= 0 || ms[0].Name == "" {
		t.Fatalf("migration version/name = %d/%q", ms[0].Version, ms[0].Name)
	}
	if len(ms[0].Up) != 1 || len(ms[0].Down) != 1 {
		t.Fatalf("up/down len = %d/%d, want 1/1", len(ms[0].Up), len(ms[0].Down))
	}
	if !strings.Contains(ms[0].Up[0], "CREATE TABLE IF NOT EXISTS content_quality_score") {
		t.Fatalf("up missing CREATE TABLE IF NOT EXISTS content_quality_score")
	}
	if !strings.Contains(ms[0].Up[0], "ENGINE=InnoDB") || !strings.Contains(ms[0].Up[0], "utf8mb4") {
		t.Fatalf("up missing InnoDB/utf8mb4")
	}
	if !strings.Contains(ms[0].Down[0], "DROP TABLE IF EXISTS content_quality_score") {
		t.Fatalf("down missing DROP TABLE IF EXISTS content_quality_score")
	}
}
