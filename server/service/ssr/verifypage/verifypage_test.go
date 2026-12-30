package verifypage

import (
	"context"
	"errors"
	"testing"
)

func TestPage(t *testing.T) {
	s := New(Config{DefaultLang: "zh-Hans", EnabledLangs: []string{"zh-Hans"}})
	data, err := s.Page(context.Background(), "zh-Hans", "show")
	if err != nil || data.Type != "show" || data.Cookie != "mac_verify_show" {
		t.Fatalf("data = %+v, %v", data, err)
	}
	if _, err := s.Page(context.Background(), "zh-Hans", "bogus"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown type err = %v", err)
	}
}
