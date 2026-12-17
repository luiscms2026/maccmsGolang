package templatepkg

import (
	"strings"
	"testing"
)

// TestGateContractForbidden pins the contract regex blacklist (the v11
// FORBIDDEN_PATTERNS subset translated to Go).
func TestGateContractForbidden(t *testing.T) {
	g := NewGate()
	cases := []struct {
		content string
		needle  string
	}{
		{"{% use 'blocks.twig' %}", "use"},
		{"{{ list|sort }}", "sort"},
		{"{% sandbox %}{% endsandbox %}", "sandbox"},
		{"{{ template_from_string('x') }}", "template_from_string"},
		{"{{ source('other.twig') }}", "source"},
		{"{{ dump() }}", "dump"},
	}
	for _, tc := range cases {
		r := g.Run(tc.content)
		if r.Passed {
			t.Errorf("Run(%q) passed, want reject", tc.content)
			continue
		}
		if !strings.Contains(strings.Join(r.Errors, ";"), tc.needle) {
			t.Errorf("Run(%q) errors = %v, want contains %q", tc.content, r.Errors, tc.needle)
		}
	}
}

// TestGateAcceptsSafe verifies legal whitelisted constructs pass.
func TestGateAcceptsSafe(t *testing.T) {
	g := NewGate()
	safe := []string{
		`{{ theme "logo" }}`,
		`{{ asset "app.css" }}`,
		`{{ if .Items }}{{ range .Items }}{{ .Name }}{{ end }}{{ end }}`,
		`{{ define "x" }}hello{{ end }}{{ template "x" }}`,
	}
	for _, content := range safe {
		if r := g.Run(content); !r.Passed {
			t.Errorf("Run(%q) = %v, want pass", content, r.Errors)
		}
	}
}

// TestGateRejectsUnregisteredFunction verifies an unregistered function is a
// sandbox violation.
func TestGateRejectsUnregisteredFunction(t *testing.T) {
	g := NewGate()
	r := g.Run("{{ evil() }}")
	if r.Passed {
		t.Fatal("Run({{ evil() }}) passed, want reject")
	}
	if !strings.Contains(strings.Join(r.Errors, ";"), "not defined") {
		t.Errorf("errors = %v, want contains \"not defined\"", r.Errors)
	}
}

// TestGateRejectsSyntaxError verifies an unclosed tag is a compile error.
func TestGateRejectsSyntaxError(t *testing.T) {
	g := NewGate()
	r := g.Run("{{ if .X }}unclosed")
	if r.Passed {
		t.Fatal("Run(unclosed) passed, want reject")
	}
	if !strings.Contains(strings.Join(r.Errors, ";"), "compile_error") {
		t.Errorf("errors = %v, want contains \"compile_error\"", r.Errors)
	}
}

// TestGateRejectsTwigTag verifies residual Twig tags are rejected (they have no
// Go-template equivalent and must not be silently passed through as literal text).
func TestGateRejectsTwigTag(t *testing.T) {
	g := NewGate()
	for _, content := range []string{
		"{% extends 'default/_layout.twig' %}",
		"{% if x %}y{% endif %}",
	} {
		if r := g.Run(content); r.Passed {
			t.Errorf("Run(%q) passed, want reject", content)
		}
	}
}
