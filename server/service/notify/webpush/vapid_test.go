package webpush

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

// vapidSource is a synthetic VapidSource for tests.
type vapidSource struct {
	enabled   bool
	publicKey string
	err       error
}

func (v *vapidSource) PublicConfig(_ context.Context) (bool, string, error) {
	return v.enabled, v.publicKey, v.err
}

// --- 验收：GET vapid 响应不含私钥，只回 enabled + vapid_public ---

func TestVapidPublicReady(t *testing.T) {
	v := NewVapid(&vapidSource{enabled: true, publicKey: "BPub_Key_123"})

	view, err := v.Public(ctx())
	if err != nil {
		t.Fatalf("Public error = %v", err)
	}
	if !view.Enabled {
		t.Fatalf("Enabled = false, want true when switch on and key present")
	}
	if view.VapidPublic != "BPub_Key_123" {
		t.Fatalf("VapidPublic = %q, want BPub_Key_123", view.VapidPublic)
	}
}

func TestVapidPublicNotReady(t *testing.T) {
	cases := []struct {
		name      string
		enabled   bool
		publicKey string
	}{
		{"switch off", false, "BPub_Key_123"},
		{"empty key", true, ""},
		{"whitespace key", true, "   "},
		{"off and empty", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := NewVapid(&vapidSource{enabled: tc.enabled, publicKey: tc.publicKey})
			view, err := v.Public(ctx())
			if err != nil {
				t.Fatalf("Public error = %v", err)
			}
			if view.Enabled {
				t.Fatalf("Enabled = true, want false (enabled=%v key=%q)", tc.enabled, tc.publicKey)
			}
			if view.VapidPublic != "" {
				t.Fatalf("VapidPublic = %q, want empty when not ready", view.VapidPublic)
			}
		})
	}
}

func TestVapidPublicSourceErrorPropagates(t *testing.T) {
	sentinel := errors.New("webpush: synthetic config failure")
	v := NewVapid(&vapidSource{enabled: true, publicKey: "k", err: sentinel})

	if _, err := v.Public(ctx()); !errors.Is(err, sentinel) {
		t.Fatalf("Public error = %v, want sentinel", err)
	}
}

// TestVapidPublicViewHasNoSecretFields enforces the "私钥与 vapid_subject 永不
// 出响应" invariant structurally: the response type has exactly two fields and
// neither is a secret. Any future field added here that carries the private key
// or the subject would fail this test.
func TestVapidPublicViewHasNoSecretFields(t *testing.T) {
	typ := reflect.TypeOf(VapidPublicView{})
	fields := reflect.VisibleFields(typ)
	if len(fields) != 2 {
		t.Fatalf("VapidPublicView has %d fields, want exactly 2 (enabled, vapid_public)", len(fields))
	}
	for _, f := range fields {
		lower := strings.ToLower(f.Name)
		if strings.Contains(lower, "private") || strings.Contains(lower, "secret") || strings.Contains(lower, "subject") {
			t.Fatalf("secret field %q leaked into VapidPublicView", f.Name)
		}
	}
	// The two expected fields, by name.
	names := map[string]bool{}
	for _, f := range fields {
		names[f.Name] = true
	}
	if !names["Enabled"] || !names["VapidPublic"] {
		t.Fatalf("VapidPublicView fields = %v, want Enabled + VapidPublic", names)
	}
}

// TestVapidSourceExposesOnlyPublicConfig enforces the same invariant at the
// configuration boundary: VapidSource has a single method that exposes the
// enabled switch and public key, and no method whose name references the
// private key or the subject — those values cannot be read at all.
func TestVapidSourceExposesOnlyPublicConfig(t *testing.T) {
	typ := reflect.TypeOf((*VapidSource)(nil)).Elem()
	if typ.NumMethod() != 1 {
		t.Fatalf("VapidSource has %d methods, want exactly 1", typ.NumMethod())
	}
	name := typ.Method(0).Name
	if strings.Contains(strings.ToLower(name), "private") || strings.Contains(strings.ToLower(name), "subject") || strings.Contains(strings.ToLower(name), "secret") {
		t.Fatalf("VapidSource method %q could expose a secret", name)
	}
	if name != "PublicConfig" {
		t.Fatalf("VapidSource method = %q, want PublicConfig", name)
	}
}
