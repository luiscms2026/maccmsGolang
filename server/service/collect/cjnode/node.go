package cjnode

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/flipped-aurora/gin-vue-admin/server/service/collect/cj"
)

// CustomField mirrors one element of the cj_node.customize_config JSON list
// (v11 assertCustomizeConfig): name is the admin label, en_name is the stable
// program_config map source key, rule is the [内容] cut rule, html_rule is the
// per-line `pattern[|]replacement` regex rule.
type CustomField struct {
	Name     string `json:"name"`
	EnName   string `json:"en_name"`
	Rule     string `json:"rule"`
	HTMLRule string `json:"html_rule"`
}

// ProgramConfig mirrors the cj_node.program_config JSON column (v11
// assertProgramConfig): map is target -> source field name, convert is
// target -> ordered conversion-function names. The play_url target is special:
// its source may be a list<string> (multiple play-source groups, joined by
// CjPublishMapper in list order) instead of a single string.
type ProgramConfig struct {
	// Map values are string (single source) or []string (play_url multi-group).
	Map map[string]any `json:"map"`
	// Convert values are ordered lists of names from AllowedConverts.
	Convert map[string][]string `json:"convert"`
}

// Node is a fully-materialized cj_node row (the stored/admin-facing
// representation, v11 CjNodeService::format).
type Node struct {
	ID               int64
	Name             string
	Mid              int
	SourceCharset    string
	SourceType       int
	URLPage          string
	PagesizeStart    int
	PagesizeEnd      int
	PageBase         string
	ParNum           int
	URLContain       string
	URLExcept        string
	URLStart         string
	URLEnd           string
	TitleRule        string
	TitleHTMLRule    string
	TypeRule         string
	TypeHTMLRule     string
	ContentRule      string
	ContentHTMLRule  string
	ContentPageStart string
	ContentPageEnd   string
	ContentPageRule  int
	ContentPage      int
	ContentNextpage  string
	CollOrder        int
	CustomizeConfig  []CustomField
	ProgramConfig    ProgramConfig
	LastRunAt        string
	CreatedAt        string
	UpdatedAt        string
}

// Page is a paginated node list result.
type Page struct {
	Items []Node
	Total int64
}

// NodeWrite is the create/update payload. A non-nil pointer field is
// "present": it is validated and written. A nil field is "absent": on create it
// receives the documented default, on update it keeps the stored value
// (partial update). This mirrors v11's array_key_exists-based `$data` handling.
type NodeWrite struct {
	Name             *string
	Mid              *int
	SourceCharset    *string
	SourceType       *int
	URLPage          *string
	PagesizeStart    *int
	PagesizeEnd      *int
	PageBase         *string
	ParNum           *int
	URLContain       *string
	URLExcept        *string
	URLStart         *string
	URLEnd           *string
	TitleRule        *string
	TitleHTMLRule    *string
	TypeRule         *string
	TypeHTMLRule     *string
	ContentRule      *string
	ContentHTMLRule  *string
	ContentPageStart *string
	ContentPageEnd   *string
	ContentPageRule  *int
	ContentPage      *int
	ContentNextpage  *string
	CollOrder        *int
	CustomizeConfig  *[]CustomField
	ProgramConfig    *ProgramConfig
}

// NodeStore is the persistence boundary for the cj_node table. A GORM adapter
// implements it in production; MemoryStore backs tests and local dev. The
// adapter owns the surrounding transaction and row lock: v11 wraps every
// create/update/delete in DeadlockRetry + Db::transaction with lock(true) on
// the row, so the read-modify-write for an update must run in one locked
// transaction. DeleteNode also cascades the node's cj_content rows and their
// cj_history fingerprints (v11 CjNodeService::delete).
type NodeStore interface {
	// FindNode returns the raw node row or ErrNotFound.
	FindNode(ctx context.Context, id int64) (*Node, error)
	// InsertNode persists a new node and returns its assigned id. The adapter
	// owns created_at/updated_at.
	InsertNode(ctx context.Context, node Node) (int64, error)
	// UpdateNode writes only the non-nil fields of patch and must return
	// ErrNotFound when the row does not exist. The adapter owns updated_at.
	UpdateNode(ctx context.Context, id int64, patch NodeWrite) error
	// DeleteNode removes the node and cascades its cj_content + cj_history
	// rows, or ErrNotFound when the node does not exist.
	DeleteNode(ctx context.Context, id int64) error
	// ListNode returns rows newest-first (v11 orders by id desc), page is
	// 1-based, and the total count.
	ListNode(ctx context.Context, page, perPage int) ([]Node, int64, error)
}

// NodeService implements the D10 CJ node configuration CRUD slice.
type NodeService struct {
	store NodeStore
}

// NewNodeService returns a NodeService backed by store.
func NewNodeService(store NodeStore) *NodeService { return &NodeService{store: store} }

// List returns the node rows newest-first, paginated.
func (s *NodeService) List(ctx context.Context, page, perPage int) (*Page, error) {
	rows, total, err := s.store.ListNode(ctx, page, perPage)
	if err != nil {
		return nil, err
	}
	items := make([]Node, 0, len(rows))
	for i := range rows {
		items = append(items, *cloneNode(&rows[i]))
	}
	return &Page{Items: items, Total: total}, nil
}

// Detail returns one node or ErrNotFound.
func (s *NodeService) Detail(ctx context.Context, id int64) (*Node, error) {
	node, err := s.store.FindNode(ctx, id)
	if err != nil {
		return nil, err
	}
	return cloneNode(node), nil
}

// Create validates the payload and inserts a new node.
func (s *NodeService) Create(ctx context.Context, w NodeWrite) (*Node, error) {
	node, err := s.persist(ctx, nil, w)
	if err != nil {
		return nil, err
	}
	return cloneNode(node), nil
}

// Update applies a partial update to the node (only present fields are
// written) and returns the updated node.
func (s *NodeService) Update(ctx context.Context, id int64, w NodeWrite) (*Node, error) {
	node, err := s.persist(ctx, &id, w)
	if err != nil {
		return nil, err
	}
	return cloneNode(node), nil
}

// Delete removes the node and cascades its cj_content + cj_history rows, or
// ErrNotFound.
func (s *NodeService) Delete(ctx context.Context, id int64) error {
	return s.store.DeleteNode(ctx, id)
}

// PreviewListPageUrls mirrors v11 CjNodeService::previewListPageUrls: validate
// the source_type/pagesize/par_num/coll_order bounds against the unsaved
// request, run the numbered count boundary, then build the list-page URL set
// offline (no DB read, no network). It reuses cj.BuildListPageURLs.
func (s *NodeService) PreviewListPageUrls(cfg cj.ListPageConfig) ([]string, error) {
	if !cj.IsAllowedSourceType(cfg.SourceType) {
		return nil, fmt.Errorf("%w: source_type not allowed", ErrValidation)
	}
	if cfg.PagesizeStart < 0 || cfg.PagesizeEnd < 0 ||
		cfg.PagesizeStart > cj.PagesizeMax || cfg.PagesizeEnd > cj.PagesizeMax {
		return nil, fmt.Errorf("%w: pagesize_start/end out of range", ErrValidation)
	}
	if cfg.ParNum < 0 || cfg.ParNum > cj.ParNumMax {
		return nil, fmt.Errorf("%w: par_num out of range", ErrValidation)
	}
	if cfg.SourceType == cj.SourceTypeNumbered {
		if err := cj.AssertListPageCount(cfg.PagesizeStart, cfg.PagesizeEnd, cfg.ParNum); err != nil {
			return nil, fmt.Errorf("%w: %v (max %d)", ErrListPagesOverLimit, err, MaxListPages)
		}
	}
	return cj.BuildListPageURLs(cfg), nil
}

// persist implements the v11 CjNodeService::save/persist partial-update
// pipeline. It reads the existing row (for updates), validates every present
// field, runs the MAX_LIST_PAGES boundary only when the patch touches
// source_type/pagesize_start/pagesize_end/par_num, then inserts or writes the
// changed fields only.
func (s *NodeService) persist(ctx context.Context, id *int64, w NodeWrite) (*Node, error) {
	isNew := id == nil

	var existing *Node
	if !isNew {
		var err error
		existing, err = s.store.FindNode(ctx, *id)
		if err != nil {
			return nil, err
		}
	}

	patch := NodeWrite{}

	// name (required on create).
	if w.Name != nil {
		n, err := validateGuardedString(*w.Name, nameMaxLength, true)
		if err != nil {
			return nil, err
		}
		patch.Name = &n
	} else if isNew {
		return nil, fmt.Errorf("%w: name is required", ErrValidation)
	}

	// mid (required on create, allow-list).
	var mid int
	if w.Mid != nil {
		if !isAllowedMid(*w.Mid) {
			return nil, fmt.Errorf("%w: mid must be one of [1,2,12], got %d", ErrValidation, *w.Mid)
		}
		mid = *w.Mid
		m := mid
		patch.Mid = &m
	} else if isNew {
		return nil, fmt.Errorf("%w: mid is required", ErrValidation)
	} else {
		mid = existing.Mid
	}

	// source_charset (default UTF-8 on create).
	if w.SourceCharset != nil {
		v, err := validateGuardedString(*w.SourceCharset, charsetMaxLength, false)
		if err != nil {
			return nil, err
		}
		patch.SourceCharset = &v
	} else if isNew {
		v := "UTF-8"
		patch.SourceCharset = &v
	}

	// source_type (required on create, allow-list).
	var sourceType int
	if w.SourceType != nil {
		if !cj.IsAllowedSourceType(cj.SourceType(*w.SourceType)) {
			return nil, fmt.Errorf("%w: source_type must be one of [1,2,3], got %d", ErrValidation, *w.SourceType)
		}
		sourceType = *w.SourceType
		st := sourceType
		patch.SourceType = &st
	} else if isNew {
		return nil, fmt.Errorf("%w: source_type is required", ErrValidation)
	} else {
		sourceType = existing.SourceType
	}

	// url_page (required on create, long string).
	if w.URLPage != nil {
		v, err := validateLongString(*w.URLPage, true)
		if err != nil {
			return nil, err
		}
		patch.URLPage = &v
	} else if isNew {
		return nil, fmt.Errorf("%w: url_page is required", ErrValidation)
	}

	// pagesize_start (default 1 on create, uint no upper bound on save).
	if w.PagesizeStart != nil {
		if *w.PagesizeStart < 0 {
			return nil, fmt.Errorf("%w: pagesize_start must be a non-negative integer", ErrValidation)
		}
		v := *w.PagesizeStart
		patch.PagesizeStart = &v
	} else if isNew {
		v := 1
		patch.PagesizeStart = &v
	}

	// pagesize_end (default 1 on create).
	if w.PagesizeEnd != nil {
		if *w.PagesizeEnd < 0 {
			return nil, fmt.Errorf("%w: pagesize_end must be a non-negative integer", ErrValidation)
		}
		v := *w.PagesizeEnd
		patch.PagesizeEnd = &v
	} else if isNew {
		v := 1
		patch.PagesizeEnd = &v
	}

	// par_num (default 1, uint <= 255).
	if w.ParNum != nil {
		if *w.ParNum < 0 || *w.ParNum > cj.ParNumMax {
			return nil, fmt.Errorf("%w: par_num must be in [0,%d]", ErrValidation, cj.ParNumMax)
		}
		v := *w.ParNum
		patch.ParNum = &v
	} else if isNew {
		v := 1
		patch.ParNum = &v
	}

	// MAX_LIST_PAGES boundary: only re-checked when the patch touches the
	// range/step/type keys and the effective source_type is numbered (a
	// migrated historical node edited without those keys does not 422).
	effective := effectiveNode(existing, patch, mid, sourceType)
	if patchTouchesRange(w) && effective.SourceType == int(cj.SourceTypeNumbered) {
		if err := cj.AssertListPageCount(effective.PagesizeStart, effective.PagesizeEnd, effective.ParNum); err != nil {
			return nil, fmt.Errorf("%w: %v (max %d)", ErrListPagesOverLimit, err, MaxListPages)
		}
	}

	// page_base (default "" on create).
	if w.PageBase != nil {
		v, err := validateGuardedString(*w.PageBase, urlMaxLength, false)
		if err != nil {
			return nil, err
		}
		patch.PageBase = &v
	} else if isNew {
		v := ""
		patch.PageBase = &v
	}

	// Short cut-rule string fields (default "" on create).
	shortFields := []struct {
		src  *string
		dst  **string
		name string
	}{
		{w.URLContain, &patch.URLContain, "url_contain"},
		{w.URLExcept, &patch.URLExcept, "url_except"},
		{w.URLStart, &patch.URLStart, "url_start"},
		{w.URLEnd, &patch.URLEnd, "url_end"},
		{w.TitleRule, &patch.TitleRule, "title_rule"},
		{w.TypeRule, &patch.TypeRule, "type_rule"},
		{w.ContentRule, &patch.ContentRule, "content_rule"},
		{w.ContentPageStart, &patch.ContentPageStart, "content_page_start"},
		{w.ContentPageEnd, &patch.ContentPageEnd, "content_page_end"},
		{w.ContentNextpage, &patch.ContentNextpage, "content_nextpage"},
	}
	for _, f := range shortFields {
		if f.src != nil {
			v, err := validateGuardedString(*f.src, shortFieldMax, false)
			if err != nil {
				return nil, err
			}
			if err := assertValidCutRule(v); err != nil {
				return nil, err
			}
			*f.dst = &v
		} else if isNew {
			v := ""
			*f.dst = &v
		}
	}

	// Long html-rule string fields (default "" on create).
	htmlFields := []struct {
		src *string
		dst **string
	}{
		{w.TitleHTMLRule, &patch.TitleHTMLRule},
		{w.TypeHTMLRule, &patch.TypeHTMLRule},
		{w.ContentHTMLRule, &patch.ContentHTMLRule},
	}
	for _, f := range htmlFields {
		if f.src != nil {
			v, err := validateLongString(*f.src, false)
			if err != nil {
				return nil, err
			}
			if err := assertValidHTMLRule(v); err != nil {
				return nil, err
			}
			*f.dst = &v
		} else if isNew {
			v := ""
			*f.dst = &v
		}
	}

	// content_page_rule (default 0, uint <= 2).
	if w.ContentPageRule != nil {
		if *w.ContentPageRule < 0 || *w.ContentPageRule > 2 {
			return nil, fmt.Errorf("%w: content_page_rule must be in [0,2]", ErrValidation)
		}
		v := *w.ContentPageRule
		patch.ContentPageRule = &v
	} else if isNew {
		v := 0
		patch.ContentPageRule = &v
	}

	// content_page (default 0, uint <= 1).
	if w.ContentPage != nil {
		if *w.ContentPage < 0 || *w.ContentPage > 1 {
			return nil, fmt.Errorf("%w: content_page must be in [0,1]", ErrValidation)
		}
		v := *w.ContentPage
		patch.ContentPage = &v
	} else if isNew {
		v := 0
		patch.ContentPage = &v
	}

	// coll_order (default 0, uint <= 2).
	if w.CollOrder != nil {
		if *w.CollOrder < 0 || *w.CollOrder > cj.CollOrderMax {
			return nil, fmt.Errorf("%w: coll_order must be in [0,%d]", ErrValidation, cj.CollOrderMax)
		}
		v := *w.CollOrder
		patch.CollOrder = &v
	} else if isNew {
		v := 0
		patch.CollOrder = &v
	}

	// customize_config (default [] on create).
	if w.CustomizeConfig != nil {
		v, err := validateCustomizeConfig(*w.CustomizeConfig)
		if err != nil {
			return nil, err
		}
		patch.CustomizeConfig = &v
	} else if isNew {
		v := []CustomField{}
		patch.CustomizeConfig = &v
	}

	// program_config (default minimal map on create).
	if w.ProgramConfig != nil {
		v, err := validateProgramConfig(w.ProgramConfig)
		if err != nil {
			return nil, err
		}
		patch.ProgramConfig = v
	} else if isNew {
		v := defaultProgramConfig()
		patch.ProgramConfig = &v
	}

	if isNew {
		node := nodeFromPatch(patch)
		newID, err := s.store.InsertNode(ctx, *node)
		if err != nil {
			return nil, err
		}
		return s.store.FindNode(ctx, newID)
	}

	if err := s.store.UpdateNode(ctx, *id, patch); err != nil {
		return nil, err
	}
	return s.store.FindNode(ctx, *id)
}

// defaultProgramConfig mirrors v11's new-node default mapping (name<-title,
// content<-content), so an admin can run without first visiting the program
// config page.
func defaultProgramConfig() ProgramConfig {
	return ProgramConfig{
		Map:     map[string]any{"name": "title", "content": "content"},
		Convert: map[string][]string{},
	}
}

// patchTouchesRange reports whether the payload touches any of the four keys
// that trigger the MAX_LIST_PAGES re-check (v11's `touched` set).
func patchTouchesRange(w NodeWrite) bool {
	return w.SourceType != nil || w.PagesizeStart != nil || w.PagesizeEnd != nil || w.ParNum != nil
}

// effectiveNode merges the existing row (or the create defaults already in
// patch) with the patch to yield the effective source_type/pagesize/par_num
// used by the count boundary. It is only called after mid/source_type have
// been resolved.
func effectiveNode(existing *Node, patch NodeWrite, mid, sourceType int) *Node {
	n := &Node{Mid: mid, SourceType: sourceType, PagesizeStart: 1, PagesizeEnd: 1, ParNum: 1}
	if existing != nil {
		n.PagesizeStart = existing.PagesizeStart
		n.PagesizeEnd = existing.PagesizeEnd
		n.ParNum = existing.ParNum
	}
	if patch.SourceType != nil {
		n.SourceType = *patch.SourceType
	}
	if patch.PagesizeStart != nil {
		n.PagesizeStart = *patch.PagesizeStart
	}
	if patch.PagesizeEnd != nil {
		n.PagesizeEnd = *patch.PagesizeEnd
	}
	if patch.ParNum != nil {
		n.ParNum = *patch.ParNum
	}
	return n
}

// nodeFromPatch materializes a new node from a fully-populated create patch.
func nodeFromPatch(patch NodeWrite) *Node {
	n := &Node{
		Name:             strVal(patch.Name),
		Mid:              intVal(patch.Mid),
		SourceCharset:    strVal(patch.SourceCharset),
		SourceType:       intVal(patch.SourceType),
		URLPage:          strVal(patch.URLPage),
		PagesizeStart:    intVal(patch.PagesizeStart),
		PagesizeEnd:      intVal(patch.PagesizeEnd),
		PageBase:         strVal(patch.PageBase),
		ParNum:           intVal(patch.ParNum),
		URLContain:       strVal(patch.URLContain),
		URLExcept:        strVal(patch.URLExcept),
		URLStart:         strVal(patch.URLStart),
		URLEnd:           strVal(patch.URLEnd),
		TitleRule:        strVal(patch.TitleRule),
		TitleHTMLRule:    strVal(patch.TitleHTMLRule),
		TypeRule:         strVal(patch.TypeRule),
		TypeHTMLRule:     strVal(patch.TypeHTMLRule),
		ContentRule:      strVal(patch.ContentRule),
		ContentHTMLRule:  strVal(patch.ContentHTMLRule),
		ContentPageStart: strVal(patch.ContentPageStart),
		ContentPageEnd:   strVal(patch.ContentPageEnd),
		ContentPageRule:  intVal(patch.ContentPageRule),
		ContentPage:      intVal(patch.ContentPage),
		ContentNextpage:  strVal(patch.ContentNextpage),
		CollOrder:        intVal(patch.CollOrder),
		CustomizeConfig:  customSliceVal(patch.CustomizeConfig),
		ProgramConfig:    programConfigVal(patch.ProgramConfig),
	}
	return n
}

// validateGuardedString mirrors v11 assertGuardedString: trim, require
// non-empty when required, cap rune length, and reject disallowed format
// characters.
func validateGuardedString(value string, maxLen int, required bool) (string, error) {
	v := strings.TrimSpace(value)
	if required && v == "" {
		return "", fmt.Errorf("%w: required string is empty", ErrValidation)
	}
	if utf8.RuneCountInString(v) > maxLen {
		return "", fmt.Errorf("%w: string exceeds %d characters", ErrValidation, maxLen)
	}
	if hasDisallowedChar(v) {
		return "", fmt.Errorf("%w: string contains disallowed format characters", ErrValidation)
	}
	return v, nil
}

// validateLongString mirrors v11 assertLongString: no format-char guard (URL
// templates / regex rules may contain tabs etc.), only the length cap and an
// optional non-empty (trimmed) requirement.
func validateLongString(value string, required bool) (string, error) {
	if required && strings.TrimSpace(value) == "" {
		return "", fmt.Errorf("%w: required string is empty", ErrValidation)
	}
	if utf8.RuneCountInString(value) > maxRuleLength {
		return "", fmt.Errorf("%w: string exceeds %d characters", ErrValidation, maxRuleLength)
	}
	return value, nil
}

// customKeyRe mirrors v11 CUSTOM_KEY_PATTERN: en_name must be ^[a-z][a-z0-9_]{0,29}$.
var customKeyRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,29}$`)

// validateCustomizeConfig mirrors v11 assertCustomizeConfig: at most
// customizeMax fields, each with a guarded name (<=60 required), a unique
// en_name matching CUSTOM_KEY_PATTERN, a guarded rule (<=100) and a long
// html_rule, both passing the cut/html rule validators.
func validateCustomizeConfig(fields []CustomField) ([]CustomField, error) {
	if len(fields) > customizeMax {
		return nil, fmt.Errorf("%w: customize_config exceeds %d fields", ErrValidation, customizeMax)
	}
	seen := make(map[string]struct{}, len(fields))
	out := make([]CustomField, 0, len(fields))
	for _, f := range fields {
		name, err := validateGuardedString(f.Name, nameMaxLength, true)
		if err != nil {
			return nil, err
		}
		rule, err := validateGuardedString(f.Rule, shortFieldMax, false)
		if err != nil {
			return nil, err
		}
		htmlRule, err := validateLongString(f.HTMLRule, false)
		if err != nil {
			return nil, err
		}
		if !customKeyRe.MatchString(f.EnName) {
			return nil, fmt.Errorf("%w: customize_config en_name %q does not match %s", ErrValidation, f.EnName, customKeyRe)
		}
		if _, dup := seen[f.EnName]; dup {
			return nil, fmt.Errorf("%w: duplicate customize_config en_name %q", ErrValidation, f.EnName)
		}
		if err := assertValidCutRule(rule); err != nil {
			return nil, err
		}
		if err := assertValidHTMLRule(htmlRule); err != nil {
			return nil, err
		}
		seen[f.EnName] = struct{}{}
		out = append(out, CustomField{Name: name, EnName: f.EnName, Rule: rule, HTMLRule: htmlRule})
	}
	return out, nil
}

// validateProgramConfig mirrors v11 assertProgramConfig: map/convert keys must
// be valid map targets (mapTargets), map must contain `name` when non-empty,
// play_url may take a list<string>, and convert values must be in
// AllowedConverts.
func validateProgramConfig(pc *ProgramConfig) (*ProgramConfig, error) {
	if pc == nil {
		return defaultProgramConfigPtr(), nil
	}
	norm := &ProgramConfig{Map: map[string]any{}, Convert: map[string][]string{}}

	if pc.Map != nil {
		for target, source := range pc.Map {
			if !isMapTarget(target) {
				return nil, fmt.Errorf("%w: program_config.map target %q is not allowed", ErrProgramConvertInvalid, target)
			}
			if target == "play_url" {
				s, err := validatePlayURLSource(source)
				if err != nil {
					return nil, err
				}
				norm.Map[target] = s
				continue
			}
			str, ok := source.(string)
			if !ok || str == "" {
				return nil, fmt.Errorf("%w: program_config.map source for %q must be a non-empty string", ErrValidation, target)
			}
			norm.Map[target] = str
		}
	}

	if len(norm.Map) != 0 {
		if _, ok := norm.Map["name"]; !ok {
			return nil, fmt.Errorf("%w: program_config.map must contain the name target", ErrValidation)
		}
	}

	if pc.Convert != nil {
		for target, names := range pc.Convert {
			if !isMapTarget(target) {
				return nil, fmt.Errorf("%w: program_config.convert target %q is not allowed", ErrProgramConvertInvalid, target)
			}
			list := make([]string, 0, len(names))
			for _, name := range names {
				if !isAllowedConvert(name) {
					return nil, fmt.Errorf("%w: conversion function %q is not allowed", ErrProgramConvertInvalid, name)
				}
				list = append(list, name)
			}
			norm.Convert[target] = list
		}
	}

	return norm, nil
}

func defaultProgramConfigPtr() *ProgramConfig {
	pc := defaultProgramConfig()
	return &pc
}

// validatePlayURLSource mirrors v11 assertPlayUrlSource: a non-empty string
// (single group) or a non-empty list of non-empty strings (multiple groups,
// capped at maxPlayURLGroups).
func validatePlayURLSource(source any) (any, error) {
	if str, ok := source.(string); ok {
		if str == "" {
			return nil, fmt.Errorf("%w: play_url source is empty", ErrValidation)
		}
		return str, nil
	}
	var list []string
	switch v := source.(type) {
	case []string:
		list = v
	case []any:
		list = make([]string, 0, len(v))
		for _, e := range v {
			s, ok := e.(string)
			if !ok || s == "" {
				return nil, fmt.Errorf("%w: play_url source list contains a non-string element", ErrValidation)
			}
			list = append(list, s)
		}
	default:
		return nil, fmt.Errorf("%w: play_url source must be a string or a list of strings", ErrValidation)
	}
	if len(list) == 0 || len(list) > maxPlayURLGroups {
		return nil, fmt.Errorf("%w: play_url source list size must be in [1,%d]", ErrValidation, maxPlayURLGroups)
	}
	for _, s := range list {
		if s == "" {
			return nil, fmt.Errorf("%w: play_url source list contains an empty string", ErrValidation)
		}
	}
	return append([]string(nil), list...), nil
}

// assertValidCutRule mirrors v11 CjRuleEngine::assertValidCutRule: a cut rule
// is constant text and/or a `[内容]` placeholder — string splitting only, no
// regex risk — so only the length is bounded.
func assertValidCutRule(rule string) error {
	if utf8.RuneCountInString(rule) > maxRuleLength {
		return fmt.Errorf("%w: rule exceeds %d characters", ErrValidation, maxRuleLength)
	}
	return nil
}

// assertValidHTMLRule mirrors v11 CjRuleEngine::assertValidHtmlRule: every
// non-empty line must be `pattern[|]replacement`, and the pattern must compile.
// v11 additionally probes for catastrophic backtracking under a lowered PCRE
// backtrack limit; Go's regexp is RE2 (linear time, no backtracking), so that
// probe is not needed — compilation is the portable check. A pattern that
// compiles in PCRE but not RE2 (backrefs/lookaround) is a documented v11↔Go
// difference for the later rule-engine slice to resolve; this guard only
// rejects what RE2 cannot compile.
func assertValidHTMLRule(rule string) error {
	if rule == "" {
		return nil
	}
	for _, line := range splitLines(rule) {
		if line == "" {
			continue
		}
		idx := strings.Index(line, "[|]")
		if idx < 0 {
			return fmt.Errorf("%w: html rule line %q lacks the [|] separator", ErrValidation, line)
		}
		pattern := line[:idx]
		wrapped := "(?i)" + strings.ReplaceAll(pattern, "/", `\/`)
		if _, err := regexp.Compile(wrapped); err != nil {
			return fmt.Errorf("%w: invalid regex %q: %v", ErrRegexInvalid, pattern, err)
		}
	}
	return nil
}

// splitLines mirrors v11 CjRuleEngine::splitLines: explode on "\n" after
// normalizing "\r\n" to "\n".
func splitLines(text string) []string {
	return strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
}

// hasDisallowedChar mirrors v11 FormatCharGuard::hasDisallowedChar for
// single-line fields: ASCII control chars (0x00-0x1F) and DEL (0x7F), Unicode
// line/paragraph separators U+2028/U+2029, and every Unicode Cf format
// character except ZWNJ (U+200C), ZWJ (U+200D) and soft hyphen (U+00AD).
func hasDisallowedChar(s string) bool {
	for _, r := range s {
		if r <= 0x1F || r == 0x7F {
			return true
		}
		if r == 0x2028 || r == 0x2029 {
			return true
		}
		if r != 0x200C && r != 0x200D && r != 0x00AD && unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}

// cloneNode returns a defensive deep copy of n so stored state is never shared
// with callers.
func cloneNode(n *Node) *Node {
	c := *n
	c.CustomizeConfig = append([]CustomField(nil), n.CustomizeConfig...)
	c.ProgramConfig = cloneProgramConfig(n.ProgramConfig)
	return &c
}

func cloneProgramConfig(pc ProgramConfig) ProgramConfig {
	out := ProgramConfig{Convert: map[string][]string{}}
	if pc.Convert != nil {
		for k, v := range pc.Convert {
			out.Convert[k] = append([]string(nil), v...)
		}
	}
	if pc.Map != nil {
		out.Map = map[string]any{}
		for k, v := range pc.Map {
			switch src := v.(type) {
			case []string:
				out.Map[k] = append([]string(nil), src...)
			default:
				out.Map[k] = v
			}
		}
	}
	return out
}

// applyPatch writes the non-nil fields of patch into n (used by MemoryStore).
func applyPatch(n *Node, patch NodeWrite) {
	if patch.Name != nil {
		n.Name = *patch.Name
	}
	if patch.Mid != nil {
		n.Mid = *patch.Mid
	}
	if patch.SourceCharset != nil {
		n.SourceCharset = *patch.SourceCharset
	}
	if patch.SourceType != nil {
		n.SourceType = *patch.SourceType
	}
	if patch.URLPage != nil {
		n.URLPage = *patch.URLPage
	}
	if patch.PagesizeStart != nil {
		n.PagesizeStart = *patch.PagesizeStart
	}
	if patch.PagesizeEnd != nil {
		n.PagesizeEnd = *patch.PagesizeEnd
	}
	if patch.PageBase != nil {
		n.PageBase = *patch.PageBase
	}
	if patch.ParNum != nil {
		n.ParNum = *patch.ParNum
	}
	if patch.URLContain != nil {
		n.URLContain = *patch.URLContain
	}
	if patch.URLExcept != nil {
		n.URLExcept = *patch.URLExcept
	}
	if patch.URLStart != nil {
		n.URLStart = *patch.URLStart
	}
	if patch.URLEnd != nil {
		n.URLEnd = *patch.URLEnd
	}
	if patch.TitleRule != nil {
		n.TitleRule = *patch.TitleRule
	}
	if patch.TitleHTMLRule != nil {
		n.TitleHTMLRule = *patch.TitleHTMLRule
	}
	if patch.TypeRule != nil {
		n.TypeRule = *patch.TypeRule
	}
	if patch.TypeHTMLRule != nil {
		n.TypeHTMLRule = *patch.TypeHTMLRule
	}
	if patch.ContentRule != nil {
		n.ContentRule = *patch.ContentRule
	}
	if patch.ContentHTMLRule != nil {
		n.ContentHTMLRule = *patch.ContentHTMLRule
	}
	if patch.ContentPageStart != nil {
		n.ContentPageStart = *patch.ContentPageStart
	}
	if patch.ContentPageEnd != nil {
		n.ContentPageEnd = *patch.ContentPageEnd
	}
	if patch.ContentPageRule != nil {
		n.ContentPageRule = *patch.ContentPageRule
	}
	if patch.ContentPage != nil {
		n.ContentPage = *patch.ContentPage
	}
	if patch.ContentNextpage != nil {
		n.ContentNextpage = *patch.ContentNextpage
	}
	if patch.CollOrder != nil {
		n.CollOrder = *patch.CollOrder
	}
	if patch.CustomizeConfig != nil {
		n.CustomizeConfig = append([]CustomField(nil), (*patch.CustomizeConfig)...)
	}
	if patch.ProgramConfig != nil {
		n.ProgramConfig = cloneProgramConfig(*patch.ProgramConfig)
	}
}

// --- pointer helpers (internal) ---

func strVal(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func intVal(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

func customSliceVal(p *[]CustomField) []CustomField {
	if p == nil {
		return []CustomField{}
	}
	return append([]CustomField(nil), (*p)...)
}

func programConfigVal(p *ProgramConfig) ProgramConfig {
	if p == nil {
		return defaultProgramConfig()
	}
	return cloneProgramConfig(*p)
}

// sortNodesDesc is used by MemoryStore.ListNode to order by id desc.
func sortNodesDesc(nodes []Node) {
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].ID > nodes[j].ID })
}
