package sms

import (
	"crypto/rand"
	"fmt"
	"math/big"
)

// randInt64 returns a crypto-random integer in [0, n). It is the production
// source for the verification code and the tencent_v5 random; tests replace the
// service/driver's generator field with a deterministic value.
func randInt64(n int64) int64 {
	if n <= 0 {
		return 0
	}
	v, err := rand.Int(rand.Reader, big.NewInt(n))
	if err != nil {
		return 0
	}
	return v.Int64()
}

// generateCode returns a 6-digit verification code (PHP
// str_pad((string) random_int(0, 999999), 6, '0', STR_PAD_LEFT)).
func generateCode() string {
	return fmt.Sprintf("%06d", randInt64(1000000))
}
