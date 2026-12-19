package update

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"
)

// Trust-root bootstrap (协议 §6.1–§6.4, issue #1731).
//
// The trust-root resource is distributed with the release, read-only, and can
// NOT be replaced by config, update.check_url, a remote response or a
// manifest-supplied key. Bootstrap only trusts the pinned root fingerprints
// compiled into the release (v11
// TrustRootLoader::PINNED_ROOT_FINGERPRINTS). With no official keys shipped the
// pin set is empty and the site gets update_trust_unavailable — it never falls
// back to unverified.
const (
	trustEnvelopeSchema = "cmsai.update.trust-envelope/1"
	trustDocumentSchema = "cmsai.update.trust-root/1"
	trustEnvelopeMax    = 65536
	trustDocumentMax    = 16384
)

var (
	keyIDRe    = regexp.MustCompile(`\A[0-9a-f]{64}\z`)
	officialRe = regexp.MustCompile(`\A[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?\z`)
)

// TrustRootLoader loads and verifies the bootstrapped trust root.
type TrustRootLoader struct {
	// source returns the raw trust-envelope bytes (the distributed resource).
	source func() ([]byte, error)
	// pinned holds the pinned root key fingerprints (key_id, lowercase hex).
	pinned []string
}

// NewTrustRootLoader returns a loader over the given envelope source and pinned
// root fingerprints. Production wires source to the bundled resource and pinned
// to the release's compiled fingerprints; tests inject a synthetic envelope and
// the synthetic root key_id.
func NewTrustRootLoader(source func() ([]byte, error), pinned []string) *TrustRootLoader {
	return &TrustRootLoader{source: source, pinned: pinned}
}

// Load reads, decodes and verifies the trust envelope, returning the verified
// TrustRoot. seenIssuedAt (nullable) is the highest trust root issued_at the
// site has already recorded; an older root is a replay (TRUST_REPLAYED).
func (l *TrustRootLoader) Load(_ context.Context, now time.Time, seenIssuedAt *time.Time) (TrustRoot, error) {
	if l.source == nil {
		return TrustRoot{}, verr(CodeTrustUnavailable, "trust root source not wired")
	}
	raw, err := l.source()
	if err != nil {
		return TrustRoot{}, verr(CodeTrustUnavailable, "trust root unreadable")
	}
	if len(raw) == 0 || len(raw) > trustEnvelopeMax {
		return TrustRoot{}, verr(CodeTrustInvalid, "envelope size")
	}

	env, err := decodeObject(raw)
	if err != nil {
		return TrustRoot{}, verr(CodeTrustInvalid, "envelope json")
	}
	if err := assertExactKeys(env, []string{"schema", "enabled", "document", "signatures"}); err != nil {
		return TrustRoot{}, verr(CodeTrustInvalid, "envelope fields")
	}
	if stringVal(env["schema"]) != trustEnvelopeSchema {
		return TrustRoot{}, verr(CodeTrustInvalid, "trust envelope schema")
	}
	if len(l.pinned) == 0 {
		return TrustRoot{}, verr(CodeTrustUnavailable, "no pinned root keys")
	}
	// `enabled` is a required boolean: a non-boolean value (e.g. "yes") is a
	// malformed trust envelope (v11 rejects it with update_trust_invalid, never
	// silently treating it as enabled).
	enabledRaw, hasEnabled := env["enabled"]
	if !hasEnabled {
		return TrustRoot{}, verr(CodeTrustInvalid, "enabled missing")
	}
	enabled, ok := boolVal(enabledRaw)
	if !ok {
		return TrustRoot{}, verr(CodeTrustInvalid, "enabled must be boolean")
	}
	if !enabled {
		return TrustRoot{}, verr(CodeTrustUnavailable, "disabled")
	}

	docEncoded, ok := stringVal(env["document"]), false
	if docEncoded == "" {
		return TrustRoot{}, verr(CodeTrustInvalid, "empty document")
	}
	document, ok := Base64URLDecode(docEncoded)
	if !ok || len(document) == 0 {
		return TrustRoot{}, verr(CodeTrustInvalid, "document base64url")
	}
	if len(document) > trustDocumentMax {
		return TrustRoot{}, verr(CodeTrustInvalid, "document too large")
	}

	doc, err := decodeObject(document)
	if err != nil {
		return TrustRoot{}, verr(CodeTrustInvalid, "document json")
	}
	if err := assertExactKeys(doc, []string{"schema", "issued_at", "keys", "official_hosts"}); err != nil {
		return TrustRoot{}, verr(CodeTrustInvalid, "document fields")
	}
	if stringVal(doc["schema"]) != trustDocumentSchema {
		return TrustRoot{}, verr(CodeTrustInvalid, "trust document schema")
	}
	issuedAt, ok := ParseTimestamp(stringVal(doc["issued_at"]))
	if !ok {
		return TrustRoot{}, verr(CodeTrustInvalid, "issued_at")
	}
	if seenIssuedAt != nil && issuedAt.Before(*seenIssuedAt) {
		return TrustRoot{}, verr(CodeTrustReplayed, "issued_at older than seen")
	}

	keys, err := l.parseKeys(doc["keys"])
	if err != nil {
		return TrustRoot{}, err
	}
	hosts, err := parseOfficialHosts(doc["official_hosts"])
	if err != nil {
		return TrustRoot{}, err
	}

	signaturesRaw, err := rawSlice(env["signatures"])
	if err != nil {
		return TrustRoot{}, verr(CodeTrustInvalid, "signatures")
	}
	if len(signaturesRaw) == 0 {
		return TrustRoot{}, verr(CodeTrustInvalid, "signatures empty")
	}
	if err := l.verifyDocumentSignatures(signaturesRaw, keys, document, now); err != nil {
		return TrustRoot{}, err
	}

	sum := sha256Hex(document)
	return TrustRoot{
		IssuedAt:       issuedAt,
		Keys:           keys,
		OfficialHosts:  hosts,
		DocumentSHA256: sum,
	}, nil
}

// parseKeys parses and validates the trust document's key list.
func (l *TrustRootLoader) parseKeys(raw json.RawMessage) (map[string]*TrustKey, error) {
	entries, err := rawSlice(raw)
	if err != nil || len(entries) == 0 {
		return nil, verr(CodeTrustInvalid, "keys")
	}
	keys := make(map[string]*TrustKey, len(entries))
	for _, entry := range entries {
		obj, err := decodeObject(entry)
		if err != nil {
			return nil, verr(CodeTrustInvalid, "key entry")
		}
		if err := assertExactKeys(obj, []string{"key_id", "alg", "role", "public_key_pem", "not_before", "not_after", "revoked_at"}); err != nil {
			return nil, verr(CodeTrustInvalid, "key fields")
		}
		keyID := stringVal(obj["key_id"])
		role := stringVal(obj["role"])
		pemStr := stringVal(obj["public_key_pem"])
		if !keyIDRe.MatchString(keyID) || stringVal(obj["alg"]) != "RS256" ||
			(role != "root" && role != "manifest") || pemStr == "" {
			return nil, verr(CodeTrustInvalid, "key fields")
		}
		computed, ok := KeyIDFromPublicKeyPEM(pemStr)
		if !ok || computed != keyID {
			return nil, verr(CodeTrustInvalid, "key_id mismatch")
		}
		pub, _ := ParseRSAPublicKeyPEM(pemStr)
		notBefore, ok := ParseTimestamp(stringVal(obj["not_before"]))
		if !ok {
			return nil, verr(CodeTrustInvalid, "key not_before")
		}
		notAfter, ok := ParseTimestamp(stringVal(obj["not_after"]))
		if !ok || !notBefore.Before(notAfter) {
			return nil, verr(CodeTrustInvalid, "key validity")
		}
		var revokedAt *time.Time
		if rawRevoked := obj["revoked_at"]; len(rawRevoked) > 0 && string(rawRevoked) != "null" {
			rt, ok := ParseTimestamp(stringVal(rawRevoked))
			if !ok {
				return nil, verr(CodeTrustInvalid, "revoked_at")
			}
			revokedAt = &rt
		}
		if _, dup := keys[keyID]; dup {
			return nil, verr(CodeTrustInvalid, "duplicate key_id")
		}
		keys[keyID] = &TrustKey{
			KeyID:        keyID,
			Role:         role,
			PublicKeyPEM: pemStr,
			PublicKey:    pub,
			NotBefore:    notBefore,
			NotAfter:     notAfter,
			RevokedAt:    revokedAt,
		}
	}
	hasRoot := false
	for _, k := range keys {
		if k.Role == "root" {
			hasRoot = true
			break
		}
	}
	if !hasRoot {
		return nil, verr(CodeTrustInvalid, "no root key")
	}
	return keys, nil
}

// parseOfficialHosts parses and normalizes the trust document's official_hosts.
func parseOfficialHosts(raw json.RawMessage) ([]string, error) {
	entries, err := rawSlice(raw)
	if err != nil || len(entries) == 0 {
		return nil, verr(CodeTrustInvalid, "official_hosts")
	}
	seen := map[string]bool{}
	var hosts []string
	for _, e := range entries {
		h := stringVal(e)
		if len(h) > 253 || !officialRe.MatchString(h) || strings.Contains(h, "..") {
			return nil, verr(CodeTrustInvalid, "official host")
		}
		normalized := strings.ToLower(h)
		if !seen[normalized] {
			seen[normalized] = true
			hosts = append(hosts, normalized)
		}
	}
	return hosts, nil
}

// verifyDocumentSignatures verifies the trust-envelope signatures over the
// decoded document bytes. At least one signature must be produced by a pinned,
// currently-valid, non-revoked root key.
func (l *TrustRootLoader) verifyDocumentSignatures(signatures []json.RawMessage, keys map[string]*TrustKey, document []byte, now time.Time) error {
	pinnedSet := make(map[string]bool, len(l.pinned))
	for _, p := range l.pinned {
		pinnedSet[p] = true
	}
	pinnedValid := 0
	for _, s := range signatures {
		obj, err := decodeObject(s)
		if err != nil {
			return verr(CodeTrustInvalid, "signature entry")
		}
		if err := assertExactKeys(obj, []string{"key_id", "alg", "signature"}); err != nil {
			return verr(CodeTrustInvalid, "signature fields")
		}
		keyID := stringVal(obj["key_id"])
		if !keyIDRe.MatchString(keyID) || stringVal(obj["alg"]) != "RS256" {
			return verr(CodeTrustInvalid, "signature fields")
		}
		key := keys[keyID]
		if key == nil || key.Role != "root" {
			return verr(CodeTrustInvalid, "signature key not in document")
		}
		sig, ok := Base64URLDecode(stringVal(obj["signature"]))
		if !ok || len(sig) == 0 || !verifyRS256(document, sig, key.PublicKey) {
			return verr(CodeTrustInvalid, "root signature")
		}
		if pinnedSet[keyID] && !key.IsRevokedAt(now) && key.IsValidAt(now) {
			pinnedValid++
		}
	}
	if pinnedValid == 0 {
		return verr(CodeTrustInvalid, "not signed by pinned root")
	}
	return nil
}
