package cachebumpshapes

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrNilCache is returned by Bump when the Cache boundary is nil: a bump that
// cannot reach the version counter must never report success (fail-closed).
var ErrNilCache = errors.New("cachebumpshapes: nil cache")

// Cache is the Valkey boundary the command drives. Each domain's version
// counter lives at `cachever:<domain>` (plus the environment key prefix applied
// by the adapter). The surface is deliberately only the bumpDomain write path:
//
//   - SetNX establishes the baseline version 1 for domain only if the key is
//     absent. A "key already exists" outcome (SetNX returned false) is NOT an
//     error for bumpDomain's purposes — the following Incr still advances the
//     version (v11 CacheKey::bumpDomain).
//   - Incr atomically increments domain's version counter and returns the new
//     value.
//
// Both are write paths that must not swallow errors (v11 bumpDomain); a nil
// Cache makes Bump fail closed.
type Cache interface {
	SetNX(ctx context.Context, domain, value string) error
	Incr(ctx context.Context, domain string) (int64, error)
}

// BumpedDomain records one domain's successful bump: the domain and the new
// version the counter advanced to.
type BumpedDomain struct {
	Domain  Domain
	Version int64
}

// Result summarizes one successful bump pass: every registered domain bumped,
// in registration order.
type Result struct {
	Bumped []BumpedDomain
}

// Summary renders the pass as the v11 cache:bump-shapes command output: one
// `<info>` line per bumped domain ("<domain> 域缓存版本号已提升至 v<n>"). The
// schedule.run worker records this text into run.output. It contains exactly
// the domains that were actually bumped, so a partial pass (which can only be
// observed alongside a non-nil Bump error) is never mistaken for a full pass.
func (r Result) Summary() string {
	var b strings.Builder
	for _, d := range r.Bumped {
		fmt.Fprintf(&b, "%s 域缓存版本号已提升至 v%d\n", d.Domain.Name, d.Version)
	}
	return b.String()
}

// BumpShapes implements the cache:bump-shapes command body (v11
// CacheBumpShapes::execute). It bumps every registered domain once, in
// registration order, and returns the pass result.
type BumpShapes struct {
	cache Cache
}

// New returns a BumpShapes backed by cache. A nil cache is a valid constructor
// argument (it fails closed at Bump, never at construction), so wiring can pass
// a not-yet-ready dependency without panicking.
func New(cache Cache) *BumpShapes {
	return &BumpShapes{cache: cache}
}

// Bump bumps every registered domain's cache version counter and returns the
// result. It is fail-closed (v11 CacheKey::bumpDomain is a write path that does
// not swallow errors): the first SetNX/Incr failure stops the pass and is
// returned as a non-nil error, so the command layer maps it to a non-zero exit
// code instead of printing a fake success. Because bumpDomain only advances a
// monotonic counter, a partial pass is safe to re-run: re-executing bumps each
// domain again and continues to completion, never corrupting a domain that was
// already bumped.
func (s *BumpShapes) Bump(ctx context.Context) (Result, error) {
	if s.cache == nil {
		return Result{}, ErrNilCache
	}

	res := Result{}
	for _, d := range domains {
		ver, err := s.bumpDomain(ctx, d.Name)
		if err != nil {
			return res, fmt.Errorf("cache:bump-shapes: bump domain %q: %w", d.Name, err)
		}
		res.Bumped = append(res.Bumped, BumpedDomain{Domain: d, Version: ver})
	}
	return res, nil
}

// bumpDomain reproduces v11 CacheKey::bumpDomain: SETNX establishes the
// baseline 1 (whoever wins is irrelevant — idempotent), then INCR advances the
// counter. SETNX-then-INCR is essential, not a plain INCR: a plain INCR on a
// missing key yields 1, which collides with the "missing key reads as 1"
// baseline and makes the invalidation a no-op on first bump. SETNX first makes
// the first bump move 1 → 2 (or N → N+1 on subsequent bumps), so every bump
// produces a distinct, ≥ 2 version.
func (s *BumpShapes) bumpDomain(ctx context.Context, domain string) (int64, error) {
	if err := s.cache.SetNX(ctx, domain, "1"); err != nil {
		return 0, err
	}
	return s.cache.Incr(ctx, domain)
}
