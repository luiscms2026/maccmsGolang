// Package pagekey holds the pure page-cache key building slice (D05) that
// mirrors v11's app/common/service/PageCacheService::buildKey(),
// normalizeQuery() and templateKeyComponent(). It is a stateless helper with
// no database, cache or HTTP dependency, so it is safe to reuse from both the
// server-side page context and the SSR rendering pipeline. It deliberately
// does not wire into any admin interface, shared service registry or cache
// store.
//
// The key is the security core of page caching: canonical domain + language +
// route + normalized whitelisted query string + a single authenticated bit +
// the template pack actually used. Every component is reproduced 1:1 from
// v11; the domain component is never derived here from a raw Host — the
// caller must supply the whitelist-verified value written by DomainResolver
// (see KeyFromDomain, which errors instead of falling back).
package pagekey

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
)

const (
	// KeyPrefix is the readable cache key prefix (v11 KEY_PREFIX).
	KeyPrefix = "cmsai:page:"

	// HashKeyPrefix prefixes the fixed-length sha256 form used when the
	// readable key would exceed MaxKeyLength (v11 KEY_PREFIX . 'h:').
	HashKeyPrefix = "cmsai:page:h:"

	// MaxKeyLength is the byte length above which the readable key is
	// replaced by KeyPrefix + sha256(identity) (v11 MAX_KEY_LENGTH).
	MaxKeyLength = 200
)

// ErrMissingDomain reports that a cache key was requested without the
// whitelist-verified domain context. It mirrors v11's RuntimeException thrown
// by PageCacheService::keyFromRequest() when domainContext/domain is absent.
var ErrMissingDomain = errors.New("pagekey: domain context missing or empty")

// BuildKey assembles the six-component page-cache key, mirroring v11
// PageCacheService::buildKey():
//
//	cmsai:page:{domain}|{lang}|{route}|{queryStr}|auth{0|1}|tpl{templatePack}
//
// rawQuery is the raw request query; only keys listed in allowedKeys survive,
// null/empty values are dropped and the remainder is sorted by key name before
// serialization (so parameter order never matters). authenticated contributes
// a single auth0/auth1 bit — never a user id. When the readable key would be
// longer than MaxKeyLength bytes it is replaced by a deterministic
// HashKeyPrefix + sha256(identity) (64 lowercase hex digits).
//
// BuildKey is deliberately pure: it performs no domain validation. Use
// KeyFromDomain to enforce the "domain must already be the whitelist-verified
// canonical value" contract.
func BuildKey(domain, lang, route string, rawQuery map[string]any, allowedKeys []string, authenticated bool, templatePack string) string {
	identity := identity(domain, lang, route, rawQuery, allowedKeys, authenticated, templatePack)
	if len(KeyPrefix)+len(identity) > MaxKeyLength {
		return HashKeyPrefix + sha256Hex(identity)
	}
	return KeyPrefix + identity
}

// KeyFromDomain is the error-returning entry point that mirrors v11
// PageCacheService::keyFromRequest(): the domain must already be the
// whitelist-verified canonical value written by DomainResolver. An empty
// domain is ErrMissingDomain — it never falls back to a raw Host or any other
// local resolution.
func KeyFromDomain(domain, lang, route string, rawQuery map[string]any, allowedKeys []string, authenticated bool, templatePack string) (string, error) {
	if domain == "" {
		return "", ErrMissingDomain
	}
	return BuildKey(domain, lang, route, rawQuery, allowedKeys, authenticated, templatePack), nil
}

// NormalizeQuery mirrors v11 PageCacheService::normalizeQuery(): it keeps only
// the whitelisted keys that are present, drops null and empty-string values,
// and coerces the remaining values to strings (scalars via their string form,
// non-scalars via JSON encoding). The returned map is not order-sensitive;
// BuildKey sorts the keys before serialization.
func NormalizeQuery(rawQuery map[string]any, allowedKeys []string) map[string]string {
	out := make(map[string]string, len(allowedKeys))
	var order map[string]string
	if slices.Contains(allowedKeys, "order") {
		order = orderParams(rawQuery)
	}
	for _, key := range allowedKeys {
		value, ok := rawQuery[key]
		if order != nil && (key == "order" || key == "sort" || key == "by") {
			if _, scalar := value.(string); scalar || !ok {
				value, ok = order[key]
			}
		}
		if !ok {
			continue
		}
		if value == nil {
			continue
		}
		if s, isString := value.(string); isString && s == "" {
			continue
		}
		out[key] = scalarString(value)
	}
	return out
}

// TemplateKeyComponent merges the template pack, html_dir and ads variant into
// the single sixth key component, mirroring v11
// PageCacheService::templateKeyComponent(): "{pack}" when htmlDir is empty,
// "{pack}/{html_dir}" otherwise, plus "#ads={variant}" when the ads variant is
// non-empty. Empty inputs are treated as absent (v11 null → "").
func TemplateKeyComponent(pack, htmlDir, adsVariant string) string {
	base := pack
	if htmlDir != "" {
		base = pack + "/" + htmlDir
	}
	if adsVariant != "" {
		return base + "#ads=" + adsVariant
	}
	return base
}

// identity builds the readable suffix (without the prefix) that is hashed
// verbatim when the full key would be too long. Kept private: callers never
// rely on key readability.
func identity(domain, lang, route string, rawQuery map[string]any, allowedKeys []string, authenticated bool, templatePack string) string {
	auth := "auth0"
	if authenticated {
		auth = "auth1"
	}
	return domain + "|" + lang + "|" + route + "|" + queryString(NormalizeQuery(rawQuery, allowedKeys)) + "|" + auth + "|tpl" + templatePack
}

// queryString serializes a normalized query map the way v11 http_build_query()
// does after ksort: keys sorted ascending by name, each pair RFC 1738 encoded
// (space → "+", everything outside [A-Za-z0-9-_.] → "%XX" uppercase, UTF-8
// bytes encoded individually) and joined with "&".
func queryString(normalized map[string]string) string {
	keys := make([]string, 0, len(normalized))
	for k := range normalized {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, phpURLEncode(k)+"="+phpURLEncode(normalized[k]))
	}
	return strings.Join(parts, "&")
}

// phpURLEncode reproduces PHP urlencode() (as used by http_build_query with
// the default RFC 1738 encoding): ASCII alphanumerics plus "-", "_" and "."
// are kept, space becomes "+", and every other byte becomes "%XX" uppercase.
// It is byte-oriented, exactly like PHP's urlencode on a UTF-8 string.
func phpURLEncode(s string) string {
	const hexDigits = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			c == '-', c == '_', c == '.':
			b.WriteByte(c)
		case c == ' ':
			b.WriteByte('+')
		default:
			b.WriteByte('%')
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&0x0F])
		}
	}
	return b.String()
}

// scalarString mirrors PHP's is_scalar ? (string)$value : (string)json_encode
// branch of normalizeQuery(). Bool follows PHP's cast (true → "1", false →
// ""); floats use the shortest Go representation (an approximation of PHP's
// (string) cast — in practice query values arrive as strings from the HTTP
// layer). Non-scalars are JSON-encoded; on encode failure the value is empty,
// mirroring json_encode() returning false.
func scalarString(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case bool:
		if t {
			return "1"
		}
		return ""
	case int:
		return strconv.Itoa(t)
	case int8:
		return strconv.FormatInt(int64(t), 10)
	case int16:
		return strconv.FormatInt(int64(t), 10)
	case int32:
		return strconv.FormatInt(int64(t), 10)
	case int64:
		return strconv.FormatInt(t, 10)
	case uint:
		return strconv.FormatUint(uint64(t), 10)
	case uint8:
		return strconv.FormatUint(uint64(t), 10)
	case uint16:
		return strconv.FormatUint(uint64(t), 10)
	case uint32:
		return strconv.FormatUint(uint64(t), 10)
	case uint64:
		return strconv.FormatUint(t, 10)
	case float32:
		return strconv.FormatFloat(float64(t), 'g', -1, 32)
	case float64:
		return strconv.FormatFloat(t, 'g', -1, 64)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			return ""
		}
		return string(b)
	}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
