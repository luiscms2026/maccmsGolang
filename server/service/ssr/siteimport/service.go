package siteimport

import (
	"context"
	"fmt"
	"strings"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/domains"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/sites"
)

// Upload/format limits mirroring v11 SiteImportExportService + Site controller.
const (
	// MaxFileSize is v10 Domain::import()'s upload size ceiling (bytes),
	// carried over by v11 unchanged.
	MaxFileSize = 10_240_000
	// MaxLines is the v11-added per-request line cap (counted after skipping
	// empty/"0" lines, duplicates included).
	MaxLines = 5000

	// ModeReplace (default) is the v10 whole-table-overwrite semantics; v11
	// deletes every site whose site_url does not appear in the file.
	ModeReplace = "replace"
	// ModeMerge only upserts, never deletes unmentioned sites.
	ModeMerge = "merge"

	// AllowedExtension is the upload extension requirement (v10 Domain::import()).
	AllowedExtension = "txt"

	// ExportFilename / ExportContentType are the response metadata the HTTP
	// adapter applies for GET /admin/sites/export.
	ExportFilename    = "mac_domains.txt"
	ExportContentType = "application/octet-stream"
)

// validModes is the mode white-list (SiteImportExportService::VALID_MODES).
var validModes = map[string]bool{ModeReplace: true, ModeMerge: true}

// Row actions (v11 plan() action values).
const (
	ActionCreate   = "create"
	ActionUpdate   = "update"
	ActionConflict = "conflict"
)

// Conflict reasons, exactly the v11 plan() strings.
const (
	reasonSiteURLInvalid        = "site_url_invalid"
	reasonSameDomain            = "site_url_wapurl_same_domain"
	reasonSiteURLDomainOccupied = "site_url_domain_occupied"
	reasonWAPURLDomainOccupied  = "site_wapurl_domain_occupied"
)

// bindTypeSite / bindTypeMobile alias seo's single source of truth (the same
// way the sites package does).
const (
	bindTypeSite   = seo.BindTypeSite
	bindTypeMobile = seo.BindTypeMobile
)

// DomainBinding is one bound-domain row in a Deletion (v11 {domain, bind_type}).
type DomainBinding struct {
	Domain   string `json:"domain"`
	BindType string `json:"bind_type"`
}

// Deletion is a site that replace mode will delete, with its bound domains.
type Deletion struct {
	SiteID  int64           `json:"site_id"`
	Name    string          `json:"name"`
	Domains []DomainBinding `json:"domains"`
}

// Duplicate is a v11 duplicate_lines entry: a later occurrence of the same
// raw site_url (Line is the earlier, surviving occurrence's line number).
type Duplicate struct {
	Line    int    `json:"line"`
	SiteURL string `json:"site_url"`
}

// Row is one preview row (v11 planToPreviewResponse row shape). SiteID is
// null for create/conflict rows and the resolved site id for update rows;
// ConflictReason is null for non-conflict rows (PHP emits null, not "").
type Row struct {
	Line           int     `json:"line"`
	SiteURL        string  `json:"site_url"`
	Action         string  `json:"action"`
	SiteID         *int64  `json:"site_id"`
	ConflictReason *string `json:"conflict_reason"`
}

// PreviewResult is the POST /admin/sites/import/preview payload.
type PreviewResult struct {
	Mode           string      `json:"mode"`
	TotalLines     int         `json:"total_lines"`
	Rows           []Row       `json:"rows"`
	DuplicateLines []Duplicate `json:"duplicate_lines"`
	Deletions      []Deletion  `json:"deletions"`
}

// Conflict is one skipped row in an ImportResult (v11 import() conflicts).
type Conflict struct {
	Line    int    `json:"line"`
	SiteURL string `json:"site_url"`
	Reason  string `json:"reason"`
}

// ImportResult is the POST /admin/sites/import payload.
type ImportResult struct {
	Mode      string     `json:"mode"`
	Created   int        `json:"created"`
	Updated   int        `json:"updated"`
	Skipped   int        `json:"skipped"`
	Conflicts []Conflict `json:"conflicts"`
	Deleted   int        `json:"deleted"`
	Deletions []Deletion `json:"deletions"`
}

// SiteImportExportService implements the D05 site import/export slice
// (05-ssr.md A2), mirroring v11 app/common/service/SiteImportExportService.php
// over the 10-segment text format:
//
//	site_url$site_name$site_keywords$site_description$template_dir$
//	html_dir$ads_dir$map_dir$mob_template_dir$site_wapurl
//
// The service takes the already-read file *content* and a mode, exactly like
// the PHP service; the upload extension/size checks (which need the HTTP
// file object) are expressed through CheckUploadFile, and the "default
// replace" for an absent mode parameter is the controller's concern
// (v11 Site::resolveImportMode). Both are documented so the future HTTP
// adapter can wire them without duplicating the rules.
//
// Known gaps (mirroring sites.SiteService): the template_dir existence check
// (template_invalid) and the post-import SiteResolver / per-site page-cache
// invalidation have no Go counterpart yet — only the domain-whitelist
// invalidator is wired, and only after a successful commit (05-ssr.md B
// "invalidate after commit").
type SiteImportExportService struct {
	store      Store
	invalidate sites.Invalidator
}

// NewSiteImportExportService returns a SiteImportExportService backed by
// store. invalidate is the domain-whitelist invalidator called after a
// non-empty Import (v11 domainResolver->invalidate()); a nil invalidator
// means "no cache to invalidate" (safe for tests that only assert persistence).
func NewSiteImportExportService(store Store, invalidate sites.Invalidator) *SiteImportExportService {
	return &SiteImportExportService{store: store, invalidate: invalidate}
}

// CheckUploadFile enforces the upload shape v11 Site::readImportFile applies
// before reading the file: extension must be "txt" (case-insensitive) and
// size must not exceed MaxFileSize. It returns ErrUploadExtForbidden /
// ErrUploadTooLarge so the HTTP adapter maps them to 422 without duplicating
// the rule.
func CheckUploadFile(extension string, size int64) error {
	if !strings.EqualFold(strings.TrimPrefix(extension, "."), AllowedExtension) {
		return ErrUploadExtForbidden
	}
	if size > MaxFileSize {
		return ErrUploadTooLarge
	}
	return nil
}

// Preview parses and validates content without writing anything. In replace
// mode it also lists the sites (and their bound domains) that would be
// deleted, via computeDeletions — read-only, exactly like the PHP preview.
func (s *SiteImportExportService) Preview(ctx context.Context, content, mode string) (*PreviewResult, error) {
	if err := assertValidMode(mode); err != nil {
		return nil, err
	}
	plan, err := s.plan(ctx, content)
	if err != nil {
		return nil, err
	}

	deletions := []Deletion{}
	if mode == ModeReplace {
		if deletions, err = s.computeDeletions(ctx, s.store, plan.keepSiteIDs); err != nil {
			return nil, err
		}
	}
	return plan.toPreviewResult(mode, deletions), nil
}

// Import applies the batch in a single transaction: per-row upsert (create or
// update) plus, in replace mode, deletion of every existing site not mentioned
// in the file. Conflict rows are skipped without failing the batch; the whole
// request fails only on the line-cap error (plan) or a real write error inside
// the transaction (which rolls back).
func (s *SiteImportExportService) Import(ctx context.Context, content, mode string) (*ImportResult, error) {
	if err := assertValidMode(mode); err != nil {
		return nil, err
	}
	plan, err := s.plan(ctx, content)
	if err != nil {
		return nil, err
	}

	var result *ImportResult
	err = s.store.Transaction(ctx, func(tx Store) error {
		var (
			created     int
			updated     int
			conflicts   []Conflict
			keepSiteIDs = cloneKeepSiteIDs(plan.keepSiteIDs)
		)

		for _, row := range plan.rows {
			if row.action == ActionConflict {
				conflicts = append(conflicts, Conflict{Line: row.line, SiteURL: row.siteURL, Reason: row.conflictReason})
				continue
			}

			var siteID int64
			if row.action == ActionCreate {
				createdSite, err := tx.CreateSite(ctx, row.site)
				if err != nil {
					return err
				}
				siteID = createdSite.ID
				// A site created by this same import is never deleted by its
				// own replace pass.
				keepSiteIDs[siteID] = true
			} else {
				siteID = *row.siteID
				if _, err := tx.UpdateSite(ctx, row.site); err != nil {
					return err
				}
			}

			// applyDomainBinding: only newly created rows get new domain
			// bindings (v11 applyDomainBinding with $isNew / wap_bind_new).
			if row.action == ActionCreate && row.pcDomain != "" {
				if _, err := tx.CreateDomain(ctx, newBoundDomain(row.pcDomain, bindTypeSite, siteID)); err != nil {
					return err
				}
			}
			if row.wapDomain != "" && row.wapBindNew {
				if _, err := tx.CreateDomain(ctx, newBoundDomain(row.wapDomain, bindTypeMobile, siteID)); err != nil {
					return err
				}
			}

			if row.action == ActionCreate {
				created++
			} else {
				updated++
			}
		}

		deletions := []Deletion{}
		if mode == ModeReplace {
			if deletions, err = s.computeDeletions(ctx, tx, keepSiteIDs); err != nil {
				return err
			}
			for _, d := range deletions {
				if err := tx.DeleteSiteAndDomains(ctx, d.SiteID); err != nil {
					return err
				}
			}
		}

		result = &ImportResult{
			Mode:      mode,
			Created:   created,
			Updated:   updated,
			Skipped:   len(conflicts),
			Conflicts: conflicts,
			Deleted:   len(deletions),
			Deletions: deletions,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	// v11 invalidates the domain whitelist after a non-empty import; per
	// 05-ssr.md B the invalidate fires after commit.
	if result.Created > 0 || result.Updated > 0 || result.Deleted > 0 {
		if err := s.invalidateAfter(ctx); err != nil {
			return nil, err
		}
	}
	return result, nil
}

// Export returns the whole `site` table as 10-segment text (one line per
// site, `$`-separated, `\n`-terminated, ordered sort ASC, id ASC — the same
// order as the list page). Sites with no bound PC/WAP domain export empty
// strings for those columns (v11 best-effort fidelity).
func (s *SiteImportExportService) Export(ctx context.Context) (string, error) {
	all, err := s.store.ListSitesAll(ctx)
	if err != nil {
		return "", err
	}

	var b strings.Builder
	for _, site := range all {
		bound, err := s.store.ListBoundDomains(ctx, site.ID)
		if err != nil {
			return "", err
		}
		pc, wap := "", ""
		for _, d := range bound {
			if d.BindType == bindTypeSite && pc == "" {
				pc = d.Domain
			}
			if d.BindType == bindTypeMobile && wap == "" {
				wap = d.Domain
			}
		}

		columns := []string{
			pc,
			site.Name,
			site.Keywords,
			site.Description,
			site.TemplateDir,
			site.HTMLDir,
			site.AdsDir,
			site.MapDir,
			site.MobTemplateDir,
			wap,
		}
		b.WriteString(strings.Join(columns, "$"))
		b.WriteByte('\n')
	}
	return b.String(), nil
}

// plan parses + validates content and decides each line's action, shared by
// Preview and Import so "what the preview shows" is exactly "what Import
// does". Except for the line-cap error it never fails on single-line problems:
// those fold into action=conflict rows (v11 "与 v10 的关键差异" #1/#2).
func (s *SiteImportExportService) plan(ctx context.Context, content string) (*importPlan, error) {
	survivors, duplicates, totalLines := dedupeLines(content)
	if totalLines > MaxLines {
		return nil, fmt.Errorf("%w: lines:%d,max:%d", ErrSiteImportTooManyLines, totalLines, MaxLines)
	}

	rows := make([]planRow, 0, len(survivors))
	keepSiteIDs := make(map[int64]bool)

	for _, entry := range survivors {
		line := entry.line
		cols := entry.cols
		siteURLRaw := entry.siteURL

		pcDomain := ""
		if siteURLRaw != "" {
			normalized, ok := domains.Normalize(siteURLRaw)
			if !ok {
				rows = append(rows, conflictRow(line, siteURLRaw, reasonSiteURLInvalid))
				continue
			}
			pcDomain = normalized
		}

		// site_wapurl: v10 mac_domain_host() normalization, failure degrades
		// silently to "no WAP binding" (not a conflict) — v11 copies verbatim.
		wapDomain := ""
		if wapRaw := colAt(cols, 9); wapRaw != "" {
			if normalized, ok := domains.Normalize(wapRaw); ok {
				wapDomain = normalized
			}
		}

		if pcDomain != "" && wapDomain != "" && pcDomain == wapDomain {
			rows = append(rows, conflictRow(line, siteURLRaw, reasonSameDomain))
			continue
		}

		action, siteID, conflictReason, err := s.resolveSiteAction(ctx, pcDomain)
		if err != nil {
			return nil, err
		}

		// Register "mentioned in the file" as soon as site_url resolves to an
		// existing site — even if the line is later skipped for another reason
		// (v11 keepSiteIds semantics, independent of per-line conflict).
		if siteID != nil {
			keepSiteIDs[*siteID] = true
		}

		if action == ActionConflict {
			rows = append(rows, conflictRow(line, siteURLRaw, conflictReason))
			continue
		}

		wapOK, wapConflictReason, wapBindNew, err := s.resolveWapAction(ctx, wapDomain, siteID)
		if err != nil {
			return nil, err
		}
		if !wapOK {
			rows = append(rows, conflictRow(line, siteURLRaw, wapConflictReason))
			continue
		}

		var existing *sites.Site
		if siteID != nil {
			if existing, err = s.store.FindSite(ctx, *siteID); err != nil {
				return nil, err
			}
		}

		data := importAttrs{
			name:           colAt(cols, 1),
			keywords:       colAt(cols, 2),
			description:    colAt(cols, 3),
			templateDir:    colAt(cols, 4),
			htmlDir:        colAt(cols, 5),
			adsDir:         colAt(cols, 6),
			mapDir:         colAt(cols, 7),
			mobTemplateDir: colAt(cols, 8),
		}

		site, verr := validateImportAttributes(data, existing)
		if verr != nil {
			// Field validation failed → conflict carrying the v11 machine
			// code (validation_failed), skip the line, don't fail the batch.
			rows = append(rows, conflictRow(line, siteURLRaw, Code(verr)))
			continue
		}
		if siteID != nil {
			site.ID = *siteID
		}

		rows = append(rows, planRow{
			line:       line,
			siteURL:    siteURLRaw,
			action:     action,
			siteID:     siteID,
			pcDomain:   pcDomain,
			wapDomain:  wapDomain,
			wapBindNew: wapBindNew,
			site:       site,
		})
	}

	return &importPlan{totalLines: totalLines, rows: rows, duplicates: duplicates, keepSiteIDs: keepSiteIDs}, nil
}

// resolveSiteAction maps a normalized PC domain to create/update/conflict:
// empty or unknown domain → create; bound to a concrete site → update;
// otherwise (default-site alias / type / topic / mobile) → conflict.
func (s *SiteImportExportService) resolveSiteAction(ctx context.Context, pcDomain string) (action string, siteID *int64, conflictReason string, err error) {
	if pcDomain == "" {
		return ActionCreate, nil, "", nil
	}
	d, err := s.store.FindDomainByName(ctx, pcDomain)
	if err != nil {
		return "", nil, "", err
	}
	if d == nil {
		return ActionCreate, nil, "", nil
	}
	if d.BindType == bindTypeSite && d.BindID != nil {
		return ActionUpdate, d.BindID, "", nil
	}
	return ActionConflict, nil, reasonSiteURLDomainOccupied, nil
}

// resolveWapAction returns (ok, conflictReason, bindNew): no WAP domain → ok;
// unknown WAP domain → ok + bindNew (will insert); already bound to the same
// site → ok, no re-bind (round-trip idempotence); otherwise conflict.
func (s *SiteImportExportService) resolveWapAction(ctx context.Context, wapDomain string, siteID *int64) (ok bool, conflictReason string, bindNew bool, err error) {
	if wapDomain == "" {
		return true, "", false, nil
	}
	d, err := s.store.FindDomainByName(ctx, wapDomain)
	if err != nil {
		return false, "", false, err
	}
	if d == nil {
		return true, "", true, nil
	}
	if d.BindType == bindTypeMobile && siteID != nil && d.BindID != nil && *d.BindID == *siteID {
		return true, "", false, nil
	}
	return false, reasonWAPURLDomainOccupied, false, nil
}

// computeDeletions lists every existing site NOT in keepSiteIDs (ordered sort
// ASC, id ASC), each with its bound site/mobile domain rows (bind_type ASC,
// sort ASC, id ASC). Preview shows it; Import executes it inside the
// transaction.
func (s *SiteImportExportService) computeDeletions(ctx context.Context, store Store, keepSiteIDs map[int64]bool) ([]Deletion, error) {
	all, err := store.ListSitesAll(ctx)
	if err != nil {
		return nil, err
	}

	deletions := make([]Deletion, 0)
	for _, site := range all {
		if keepSiteIDs[site.ID] {
			continue
		}
		bound, err := store.ListBoundDomains(ctx, site.ID)
		if err != nil {
			return nil, err
		}
		bindings := make([]DomainBinding, 0, len(bound))
		for _, d := range bound {
			bindings = append(bindings, DomainBinding{Domain: d.Domain, BindType: d.BindType})
		}
		deletions = append(deletions, Deletion{SiteID: site.ID, Name: site.Name, Domains: bindings})
	}
	return deletions, nil
}

func (s *SiteImportExportService) invalidateAfter(ctx context.Context) error {
	if s.invalidate == nil {
		return nil
	}
	return s.invalidate.Invalidate(ctx)
}

// assertValidMode rejects any mode outside {replace, merge} (422).
func assertValidMode(mode string) error {
	if !validModes[mode] {
		return ErrValidationFailed
	}
	return nil
}

// dedupeLines mirrors v11 dedupeLines: skip raw ""/"0" lines (not counted,
// not duplicated); split on `$` after trim(); key survivors by the RAW site_url
// string (later occurrence overwrites the earlier one, v10 dict semantics),
// recording the earlier line number in duplicates. Survivors keep first-
// occurrence order (PHP associative-array iteration).
func dedupeLines(content string) (survivors []rawEntry, duplicates []Duplicate, totalLines int) {
	rawLines := strings.Split(content, "\n")
	index := make(map[string]int)
	for i, raw := range rawLines {
		if raw == "" || raw == "0" {
			continue
		}
		totalLines++
		lineNo := i + 1
		trimmed := strings.Trim(raw, phpTrimChars)
		cols := strings.Split(trimmed, "$")
		siteURL := cols[0]
		if pos, ok := index[siteURL]; ok {
			duplicates = append(duplicates, Duplicate{Line: survivors[pos].line, SiteURL: siteURL})
			survivors[pos] = rawEntry{line: lineNo, siteURL: siteURL, cols: cols}
		} else {
			index[siteURL] = len(survivors)
			survivors = append(survivors, rawEntry{line: lineNo, siteURL: siteURL, cols: cols})
		}
	}
	return survivors, duplicates, totalLines
}

// rawEntry is one surviving (deduplicated) line.
type rawEntry struct {
	line    int
	siteURL string
	cols    []string
}

// planRow is one parsed line's resolved action (preview rows project it).
type planRow struct {
	line           int
	siteURL        string
	action         string
	siteID         *int64
	conflictReason string
	pcDomain       string
	wapDomain      string
	wapBindNew     bool
	site           *sites.Site
}

type importPlan struct {
	totalLines  int
	rows        []planRow
	duplicates  []Duplicate
	keepSiteIDs map[int64]bool
}

func (p *importPlan) toPreviewResult(mode string, deletions []Deletion) *PreviewResult {
	rows := make([]Row, 0, len(p.rows))
	for _, r := range p.rows {
		var reason *string
		if r.action == ActionConflict {
			reason = &r.conflictReason
		}
		rows = append(rows, Row{
			Line:           r.line,
			SiteURL:        r.siteURL,
			Action:         r.action,
			SiteID:         r.siteID,
			ConflictReason: reason,
		})
	}
	return &PreviewResult{
		Mode:           mode,
		TotalLines:     p.totalLines,
		Rows:           rows,
		DuplicateLines: p.duplicates,
		Deletions:      deletions,
	}
}

func conflictRow(line int, siteURL, reason string) planRow {
	return planRow{line: line, siteURL: siteURL, action: ActionConflict, conflictReason: reason}
}

func colAt(cols []string, i int) string {
	if i < len(cols) {
		return cols[i]
	}
	return ""
}

func cloneKeepSiteIDs(m map[int64]bool) map[int64]bool {
	out := make(map[int64]bool, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func newBoundDomain(domain, bindType string, siteID int64) *sites.Domain {
	return &sites.Domain{
		Domain:   domain,
		BindType: bindType,
		BindID:   &siteID,
		Status:   1,
		Sort:     0,
	}
}
