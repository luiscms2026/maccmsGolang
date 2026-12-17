package mail

import (
	"errors"
	"testing"
	"time"
)

func TestTokenRoundTrip(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	token := IssueUnsubscribeToken(42, "comment.reply", "secret", now)

	userID, typ, err := VerifyUnsubscribeToken(token, "secret", now)
	if err != nil {
		t.Fatalf("VerifyUnsubscribeToken: %v", err)
	}
	if userID != 42 || typ != "comment.reply" {
		t.Fatalf("claims = (%d, %q), want (42, comment.reply)", userID, typ)
	}
}

func TestTokenWrongSecretFails(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	token := IssueUnsubscribeToken(42, "comment.reply", "secret", now)
	if _, _, err := VerifyUnsubscribeToken(token, "other", now); !errors.Is(err, ErrMailUnsubscribeTokenInvalid) {
		t.Fatalf("wrong-secret err = %v, want mail_unsubscribe_token_invalid", err)
	}
}

func TestTokenTamperedPayloadFails(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	token := IssueUnsubscribeToken(42, "comment.reply", "secret", now)
	// Flip a character in the base64url payload segment.
	parts := splitDot(token)
	payload := parts[0]
	if len(payload) < 2 {
		t.Fatal("payload too short")
	}
	flipped := payload
	last := flipped[len(flipped)-1]
	if last == 'A' {
		flipped = flipped[:len(flipped)-1] + "B"
	} else {
		flipped = flipped[:len(flipped)-1] + "A"
	}
	if _, _, err := VerifyUnsubscribeToken(flipped+"."+parts[1], "secret", now); !errors.Is(err, ErrMailUnsubscribeTokenInvalid) {
		t.Fatalf("tampered-payload err = %v, want mail_unsubscribe_token_invalid", err)
	}
}

func TestTokenExpiredFails(t *testing.T) {
	issue := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	token := IssueUnsubscribeToken(42, "comment.reply", "secret", issue)
	// Verify 31 days later (past the 30-day TTL).
	later := issue.Add(31 * 24 * time.Hour)
	if _, _, err := VerifyUnsubscribeToken(token, "secret", later); !errors.Is(err, ErrMailUnsubscribeTokenInvalid) {
		t.Fatalf("expired err = %v, want mail_unsubscribe_token_invalid", err)
	}
}

func TestTokenWithinTTLPasses(t *testing.T) {
	issue := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	token := IssueUnsubscribeToken(42, "all", "secret", issue)
	later := issue.Add(29 * 24 * time.Hour)
	if userID, typ, err := VerifyUnsubscribeToken(token, "secret", later); err != nil || userID != 42 || typ != "all" {
		t.Fatalf("within-TTL = (%d,%q,%v), want (42,all,nil)", userID, typ, err)
	}
}

func TestTokenMalformedFails(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	for _, tok := range []string{"", "no-dot", "a.b.c", "!!!.!!!", "abc.def"} {
		if _, _, err := VerifyUnsubscribeToken(tok, "secret", now); !errors.Is(err, ErrMailUnsubscribeTokenInvalid) {
			t.Errorf("malformed %q err = %v, want mail_unsubscribe_token_invalid", tok, err)
		}
	}
}

// splitDot splits token on "." into its two segments.
func splitDot(s string) []string {
	out := make([]string, 0, 2)
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '.' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	out = append(out, s[start:])
	return out
}
