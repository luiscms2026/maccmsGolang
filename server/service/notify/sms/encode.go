package sms

import (
	"crypto/hmac"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
)

// This file holds the deterministic encoding/signing helpers the three drivers
// share, porting the exact byte-level behavior of the PHP implementations
// (rawurlencode, hash('sha256', ...), hash_hmac with raw output).

// rawurlencode matches PHP rawurlencode: RFC 3986 percent-encoding of every
// byte that is not an unreserved character (ALPHA / DIGIT / "-" / "." / "_" /
// "~"). Unlike Go's url.QueryEscape it encodes space as %20 (not "+") and does
// not touch "~", so provider signatures match v11 byte-for-byte.
func rawurlencode(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isUnreserved(c) {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func isUnreserved(c byte) bool {
	return ('a' <= c && c <= 'z') || ('A' <= c && c <= 'Z') || ('0' <= c && c <= '9') ||
		c == '-' || c == '_' || c == '.' || c == '~'
}

// sha256hex returns the lowercase hex sha256 of s (PHP hash('sha256', s)).
func sha256hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// hmacSHA1Base64 returns base64(hmac-sha1(key, msg)) (PHP
// base64_encode(hash_hmac('sha1', msg, key, true))).
func hmacSHA1Base64(key, msg string) string {
	mac := hmac.New(sha1.New, []byte(key))
	mac.Write([]byte(msg))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// hmacSHA256 returns the raw hmac-sha256(key, msg) bytes (PHP
// hash_hmac('sha256', msg, key, true)).
func hmacSHA256(key []byte, msg string) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(msg))
	return mac.Sum(nil)
}

// hmacSHA256Hex returns the lowercase hex hmac-sha256(key, msg) (PHP
// hash_hmac('sha256', msg, key) without the raw flag).
func hmacSHA256Hex(key []byte, msg string) string {
	return hex.EncodeToString(hmacSHA256(key, msg))
}

// sortedKeys returns the keys of m in lexicographic order — the deterministic
// ordering used for canonical query strings and positional template params.
func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// paramValues returns the template-variable values in deterministic (sorted-key)
// order, porting PHP array_values over the param map. The verification-code job
// always carries a single "code" key, so the ordering is unambiguous there;
// for multi-variable templates the sorted-key order is the documented,
// deterministic approximation of PHP's insertion order.
func paramValues(params map[string]string) []string {
	keys := sortedKeys(params)
	out := make([]string, 0, len(keys))
	for _, k := range keys {
		out = append(out, params[k])
	}
	return out
}
