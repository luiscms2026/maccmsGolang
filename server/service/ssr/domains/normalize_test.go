package domains

import "testing"

func TestNormalize(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
		ok   bool
	}{
		{name: "ascii passthrough", raw: "example.com", want: "example.com", ok: true},
		{name: "uppercase lowers", raw: "EXAMPLE.COM", want: "example.com", ok: true},
		{name: "mixed case", raw: "Www.Example.COM", want: "www.example.com", ok: true},
		{name: "surrounding whitespace trimmed", raw: "  example.com\t\n", want: "example.com", ok: true},
		{name: "one trailing dot", raw: "example.com.", want: "example.com", ok: true},
		{name: "several trailing dots", raw: "example.com..", want: "example.com", ok: true},
		{name: "port stripped", raw: "example.com:8080", want: "example.com", ok: true},
		{name: "port with trailing dot", raw: "EXAMPLE.com.:8080", want: "example.com", ok: true},
		{name: "single label", raw: "localhost", want: "localhost", ok: true},
		{name: "hyphen in middle", raw: "my-site.example.com", want: "my-site.example.com", ok: true},
		{name: "idn chinese", raw: "中文.com", want: "xn--fiq228c.com", ok: true},
		{name: "idn german", raw: "münchen.de", want: "xn--mnchen-3ya.de", ok: true},
		{name: "idn espanol", raw: "mañana.com", want: "xn--maana-pta.com", ok: true},

		{name: "empty", raw: "", ok: false},
		{name: "whitespace only", raw: "   \t  ", ok: false},
		{name: "only dots", raw: "...", ok: false},
		{name: "underscore label", raw: "exa_mple.com", ok: false},
		{name: "leading hyphen label", raw: "-example.com", ok: false},
		{name: "trailing hyphen label", raw: "example-.com", ok: false},
		{name: "double hyphen in middle allowed", raw: "a--b.com", want: "a--b.com", ok: true},
		{name: "label over 63 chars", raw: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.com", ok: false},
		{name: "colon with empty port", raw: "example.com:", ok: false},
		{name: "double port", raw: "example.com:80:90", ok: false},
		{name: "colon mid label", raw: "exa:mple.com", ok: false},
		{name: "space inside", raw: "exa mple.com", ok: false},
		{name: "empty label leading dot", raw: ".example.com", ok: false},
		{name: "empty label double dot", raw: "example..com", ok: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := Normalize(tt.raw)
			if ok != tt.ok {
				t.Fatalf("Normalize(%q) ok = %v, want %v (got %q)", tt.raw, ok, tt.ok, got)
			}
			if ok && got != tt.want {
				t.Fatalf("Normalize(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}

// TestNormalizeLengthCap asserts the 253-character total-length ceiling after
// punycode conversion.
func TestNormalizeLengthCap(t *testing.T) {
	// 63-char labels are legal; 4 labels + 3 dots = 255 chars > 253.
	long := makeLabel(63) + "." + makeLabel(63) + "." + makeLabel(63) + "." + makeLabel(63)
	if _, ok := Normalize(long); ok {
		t.Fatalf("Normalize(%d chars) should be rejected (>253)", len(long))
	}

	// 253 chars total (3×63 + 20 + 20 + 19 label chars + 5 dots) is within the cap.
	within := makeLabel(63) + "." + makeLabel(63) + "." + makeLabel(63) + "." + makeLabel(20) + "." + makeLabel(20) + "." + makeLabel(19)
	if len(within) != 253 {
		t.Fatalf("test setup: within = %d chars, want 253", len(within))
	}
	if _, ok := Normalize(within); !ok {
		t.Fatalf("Normalize(253-char valid domain) should pass")
	}
}

func makeLabel(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = 'a'
	}
	return string(b)
}
