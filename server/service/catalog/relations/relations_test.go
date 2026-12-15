package relations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func idInput(mid Mid, id uint32) Input {
	v := id
	return Input{DstMid: mid, DstID: &v}
}

func nameInput(mid Mid, name string) Input {
	return Input{DstMid: mid, DstName: &name}
}

func TestNormalizeDedupsIDForm(t *testing.T) {
	raw := []Input{
		idInput(MidVod, 5),
		idInput(MidArt, 9),
		idInput(MidVod, 5), // duplicate: dropped
		idInput(MidVod, 7),
	}
	got, err := Normalize(context.Background(), raw, []Mid{MidVod, MidArt}, nil)
	if err != nil {
		t.Fatalf("Normalize() err = %v, want nil", err)
	}
	want := []Item{
		{DstMid: MidVod, DstID: 5},
		{DstMid: MidArt, DstID: 9},
		{DstMid: MidVod, DstID: 7},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Normalize() = %v, want %v", got, want)
	}
}

func TestNormalizeDedupsNameFormAfterTrim(t *testing.T) {
	raw := []Input{
		nameInput(MidVod, " hello "),
		nameInput(MidVod, "hello"), // duplicate after trim: dropped
		nameInput(MidVod, "world"),
	}
	got, err := Normalize(context.Background(), raw, []Mid{MidVod}, nil)
	if err != nil {
		t.Fatalf("Normalize() err = %v, want nil", err)
	}
	want := []Item{
		{DstMid: MidVod, DstName: "hello"},
		{DstMid: MidVod, DstName: "world"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Normalize() = %v, want %v", got, want)
	}
}

func TestNormalizeFormsDoNotCollapse(t *testing.T) {
	// An ID item and a name item sharing dst_mid are distinct forms and must
	// not de-duplicate into each other, even though both use MidVod.
	raw := []Input{
		idInput(MidVod, 5),
		nameInput(MidVod, "5"),
		idInput(MidVod, 5), // duplicate ID: dropped
	}
	got, err := Normalize(context.Background(), raw, []Mid{MidVod}, nil)
	if err != nil {
		t.Fatalf("Normalize() err = %v, want nil", err)
	}
	want := []Item{
		{DstMid: MidVod, DstID: 5},
		{DstMid: MidVod, DstName: "5"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Normalize() = %v, want %v", got, want)
	}
}

func TestNormalizeCrossMidNotDeduped(t *testing.T) {
	raw := []Input{
		idInput(MidVod, 5),
		idInput(MidArt, 5), // different mid: kept
		idInput(MidManga, 5),
	}
	got, err := Normalize(context.Background(), raw, []Mid{MidVod, MidArt, MidManga}, nil)
	if err != nil {
		t.Fatalf("Normalize() err = %v, want nil", err)
	}
	want := []Item{
		{DstMid: MidVod, DstID: 5},
		{DstMid: MidArt, DstID: 5},
		{DstMid: MidManga, DstID: 5},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Normalize() = %v, want %v", got, want)
	}
}

func TestNormalizeKeepsFirstOccurrencePosition(t *testing.T) {
	raw := []Input{
		idInput(MidVod, 5),
		nameInput(MidArt, "a"),
		idInput(MidVod, 5),     // dropped
		nameInput(MidArt, "a"), // dropped
		idInput(MidVod, 6),
	}
	got, err := Normalize(context.Background(), raw, []Mid{MidVod, MidArt}, nil)
	if err != nil {
		t.Fatalf("Normalize() err = %v, want nil", err)
	}
	want := []Item{
		{DstMid: MidVod, DstID: 5},
		{DstMid: MidArt, DstName: "a"},
		{DstMid: MidVod, DstID: 6},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Normalize() = %v, want %v", got, want)
	}
}

func TestNormalizeEmpty(t *testing.T) {
	got, err := Normalize(context.Background(), nil, []Mid{MidVod}, nil)
	if err != nil {
		t.Fatalf("Normalize() err = %v, want nil", err)
	}
	if got == nil || len(got) != 0 {
		t.Fatalf("Normalize() = %v, want empty non-nil slice", got)
	}
}

func TestNormalizeTooMany(t *testing.T) {
	raw := make([]Input, MaxRelations+1)
	for i := range raw {
		raw[i] = idInput(MidVod, uint32(i+1))
	}
	if _, err := Normalize(context.Background(), raw, []Mid{MidVod}, nil); !errors.Is(err, ErrTooMany) {
		t.Fatalf("Normalize() err = %v, want ErrTooMany", err)
	}
}

func TestNormalizeFormValidation(t *testing.T) {
	t.Run("both forms set", func(t *testing.T) {
		id := uint32(5)
		name := "x"
		in := Input{DstMid: MidVod, DstID: &id, DstName: &name}
		if _, err := Normalize(context.Background(), []Input{in}, []Mid{MidVod}, nil); !errors.Is(err, ErrForm) {
			t.Fatalf("Normalize() err = %v, want ErrForm", err)
		}
	})

	t.Run("neither form set", func(t *testing.T) {
		in := Input{DstMid: MidVod}
		if _, err := Normalize(context.Background(), []Input{in}, []Mid{MidVod}, nil); !errors.Is(err, ErrForm) {
			t.Fatalf("Normalize() err = %v, want ErrForm", err)
		}
	})
}

func TestNormalizeMidValidation(t *testing.T) {
	if _, err := Normalize(context.Background(), []Input{idInput(MidVod, 5)}, []Mid{MidArt}, nil); !errors.Is(err, ErrDstMid) {
		t.Fatalf("Normalize() err = %v, want ErrDstMid", err)
	}
}

func TestNormalizeIDValidation(t *testing.T) {
	t.Run("zero id rejected", func(t *testing.T) {
		if _, err := Normalize(context.Background(), []Input{idInput(MidVod, 0)}, []Mid{MidVod}, nil); !errors.Is(err, ErrDstID) {
			t.Fatalf("Normalize() err = %v, want ErrDstID", err)
		}
	})
}

func TestNormalizeNameValidation(t *testing.T) {
	allowed := []Mid{MidVod}

	t.Run("empty after trim", func(t *testing.T) {
		if _, err := Normalize(context.Background(), []Input{nameInput(MidVod, "   ")}, allowed, nil); !errors.Is(err, ErrDstName) {
			t.Fatalf("Normalize() err = %v, want ErrDstName", err)
		}
	})

	t.Run("comma rejected", func(t *testing.T) {
		if _, err := Normalize(context.Background(), []Input{nameInput(MidVod, "a,b")}, allowed, nil); !errors.Is(err, ErrDstName) {
			t.Fatalf("Normalize() err = %v, want ErrDstName", err)
		}
	})

	t.Run("over 255 runes rejected", func(t *testing.T) {
		if _, err := Normalize(context.Background(), []Input{nameInput(MidVod, strings.Repeat("界", 256))}, allowed, nil); !errors.Is(err, ErrDstName) {
			t.Fatalf("Normalize() err = %v, want ErrDstName", err)
		}
	})

	t.Run("exactly 255 runes accepted", func(t *testing.T) {
		name := strings.Repeat("界", 255)
		got, err := Normalize(context.Background(), []Input{nameInput(MidVod, name)}, allowed, nil)
		if err != nil {
			t.Fatalf("Normalize() err = %v, want nil", err)
		}
		want := []Item{{DstMid: MidVod, DstName: name}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Normalize() = %v, want %v", got, want)
		}
	})
}

func TestNormalizeNameUsesPHPTrimCharset(t *testing.T) {
	allowed := []Mid{MidVod}

	t.Run("only ideographic space is kept and accepted", func(t *testing.T) {
		got, err := Normalize(context.Background(), []Input{nameInput(MidVod, " \u3000 ")}, allowed, nil)
		if err != nil {
			t.Fatalf("Normalize() err = %v, want nil", err)
		}
		want := []Item{{DstMid: MidVod, DstName: "\u3000"}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Normalize() = %v, want %v", got, want)
		}
	})

	t.Run("unicode whitespace is preserved and not deduped against plain name", func(t *testing.T) {
		raw := []Input{
			nameInput(MidVod, "\u00a0a\u3000"),
			nameInput(MidVod, "a"),
		}
		got, err := Normalize(context.Background(), raw, allowed, nil)
		if err != nil {
			t.Fatalf("Normalize() err = %v, want nil", err)
		}
		want := []Item{
			{DstMid: MidVod, DstName: "\u00a0a\u3000"},
			{DstMid: MidVod, DstName: "a"},
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Normalize() = %v, want %v", got, want)
		}
	})

	t.Run("form feed is not trimmed by PHP trim charset", func(t *testing.T) {
		got, err := Normalize(context.Background(), []Input{nameInput(MidVod, " \f ")}, allowed, nil)
		if err != nil {
			t.Fatalf("Normalize() err = %v, want nil", err)
		}
		want := []Item{{DstMid: MidVod, DstName: "\f"}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Normalize() = %v, want %v", got, want)
		}
	})
}

// decodeOK decodes body as a JSON array of relation items, failing the test on
// any error.
func decodeOK(t *testing.T, body string) []Input {
	t.Helper()
	items, err := Decode(json.RawMessage(body))
	if err != nil {
		t.Fatalf("Decode(%s) = %v, want nil", body, err)
	}
	return items
}

// decodeErr asserts Decode fails with the given sentinel error.
func decodeErr(t *testing.T, body string, want error) {
	t.Helper()
	_, err := Decode(json.RawMessage(body))
	if !errors.Is(err, want) {
		t.Fatalf("Decode(%s) err = %v, want %v", body, err, want)
	}
}

func TestDecodeIDAndNameForms(t *testing.T) {
	items := decodeOK(t, `[{"dst_mid":1,"dst_id":5},{"dst_mid":2,"dst_name":" hello "},{"dst_mid":1,"dst_id":"7"}]`)
	if len(items) != 3 {
		t.Fatalf("Decode() len = %d, want 3", len(items))
	}
	if items[0].DstMid != MidVod || items[0].DstID == nil || *items[0].DstID != 5 || items[0].DstName != nil {
		t.Fatalf("items[0] = %+v, want {MidVod dst_id=5}", items[0])
	}
	if items[1].DstMid != MidArt || items[1].DstID != nil || items[1].DstName == nil || *items[1].DstName != " hello " {
		t.Fatalf("items[1] = %+v, want {MidArt dst_name=\" hello \"}", items[1])
	}
	// dst_id as a pure-digit string decodes to the same uint32 (strictPosInt).
	if items[2].DstID == nil || *items[2].DstID != 7 {
		t.Fatalf("items[2] = %+v, want dst_id=7", items[2])
	}
}

func TestDecodeEmptyList(t *testing.T) {
	items := decodeOK(t, `[]`)
	if items == nil || len(items) != 0 {
		t.Fatalf("Decode([]) = %v, want empty non-nil slice", items)
	}
}

func TestDecodeUnknownKey(t *testing.T) {
	cases := []string{
		`[{"dst_mid":1,"dst_id":5,"bogus":1}]`,      // extra key on the ID form
		`[{"dst_mid":1,"dst_name":"x","extra":2}]`,  // extra key on the name form
		`[{"dst_mid":1}]`,                           // neither dst_id nor dst_name
		`[{"dst_mid":1,"dst_id":5,"dst_name":"x"}]`, // both forms set
		`[{"dst_id":5}]`,                            // missing dst_mid
		`[{"dst_mid":1,"dst_id":5,"DST_MID":1}]`,    // case-sensitive unknown key
	}
	for _, c := range cases {
		decodeErr(t, c, ErrUnknownKey)
	}
}

func TestDecodeShape(t *testing.T) {
	notList := []string{
		`{}`,   // object, not array
		`null`, // null
		`"x"`,  // scalar string
		`1`,    // scalar number
		``,     // empty payload
		`[`,    // malformed
	}
	for _, c := range notList {
		decodeErr(t, c, ErrNotList)
	}

	notObject := []string{
		`[null]`, // null item
		`[1]`,    // scalar item
		`[[1]]`,  // array item (v11 array_is_list rejects a list)
		`["x"]`,  // string item
		`[1,2]`,  // array of scalars
	}
	for _, c := range notObject {
		decodeErr(t, c, ErrNotObject)
	}
}

func TestDecodeDstMidMustBeNativeInt(t *testing.T) {
	cases := []string{
		`[{"dst_mid":"1","dst_id":5}]`,     // string is not a native int
		`[{"dst_mid":1.5,"dst_id":5}]`,     // float
		`[{"dst_mid":true,"dst_id":5}]`,    // boolean
		`[{"dst_mid":null,"dst_id":5}]`,    // null
		`[{"dst_mid":128,"dst_id":5}]`,     // out of int8 range
		`[{"dst_mid":-1,"dst_id":5}]`,      // negative
		`[{"dst_mid":"1","dst_name":"x"}]`, // name form, string mid
	}
	for _, c := range cases {
		decodeErr(t, c, ErrDstMidInt)
	}
}

func TestDecodeDstIDStrict(t *testing.T) {
	cases := []string{
		`[{"dst_mid":1,"dst_id":0}]`,            // zero is not positive
		`[{"dst_mid":1,"dst_id":"0"}]`,          // "0" string not positive
		`[{"dst_mid":1,"dst_id":"007"}]`,        // leading zero string
		`[{"dst_mid":1,"dst_id":1.5}]`,          // float
		`[{"dst_mid":1,"dst_id":"1.5"}]`,        // float string
		`[{"dst_mid":1,"dst_id":"1e3"}]`,        // exponent string
		`[{"dst_mid":1,"dst_id":-1}]`,           // negative
		`[{"dst_mid":1,"dst_id":"-1"}]`,         // negative string
		`[{"dst_mid":1,"dst_id":true}]`,         // boolean
		`[{"dst_mid":1,"dst_id":null}]`,         // null
		`[{"dst_mid":1,"dst_id":4294967296}]`,   // exceeds uint32 column
		`[{"dst_mid":1,"dst_id":"4294967296"}]`, // string form of the overflow
	}
	for _, c := range cases {
		decodeErr(t, c, ErrDstIDInt)
	}

	// Boundary and string form are accepted.
	items := decodeOK(t, `[{"dst_mid":1,"dst_id":4294967295},{"dst_mid":1,"dst_id":"5"}]`)
	if len(items) != 2 || items[0].DstID == nil || *items[0].DstID != 4294967295 {
		t.Fatalf("Decode(4294967295) = %+v, want dst_id=4294967295", items)
	}
	if items[1].DstID == nil || *items[1].DstID != 5 {
		t.Fatalf("Decode(\"5\") = %+v, want dst_id=5", items)
	}
}

func TestDecodeDstNameMustBeString(t *testing.T) {
	cases := []string{
		`[{"dst_mid":1,"dst_name":5}]`,       // number
		`[{"dst_mid":1,"dst_name":null}]`,    // null
		`[{"dst_mid":1,"dst_name":true}]`,    // boolean
		`[{"dst_mid":1,"dst_name":["a"]}]`,   // array
		`[{"dst_mid":1,"dst_name":{"a":1}}]`, // object
	}
	for _, c := range cases {
		decodeErr(t, c, ErrDstNameType)
	}
}

func TestDecodeTooMany(t *testing.T) {
	var b strings.Builder
	b.WriteString(`[{"dst_mid":1,"dst_id":1}`)
	for i := 2; i <= MaxRelations+1; i++ {
		fmt.Fprintf(&b, `,{"dst_mid":1,"dst_id":%d}`, i)
	}
	b.WriteString(`]`)
	decodeErr(t, b.String(), ErrTooMany)
}

func TestDecodeThenNormalize(t *testing.T) {
	raw := `[{"dst_mid":1,"dst_id":5},{"dst_mid":1,"dst_id":5},{"dst_mid":1,"dst_name":" hello "}]`
	items := decodeOK(t, raw)
	got, err := Normalize(context.Background(), items, []Mid{MidVod}, nil)
	if err != nil {
		t.Fatalf("Normalize(Decode(%s)) = %v, want nil", raw, err)
	}
	want := []Item{
		{DstMid: MidVod, DstID: 5},
		{DstMid: MidVod, DstName: "hello"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Normalize(Decode(%s)) = %v, want %v", raw, got, want)
	}
}

func TestNormalizeExistsHook(t *testing.T) {
	t.Run("missing id rejected", func(t *testing.T) {
		exists := func(_ context.Context, mid Mid, id uint32) (bool, error) {
			return false, nil
		}
		_, err := Normalize(context.Background(), []Input{idInput(MidVod, 5)}, []Mid{MidVod}, exists)
		if !errors.Is(err, ErrDstIDMissing) {
			t.Fatalf("Normalize() err = %v, want ErrDstIDMissing", err)
		}
	})

	t.Run("existing id accepted", func(t *testing.T) {
		exists := func(_ context.Context, mid Mid, id uint32) (bool, error) {
			if mid == MidVod && id == 5 {
				return true, nil
			}
			return false, nil
		}
		got, err := Normalize(context.Background(), []Input{idInput(MidVod, 5)}, []Mid{MidVod}, exists)
		if err != nil {
			t.Fatalf("Normalize() err = %v, want nil", err)
		}
		want := []Item{{DstMid: MidVod, DstID: 5}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Normalize() = %v, want %v", got, want)
		}
	})

	t.Run("hook error propagated", func(t *testing.T) {
		sentinel := errors.New("db down")
		exists := func(_ context.Context, _ Mid, _ uint32) (bool, error) {
			return false, sentinel
		}
		if _, err := Normalize(context.Background(), []Input{idInput(MidVod, 5)}, []Mid{MidVod}, exists); !errors.Is(err, sentinel) {
			t.Fatalf("Normalize() err = %v, want %v", err, sentinel)
		}
	})

	t.Run("name form skips existence check", func(t *testing.T) {
		exists := func(_ context.Context, _ Mid, _ uint32) (bool, error) {
			t.Fatal("exists must not be called for the name form")
			return false, nil
		}
		got, err := Normalize(context.Background(), []Input{nameInput(MidVod, "hello")}, []Mid{MidVod}, exists)
		if err != nil {
			t.Fatalf("Normalize() err = %v, want nil", err)
		}
		want := []Item{{DstMid: MidVod, DstName: "hello"}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Normalize() = %v, want %v", got, want)
		}
	})
}
