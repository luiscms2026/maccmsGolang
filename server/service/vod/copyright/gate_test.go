package copyright

import "testing"

func gateEqual(t *testing.T, got, want Gate) {
	t.Helper()
	if got != want {
		t.Fatalf("gate = %+v, want %+v", got, want)
	}
}

func TestPlayPageGateCopyrightBranch(t *testing.T) {
	cases := []struct {
		name   string
		status Status
		want   Gate
	}{
		{name: "status 1 closed", status: StatusBlank, want: Gate{State: StateClosed, Reason: ReasonCopyright, Code: CodeOK}},
		{name: "status 4 embed", status: StatusPlayer, want: Gate{State: StateEmbed, Reason: ReasonCopyright, Code: CodeOK}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			in := PlayInput{Copyrighted: true, CopyrightStatus: tc.status, Blocked: true, PlayPasswordLocked: true}
			gateEqual(t, PlayPageGate(in), tc.want)
		})
	}

	// status 0/2/3 do not lock play: the block/password below still decides.
	in := PlayInput{Copyrighted: true, CopyrightStatus: StatusDetail, Blocked: true, PlayPasswordLocked: true}
	got := PlayPageGate(in)
	if got.State != StateLocked {
		t.Fatalf("status 2 must not lock play; got %+v, want locked", got)
	}
}

func TestPlayPageGateBlockedBranch(t *testing.T) {
	base := PlayInput{Blocked: true}

	t.Run("group", func(t *testing.T) {
		in := base // PlayAllowedByGroup=false, PlayTrysee=false → groupAllows=false
		gateEqual(t, PlayPageGate(in), Gate{State: StateLocked, Reason: ReasonGroup, Code: CodePlayNoPopedom})
	})

	t.Run("trysee counts as group allow", func(t *testing.T) {
		in := base
		in.PlayTrysee = true // groupAllows = true, no points → mpt
		gateEqual(t, PlayPageGate(in), Gate{State: StateLocked, Reason: ReasonMPT, Code: CodePlayNoPopedom})
	})

	t.Run("view points", func(t *testing.T) {
		in := base
		in.PlayAllowedByGroup = true
		in.ViewPointsStillLocked = true
		in.ViewPointsPrice = 12
		gateEqual(t, PlayPageGate(in), Gate{State: StateLocked, Reason: ReasonPoints, Code: CodePoints, Points: 12})
	})

	t.Run("play points", func(t *testing.T) {
		in := base
		in.PlayAllowedByGroup = true
		in.PlayPointsStillLocked = true
		in.PlayPointsPrice = 7
		gateEqual(t, PlayPageGate(in), Gate{State: StateLocked, Reason: ReasonPoints, Code: CodePoints, Points: 7})
	})

	t.Run("points exempt falls to mpt", func(t *testing.T) {
		in := base
		in.PlayAllowedByGroup = true
		in.PointsExempt = true
		in.ViewPointsStillLocked = true
		in.PlayPointsStillLocked = true
		gateEqual(t, PlayPageGate(in), Gate{State: StateLocked, Reason: ReasonMPT, Code: CodePlayNoPopedom})
	})

	t.Run("view points take precedence over play points", func(t *testing.T) {
		in := base
		in.PlayAllowedByGroup = true
		in.ViewPointsStillLocked = true
		in.ViewPointsPrice = 12
		in.PlayPointsStillLocked = true
		in.PlayPointsPrice = 7
		gateEqual(t, PlayPageGate(in), Gate{State: StateLocked, Reason: ReasonPoints, Code: CodePoints, Points: 12})
	})
}

func TestPlayPageGatePriority(t *testing.T) {
	cases := []struct {
		name string
		in   PlayInput
		want Gate
	}{
		{
			name: "episode points",
			in:   PlayInput{EpisodeLocked: true, EpisodePointsPrice: 5},
			want: Gate{State: StateLocked, Reason: ReasonPoints, Code: CodePoints, Points: 5},
		},
		{
			name: "detail password embed",
			in:   PlayInput{DetailPasswordLocked: true},
			want: Gate{State: StateEmbed, Reason: ReasonDetailPassword, Code: CodeOK},
		},
		{
			name: "play password embed",
			in:   PlayInput{PlayPasswordLocked: true},
			want: Gate{State: StateEmbed, Reason: ReasonPlayPassword, Code: CodeOK},
		},
		{
			name: "trysee embed",
			in:   PlayInput{PlayTrysee: true, TryseeMinutes: 6},
			want: Gate{State: StateEmbed, Reason: ReasonTrysee, Code: CodeTrysee, Trysee: 6},
		},
		{
			name: "ok",
			in:   PlayInput{},
			want: Gate{State: StateOK, Code: CodeOK},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gateEqual(t, PlayPageGate(tc.in), tc.want)
		})
	}

	t.Run("blocked wins over password", func(t *testing.T) {
		in := PlayInput{Blocked: true, PlayAllowedByGroup: true, PlayPasswordLocked: true}
		gateEqual(t, PlayPageGate(in), Gate{State: StateLocked, Reason: ReasonMPT, Code: CodePlayNoPopedom})
	})

	t.Run("episode wins over password", func(t *testing.T) {
		in := PlayInput{EpisodeLocked: true, EpisodePointsPrice: 5, DetailPasswordLocked: true, PlayPasswordLocked: true}
		gateEqual(t, PlayPageGate(in), Gate{State: StateLocked, Reason: ReasonPoints, Code: CodePoints, Points: 5})
	})

	t.Run("detail password wins over play password", func(t *testing.T) {
		in := PlayInput{DetailPasswordLocked: true, PlayPasswordLocked: true}
		gateEqual(t, PlayPageGate(in), Gate{State: StateEmbed, Reason: ReasonDetailPassword, Code: CodeOK})
	})

	t.Run("password wins over trysee", func(t *testing.T) {
		in := PlayInput{PlayPasswordLocked: true, PlayTrysee: true, TryseeMinutes: 6}
		gateEqual(t, PlayPageGate(in), Gate{State: StateEmbed, Reason: ReasonPlayPassword, Code: CodeOK})
	})
}

func TestDownPageGate(t *testing.T) {
	t.Run("copyright status 1 closed", func(t *testing.T) {
		in := DownInput{Copyrighted: true, CopyrightStatus: StatusBlank, Blocked: true, DownPasswordLocked: true}
		gateEqual(t, DownPageGate(in), Gate{State: StateClosed, Reason: ReasonCopyright, Code: CodeOK})
	})

	t.Run("copyright status 4 does not lock down", func(t *testing.T) {
		in := DownInput{Copyrighted: true, CopyrightStatus: StatusPlayer}
		gateEqual(t, DownPageGate(in), Gate{State: StateOK, Code: CodeOK})
	})

	t.Run("group blocked code 1001", func(t *testing.T) {
		in := DownInput{Blocked: true}
		gateEqual(t, DownPageGate(in), Gate{State: StateLocked, Reason: ReasonGroup, Code: CodeDownNoPopedom})
	})

	t.Run("down points", func(t *testing.T) {
		in := DownInput{Blocked: true, DownAllowedByGroup: true, DownPointsStillLocked: true, DownPointsPrice: 9}
		gateEqual(t, DownPageGate(in), Gate{State: StateLocked, Reason: ReasonPoints, Code: CodePoints, Points: 9})
	})

	t.Run("detail password locked code 1001", func(t *testing.T) {
		in := DownInput{Blocked: true, DownAllowedByGroup: true, DetailPasswordLocked: true}
		gateEqual(t, DownPageGate(in), Gate{State: StateLocked, Reason: ReasonDetailPassword, Code: CodeDownNoPopedom})
	})

	t.Run("mpt code 1001", func(t *testing.T) {
		in := DownInput{Blocked: true, DownAllowedByGroup: true}
		gateEqual(t, DownPageGate(in), Gate{State: StateLocked, Reason: ReasonMPT, Code: CodeDownNoPopedom})
	})

	t.Run("down password embed", func(t *testing.T) {
		in := DownInput{DownPasswordLocked: true}
		gateEqual(t, DownPageGate(in), Gate{State: StateEmbed, Reason: ReasonDownPassword, Code: CodeOK})
	})

	t.Run("ok", func(t *testing.T) {
		gateEqual(t, DownPageGate(DownInput{}), Gate{State: StateOK, Code: CodeOK})
	})

	t.Run("blocked wins over down password", func(t *testing.T) {
		in := DownInput{Blocked: true, DownAllowedByGroup: true, DownPasswordLocked: true}
		gateEqual(t, DownPageGate(in), Gate{State: StateLocked, Reason: ReasonMPT, Code: CodeDownNoPopedom})
	})
}
