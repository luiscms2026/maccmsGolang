package update

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Manifest-envelope verification and gating (协议 §4/§5/§6.3/§7, issue #1731).
//
// The order is fixed: strict envelope parse → decode `manifest` raw bytes →
// length cap → verify signature → only then parse the manifest JSON → field
// whitelist → channel/freshness/replay/version/runtime/compat/official-source
// gates. Any failure returns a *VerificationError and produces no half-result,
// no task and no state write.

const (
	envelopeSchema  = "cmsai.update.envelope/1"
	manifestSchema  = "cmsai.update.manifest/1"
	envelopeMax     = 131072
	manifestMax     = 65536
	maxArtifactSize = 2 * 1024 * 1024 * 1024 // 2 GiB
	clockSkew       = 300 * time.Second
	minValidity     = 3600 * time.Second
	maxValidity     = 7 * 24 * 3600 * time.Second
)

var (
	versionRe    = regexp.MustCompile(`\A[0-9][0-9A-Za-z._+-]{0,63}\z`)
	comparableRe = regexp.MustCompile(`\A\d+(?:\.\d+)*(?:[-+._][0-9A-Za-z.+_-]*)?\z`)
	sha256Re     = regexp.MustCompile(`\A[0-9a-f]{64}\z`)
	formatRe     = regexp.MustCompile(`\A[a-z0-9.]{1,16}\z`)
)

var manifestFields = []string{
	"schema", "channel", "sequence", "version", "published_at", "expires_at",
	"severity", "patch_kind", "min_supported_version", "runtime", "compat",
	"artifact", "release_url", "notes",
}

// SiteState is the site-side facts the verification gates need (协议
// §5.2–§5.3, §7.3). The caller reads them from shared storage / runtime and
// passes them in; this struct reads no config, no file and no state.
type SiteState struct {
	CurrentVersion  string
	HighestSequence int64 // 0 when unknown (fresh channel): replay check skipped
	SchemaVersion   int64
	PHPVersion      string
	DB              string
	Web             string
}

// Runtime is the manifest runtime section.
type Runtime struct {
	PHP string
	DB  []string
	Web []string
}

// Compat is the manifest compat section.
type Compat struct {
	SchemaVersionMax int64
	MinClient        string // "" = unset
}

// Artifact is the manifest artifact section.
type Artifact struct {
	Kind   string
	URL    string
	SHA256 string
	Size   int64
	Format string
}

// VerifiedManifest is a manifest that passed signature, freshness, replay,
// version, runtime, compatibility and official-source gates (协议 §5). All
// fields come from verified bytes; ManifestSHA256 is the sha256 of the raw
// manifest bytes (audit/executor cross-check). IsUpdate=false means the
// manifest is valid but not newer than the site (协议 V7: no prompt, no error).
type VerifiedManifest struct {
	Channel             string
	Sequence            int64
	Version             string
	PublishedAt         time.Time
	ExpiresAt           time.Time
	Severity            string
	PatchKind           string
	MinSupportedVersion string
	Runtime             Runtime
	Compat              Compat
	Artifact            Artifact
	ReleaseURL          string
	Notes               string
	ManifestSHA256      string
	IsUpdate            bool
}

// ManifestVerifier verifies manifest envelopes against a trust root.
type ManifestVerifier struct {
	root TrustRoot
}

// NewManifestVerifier returns a verifier over the given trust root.
func NewManifestVerifier(root TrustRoot) *ManifestVerifier {
	return &ManifestVerifier{root: root}
}

// Verify verifies an envelope for the requested channel against the site
// state, at time now. It returns the VerifiedManifest or a *VerificationError.
func (v *ManifestVerifier) Verify(envelopeBytes []byte, channel string, site SiteState, now time.Time) (*VerifiedManifest, error) {
	if channel != "stable" && channel != "security" {
		return nil, verr(CodeManifestInvalid, "channel argument")
	}
	if len(envelopeBytes) == 0 || len(envelopeBytes) > envelopeMax {
		return nil, verr(CodeEnvelopeInvalid, "size")
	}

	env, err := decodeObject(envelopeBytes)
	if err != nil {
		return nil, verr(CodeEnvelopeInvalid, "json")
	}
	if sv := stringVal(env["schema"]); sv != envelopeSchema {
		if sv != "" {
			return nil, verr(CodeSchemaUnsupported, "envelope schema")
		}
		return nil, verr(CodeEnvelopeInvalid, "envelope schema")
	}
	if err := assertExactKeys(env, []string{"schema", "key_id", "alg", "manifest", "signature"}); err != nil {
		return nil, verr(CodeEnvelopeInvalid, "envelope fields")
	}

	keyID := stringVal(env["key_id"])
	if !keyIDRe.MatchString(keyID) || stringVal(env["alg"]) != "RS256" {
		return nil, verr(CodeEnvelopeInvalid, "key_id/alg")
	}
	manifestEnc := stringVal(env["manifest"])
	signatureEnc := stringVal(env["signature"])
	manifestBytes, ok := Base64URLDecode(manifestEnc)
	if !ok || len(manifestBytes) == 0 {
		return nil, verr(CodeEnvelopeInvalid, "base64url manifest")
	}
	signature, ok := Base64URLDecode(signatureEnc)
	if !ok || len(signature) == 0 {
		return nil, verr(CodeEnvelopeInvalid, "base64url signature")
	}
	if len(manifestBytes) > manifestMax {
		return nil, verr(CodeManifestTooLarge, "manifest")
	}

	if err := v.assertSignature(keyID, manifestBytes, signature, now); err != nil {
		return nil, err
	}

	mobj, err := decodeObject(manifestBytes)
	if err != nil {
		return nil, verr(CodeManifestInvalid, "json")
	}
	if err := assertExactKeys(mobj, manifestFields); err != nil {
		return nil, verr(CodeManifestInvalid, "unknown field")
	}

	parsed, err := v.parseManifest(mobj)
	if err != nil {
		return nil, err
	}
	if parsed.channel != channel {
		return nil, verr(CodeChannelMismatch, parsed.channel)
	}

	if err := assertFreshness(parsed.publishedAt, parsed.expiresAt, now); err != nil {
		return nil, err
	}
	if site.HighestSequence > 0 && parsed.sequence <= site.HighestSequence {
		return nil, verr(CodeManifestReplayed, "sequence")
	}

	isUpdate := isNewerVersion(parsed.version, site.CurrentVersion)
	if isUpdate {
		if err := assertVersionSupported(parsed.minSupportedVersion, site.CurrentVersion); err != nil {
			return nil, err
		}
		if err := assertRuntimeCompatible(parsed.runtime, site); err != nil {
			return nil, err
		}
		if err := assertCompatibility(parsed.compat, site); err != nil {
			return nil, err
		}
	}

	if err := assertOfficialArtifact(parsed.artifact, v.root); err != nil {
		return nil, err
	}

	return &VerifiedManifest{
		Channel:             parsed.channel,
		Sequence:            parsed.sequence,
		Version:             parsed.version,
		PublishedAt:         parsed.publishedAt,
		ExpiresAt:           parsed.expiresAt,
		Severity:            parsed.severity,
		PatchKind:           parsed.patchKind,
		MinSupportedVersion: parsed.minSupportedVersion,
		Runtime:             parsed.runtime,
		Compat:              parsed.compat,
		Artifact:            parsed.artifact,
		ReleaseURL:          parsed.releaseURL,
		Notes:               parsed.notes,
		ManifestSHA256:      sha256Hex(manifestBytes),
		IsUpdate:            isUpdate,
	}, nil
}

func (v *ManifestVerifier) assertSignature(keyID string, manifestBytes, signature []byte, now time.Time) error {
	key := v.root.Key(keyID)
	if key == nil || key.Role != "manifest" {
		return verr(CodeSignatureUnknownKey, keyID)
	}
	if key.IsRevokedAt(now) {
		return verr(CodeSignatureRevoked, keyID)
	}
	if !key.IsValidAt(now) {
		return verr(CodeSignatureExpired, keyID)
	}
	if !verifyRS256(manifestBytes, signature, key.PublicKey) {
		return verr(CodeSignatureInvalid, keyID)
	}
	return nil
}

// parsedManifest is the validated intermediate before gates.
type parsedManifest struct {
	channel             string
	sequence            int64
	version             string
	publishedAt         time.Time
	expiresAt           time.Time
	severity            string
	patchKind           string
	minSupportedVersion string
	runtime             Runtime
	compat              Compat
	artifact            Artifact
	releaseURL          string
	notes               string
}

func (v *ManifestVerifier) parseManifest(m map[string]json.RawMessage) (*parsedManifest, error) {
	if sv := stringVal(m["schema"]); sv != manifestSchema {
		if sv != "" {
			return nil, verr(CodeSchemaUnsupported, "manifest schema")
		}
		return nil, verr(CodeManifestInvalid, "manifest schema")
	}

	channel := stringVal(m["channel"])
	version := stringVal(m["version"])
	publishedAt, okPub := ParseTimestamp(stringVal(m["published_at"]))
	expiresAt, okExp := ParseTimestamp(stringVal(m["expires_at"]))
	severity := stringVal(m["severity"])
	patchKind := stringVal(m["patch_kind"])
	minSupported := stringVal(m["min_supported_version"])
	sequence, okSeq := intVal(m["sequence"])
	if (channel != "stable" && channel != "security") ||
		!versionRe.MatchString(version) ||
		!okPub || !okExp ||
		(severity != "security" && severity != "normal") ||
		(patchKind != "security" && patchKind != "feature" && patchKind != "fix") ||
		!versionRe.MatchString(minSupported) ||
		!okSeq || sequence < 1 {
		return nil, verr(CodeManifestInvalid, "scalar fields")
	}

	releaseURL := stringVal(m["release_url"])
	if len(releaseURL) > 2048 || !isDisplayableURL(releaseURL) {
		return nil, verr(CodeManifestInvalid, "release_url")
	}
	// notes must be a JSON string or null; any other type (number, object,
	// array) is a malformed manifest (v11 update_manifest_invalid).
	notes := ""
	if notesRaw, hasNotes := m["notes"]; hasNotes && string(notesRaw) != "null" {
		var noteStr string
		if err := json.Unmarshal(notesRaw, &noteStr); err != nil {
			return nil, verr(CodeManifestInvalid, "notes")
		}
		if len(noteStr) > 4000 {
			return nil, verr(CodeManifestInvalid, "notes")
		}
		notes = noteStr
	}

	runtime, err := parseRuntime(m["runtime"])
	if err != nil {
		return nil, err
	}
	compat, err := parseCompat(m["compat"])
	if err != nil {
		return nil, err
	}
	artifact, err := parseArtifact(m["artifact"])
	if err != nil {
		return nil, err
	}

	return &parsedManifest{
		channel:             channel,
		sequence:            sequence,
		version:             version,
		publishedAt:         publishedAt,
		expiresAt:           expiresAt,
		severity:            severity,
		patchKind:           patchKind,
		minSupportedVersion: minSupported,
		runtime:             runtime,
		compat:              compat,
		artifact:            artifact,
		releaseURL:          releaseURL,
		notes:               notes,
	}, nil
}

func parseRuntime(raw json.RawMessage) (Runtime, error) {
	obj, err := decodeObject(raw)
	if err != nil {
		return Runtime{}, verr(CodeManifestInvalid, "runtime")
	}
	if err := assertExactKeys(obj, []string{"php", "db", "web"}); err != nil {
		return Runtime{}, verr(CodeManifestInvalid, "runtime")
	}
	php := stringVal(obj["php"])
	db, okDB := stringList(obj["db"])
	web, okWeb := stringList(obj["web"])
	if strings.TrimSpace(php) == "" || !okDB || !okWeb || !validPHPConstraint(php) {
		return Runtime{}, verr(CodeManifestInvalid, "runtime fields")
	}
	return Runtime{PHP: php, DB: db, Web: web}, nil
}

// validPHPConstraint reports whether constraint is a well-formed space-separated
// PHP version constraint (v11 phpSatisfies input). An illegal constraint is a
// malformed manifest (update_manifest_invalid), distinct from a legal constraint
// the runtime fails to satisfy (update_runtime_incompatible).
func validPHPConstraint(constraint string) bool {
	tokens := strings.Fields(constraint)
	if len(tokens) == 0 {
		return false
	}
	for _, t := range tokens {
		if _, _, ok := splitPHPConstraint(t); !ok {
			return false
		}
	}
	return true
}

func parseCompat(raw json.RawMessage) (Compat, error) {
	obj, err := decodeObject(raw)
	if err != nil {
		return Compat{}, verr(CodeManifestInvalid, "compat")
	}
	if err := assertExactKeys(obj, []string{"schema_version_max", "min_client"}); err != nil {
		return Compat{}, verr(CodeManifestInvalid, "compat")
	}
	maxv, ok := intVal(obj["schema_version_max"])
	if !ok || maxv < 1 {
		return Compat{}, verr(CodeManifestInvalid, "schema_version_max")
	}
	var minClient string
	if len(obj["min_client"]) > 0 && string(obj["min_client"]) != "null" {
		minClient = stringVal(obj["min_client"])
		if !versionRe.MatchString(minClient) {
			return Compat{}, verr(CodeManifestInvalid, "min_client")
		}
	}
	return Compat{SchemaVersionMax: maxv, MinClient: minClient}, nil
}

func parseArtifact(raw json.RawMessage) (Artifact, error) {
	obj, err := decodeObject(raw)
	if err != nil {
		return Artifact{}, verr(CodeManifestInvalid, "artifact")
	}
	if err := assertExactKeys(obj, []string{"kind", "url", "sha256", "size", "format"}); err != nil {
		return Artifact{}, verr(CodeManifestInvalid, "artifact")
	}
	kind := stringVal(obj["kind"])
	url := stringVal(obj["url"])
	sha := stringVal(obj["sha256"])
	size, ok := intVal(obj["size"])
	format := stringVal(obj["format"])
	if kind != "release-bundle" ||
		url == "" ||
		!sha256Re.MatchString(sha) ||
		!ok || size < 1 || size > maxArtifactSize ||
		!formatRe.MatchString(format) {
		return Artifact{}, verr(CodeManifestInvalid, "artifact fields")
	}
	return Artifact{Kind: kind, URL: url, SHA256: sha, Size: size, Format: format}, nil
}

func assertOfficialArtifact(a Artifact, root TrustRoot) error {
	if !isOfficialArtifactURL(a.URL, root) {
		return verr(CodeSourceNotOfficial, "artifact url")
	}
	return nil
}

func isOfficialArtifactURL(url string, root TrustRoot) bool {
	scheme, host, port, ok := splitURL(url)
	if !ok || scheme != "https" || host == "" {
		return false
	}
	if strings.Contains(url, "@") {
		return false // userinfo present
	}
	return root.AllowsHost(host, port)
}

func assertFreshness(publishedAt, expiresAt, now time.Time) error {
	validity := expiresAt.Sub(publishedAt)
	if validity < minValidity || validity > maxValidity {
		return verr(CodeManifestInvalid, "validity window")
	}
	if now.After(expiresAt) {
		return verr(CodeManifestExpired, "expired")
	}
	if publishedAt.Sub(now) > clockSkew {
		return verr(CodeManifestNotYetValid, "not yet valid")
	}
	return nil
}

func assertVersionSupported(minSupported, current string) error {
	if !comparableRe.MatchString(current) || !comparableRe.MatchString(minSupported) {
		return nil
	}
	if compareVersion(current, minSupported) < 0 {
		return verr(CodeVersionNotSupported, "min_supported_version")
	}
	return nil
}

func assertRuntimeCompatible(r Runtime, site SiteState) error {
	if !phpSatisfies(site.PHPVersion, r.PHP) ||
		!containsStr(r.DB, site.DB) ||
		!containsStr(r.Web, site.Web) {
		return verr(CodeRuntimeIncompatible, "runtime")
	}
	return nil
}

func assertCompatibility(c Compat, site SiteState) error {
	if site.SchemaVersion > c.SchemaVersionMax {
		return verr(CodeCompatConflict, "schema_version_max")
	}
	if c.MinClient != "" &&
		comparableRe.MatchString(c.MinClient) &&
		comparableRe.MatchString(site.CurrentVersion) &&
		compareVersion(site.CurrentVersion, c.MinClient) < 0 {
		return verr(CodeCompatConflict, "min_client")
	}
	return nil
}

func isNewerVersion(manifestVersion, current string) bool {
	if !comparableRe.MatchString(manifestVersion) || !comparableRe.MatchString(current) {
		return true
	}
	return compareVersion(manifestVersion, current) > 0
}

func isDisplayableURL(url string) bool {
	scheme, host, _, ok := splitURL(url)
	return ok && (scheme == "http" || scheme == "https") && host != ""
}

// splitURL parses a URL into scheme/host/port, rejecting anything with userinfo
// or an unparseable form. It is stricter than net/url on purpose: the protocol
// only accepts plain https URLs without credentials.
func splitURL(raw string) (scheme, host string, port *int, ok bool) {
	if raw == "" || strings.ContainsAny(raw, " \t\n\r") || strings.Contains(raw, "@") {
		return "", "", nil, false
	}
	schemeEnd := strings.Index(raw, "://")
	if schemeEnd <= 0 {
		return "", "", nil, false
	}
	scheme = strings.ToLower(raw[:schemeEnd])
	rest := raw[schemeEnd+3:]
	pathStart := strings.IndexAny(rest, "/?#")
	authority := rest
	if pathStart >= 0 {
		authority = rest[:pathStart]
	}
	if authority == "" {
		return "", "", nil, false
	}
	host = authority
	if i := strings.LastIndex(authority, ":"); i > 0 && !strings.Contains(authority[i+1:], "]") {
		p, err := strconv.Atoi(authority[i+1:])
		if err == nil {
			host = authority[:i]
			port = &p
		}
	}
	host = strings.ToLower(host)
	if host == "" {
		return "", "", nil, false
	}
	return scheme, host, port, true
}

func stringList(raw json.RawMessage) ([]string, bool) {
	entries, err := rawSlice(raw)
	if err != nil || len(entries) == 0 {
		return nil, false
	}
	var out []string
	seen := map[string]bool{}
	for _, e := range entries {
		s := stringVal(e)
		if s == "" || len(s) > 64 {
			return nil, false
		}
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out, true
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// phpSatisfies evaluates a space-separated PHP version constraint against
// version (v11 phpSatisfies).
func phpSatisfies(version, constraint string) bool {
	tokens := strings.Fields(constraint)
	if len(tokens) == 0 {
		return false
	}
	for _, t := range tokens {
		op, target, ok := splitPHPConstraint(t)
		if !ok {
			return false
		}
		if op == "=" {
			op = "=="
		}
		cmp := compareVersion(version, target)
		switch op {
		case ">=":
			if cmp < 0 {
				return false
			}
		case "<=":
			if cmp > 0 {
				return false
			}
		case ">":
			if cmp <= 0 {
				return false
			}
		case "<":
			if cmp >= 0 {
				return false
			}
		case "==":
			if cmp != 0 {
				return false
			}
		default:
			return false
		}
	}
	return true
}

var phpConstraintRe = regexp.MustCompile(`\A(>=|<=|>|<|==|=)(\d+(?:\.\d+){0,3})\z`)

func splitPHPConstraint(t string) (op, target string, ok bool) {
	m := phpConstraintRe.FindStringSubmatch(t)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}
