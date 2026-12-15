package sourcecheck

import (
	"errors"
	"testing"
)

func TestResolveCollectWins(t *testing.T) {
	collect := []Entry{
		{URL: "http://a.com/api", Type: 1, AppID: "cid", AppKey: "ckey", Param: "ac=list"},
	}
	custom := []Entry{
		{URL: "http://a.com/api", Type: 2, AppID: "xid", AppKey: "xkey", Param: "x"},
	}
	cloud := []Entry{
		{URL: "http://a.com/api", Type: 1},
	}

	got, err := Resolve("http://a.com/api", 1, collect, custom, cloud)
	if err != nil {
		t.Fatalf("Resolve err = %v, want nil", err)
	}
	want := Context{Type: 1, AppID: "cid", AppKey: "ckey", Param: "ac=list"}
	if got != want {
		t.Fatalf("Resolve = %+v, want %+v", got, want)
	}
}

func TestResolveCustomWhenNotCollect(t *testing.T) {
	collect := []Entry{{URL: "http://other.com", Type: 1}}
	custom := []Entry{
		{URL: "http://x.com/api", Type: 2, AppID: "xid", AppKey: "xkey", Param: "x"},
	}

	got, err := Resolve("http://x.com/api", 1, collect, custom, nil)
	if err != nil {
		t.Fatalf("Resolve err = %v, want nil", err)
	}
	want := Context{Type: 2, AppID: "xid", AppKey: "xkey", Param: "x"}
	if got != want {
		t.Fatalf("Resolve = %+v, want %+v", got, want)
	}
}

func TestResolveCloudWithRegisteredType(t *testing.T) {
	cloud := []Entry{
		{URL: "http://catalog.com", Type: 2},
		{URL: "http://catalog2.com", Type: 1},
	}

	got, err := Resolve("http://catalog.com", 1, nil, nil, cloud)
	if err != nil {
		t.Fatalf("Resolve err = %v, want nil", err)
	}
	want := Context{Type: 2}
	if got != want {
		t.Fatalf("Resolve = %+v, want %+v", got, want)
	}
}

func TestResolveCloudFallsBackToRequestedType(t *testing.T) {
	cloud := []Entry{{URL: "http://catalog.com", Type: 0}}

	got, err := Resolve("http://catalog.com", 2, nil, nil, cloud)
	if err != nil {
		t.Fatalf("Resolve err = %v, want nil", err)
	}
	// cloud always carries empty auth material, regardless of requestedType.
	want := Context{Type: 2, AppID: "", AppKey: "", Param: ""}
	if got != want {
		t.Fatalf("Resolve = %+v, want %+v", got, want)
	}
}

func TestResolveUnknownURL(t *testing.T) {
	collect := []Entry{{URL: "http://known.com", Type: 1}}
	custom := []Entry{{URL: "http://custom.com", Type: 1}}
	cloud := []Entry{{URL: "http://cloud.com", Type: 1}}

	_, err := Resolve("http://nowhere.com", 1, collect, custom, cloud)
	if err == nil {
		t.Fatal("Resolve err = nil, want ErrUnknownURL")
	}
	if !errors.Is(err, ErrUnknownURL) {
		t.Fatalf("Resolve err = %v, want ErrUnknownURL", err)
	}
	if Code(err) != CodeUnknownURL {
		t.Fatalf("Code = %q, want %q", Code(err), CodeUnknownURL)
	}
}

func TestResolveExactMatchNoNormalization(t *testing.T) {
	collect := []Entry{{URL: "http://a.com", Type: 1}}
	custom := []Entry{{URL: "http://a.com/", Type: 1}}

	// Trailing slash / case are distinct URLs here: v11 uses exact `===` on the
	// raw URL and does not normalize before the eligibility check.
	if got, err := Resolve("http://a.com/", 1, collect, custom, nil); err != nil {
		t.Fatalf("Resolve(%q) err = %v, want custom match", "http://a.com/", err)
	} else if got.Type != 1 {
		t.Fatalf("Resolve(%q) type = %d, want 1", "http://a.com/", got.Type)
	}

	// A URL that matches none (even after cosmetic equivalence) is rejected.
	if _, err := Resolve("HTTP://a.com", 1, collect, custom, nil); !errors.Is(err, ErrUnknownURL) {
		t.Fatalf("Resolve(HTTP://a.com) err = %v, want ErrUnknownURL", err)
	}
}

func TestResolveOrderPrecedence(t *testing.T) {
	// Same URL present in custom and cloud but not collect: custom must win.
	custom := []Entry{{URL: "http://s.com", Type: 2, AppID: "custom-id"}}
	cloud := []Entry{{URL: "http://s.com", Type: 1}}

	got, err := Resolve("http://s.com", 1, nil, custom, cloud)
	if err != nil {
		t.Fatalf("Resolve err = %v, want nil", err)
	}
	if got.AppID != "custom-id" || got.Type != 2 {
		t.Fatalf("Resolve = %+v, want custom context", got)
	}

	// Same URL present in collect and cloud: collect must win.
	collect := []Entry{{URL: "http://s.com", Type: 1, AppID: "collect-id"}}
	got, err = Resolve("http://s.com", 1, collect, custom, cloud)
	if err != nil {
		t.Fatalf("Resolve err = %v, want nil", err)
	}
	if got.AppID != "collect-id" || got.Type != 1 {
		t.Fatalf("Resolve = %+v, want collect context", got)
	}
}

func TestResolveEmptySetsReject(t *testing.T) {
	if _, err := Resolve("http://x.com", 1, nil, nil, nil); !errors.Is(err, ErrUnknownURL) {
		t.Fatalf("Resolve err = %v, want ErrUnknownURL", err)
	}
}

func TestCodeUnknownError(t *testing.T) {
	if got := Code(errors.New("other")); got != "" {
		t.Fatalf("Code(other) = %q, want empty", got)
	}
	if got := Code(nil); got != "" {
		t.Fatalf("Code(nil) = %q, want empty", got)
	}
}
