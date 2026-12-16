package meilisync

import "strings"

// Config is the meili + lang config snapshot the naming and sync services need.
// The integrator resolves it from config.meili (enabled / sync_on_save /
// index_uid / index_prefix) and config.lang.default via the Valkey-backed
// ConfigService; tests supply it directly. A zero Config means "disabled".
type Config struct {
	// Enabled mirrors meili.enabled. false → the sync service is a no-op.
	Enabled bool
	// SyncOnSave mirrors meili.sync_on_save. false → visible rows are neither
	// written nor deleted on save; only physically-deleted rows are removed
	// (v11 issue #604).
	SyncOnSave bool
	// IndexUID mirrors meili.index_uid (the v10 direct index-name override).
	// Empty keeps the `{index_prefix}content_{default_lang}` scheme.
	IndexUID string
	// IndexPrefix mirrors meili.index_prefix (multi-site isolation on a shared
	// Meili cluster; empty = no prefix).
	IndexPrefix string
	// DefaultLang mirrors lang.default (the site default interface language,
	// e.g. "zh-Hans").
	DefaultLang string
}

// ConfigProvider supplies the meili config snapshot. It must be cheap and must
// not panic; the sync service additionally wraps everything in a recover so a
// misbehaving provider can never turn a content save into a failure.
type ConfigProvider func() Config

// MeiliIndexNaming computes the content index uid, mirroring v11
// MeiliIndexNaming (MeiliIndexNaming.php:38): `{index_prefix}content_
// {default_lang}` with lowercase cleaning, or the `meili.index_uid` override
// when set (kept as the admin specified it, case preserved).
type MeiliIndexNaming struct {
	config ConfigProvider
}

// NewIndexNaming returns a MeiliIndexNaming backed by config.
func NewIndexNaming(config ConfigProvider) *MeiliIndexNaming {
	return &MeiliIndexNaming{config: config}
}

func (n *MeiliIndexNaming) configOf() Config {
	if n.config == nil {
		return Config{}
	}
	return n.config()
}

// ContentIndexUid returns the content index uid. The override (meili.index_uid)
// wins when non-empty after cleaning; otherwise it builds
// `{index_prefix}_content_{default_lang}` with the prefix and language segment
// lowercased and cleaned to the Meili uid character set [a-z0-9_-]. An empty or
// fully-cleaned language segment falls back to "default".
func (n *MeiliIndexNaming) ContentIndexUid() string {
	cfg := n.configOf()

	if override := sanitizeUID(cfg.IndexUID); override != "" {
		return override
	}

	lang := sanitize(cfg.DefaultLang)
	if lang == "" {
		lang = "default"
	}
	base := "content_" + lang

	if prefix := sanitize(cfg.IndexPrefix); prefix != "" {
		return prefix + "_" + base
	}
	return base
}

// SanitizedPrefix returns the lowercase-cleaned meili.index_prefix, mirroring
// v11 MeiliIndexNaming::sanitizedPrefix — the same cleaning rule the orphan
// index detection uses so both sides agree on the site's index family.
func (n *MeiliIndexNaming) SanitizedPrefix() string {
	return sanitize(n.configOf().IndexPrefix)
}

// sanitizeUID cleans a value for use as an index uid override, preserving case
// (the admin-specified index name is used verbatim, v11 MeiliIndexNaming::
// sanitizeUid): keep only [A-Za-z0-9_-], drop everything else.
func sanitizeUID(value string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'A' && r <= 'Z':
			return r
		case r >= 'a' && r <= 'z':
			return r
		case r >= '0' && r <= '9':
			return r
		case r == '_' || r == '-':
			return r
		default:
			return -1
		}
	}, strings.TrimSpace(value))
}

// sanitize lowercases and then keeps only [a-z0-9_-], mirroring v11
// MeiliIndexNaming::sanitize (defensive: language codes and admin prefixes are
// expected to already be safe, this only drops anything outside the Meili uid
// charset).
func sanitize(value string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'A' && r <= 'Z':
			return r + ('a' - 'A')
		case r >= 'a' && r <= 'z':
			return r
		case r >= '0' && r <= '9':
			return r
		case r == '_' || r == '-':
			return r
		default:
			return -1
		}
	}, strings.TrimSpace(value))
}
