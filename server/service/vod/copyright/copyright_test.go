package copyright

import "testing"

func TestStatusValid(t *testing.T) {
	for s := StatusOff; s <= StatusPlayer; s++ {
		if !s.Valid() {
			t.Fatalf("Status(%d).Valid() = false, want true", s)
		}
	}
	if Status(-1).Valid() || Status(5).Valid() {
		t.Fatal("out-of-range status must be invalid")
	}
}

func TestCopyrightLocks(t *testing.T) {
	cases := []struct {
		name      string
		copyright bool
		status    Status
		dim       Dimension
		want      bool
	}{
		{name: "non-copyright never locks", copyright: false, status: StatusBlank, dim: DimensionPlay, want: false},
		{name: "non-copyright never locks down", copyright: false, status: StatusBlank, dim: DimensionDown, want: false},

		{name: "play status 1 locks", copyright: true, status: StatusBlank, dim: DimensionPlay, want: true},
		{name: "play status 4 locks", copyright: true, status: StatusPlayer, dim: DimensionPlay, want: true},
		{name: "play status 0 no lock", copyright: true, status: StatusOff, dim: DimensionPlay, want: false},
		{name: "play status 2 no lock", copyright: true, status: StatusDetail, dim: DimensionPlay, want: false},
		{name: "play status 3 no lock", copyright: true, status: StatusPlay, dim: DimensionPlay, want: false},

		{name: "down status 1 locks", copyright: true, status: StatusBlank, dim: DimensionDown, want: true},
		{name: "down status 4 no lock", copyright: true, status: StatusPlayer, dim: DimensionDown, want: false},
		{name: "down status 2 no lock", copyright: true, status: StatusDetail, dim: DimensionDown, want: false},
		{name: "down status 3 no lock", copyright: true, status: StatusPlay, dim: DimensionDown, want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CopyrightLocks(tc.copyright, tc.status, tc.dim); got != tc.want {
				t.Fatalf("CopyrightLocks(%v, %d, %q) = %v, want %v", tc.copyright, tc.status, tc.dim, got, tc.want)
			}
		})
	}
}

func TestShouldShow(t *testing.T) {
	cases := []struct {
		name      string
		copyright bool
		status    Status
		phase     Status
		want      bool
	}{
		{name: "copyright matches phase", copyright: true, status: StatusDetail, phase: StatusDetail, want: true},
		{name: "copyright mismatched phase", copyright: true, status: StatusDetail, phase: StatusPlayer, want: false},
		{name: "non-copyright never shows", copyright: false, status: StatusDetail, phase: StatusDetail, want: false},
		{name: "play phase", copyright: true, status: StatusPlay, phase: StatusPlay, want: true},
		{name: "player phase", copyright: true, status: StatusPlayer, phase: StatusPlayer, want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ShouldShow(tc.copyright, tc.status, tc.phase); got != tc.want {
				t.Fatalf("ShouldShow(%v, %d, %d) = %v, want %v", tc.copyright, tc.status, tc.phase, got, tc.want)
			}
		})
	}
}

func TestSafeJumpURL(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{name: "http absolute", in: "http://example.com/a", want: "http://example.com/a"},
		{name: "https absolute", in: "https://example.com/a", want: "https://example.com/a"},
		{name: "uppercase scheme kept", in: "HTTPS://example.com/a", want: "HTTPS://example.com/a"},
		{name: "site path", in: "/vod/123", want: "/vod/123"},
		{name: "bare root slash rejected", in: "/", want: ""},
		{name: "protocol relative rejected", in: "//example.com", want: ""},
		{name: "javascript scheme rejected", in: "javascript:alert(1)", want: ""},
		{name: "bare relative rejected", in: "vod/123", want: ""},
		{name: "empty rejected", in: "", want: ""},
		{name: "whitespace tail rejected", in: "http://example.com/a b", want: ""},
		{name: "scheme with no tail rejected", in: "http://", want: ""},
		{name: "https with no tail rejected", in: "https://", want: ""},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := SafeJumpURL(tc.in); got != tc.want {
				t.Fatalf("SafeJumpURL(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestNoticePayload(t *testing.T) {
	got := NoticePayload("版权所有", "javascript:alert(1)")
	if got.Notice != "版权所有" {
		t.Fatalf("Notice = %q, want %q", got.Notice, "版权所有")
	}
	if got.JumpURL != "" {
		t.Fatalf("JumpURL = %q, want empty (sanitized)", got.JumpURL)
	}
	if got.WaitSeconds != DefaultWaitSeconds {
		t.Fatalf("WaitSeconds = %d, want %d", got.WaitSeconds, DefaultWaitSeconds)
	}

	got = NoticePayload("版权所有", "/vod/1")
	if got.JumpURL != "/vod/1" {
		t.Fatalf("JumpURL = %q, want %q", got.JumpURL, "/vod/1")
	}
}
