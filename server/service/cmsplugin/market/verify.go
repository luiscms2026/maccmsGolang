package market

import (
	"bytes"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"strings"
)

// VerifyCatalog mirrors v11 CatalogSignatureVerifier::verify
// (app/common/service/plugin/market/CatalogSignatureVerifier.php:12-36): it
// accepts the raw catalog body and a PEM-encoded RSA public key, and returns
// true only when items is a non-empty array, sig_alg (default RS256) is exactly
// "RS256", the base64 signature decodes, and the signature verifies over the
// canonical payload {"items": <items>} with SHA-256.
//
// The canonical payload is reproduced exactly the way PHP json_encode does it
// (JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES, compact): object keys keep
// their insertion order rather than being sorted. v11 catalogs are produced by
// a PHP signer whose item keys are in a fixed, non-alphabetical order (e.g.
// id,slug,title,version,intro,author,image,price,status,cms_compat), so
// re-encoding through Go's encoding/json (which sorts map keys alphabetically)
// would produce a different byte stream and reject every valid PHP signature.
// The verifier therefore re-serializes the raw items token-by-token, preserving
// key order and number lexemes. Any malformed input, bad key or failed
// verification returns false — never a panic.
func VerifyCatalog(raw []byte, publicKeyPEM string) bool {
	if len(raw) == 0 || publicKeyPEM == "" {
		return false
	}
	itemsRaw, sigAlg, sigRaw, ok := catalogEnvelope(raw)
	if !ok {
		return false
	}
	// items must be a non-empty array.
	if !nonEmptyJSONArray(itemsRaw) {
		return false
	}
	// sig_alg defaults to "RS256" only when absent or null; a non-string value
	// is cast to a string by PHP and can never equal "RS256", so reject it.
	if !isJSONNull(sigAlg) {
		alg, ok := stringValue(sigAlg)
		if !ok || strings.ToUpper(alg) != "RS256" {
			return false
		}
	}
	// signature must be a base64 string (v11 rejects non-strings and null).
	sigStr, ok := stringValue(sigRaw)
	if !ok {
		return false
	}
	sig, err := base64.StdEncoding.DecodeString(sigStr)
	if err != nil || len(sig) == 0 {
		return false
	}

	// Rebuild {"items": <items>} the way PHP does: compact, key order preserved.
	itemsJSON, err := compactJSONPreservingOrder(itemsRaw)
	if err != nil || len(itemsJSON) == 0 {
		return false
	}
	payload := make([]byte, 0, len(itemsJSON)+len(`{"items":`)+1)
	payload = append(payload, `{"items":`...)
	payload = append(payload, itemsJSON...)
	payload = append(payload, '}')

	pub, err := parseRSAPublicKey(publicKeyPEM)
	if err != nil {
		return false
	}
	digest := sha256.Sum256(payload)
	return rsa.VerifyPKCS1v15(pub, crypto.SHA256, digest[:], sig) == nil
}

// catalogEnvelope extracts the raw JSON values of items, sig_alg and signature
// from the body without losing the item key order. The bool result is false
// when the body is not a JSON object or the items field is missing.
func catalogEnvelope(raw []byte) (items, sigAlg, signature json.RawMessage, ok bool) {
	var env struct {
		Items     json.RawMessage `json:"items"`
		SigAlg    json.RawMessage `json:"sig_alg"`
		Signature json.RawMessage `json:"signature"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, nil, nil, false
	}
	if len(env.Items) == 0 {
		return nil, nil, nil, false
	}
	return env.Items, env.SigAlg, env.Signature, true
}

// isJSONNull reports whether raw is absent or the JSON literal null (matching
// PHP's `??` coalescing, which treats both as missing).
func isJSONNull(raw json.RawMessage) bool {
	if len(raw) == 0 {
		return true
	}
	return bytes.Equal(bytes.TrimSpace(raw), []byte("null"))
}

// stringValue reports whether raw is a JSON string, returning its contents. A
// null or any non-string token yields ok=false.
func stringValue(raw json.RawMessage) (string, bool) {
	if isJSONNull(raw) {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

// nonEmptyJSONArray reports whether raw is a non-empty JSON array.
func nonEmptyJSONArray(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) < 2 || trimmed[0] != '[' {
		return false
	}
	// Reject "[]".
	inner := bytes.TrimSpace(trimmed[1 : len(trimmed)-1])
	return len(inner) > 0
}

// compactJSONPreservingOrder re-serializes a JSON value compactly, preserving
// object key insertion order and number lexemes. It is the Go equivalent of PHP
// json_decode + json_encode with JSON_UNESCAPED_UNICODE |
// JSON_UNESCAPED_SLASHES: whitespace is dropped, strings use Go's JSON escaping
// (identical to PHP for catalog field content), and numbers are emitted exactly
// as they appeared in the signed source.
func compactJSONPreservingOrder(raw []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var buf bytes.Buffer
	if err := writeValue(dec, &buf); err != nil {
		return nil, err
	}
	// Ensure there is no trailing token beyond the value.
	if _, err := dec.Token(); err == nil {
		return nil, errors.New("market: trailing JSON token")
	}
	return buf.Bytes(), nil
}

// writeValue reads one JSON value from dec and writes its compact form to out,
// recursing into objects and arrays in document order.
func writeValue(dec *json.Decoder, out *bytes.Buffer) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	return writeToken(dec, out, tok)
}

func writeToken(dec *json.Decoder, out *bytes.Buffer, tok json.Token) error {
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			out.WriteByte('{')
			first := true
			for dec.More() {
				if !first {
					out.WriteByte(',')
				}
				first = false
				keyTok, err := dec.Token()
				if err != nil {
					return err
				}
				key, ok := keyTok.(string)
				if !ok {
					return errors.New("market: object key is not a string")
				}
				writeJSONString(out, key)
				out.WriteByte(':')
				if err := writeValue(dec, out); err != nil {
					return err
				}
			}
			if _, err := dec.Token(); err != nil { // consume closing '}'
				return err
			}
			out.WriteByte('}')
		case '[':
			out.WriteByte('[')
			first := true
			for dec.More() {
				if !first {
					out.WriteByte(',')
				}
				first = false
				if err := writeValue(dec, out); err != nil {
					return err
				}
			}
			if _, err := dec.Token(); err != nil { // consume closing ']'
				return err
			}
			out.WriteByte(']')
		default:
			return errors.New("market: unexpected delimiter")
		}
	case string:
		writeJSONString(out, t)
	case json.Number:
		out.WriteString(t.String())
	case bool:
		if t {
			out.WriteString("true")
		} else {
			out.WriteString("false")
		}
	case nil:
		out.WriteString("null")
	default:
		return errors.New("market: unexpected token type")
	}
	return nil
}

// writeJSONString writes s as a JSON string with the same escaping as
// encoding/json with SetEscapeHTML(false): no HTML, slash or unicode escaping.
func writeJSONString(out *bytes.Buffer, s string) {
	var sb bytes.Buffer
	enc := json.NewEncoder(&sb)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(s)
	b := sb.Bytes()
	out.Write(b[:len(b)-1]) // strip the trailing newline added by Encode
}

// parseRSAPublicKey parses a PEM-encoded PKIX RSA public key.
func parseRSAPublicKey(pemStr string) (*rsa.PublicKey, error) {
	block, _ := pem.Decode([]byte(pemStr))
	if block == nil {
		return nil, errors.New("market: no PEM block")
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	rsaPub, ok := pub.(*rsa.PublicKey)
	if !ok {
		return nil, errors.New("market: not an RSA public key")
	}
	return rsaPub, nil
}

// stringOr returns v when it is a string, otherwise def.
func stringOr(v any, def string) string {
	if s, ok := v.(string); ok {
		return s
	}
	return def
}
