package urlrule

import "testing"

// TestEncodeIDAgainstV10Golden pins IdCodec::encode() against the byte-exact
// golden vectors produced by running v10 mac_alphaID() verbatim in a PHP 8.3
// container (v11 tests/Unit/Util/IdCodecTest.php). Every synthetic input, no
// network/database/credentials.
func TestEncodeIDAgainstV10Golden(t *testing.T) {
	tests := []struct {
		name string
		id   int64
		key  string
		len  int
		want string
	}{
		{"id=1,key=abcdefg,len=6", 1, "abcdefg", 6, "SCCCCS"},
		{"id=123,key=abcdefg,len=6", 123, "abcdefg", 6, "SCCCSz"},
		{"id=999999,key=abcdefg,len=6", 999999, "abcdefg", 6, "SCIsFS"},
		{"id=1,key=abcdefg,len=4", 1, "abcdefg", 4, "SCCS"},
		{"id=123456789,key=abcdefg,len=6", 123456789, "abcdefg", 6, "SLHCEV"},
		{"id=123,key=MyS3cretKey!,len=6", 123, "MyS3cretKey!", 6, "V555Vt"},
		{"id=62,key=abcdefg,len=6", 62, "abcdefg", 6, "SCCCSC"},
		{"id=61,key=abcdefg,len=6", 61, "abcdefg", 6, "SCCCCz"},
		{"id=1,key=(empty),len=6", 1, "", 6, "baaaab"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := EncodeID(tt.id, tt.key, tt.len)
			if err != nil {
				t.Fatalf("EncodeID(%d, %q, %d): %v", tt.id, tt.key, tt.len, err)
			}
			if got != tt.want {
				t.Fatalf("EncodeID(%d, %q, %d) = %q, want %q", tt.id, tt.key, tt.len, got, tt.want)
			}
			// round-trip: every golden encodes back to the same id.
			back, ok := DecodeID(got, tt.key, tt.len)
			if !ok {
				t.Fatalf("DecodeID(%q, %q, %d) failed", got, tt.key, tt.len)
			}
			if back != tt.id {
				t.Fatalf("DecodeID(%q, %q, %d) = %d, want %d", got, tt.key, tt.len, back, tt.id)
			}
		})
	}
}

// TestDecodeIDRejectsUnknownChar pins v11's explicit deviation from v10: a
// character outside the 62-char alphabet fails the whole decode (no silent
// position-0), and empty input / minLength < 1 also fail.
func TestDecodeIDRejectsUnknownChar(t *testing.T) {
	if _, ok := DecodeID("SCC_CS", "abcdefg", 6); ok {
		t.Fatalf(`DecodeID("SCC_CS") = ok, want fail (underscore not in alphabet)`)
	}
	if _, ok := DecodeID("", "abcdefg", 6); ok {
		t.Fatalf(`DecodeID("") = ok, want fail (empty)`)
	}
	if _, ok := DecodeID("SCCCCS", "abcdefg", 0); ok {
		t.Fatalf(`DecodeID(_, _, 0) = ok, want fail (minLength < 1)`)
	}
}

// TestEncodeIDErrors pins the two InvalidArgumentException cases.
func TestEncodeIDErrors(t *testing.T) {
	if _, err := EncodeID(-1, "abcdefg", 6); err == nil {
		t.Fatalf("EncodeID(-1) = nil error, want errIDNegative")
	}
	if _, err := EncodeID(1, "abcdefg", 0); err == nil {
		t.Fatalf("EncodeID(_, _, 0) = nil error, want errMinLength")
	}
}

// TestEncodeIDDifferentKeyAndLength pins the two v11 sensitivity assertions:
// a different key yields a different code, and a larger minLength yields a
// longer code.
func TestEncodeIDDifferentKeyAndLength(t *testing.T) {
	a, _ := EncodeID(123, "abcdefg", 6)
	b, _ := EncodeID(123, "MyS3cretKey!", 6)
	if a == b {
		t.Fatalf("different keys produced the same code %q", a)
	}
	short, _ := EncodeID(1, "abcdefg", 4)
	long, _ := EncodeID(1, "abcdefg", 6)
	if len(short) >= len(long) {
		t.Fatalf("len(encode(1,key,4))=%d >= len(encode(1,key,6))=%d", len(short), len(long))
	}
}
