package templatemarket

import (
	"strings"
	"testing"
)

func TestPackageGateAcceptsSafe(t *testing.T) {
	g := NewPackageGate()
	files := map[string]string{
		"html/index/index.twig": `{{ theme "logo" }} {{ asset "app.css" }}`,
		"html/vod/detail.twig":  "{{ if .Items }}{{ range .Items }}{{ .Name }}{{ end }}{{ end }}",
		"asset/app.css":         "body{}",
	}
	if r := g.RunPackage(files, "mydir"); !r.Passed {
		t.Fatalf("RunPackage = %v, want pass", r.Errors)
	}
}

func TestPackageGateRejectsForbiddenWithRelpath(t *testing.T) {
	g := NewPackageGate()
	files := map[string]string{
		"html/index/index.twig": "{{ x|sort }}",
	}
	r := g.RunPackage(files, "mydir")
	if r.Passed {
		t.Fatal("RunPackage passed, want reject")
	}
	joined := strings.Join(r.Errors, ";")
	if !strings.Contains(joined, "html/index/index.twig:") || !strings.Contains(joined, "sort") {
		t.Fatalf("errors = %v, want relpath-prefixed sort rejection", r.Errors)
	}
}

func TestPackageGateRejectsUnregisteredFunction(t *testing.T) {
	g := NewPackageGate()
	files := map[string]string{"html/index/index.twig": "{{ evil() }}"}
	if r := g.RunPackage(files, "d"); r.Passed {
		t.Fatal("RunPackage passed unregistered function, want reject")
	}
}

// TestPackageGateRejectsUppercaseTwig locks the P1 fix for the case-insensitive
// extension bypass: a package shipping `html/index/index.TWIG` with a forbidden
// construct must be gated (the fileguard lowercases the extension and admits the
// file, so the gate must not skip it on the case of the suffix).
func TestPackageGateRejectsUppercaseTwig(t *testing.T) {
	g := NewPackageGate()
	files := map[string]string{"html/index/index.TWIG": "{{ x|sort }}"}
	r := g.RunPackage(files, "mydir")
	if r.Passed {
		t.Fatal("RunPackage passed a .TWIG forbidden construct, want reject")
	}
	if !strings.Contains(strings.Join(r.Errors, ";"), "sort") {
		t.Fatalf("errors = %v, want sort rejection", r.Errors)
	}
}
