// Package urlrule implements the D05 URL-rule (伪静态) generation and
// reverse-resolution slice that mirrors v11's
// app/common/service/UrlRuleService.php plus the two pure helpers it delegates
// to — app/common/util/UrlRuleTemplate.php and app/common/util/IdCodec.php.
//
// It is the single address authority shared by canonical / sitemap / RSS / 301
// (v11 tests/Feature/Seo/UrlRuleAddressConsistencyHttpTest.php: 同一条内容,
// 地址逐字相等): Build renders the 12 page-kind templates, Parse reverses a
// path back into a kind + params pair, and the `<type>_id_mode` degradation
// (0 numeric / 1 alias / 2 IdCodec) governs how the {en}/{type_en} placeholder
// is presented and read back.
//
// The package holds no database, cache or HTTP handle. The two id_mode=1
// lookups that must touch the content tables are delegated to an AliasStore so
// the integrator can wire the GORM adapter without this package holding
// credentials; id_mode=0/2 are pure and never call the store.
package urlrule

import (
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"math"
	"sort"
)

// idCodecAlphabet is v10 mac_alphaID()'s 62-character base table
// (IdCodec::ALPHABET), in the exact order a-z 0-9 A-Z.
const idCodecAlphabet = "abcdefghijklmnopqrstuvwxyz0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"

var (
	// errIDNegative mirrors IdCodec::encode()'s InvalidArgumentException for id < 0.
	errIDNegative = errors.New("urlrule: id must be >= 0")
	// errMinLength mirrors IdCodec::encode()/decode()'s InvalidArgumentException for minLength < 1.
	errMinLength = errors.New("urlrule: minLength must be >= 1")
	// errIDOverflow reports an int64 overflow inside the base-conversion. v11's
	// PHP int also overflows for very large offsets (encode_len beyond ~10), so
	// this is a faithful, but explicit, limit rather than silent wraparound.
	errIDOverflow = errors.New("urlrule: id codec int64 overflow")
)

// EncodeID mirrors IdCodec::encode(): a non-negative id is turned into the
// base-62 string over the key-shuffled alphabet, left-padded by the minLength
// offset so every result carries at least minLength characters.
func EncodeID(id int64, key string, minLength int) (string, error) {
	if id < 0 {
		return "", errIDNegative
	}
	if minLength < 1 {
		return "", errMinLength
	}

	alphabet := shuffledAlphabet(key)
	base := int64(len(alphabet))

	value := id
	if minLength > 1 {
		offset, err := powInt64(base, minLength-1)
		if err != nil {
			return "", errIDOverflow
		}
		value += offset
	}
	if value == 0 {
		// v10/v11: id=0 with minLength=1 encodes to the empty string.
		return "", nil
	}

	var buf []byte
	for value > 0 {
		rem := value % base
		buf = append(buf, alphabet[rem])
		value = (value - rem) / base
	}
	// buf is least-significant first; reverse to most-significant first.
	for i, j := 0, len(buf)-1; i < j; i, j = i+1, j-1 {
		buf[i], buf[j] = buf[j], buf[i]
	}
	return string(buf), nil
}

// DecodeID mirrors IdCodec::decode(): it reverses EncodeID, returning
// (id, true) on success and (0, false) for an empty input, a minLength < 1, a
// character outside the alphabet, or an overflow — never a guessed value
// (v11's explicit deviation from v10's silent "unknown char → position 0").
func DecodeID(value string, key string, minLength int) (int64, bool) {
	if value == "" || minLength < 1 {
		return 0, false
	}

	alphabet := shuffledAlphabet(key)
	base := int64(len(alphabet))
	pos := make(map[byte]int64, len(alphabet))
	for i := 0; i < len(alphabet); i++ {
		pos[alphabet[i]] = int64(i)
	}

	var out int64
	for i := 0; i < len(value); i++ {
		p, ok := pos[value[i]]
		if !ok {
			return 0, false
		}
		next, ok := mulAddInt64(base, out, p)
		if !ok {
			return 0, false
		}
		out = next
	}

	if minLength > 1 {
		offset, err := powInt64(base, minLength-1)
		if err != nil {
			return 0, false
		}
		out -= offset
	}
	if out >= 0 {
		return out, true
	}
	return 0, false
}

// shuffledAlphabet mirrors IdCodec::shuffledAlphabet(): the 62-character table
// reordered by the key's SHA-256 digest. v11 does this with
// `array_multisort($weights, SORT_DESC, $chars)` — the first array ($weights)
// is the descending primary key and the second ($chars) is the ascending
// tiebreaker, so the effective sort key is (weight DESC, char ASC). Because the
// 62 chars are all distinct this is a total order and fully deterministic (the
// PHP 7.0-vs-8.0 "stability" note in IdCodec does not change the output).
//
// An empty key — or the string "0", which PHP's empty() also treats as empty —
// returns the table unchanged.
func shuffledAlphabet(key string) string {
	if key == "" || key == "0" {
		return idCodecAlphabet
	}

	digest := sha256.Sum256([]byte(key))
	hexStr := hex.EncodeToString(digest[:])
	if len(hexStr) < len(idCodecAlphabet) {
		// Dead branch in v11 too (sha256 hex is always 64 chars >= 62), kept
		// for byte fidelity with IdCodec::shuffledAlphabet().
		digest512 := sha512.Sum512([]byte(key))
		hexStr = hex.EncodeToString(digest512[:])
	}

	type pair struct {
		weight byte
		char   byte
	}
	pairs := make([]pair, len(idCodecAlphabet))
	for i := 0; i < len(idCodecAlphabet); i++ {
		pairs[i] = pair{weight: hexStr[i], char: idCodecAlphabet[i]}
	}
	sort.SliceStable(pairs, func(i, j int) bool {
		if pairs[i].weight != pairs[j].weight {
			return pairs[i].weight > pairs[j].weight
		}
		return pairs[i].char < pairs[j].char
	})

	out := make([]byte, len(pairs))
	for i, p := range pairs {
		out[i] = p.char
	}
	return string(out)
}

// powInt64 returns base^exp with overflow detection. exp is always >= 0 for
// the call sites here.
func powInt64(base int64, exp int) (int64, error) {
	if exp < 0 {
		return 0, errIDOverflow
	}
	result := int64(1)
	for i := 0; i < exp; i++ {
		if result > math.MaxInt64/base {
			return 0, errIDOverflow
		}
		result *= base
	}
	return result, nil
}

// mulAddInt64 returns base*acc+add with overflow detection.
func mulAddInt64(base, acc, add int64) (int64, bool) {
	if acc != 0 && acc > (math.MaxInt64-add)/base {
		return 0, false
	}
	return base*acc + add, true
}
