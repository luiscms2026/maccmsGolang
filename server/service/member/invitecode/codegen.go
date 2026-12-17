package invitecode

import (
	cryptorand "crypto/rand"
	"math/big"
	mathrand "math/rand/v2"
)

// inviteAlphabet is the 31-character invite-code alphabet (v11
// InviteCodeGenerator::ALPHABET): uppercase letters and digits minus the
// confusable 0/O, 1/I and L.
const inviteAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

// inviteCodeLength is the fixed 8-character invite-code length (v11
// InviteCodeGenerator::LENGTH).
const inviteCodeLength = 8

// CodeGenerator produces one invite-code candidate (v11
// InviteCodeGenerator::next). It is injectable so tests can drive collision and
// retry deterministically; the affected===1 conditional write plus the
// CodeTaken re-check are the real uniqueness guards, not the RNG distribution.
type CodeGenerator func() string

// DefaultCodeGenerator returns a CodeGenerator sampling uniformly from
// inviteAlphabet via crypto/rand (v11 random_int(0, 30) per position).
func DefaultCodeGenerator() CodeGenerator {
	return func() string {
		b := make([]byte, inviteCodeLength)
		for i := range b {
			b[i] = inviteAlphabet[randomAlphabetIndex()]
		}
		return string(b)
	}
}

// randomAlphabetIndex draws a uniform index into inviteAlphabet. It prefers
// crypto/rand (v11 random_int); on a crypto/rand failure it falls back to
// math/rand/v2 so a candidate is still produced — the uniqueness of the final
// code is decided by the conditional update, not by the RNG source.
func randomAlphabetIndex() int {
	n, err := cryptorand.Int(cryptorand.Reader, big.NewInt(int64(len(inviteAlphabet))))
	if err != nil {
		return mathrand.IntN(len(inviteAlphabet))
	}
	return int(n.Int64())
}
