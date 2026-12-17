package mail

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strconv"
	"strings"
	"time"
)

// This file ports v11 MailUnsubscribeTokenService
// (app/common/service/mail/MailUnsubscribeTokenService.php): an HMAC-SHA256
// signed token with a 30-day TTL so an unsubscribe link cannot be forged from a
// plaintext uid in the URL.
//
// Token format (two independent delimiters, exactly as v11):
//
//	base64url(uid|type|expireAt) . "." . base64url(hex(hmac_sha256(payload, secret)))
//
//   - the payload's internal separator is "|" (never ".", because notify types
//     themselves contain "." e.g. "comment.reply");
//   - the outer separator is ".", joining the two base64url segments;
//   - the signature is the hex string of the HMAC-SHA256 digest (hash_hmac),
//     compared with a constant-time equality check (hash_equals).
//
// Verification recomputes the HMAC and checks the TTL; any wrong signature,
// malformed structure or expiry is the single 422
// mail_unsubscribe_token_invalid — no reason is distinguished.

// UnsubscribeTokenTTL is the 30-day token lifetime (v11 TTL_SECONDS).
const UnsubscribeTokenTTL = 30 * 24 * time.Hour

// IssueUnsubscribeToken returns a signed unsubscribe token for (userID, type)
// valid for UnsubscribeTokenTTL from now, signed with secret. It is a pure
// function: the caller (MailService) supplies the secret from config.mail
// unsubscribe_secret.
func IssueUnsubscribeToken(userID int64, typ, secret string, now time.Time) string {
	expireAt := now.Add(UnsubscribeTokenTTL).Unix()
	payload := strconv.FormatInt(userID, 10) + "|" + typ + "|" + strconv.FormatInt(expireAt, 10)
	sig := hmacSHA256Hex(payload, secret)
	return base64urlEncode(payload) + "." + base64urlEncode(sig)
}

// VerifyUnsubscribeToken validates token against secret and the current time,
// returning the embedded (userID, type). Any failure returns
// ErrMailUnsubscribeTokenInvalid (unified, no reason distinguished).
func VerifyUnsubscribeToken(token, secret string, now time.Time) (int64, string, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 2 {
		return 0, "", ErrMailUnsubscribeTokenInvalid
	}
	payload, ok := base64urlDecode(parts[0])
	if !ok {
		return 0, "", ErrMailUnsubscribeTokenInvalid
	}
	sigHex, ok := base64urlDecode(parts[1])
	if !ok {
		return 0, "", ErrMailUnsubscribeTokenInvalid
	}
	expected := hmacSHA256Hex(payload, secret)
	if !hmac.Equal([]byte(expected), []byte(sigHex)) {
		return 0, "", ErrMailUnsubscribeTokenInvalid
	}

	segments := strings.Split(payload, "|")
	if len(segments) != 3 {
		return 0, "", ErrMailUnsubscribeTokenInvalid
	}
	userIDRaw, typ, expireAtRaw := segments[0], segments[1], segments[2]
	if !isAllDigits(userIDRaw) || !isAllDigits(expireAtRaw) {
		return 0, "", ErrMailUnsubscribeTokenInvalid
	}
	userID, err := strconv.ParseInt(userIDRaw, 10, 64)
	if err != nil {
		return 0, "", ErrMailUnsubscribeTokenInvalid
	}
	expireAt, err := strconv.ParseInt(expireAtRaw, 10, 64)
	if err != nil {
		return 0, "", ErrMailUnsubscribeTokenInvalid
	}
	if expireAt < now.Unix() {
		return 0, "", ErrMailUnsubscribeTokenInvalid
	}
	return userID, typ, nil
}

// hmacSHA256Hex returns the lowercase hex string of HMAC-SHA256(payload, key),
// matching PHP hash_hmac('sha256', ...).
func hmacSHA256Hex(payload, key string) string {
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(payload))
	return hex.EncodeToString(mac.Sum(nil))
}

// base64urlEncode returns base64url without padding (PHP rtrim(strtr(..., '+/', '-_'), '=')).
func base64urlEncode(value string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(value))
}

// base64urlDecode decodes a base64url (padding optional) value, mirroring PHP
// base64UrlDecode: translate -_ to +/, re-add padding, then strict standard
// base64 decode.
func base64urlDecode(value string) (string, bool) {
	padded := strings.ReplaceAll(strings.ReplaceAll(value, "-", "+"), "_", "/")
	switch len(padded) % 4 {
	case 2:
		padded += "=="
	case 3:
		padded += "="
	}
	raw, err := base64.StdEncoding.DecodeString(padded)
	if err != nil {
		return "", false
	}
	return string(raw), true
}
