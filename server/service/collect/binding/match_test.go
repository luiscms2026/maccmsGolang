package binding

import (
	"reflect"
	"testing"
)

func TestParseCustomRules(t *testing.T) {
	tests := []struct {
		name string
		text string
		want map[string]string
	}{
		{
			name: "empty",
			text: "",
			want: map[string]string{},
		},
		{
			name: "single rule",
			text: "动作=动作片",
			want: map[string]string{"动作片": "动作"},
		},
		{
			name: "trims whitespace and CR",
			text: " 动作 = 动作片 \r\n喜剧=喜剧片\r\n",
			want: map[string]string{"动作片": "动作", "喜剧片": "喜剧"},
		},
		{
			name: "splits on first equals only",
			text: "a=b=c",
			want: map[string]string{"b=c": "a"},
		},
		{
			name: "skips lines without equals",
			text: "no-equals\n动作=动作片",
			want: map[string]string{"动作片": "动作"},
		},
		{
			name: "empty local name still records entry",
			text: "=foo",
			want: map[string]string{"foo": ""},
		},
		{
			name: "blank lines skipped",
			text: "\n  \n动作=动作片\n",
			want: map[string]string{"动作片": "动作"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseCustomRules(tt.text)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("ParseCustomRules(%q) = %#v, want %#v", tt.text, got, tt.want)
			}
		})
	}
}

func TestParseSynonyms(t *testing.T) {
	tests := []struct {
		name string
		text string
		want Synonyms
	}{
		{
			name: "empty",
			text: "",
			want: Synonyms{},
		},
		{
			name: "single group",
			text: "动作=动作片,动作",
			want: Synonyms{"动作": {"动作片", "动作"}},
		},
		{
			name: "drops empty words",
			text: "动作=动作片,,动作,",
			want: Synonyms{"动作": {"动作片", "动作"}},
		},
		{
			name: "empty synonym list",
			text: "标准=",
			want: Synonyms{"标准": {}},
		},
		{
			name: "skips line without equals",
			text: "无等号\n动作=动作片",
			want: Synonyms{"动作": {"动作片"}},
		},
		{
			name: "skips empty standard name",
			text: "=foo\n动作=动作片",
			want: Synonyms{"动作": {"动作片"}},
		},
		{
			name: "trims standard and words",
			text: " 动作 = 动作片 , 动作 ",
			want: Synonyms{"动作": {"动作片", "动作"}},
		},
		{
			name: "splits on CRLF and other line breaks",
			text: "动作=动作片\r\n喜剧=喜剧片\u2028恐怖=恐怖片",
			want: Synonyms{"动作": {"动作片"}, "喜剧": {"喜剧片"}, "恐怖": {"恐怖片"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := ParseSynonyms(tt.text)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("ParseSynonyms(%q) = %#v, want %#v", tt.text, got, tt.want)
			}
		})
	}
}

func TestFormatSynonymsRoundTrip(t *testing.T) {
	table := Synonyms{
		"动作": {"动作片", "动作"},
		"喜剧": {"喜剧片", "搞笑"},
	}
	text := FormatSynonyms(table)
	got := ParseSynonyms(text)
	if !reflect.DeepEqual(got, table) {
		t.Fatalf("round trip mismatch: %#v -> %q -> %#v", table, text, got)
	}
}

func TestStripSuffix(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"动作片", "动作"},
		{"动作剧", "动作"},
		{"动作", "动作"},    // too short: last char would be a suffix but len<=1
		{"片", "片"},      // exactly one suffix rune, not stripped
		{"动作片类", "动作片"}, // only the first (trailing) suffix is stripped
		{"", ""},
	}
	for _, tt := range tests {
		if got := stripSuffix(tt.in); got != tt.want {
			t.Errorf("stripSuffix(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestContainsMatch(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"动作片大全", "动作片", true},  // 5 vs 3 -> 0.6 >= 0.6, contains
		{"动作片", "动作片大全", true},  // symmetric
		{"动作", "喜剧", false},     // both < 3 chars
		{"动作片", "动作", false},    // short side < 3
		{"动作片大全", "喜剧片", false}, // no containment
		{"动作片大全", "动作片大全", true},
	}
	for _, tt := range tests {
		if got := containsMatch(tt.a, tt.b); got != tt.want {
			t.Errorf("containsMatch(%q, %q) = %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestFuzzyMatch(t *testing.T) {
	local := []LocalType{
		{ID: 1, Name: "动作"},
		{ID: 2, Name: "喜剧"},
		{ID: 3, Name: "动作片大全"},
	}

	t.Run("empty remote", func(t *testing.T) {
		if got := FuzzyMatch("", local, nil); got != 0 {
			t.Fatalf("FuzzyMatch empty = %d, want 0", got)
		}
	})

	t.Run("suffix-stripped exact round", func(t *testing.T) {
		// remote 动作片 strips to 动作 == local[0] stripped.
		if got := FuzzyMatch("动作片", local, nil); got != 1 {
			t.Fatalf("FuzzyMatch(动作片) = %d, want 1", got)
		}
	})

	t.Run("suffix-stripped both sides", func(t *testing.T) {
		// remote 动作片 and local 动作类 both strip to 动作: only the first
		// branch (remoteStripped == localStripped) can hit.
		l := []LocalType{{ID: 7, Name: "动作类"}}
		if got := FuzzyMatch("动作片", l, nil); got != 7 {
			t.Fatalf("FuzzyMatch(动作片) = %d, want 7", got)
		}
	})

	t.Run("synonym round", func(t *testing.T) {
		synonyms := Synonyms{"喜劇": {"喜剧", "搞笑"}}
		// remote 搞笑 is in group 喜劇; local 喜剧 (name form) also in group.
		if got := FuzzyMatch("搞笑", local, synonyms); got != 2 {
			t.Fatalf("FuzzyMatch(搞笑) = %d, want 2", got)
		}
	})

	t.Run("contains round", func(t *testing.T) {
		// remote 动作片大全 contains local 动作片大全 exactly (round 3 first compare).
		if got := FuzzyMatch("动作片大全", local, nil); got != 3 {
			t.Fatalf("FuzzyMatch(动作片大全) = %d, want 3", got)
		}
	})

	t.Run("no match", func(t *testing.T) {
		if got := FuzzyMatch("纪录片", local, nil); got != 0 {
			t.Fatalf("FuzzyMatch(纪录片) = %d, want 0", got)
		}
	})

	t.Run("id order first hit", func(t *testing.T) {
		// Two locals both contain-match: take the lowest id first.
		l := []LocalType{{ID: 10, Name: "动作片大全"}, {ID: 20, Name: "动作片大全"}}
		if got := FuzzyMatch("动作片大全", l, nil); got != 10 {
			t.Fatalf("FuzzyMatch = %d, want 10", got)
		}
	})
}

func TestMatchUnbound(t *testing.T) {
	local := []LocalType{
		{ID: 1, Name: "动作"},
		{ID: 2, Name: "喜剧"},
	}

	t.Run("exact match", func(t *testing.T) {
		remote := map[string]string{"r1": "动作", "r2": "喜剧"}
		got := MatchUnbound(local, remote, nil, nil, nil, true)
		wantNew := map[string]int64{"r1": 1, "r2": 2}
		if !reflect.DeepEqual(got.New, wantNew) || got.Bound != 2 {
			t.Fatalf("MatchUnbound = %+v, want New=%v Bound=2", got, wantNew)
		}
	})

	t.Run("never overwrites already bound", func(t *testing.T) {
		remote := map[string]string{"r1": "动作"}
		existing := map[string]int64{"r1": 5}
		got := MatchUnbound(local, remote, existing, nil, nil, true)
		if len(got.New) != 0 || got.Bound != 1 {
			t.Fatalf("MatchUnbound = %+v, want empty New and Bound=1", got)
		}
	})

	t.Run("custom rule round", func(t *testing.T) {
		// 动作目录 does not fuzzy-match 动作 (no suffix, contains short side < 3),
		// so the custom rule is the only round that can bind it.
		remote := map[string]string{"r1": "动作目录"}
		custom := map[string]string{"动作目录": "动作"}
		got := MatchUnbound(local, remote, nil, custom, nil, true)
		wantNew := map[string]int64{"r1": 1}
		if !reflect.DeepEqual(got.New, wantNew) || got.Bound != 1 {
			t.Fatalf("MatchUnbound = %+v, want New=%v Bound=1", got, wantNew)
		}
	})

	t.Run("custom rule disabled", func(t *testing.T) {
		remote := map[string]string{"r1": "动作目录"}
		custom := map[string]string{"动作目录": "动作"}
		got := MatchUnbound(local, remote, nil, custom, nil, false)
		// No exact (动作目录 != 动作) and no fuzzy hit (contains short side < 3).
		if len(got.New) != 0 || got.Bound != 0 {
			t.Fatalf("MatchUnbound = %+v, want empty New and Bound=0", got)
		}
	})

	t.Run("fuzzy round fallback", func(t *testing.T) {
		remote := map[string]string{"r1": "动作片"}
		got := MatchUnbound(local, remote, nil, nil, nil, true)
		wantNew := map[string]int64{"r1": 1}
		if !reflect.DeepEqual(got.New, wantNew) || got.Bound != 1 {
			t.Fatalf("MatchUnbound = %+v, want New=%v Bound=1", got, wantNew)
		}
	})

	t.Run("bound counts already plus new", func(t *testing.T) {
		remote := map[string]string{"r1": "动作", "r2": "动作"}
		existing := map[string]int64{"r1": 5}
		got := MatchUnbound(local, remote, existing, nil, nil, true)
		wantNew := map[string]int64{"r2": 1}
		if !reflect.DeepEqual(got.New, wantNew) || got.Bound != 2 {
			t.Fatalf("MatchUnbound = %+v, want New=%v Bound=2", got, wantNew)
		}
	})

	t.Run("duplicate local name last id wins for exact", func(t *testing.T) {
		l := []LocalType{{ID: 1, Name: "动作"}, {ID: 2, Name: "动作"}}
		remote := map[string]string{"r1": "动作"}
		got := MatchUnbound(l, remote, nil, nil, nil, true)
		wantNew := map[string]int64{"r1": 2}
		if !reflect.DeepEqual(got.New, wantNew) {
			t.Fatalf("MatchUnbound = %+v, want New=%v", got, wantNew)
		}
	})

	t.Run("non-positive existing binding is unbound", func(t *testing.T) {
		remote := map[string]string{"r1": "动作"}
		existing := map[string]int64{"r1": 0}
		got := MatchUnbound(local, remote, existing, nil, nil, true)
		wantNew := map[string]int64{"r1": 1}
		if !reflect.DeepEqual(got.New, wantNew) || got.Bound != 1 {
			t.Fatalf("MatchUnbound = %+v, want New=%v Bound=1", got, wantNew)
		}
	})

	t.Run("no match leaves unbound", func(t *testing.T) {
		remote := map[string]string{"r1": "纪录片"}
		got := MatchUnbound(local, remote, nil, nil, nil, true)
		if len(got.New) != 0 || got.Bound != 0 {
			t.Fatalf("MatchUnbound = %+v, want empty New and Bound=0", got)
		}
	})
}
