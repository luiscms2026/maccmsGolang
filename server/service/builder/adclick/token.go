package adclick

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"
)

// Token wire format (v11 AuditPayloadCrypto, used by mac_ad_click_token /
// mac_ad_click_parse in app/common.php): AES-256-GCM with a random 12-byte IV,
// stored as "MACENC1:" + base64(iv + tag + ciphertext). The AES key is the raw
// SHA-256 of the configured secret (AuditPayloadCrypto::key), so two callers
// with the same secret are interoperable.
const (
	// Prefix is the ciphertext marker. A token without it is not a ciphertext
	// and must be rejected (v11 AuditPayloadCrypto::PREFIX).
	Prefix = "MACENC1:"
	ivLen  = 12 // GCM standard nonce size
	tagLen = 16 // aes-256-gcm tag size
)

// slotRe is the slot whitelist: [a-z0-9_], 1 to 32 characters (v11
// mac_ad_click_parse).
var slotRe = regexp.MustCompile(`^[a-z0-9_]{1,32}$`)

// Payload is the decrypted token content {id, slot, ts} (v11
// mac_ad_click_parse): id is the config-row id, slot the ad slot name, ts the
// render timestamp. Both id and ts must be positive integers.
type Payload struct {
	ID   int64
	Slot string
	TS   int64
}

// key derives the AES-256 key from the configured secret (v11
// AuditPayloadCrypto::key: hash('sha256', $secret, true)).
func key(secret string) []byte {
	h := sha256.Sum256([]byte(secret))
	return h[:]
}

// Encrypt seals p into a MACENC1 token (v11 mac_ad_click_token). It is the
// inverse of Parse and is exported so tests — and later the lulu-theme render
// slice, which mints tokens when rendering ad slots — can produce well-formed
// tokens against a synthetic secret.
func Encrypt(secret string, p Payload) (string, error) {
	plain, err := json.Marshal(struct {
		ID   int64  `json:"id"`
		Slot string `json:"slot"`
		TS   int64  `json:"ts"`
	}{p.ID, p.Slot, p.TS})
	if err != nil {
		return "", err
	}
	return encryptRaw(secret, plain)
}

// encryptRaw seals an arbitrary plaintext (tests use it to build structurally
// invalid tokens without round-tripping through Payload).
func encryptRaw(secret string, plain []byte) (string, error) {
	block, err := aes.NewCipher(key(secret))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	iv := make([]byte, ivLen)
	if _, err := rand.Read(iv); err != nil {
		return "", err
	}
	// gcm.Seal returns ciphertext||tag; v11 stores iv + tag + ciphertext, so
	// split the tag back out to reproduce that exact byte layout.
	sealed := gcm.Seal(nil, iv, plain, nil)
	ct := sealed[:len(sealed)-tagLen]
	tag := sealed[len(sealed)-tagLen:]
	blob := make([]byte, 0, ivLen+tagLen+len(ct))
	blob = append(blob, iv...)
	blob = append(blob, tag...)
	blob = append(blob, ct...)
	return Prefix + base64.StdEncoding.EncodeToString(blob), nil
}

// Parse decrypts and validates token against secret, returning nil on any
// failure (v11 mac_ad_click_parse). A token is accepted only when it carries
// the MACENC1 prefix, decrypts under the secret, decodes to a JSON object with
// id/slot/ts, id and ts are positive integers and slot matches
// ^[a-z0-9_]{1,32}$. Anything else (a plain string, a wrong secret, a tampered
// ciphertext, a structurally wrong or out-of-range payload) is nil.
func Parse(token, secret string) *Payload {
	if !strings.HasPrefix(token, Prefix) {
		return nil
	}
	raw, err := base64.StdEncoding.DecodeString(token[len(Prefix):])
	if err != nil || len(raw) < ivLen+tagLen+1 {
		return nil
	}
	plain, ok := decrypt(raw, key(secret))
	if !ok {
		return nil
	}

	var data struct {
		ID   *int64  `json:"id"`
		Slot *string `json:"slot"`
		TS   *int64  `json:"ts"`
	}
	if err := json.Unmarshal(plain, &data); err != nil {
		return nil
	}
	// Missing keys, null values and non-integers decode to nil/error; positive
	// integer checks mirror v11's is_int && <= 0 rejection.
	if data.ID == nil || *data.ID <= 0 {
		return nil
	}
	if data.Slot == nil || !slotRe.MatchString(*data.Slot) {
		return nil
	}
	if data.TS == nil || *data.TS <= 0 {
		return nil
	}
	return &Payload{ID: *data.ID, Slot: *data.Slot, TS: *data.TS}
}

// decrypt verifies and decrypts a v11-layout blob (iv + tag + ciphertext).
func decrypt(raw, key []byte) ([]byte, bool) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, false
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, false
	}
	iv := raw[:ivLen]
	tag := raw[ivLen : ivLen+tagLen]
	ct := raw[ivLen+tagLen:]
	// gcm.Open expects ciphertext||tag; v11 stores tag||ciphertext, so reorder.
	in := make([]byte, 0, len(ct)+len(tag))
	in = append(in, ct...)
	in = append(in, tag...)
	plain, err := gcm.Open(nil, iv, in, nil)
	if err != nil {
		return nil, false
	}
	return plain, true
}
