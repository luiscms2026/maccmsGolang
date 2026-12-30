// This file mirrors app/common/service/UrlRuleService.php: the 12 page-kind
// template order, the 9 id_mode degradation and the alias reverse resolution.
package urlrule

import (
	"context"
	"errors"
	"strconv"
	"strings"
)

// Kind is one of the 12 url_rule page kinds (UrlRuleService::TYPES).
type Kind string

const (
	KindVod          Kind = "vod"
	KindArt          Kind = "art"
	KindManga        Kind = "manga"
	KindActor        Kind = "actor"
	KindRole         Kind = "role"
	KindTopic        Kind = "topic"
	KindWebsite      Kind = "website"
	KindLive         Kind = "live"
	KindType         Kind = "type"
	KindPlay         Kind = "play"
	KindDown         Kind = "down"
	KindMangaChapter Kind = "manga_chapter"
)

// Kinds is the parse dispatch order — UrlRuleService::TYPES in declaration
// order. On the (config-validator-excluded) chance that a path matches several
// templates, the first kind wins.
var Kinds = []Kind{
	KindVod, KindArt, KindManga, KindActor, KindRole, KindTopic,
	KindWebsite, KindLive, KindType, KindPlay, KindDown, KindMangaChapter,
}

// IDModeKinds is UrlRuleService::ID_MODE_TYPES — the nine kinds that carry an
// independent `<type>_id_mode` config key. play/down reuse vod_id_mode and
// manga_chapter reuses manga_id_mode (they alias a video/manga, not a row of
// their own).
var IDModeKinds = []Kind{
	KindVod, KindArt, KindManga, KindActor, KindRole, KindTopic,
	KindWebsite, KindLive, KindType,
}

// idModeKindsSet is the membership set behind IDModeKinds.
var idModeKindsSet = func() map[Kind]bool {
	m := make(map[Kind]bool, len(IDModeKinds))
	for _, k := range IDModeKinds {
		m[k] = true
	}
	return m
}()

// Params is the placeholder→value map shared by Build (input) and Parse
// (output). Integer placeholders carry int64, alias placeholders carry string,
// mirroring v11's array<string, int|string>.
type Params map[string]any

// Resolved is one Parse result: the matched page kind and its placeholder map.
type Resolved struct {
	Kind   Kind
	Params Params
}

var (
	// ErrMiss reports that a path matched no url_rule template. The caller
	// (SSR router) treats this as "not my route" and continues down its own
	// fallback chain or answers 404 — Parse never auto-resolves a controller.
	ErrMiss = errors.New("urlrule: path does not match any template")

	// ErrUnknownKind reports a kind outside the 12-page-kind whitelist.
	ErrUnknownKind = errors.New("urlrule: unknown page kind")

	// ErrUnknownIDModeKind reports an id_mode type outside the 9-key set.
	ErrUnknownIDModeKind = errors.New("urlrule: unknown id_mode kind")

	// ErrNotFound is the AliasStore "no matching row" sentinel (v11's null
	// Db::value() result). It is not a miss at the URL level; it flows through
	// the id_mode=1 degradation.
	ErrNotFound = errors.New("urlrule: content alias not found")

	// ErrNoStore reports an id_mode=1 operation that needs the AliasStore but
	// was constructed without one.
	ErrNoStore = errors.New("urlrule: id_mode=1 requires an alias store")
)

// Config is the url_rule scope: the 12 page-kind templates, the 9 id_mode
// values, the shared IdCodec key/length and the global url_html_suffix used to
// tolerate a trailing ".html" on inbound paths. It is supplied by the
// integrator (the config service), keeping this package free of a config-store
// dependency.
type Config struct {
	Templates map[Kind]string
	IDModes   map[Kind]int
	EncodeKey string
	EncodeLen int
	// Suffix is the global url_html_suffix (factory default "html"). A
	// trailing "."+Suffix on an inbound path is tolerated during Parse. Empty
	// disables the tolerance.
	Suffix string
}

// DefaultConfig returns the v11 url_rule factory defaults
// (ConfigService::SCOPES['url_rule']): the 12 templates, id_mode=0 for all
// nine kinds, encode_key 'abcdefg', encode_len 6, suffix 'html'.
func DefaultConfig() Config {
	return Config{
		Templates: map[Kind]string{
			KindVod:          "/vod/{id}.html",
			KindArt:          "/art/{id}.html",
			KindManga:        "/manga/{id}.html",
			KindActor:        "/actor/{id}.html",
			KindRole:         "/role/{id}.html",
			KindTopic:        "/topic/{id}.html",
			KindWebsite:      "/website/{id}.html",
			KindLive:         "/live/{id}.html",
			KindType:         "/type/{en}.html",
			KindPlay:         "/play/{id}/{sid}/{nid}.html",
			KindDown:         "/down/{id}/{sid}/{nid}.html",
			KindMangaChapter: "/manga/{id}/{sid}/{nid}.html",
		},
		IDModes: map[Kind]int{
			KindVod: 0, KindArt: 0, KindManga: 0, KindActor: 0, KindRole: 0,
			KindTopic: 0, KindWebsite: 0, KindLive: 0, KindType: 0,
		},
		EncodeKey: "abcdefg",
		EncodeLen: 6,
		Suffix:    "html",
	}
}

// AliasStore is the persistence boundary for the two id_mode=1 degradations
// that must read a content table. id_mode=0 and id_mode=2 never call it; a nil
// store is fine for those modes. All three methods return ErrNotFound when the
// requested row is absent (v11's null `value()` result).
type AliasStore interface {
	// EnByID returns the bare en column of the row with the given id (v11
	// `where('id',$id)->value('en')`, no visibility filter — used by the
	// issue #534 {en} presentation).
	EnByID(ctx context.Context, kind Kind, id int64) (string, error)
	// IDByEn returns the minimum id among rows whose en equals the alias (v11
	// `where('en',$alias)->order('id','asc')->value('id')`, no visibility
	// filter — used by reverseAlias).
	IDByEn(ctx context.Context, kind Kind, en string) (int64, error)
	// VisibleEnByID returns the en column of a status=1 type row with the
	// given id (v11 decodeTypeAliasToRealEn). Only KindType uses it.
	VisibleEnByID(ctx context.Context, kind Kind, id int64) (string, error)
}

// Service generates and reverses url_rule paths for one config snapshot.
type Service struct {
	cfg   Config
	store AliasStore
}

// New returns a Service over the given config and alias store. store may be
// nil when every id_mode is 0/2.
func New(cfg Config, store AliasStore) *Service {
	return &Service{cfg: cfg, store: store}
}

// Build renders the path for a single known kind, mirroring
// UrlRuleService::build(). Unknown kinds return ErrUnknownKind. When the
// template carries {en} but the caller only supplied an integer id (issue
// #534), the {en} value is derived through the kind's id_mode degradation.
func (s *Service) Build(ctx context.Context, kind Kind, params Params) (string, error) {
	tpl, ok := s.cfg.Templates[kind]
	if !ok {
		return "", ErrUnknownKind
	}

	// issue #534: a theme's url_vod(item.id) passes only an id while the
	// template wants {en}; present the alias according to id_mode instead of
	// failing on a missing param. Only an integer id triggers this.
	if kind != KindType && strings.Contains(tpl, "{en}") {
		if _, hasEn := params["en"]; !hasEn {
			if id, isID := asInt64(params["id"]); isID {
				en, err := s.presentedAlias(ctx, kind, id)
				if err != nil {
					return "", err
				}
				params = withParam(params, "en", en)
			}
		}
	}

	return buildTemplate(tpl, params)
}

// Parse reverses a path into a kind + params pair by trying the 12 templates in
// Kinds order (UrlRuleService::parseAny). A path that matches no template, or
// whose {en}/{type_en} alias cannot be resolved back, returns ErrMiss — never a
// guessed controller dispatch.
func (s *Service) Parse(ctx context.Context, path string) (Resolved, error) {
	candidates := suffixCandidates(path, s.cfg.Suffix)

	for _, kind := range Kinds {
		tpl, ok := s.cfg.Templates[kind]
		if !ok {
			continue
		}
		for _, candidate := range candidates {
			params, matched := parseTemplate(tpl, candidate)
			if !matched {
				continue
			}
			resolved, ok := s.resolveMatch(ctx, kind, params)
			if !ok {
				return Resolved{}, ErrMiss
			}
			return Resolved{Kind: kind, Params: resolved}, nil
		}
	}
	return Resolved{}, ErrMiss
}

// resolveMatch applies the id_mode reverse resolution to a template match,
// mirroring UrlRuleService::parseAny()'s split between detail and type kinds.
func (service *Service) ParsePrevious(ctx context.Context, kind Kind, pattern, path string) (Resolved, bool) {
	if _, ok := service.cfg.Templates[kind]; !ok || !IsValidTemplate(pattern) {
		return Resolved{}, false
	}
	params, ok := parseTemplate(pattern, path)
	if !ok {
		return Resolved{}, false
	}
	params, ok = service.resolveMatch(ctx, kind, params)
	return Resolved{Kind: kind, Params: params}, ok
}

func (s *Service) resolveMatch(ctx context.Context, kind Kind, params Params) (Params, bool) {
	if kind == KindType {
		return s.resolveTypeMatch(ctx, params)
	}
	return s.resolveDetailMatch(ctx, kind, params)
}

// resolveDetailMatch mirrors UrlRuleService::resolveDetailMatch(): a {id}
// placeholder (or a kind with no id/en) is returned as-is; an {en} placeholder
// is reduced to an id through reverseAlias.
func (s *Service) resolveDetailMatch(ctx context.Context, kind Kind, params Params) (Params, bool) {
	if _, hasID := params["id"]; hasID {
		return params, true
	}
	rawEn, hasEn := params["en"].(string)
	if !hasEn {
		// play/down/manga_chapter templates legitimately carry sid/nid and
		// neither id nor en — return as-is.
		return params, true
	}
	if !idModeKindsSet[kind] {
		// Defensive: only reachable if an operator rewrote a play/down/
		// manga_chapter template to use {en}, which v11 refuses to resolve.
		return nil, false
	}

	id, ok := s.reverseAlias(ctx, kind, rawEn)
	if !ok {
		return nil, false
	}
	delete(params, "en")
	params["id"] = id
	return params, true
}

// resolveTypeMatch mirrors UrlRuleService::resolveTypeMatch(): the type kind
// must resolve {en} down to the real type slug (decodeTypeAliasToRealEn).
func (s *Service) resolveTypeMatch(ctx context.Context, params Params) (Params, bool) {
	rawEn, ok := params["en"].(string)
	if !ok {
		return nil, false
	}
	en, ok := s.decodeTypeAliasToRealEn(ctx, rawEn)
	if !ok {
		return nil, false
	}
	params["en"] = en
	return params, true
}

// decodeTypeAliasToRealEn mirrors UrlRuleService::decodeTypeAliasToRealEn():
// type_id_mode=1 keeps the raw slug; 0/2 reduce the numeric/encoded value to a
// type id and read back the real, visible (status=1) en.
func (s *Service) decodeTypeAliasToRealEn(ctx context.Context, rawEn string) (string, bool) {
	if s.cfg.IDModes[KindType] == 1 {
		return rawEn, true
	}

	var id int64
	if s.cfg.IDModes[KindType] == 2 {
		v, ok := DecodeID(rawEn, s.cfg.EncodeKey, s.cfg.EncodeLen)
		if !ok {
			return "", false
		}
		id = v
	} else {
		v, ok := canonicalIntOrNull(rawEn)
		if !ok {
			return "", false
		}
		id = v
	}

	en, err := s.visibleEnByID(ctx, KindType, id)
	if err != nil || en == "" {
		return "", false
	}
	return en, true
}

// ResolveAlias mirrors UrlRuleService::resolveAlias(): it computes the {en}/
// {type_en} value for a content id under the idModeKind's `<type>_id_mode`.
//   - mode 0 → the numeric id as a string;
//   - mode 1 → rawAlias when it is a valid alias, otherwise the numeric id;
//   - mode 2 → IdCodec::encode.
//
// rawAlias is the row's en column (empty when unknown). This method is pure —
// it does not touch the store.
func (s *Service) ResolveAlias(idModeKind Kind, id int64, rawAlias string) (string, error) {
	if !idModeKindsSet[idModeKind] {
		return "", ErrUnknownIDModeKind
	}
	return s.aliasValue(idModeKind, id, rawAlias)
}

// aliasValue is ResolveAlias without the membership check.
func (s *Service) aliasValue(idModeKind Kind, id int64, rawAlias string) (string, error) {
	switch s.cfg.IDModes[idModeKind] {
	case 1:
		if rawAlias != "" && IsValidAlias(rawAlias) {
			return rawAlias, nil
		}
		return strconv.FormatInt(id, 10), nil
	case 2:
		return EncodeID(id, s.cfg.EncodeKey, s.cfg.EncodeLen)
	default:
		return strconv.FormatInt(id, 10), nil
	}
}

// presentedAlias mirrors UrlRuleService::presentedAlias(): it derives the {en}
// value for an integer id under the kind's effective id_mode. play/down reuse
// vod_id_mode and manga_chapter reuses manga_id_mode.
func (s *Service) presentedAlias(ctx context.Context, kind Kind, id int64) (string, error) {
	aliasKind := kind
	switch kind {
	case KindPlay, KindDown:
		aliasKind = KindVod
	case KindMangaChapter:
		aliasKind = KindManga
	}
	if !idModeKindsSet[aliasKind] {
		return strconv.FormatInt(id, 10), nil
	}

	rawAlias := ""
	if s.cfg.IDModes[aliasKind] == 1 {
		en, err := s.enByID(ctx, aliasKind, id)
		if err != nil {
			// v11 presentedAlias() reads Db::value('en') and passes null to
			// resolveAlias(), which degrades a missing/empty alias back to the
			// numeric id. Only a genuine store error propagates.
			if !errors.Is(err, ErrNotFound) {
				return "", err
			}
		} else {
			rawAlias = en
		}
	}
	return s.aliasValue(aliasKind, id, rawAlias)
}

// reverseAlias mirrors UrlRuleService::reverseAlias(): the {en} value of a
// detail kind is reduced back to the numeric id under `<type>_id_mode`.
//   - mode 0 → canonical integer;
//   - mode 1 → the minimum id whose en equals the alias (store);
//   - mode 2 → IdCodec::decode.
func (s *Service) reverseAlias(ctx context.Context, kind Kind, alias string) (int64, bool) {
	switch s.cfg.IDModes[kind] {
	case 2:
		return DecodeID(alias, s.cfg.EncodeKey, s.cfg.EncodeLen)
	case 1:
		id, err := s.idByEn(ctx, kind, alias)
		if err != nil {
			return 0, false
		}
		return id, true
	default:
		return canonicalIntOrNull(alias)
	}
}

// canonicalIntOrNull mirrors UrlRuleService::canonicalIntOrNull(): all digits,
// no leading zero (a single "0" is allowed), with no further range clamp —
// used for the id_mode=0 {en} reverse path where the lower bound relaxes to 0.
func canonicalIntOrNull(raw string) (int64, bool) {
	if raw == "" || !allDigits(raw) {
		return 0, false
	}
	if len(raw) > 1 && raw[0] == '0' {
		return 0, false
	}
	v, err := strconv.ParseInt(raw, 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func (s *Service) enByID(ctx context.Context, kind Kind, id int64) (string, error) {
	if s.store == nil {
		return "", ErrNoStore
	}
	return s.store.EnByID(ctx, kind, id)
}

func (s *Service) idByEn(ctx context.Context, kind Kind, en string) (int64, error) {
	if s.store == nil {
		return 0, ErrNoStore
	}
	return s.store.IDByEn(ctx, kind, en)
}

func (s *Service) visibleEnByID(ctx context.Context, kind Kind, id int64) (string, error) {
	if s.store == nil {
		return "", ErrNoStore
	}
	return s.store.VisibleEnByID(ctx, kind, id)
}

// suffixCandidates returns the inbound path plus its url_html_suffix-toggled
// form, so a path is recognized with or without the trailing ".html" (v11's
// url_html_suffix behaviour, which the fresh SSR router reproduces here).
func suffixCandidates(path, suffix string) []string {
	if suffix == "" {
		return []string{path}
	}
	s := "." + suffix
	if strings.HasSuffix(path, s) {
		return []string{path, strings.TrimSuffix(path, s)}
	}
	return []string{path, path + s}
}

func withParam(params Params, key string, value any) Params {
	out := make(Params, len(params)+1)
	for k, v := range params {
		out[k] = v
	}
	out[key] = value
	return out
}
