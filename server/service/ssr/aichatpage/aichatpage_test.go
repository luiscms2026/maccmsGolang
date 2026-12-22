package aichatpage

import (
	"context"
	"testing"
)

func TestPage(t *testing.T) {
	s := New(Config{DefaultLang: "zh-Hans", EnabledLangs: []string{"zh-Hans", "en"}, MaxChars: 100})
	data, err := s.Page(context.Background(), "zh-Hans")
	if err != nil || data.AiChat == nil || data.AiChat.ApiURL != "/api/ai/chat" || data.AiChat.MaxChars != 100 {
		t.Fatalf("data = %+v, %v", data, err)
	}
	// default max_chars.
	s2 := New(Config{DefaultLang: "zh-Hans", EnabledLangs: []string{"zh-Hans"}})
	data2, _ := s2.Page(context.Background(), "zh-Hans")
	if data2.AiChat.MaxChars != 8000 {
		t.Fatalf("default max_chars = %d, want 8000", data2.AiChat.MaxChars)
	}
}
