package sites

import (
	"context"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/domains"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/seo"
)

// Bind-type allow-list mirroring v11 DomainService::BIND_TYPES and
// DomainResolver's whitelist semantics. The values live in the seo package as
// the single source of truth (seo.BindTypeSite/Mobile/Type/Topic); these local
// aliases keep the CRUD code readable without re-exporting seo.
const (
	bindTypeSite   = seo.BindTypeSite
	bindTypeMobile = seo.BindTypeMobile
	bindTypeType   = seo.BindTypeType
	bindTypeTopic  = seo.BindTypeTopic
)

// sortMax mirrors v11 DomainService::SORT_MAX (domain.sort is unsigned
// smallint, 0-65535).
const sortMax = 65535

// DomainInput carries the writable fields of a `domain` row. Opt fields
// distinguish "absent" from "submitted as null" so Create/Update mirror v11
// DomainService::buildAttributes: absent keys fall back to defaults (create)
// or the stored value (update); explicit null is rejected (422) for every
// field except bind_id when bind_type is site/mobile.
type DomainInput struct {
	Domain   Opt[string]
	BindType Opt[string]
	BindID   Opt[int64]
	Status   Opt[int]
	Sort     Opt[int]
}

// DomainService implements the D05 `domain` table CRUD (05-ssr.md A1).
type DomainService struct {
	store      Store
	invalidate Invalidator
}

// NewDomainService returns a DomainService backed by store. invalidate is the
// whitelist-cache invalidator called after every successful write; a nil
// invalidator means "no cache to invalidate" (safe for tests that only assert
// persistence).
func NewDomainService(store Store, invalidate Invalidator) *DomainService {
	return &DomainService{store: store, invalidate: invalidate}
}

// Create validates and inserts a domain row, mapping a unique-index violation
// on `domain` to ErrDomainDuplicate, then invalidates the whitelist cache.
func (s *DomainService) Create(ctx context.Context, in DomainInput) (*Domain, error) {
	d, err := s.build(ctx, in, nil)
	if err != nil {
		return nil, err
	}
	created, err := s.store.CreateDomain(ctx, d)
	if err != nil {
		return nil, err
	}
	if err := s.invalidateAfter(ctx); err != nil {
		return nil, err
	}
	return created, nil
}

// Update applies a partial change to the domain identified by id, reusing the
// same validation rules as Create, then invalidates the whitelist cache.
func (s *DomainService) Update(ctx context.Context, id int64, in DomainInput) (*Domain, error) {
	existing, err := s.store.FindDomain(ctx, id)
	if err != nil {
		return nil, err
	}
	if existing == nil {
		return nil, ErrNotFound
	}

	d, err := s.build(ctx, in, existing)
	if err != nil {
		return nil, err
	}
	d.ID = id

	updated, err := s.store.UpdateDomain(ctx, d)
	if err != nil {
		return nil, err
	}
	if err := s.invalidateAfter(ctx); err != nil {
		return nil, err
	}
	return updated, nil
}

// Delete physically removes the domain row (no soft delete, v11 B) and
// invalidates the whitelist cache.
func (s *DomainService) Delete(ctx context.Context, id int64) error {
	if err := s.mustExist(ctx, id); err != nil {
		return err
	}
	if err := s.store.DeleteDomain(ctx, id); err != nil {
		return err
	}
	return s.invalidateAfter(ctx)
}

// UpdateStatus sets the domain's status (0/1) and invalidates the whitelist
// cache. Disabled rows drop out of the resolver whitelist.
func (s *DomainService) UpdateStatus(ctx context.Context, id int64, status int) (*Domain, error) {
	if err := s.mustExist(ctx, id); err != nil {
		return nil, err
	}
	if status < 0 || status > 1 {
		return nil, ErrValidationFailed
	}
	existing, err := s.store.FindDomain(ctx, id)
	if err != nil {
		return nil, err
	}
	existing.Status = uint8(status)
	updated, err := s.store.UpdateDomain(ctx, existing)
	if err != nil {
		return nil, err
	}
	if err := s.invalidateAfter(ctx); err != nil {
		return nil, err
	}
	return updated, nil
}

// Get returns the domain row, or ErrNotFound when it does not exist.
func (s *DomainService) Get(ctx context.Context, id int64) (*Domain, error) {
	d, err := s.store.FindDomain(ctx, id)
	if err != nil {
		return nil, err
	}
	if d == nil {
		return nil, ErrNotFound
	}
	return d, nil
}

// List returns a page of domain rows ordered sort ASC, id ASC, plus the total
// row count (v11 DomainService::list).
func (s *DomainService) List(ctx context.Context, page, perPage int) ([]Domain, int64, error) {
	return s.store.ListDomains(ctx, page, perPage)
}

func (s *DomainService) mustExist(ctx context.Context, id int64) error {
	if _, err := s.Get(ctx, id); err != nil {
		return err
	}
	return nil
}

func (s *DomainService) invalidateAfter(ctx context.Context) error {
	if s.invalidate == nil {
		return nil
	}
	return s.invalidate.Invalidate(ctx)
}

// build resolves the input fields against the existing row (nil for create)
// and returns a fully-validated Domain, mirroring v11 DomainService::
// buildAttributes + resolveBindId.
func (s *DomainService) build(ctx context.Context, in DomainInput, existing *Domain) (*Domain, error) {
	domain, err := resolveDomainField(in.Domain, existing, func(ex *Domain) string { return ex.Domain })
	if err != nil {
		return nil, err
	}

	bindType, err := resolveBindTypeField(in.BindType, existing)
	if err != nil {
		return nil, err
	}

	bindID, err := s.resolveBindID(ctx, in.BindID, existing, bindType)
	if err != nil {
		return nil, err
	}

	status, err := resolveStatusField(in.Status, existing)
	if err != nil {
		return nil, err
	}

	sort, err := resolveSortField(in.Sort, existing)
	if err != nil {
		return nil, err
	}

	return &Domain{
		Domain:   domain,
		BindType: bindType,
		BindID:   bindID,
		Status:   uint8(status),
		Sort:     uint16(sort),
	}, nil
}

// resolveDomainField normalizes the submitted domain. Absent falls back to the
// stored value (update) or "" (create → rejected); explicit null is rejected.
func resolveDomainField(opt Opt[string], existing *Domain, stored func(*Domain) string) (string, error) {
	if opt.IsNull() {
		return "", ErrValidationFailed
	}
	raw, ok := opt.Value()
	if !ok {
		if existing != nil {
			raw = stored(existing)
		}
	}
	if raw == "" {
		return "", ErrValidationFailed
	}
	normalized, ok := domains.Normalize(raw)
	if !ok {
		return "", ErrValidationFailed
	}
	return normalized, nil
}

func resolveBindTypeField(opt Opt[string], existing *Domain) (string, error) {
	if opt.IsNull() {
		return "", ErrValidationFailed
	}
	bt, ok := opt.Value()
	if !ok && existing != nil {
		bt = existing.BindType
	}
	switch bt {
	case bindTypeSite, bindTypeMobile, bindTypeType, bindTypeTopic:
		return bt, nil
	default:
		return "", ErrValidationFailed
	}
}

// resolveBindID mirrors v11 DomainService::resolveBindId:
//
//   - bind_type ∈ {site, mobile}: bind_id may be null (default-site alias /
//     WAP) or a positive id that must exist in `site` (else
//     ErrSiteBindTargetNotFound);
//   - bind_type ∈ {type, topic}: bind_id must be a positive id that exists in
//     the corresponding table (else ErrDomainBindTargetNotFound).
//
// The "absent" case resolves to the stored bind_id on update or null on
// create, exactly like v11's `$existing['bind_id'] ?? null`.
func (s *DomainService) resolveBindID(ctx context.Context, opt Opt[int64], existing *Domain, bindType string) (*int64, error) {
	var value *int64
	switch {
	case opt.IsNull():
		value = nil
	case opt.Present():
		v, _ := opt.Value()
		value = &v
	default: // absent
		if existing != nil {
			value = existing.BindID
		}
	}

	if bindType == bindTypeSite || bindType == bindTypeMobile {
		if value == nil {
			return nil, nil
		}
		if *value <= 0 {
			return nil, ErrValidationFailed
		}
		exists, err := s.store.SiteExists(ctx, *value)
		if err != nil {
			return nil, err
		}
		if !exists {
			return nil, ErrSiteBindTargetNotFound
		}
		return value, nil
	}

	if value == nil || *value <= 0 {
		return nil, ErrValidationFailed
	}
	exists, err := s.targetExists(ctx, bindType, *value)
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, ErrDomainBindTargetNotFound
	}
	return value, nil
}

func (s *DomainService) targetExists(ctx context.Context, bindType string, id int64) (bool, error) {
	if bindType == bindTypeType {
		return s.store.TypeExists(ctx, id)
	}
	return s.store.TopicExists(ctx, id)
}

func resolveStatusField(opt Opt[int], existing *Domain) (int, error) {
	if opt.IsNull() {
		return 0, ErrValidationFailed
	}
	v, ok := opt.Value()
	if !ok {
		if existing != nil {
			v = int(existing.Status)
		} else {
			v = 1 // v11 default
		}
	}
	if v < 0 || v > 1 {
		return 0, ErrValidationFailed
	}
	return v, nil
}

func resolveSortField(opt Opt[int], existing *Domain) (int, error) {
	if opt.IsNull() {
		return 0, ErrValidationFailed
	}
	v, ok := opt.Value()
	if !ok {
		if existing != nil {
			v = int(existing.Sort)
		}
		// create default is 0
	}
	if v < 0 || v > sortMax {
		return 0, ErrValidationFailed
	}
	return v, nil
}
