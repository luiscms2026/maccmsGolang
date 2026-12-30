package themepackpage

import "testing"

func TestIsSafeRelpath(t *testing.T) {
	cases := map[string]bool{
		"assets/icon.svg": true,
		"css/theme.css":   true,
		"../secret":       false,
		"/etc/passwd":     false,
		"a//b":            false,
		"a\\b":            false,
		"":                false,
		"..":              false,
	}
	for p, want := range cases {
		if got := IsSafeRelpath(p); got != want {
			t.Errorf("IsSafeRelpath(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestIsAllowedRelpath(t *testing.T) {
	if !IsAllowedRelpath("assets/icon.svg") {
		t.Fatalf("assets/icon.svg should be allowed")
	}
	if IsAllowedRelpath("secret.txt") {
		t.Fatalf("secret.txt should be rejected")
	}
}
