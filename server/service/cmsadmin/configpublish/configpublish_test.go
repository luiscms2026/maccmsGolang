package configpublish

import (
	"context"
	"errors"
	"testing"
)

// TestD01 is the D01 domain entry owned by this package: the config-publish
// side-effect orchestration (01-admin.md E/G06). It runs the acceptance cases —
// template.active change → config domain +1 and default-site page-cache
// invalidation; lang.default change → type-domain invalidation; replay
// idempotent — plus the negative cases (non-cache template keys and non-default
// lang keys must NOT fan out) and the fault-injection cases (a failed bump or
// invalidation is surfaced, not swallowed).
//
// This package is the service slice only (HTTP mounting and the one-line wiring
// into settings.Service.Update belong to the integrator), so the assertions are
// verified at the orchestration boundary via a synthetic MemoryCache.
func TestD01(t *testing.T) {
	t.Run("G06", func(t *testing.T) {
		t.Run("template_active_bumps_config_and_invalidates_default_site", testD01G06TemplateActive)
		t.Run("lang_default_bumps_type", testD01G06LangDefault)
		t.Run("comment_gbook_invalidate_default_site", testD01G06CommentGbook)
		t.Run("replay_idempotent", testD01G06Replay)
		t.Run("negative_template_non_cache_key", testD01G06NegativeTemplateKey)
		t.Run("negative_lang_non_default_key", testD01G06NegativeLangKey)
		t.Run("fault_config_bump_surfaces", testD01G06FaultConfigBump)
		t.Run("fault_invalidate_tag_surfaces", testD01G06FaultInvalidateTag)
	})
}

func testD01G06TemplateActive(t *testing.T) {
	c := NewMemoryCache()
	c.RegisterTag(DomainTag("example.test"), "cmsai:page:example.test|zh|/|home|auth0|tpl1")
	c.RegisterTag(DomainTag("m.example.test"), "cmsai:page:m.example.test|zh|/|home|auth0|tpl1")

	err := AfterWrite(context.Background(), c, Event{
		Scope:              "template",
		ChangedKeys:        []string{"active"},
		DefaultSiteDomains: []string{"example.test", "m.example.test"},
	})
	if err != nil {
		t.Fatalf("AfterWrite: %v", err)
	}

	// config domain version advanced by one.
	if seq, _ := c.BumpSeq(context.Background(), DomainConfig); seq != 1 {
		t.Fatalf("config domain version must be 1 after publish, got %d", seq)
	}
	// type domain untouched by a template publish.
	if seq, _ := c.BumpSeq(context.Background(), DomainType); seq != 0 {
		t.Fatalf("type domain must not be bumped by template publish, got %d", seq)
	}
	// default-site page cache invalidated for both domains (empty tag sets).
	for _, d := range []string{"example.test", "m.example.test"} {
		if n, _ := c.InvalidateTag(context.Background(), DomainTag(d)); n != 0 {
			t.Fatalf("default-site domain %q tag must be empty after invalidation, %d keys left", d, n)
		}
	}
}

func testD01G06LangDefault(t *testing.T) {
	c := NewMemoryCache()

	err := AfterWrite(context.Background(), c, Event{
		Scope:              "lang",
		ChangedKeys:        []string{"default"},
		DefaultSiteDomains: []string{"example.test"},
	})
	if err != nil {
		t.Fatalf("AfterWrite: %v", err)
	}

	if seq, _ := c.BumpSeq(context.Background(), DomainConfig); seq != 1 {
		t.Fatalf("config domain version must be 1, got %d", seq)
	}
	if seq, _ := c.BumpSeq(context.Background(), DomainType); seq != 1 {
		t.Fatalf("type domain version must be 1 after lang.default change, got %d", seq)
	}
	// lang.default does not touch the default-site page cache.
	if n, _ := c.InvalidateTag(context.Background(), DomainTag("example.test")); n != 0 {
		t.Fatalf("lang.default change must not invalidate page cache, %d keys deleted", n)
	}
}

func testD01G06CommentGbook(t *testing.T) {
	for _, scope := range []string{"comment", "gbook"} {
		t.Run(scope, func(t *testing.T) {
			c := NewMemoryCache()
			c.RegisterTag(DomainTag("example.test"), "cmsai:page:example.test|zh|/|detail|auth0|tpl1")

			err := AfterWrite(context.Background(), c, Event{
				Scope:              scope,
				ChangedKeys:        []string{"enabled"},
				DefaultSiteDomains: []string{"example.test"},
			})
			if err != nil {
				t.Fatalf("AfterWrite(%s): %v", scope, err)
			}
			if seq, _ := c.BumpSeq(context.Background(), DomainConfig); seq != 1 {
				t.Fatalf("config domain version must be 1, got %d", seq)
			}
			if n, _ := c.InvalidateTag(context.Background(), DomainTag("example.test")); n != 0 {
				t.Fatalf("%s scope must invalidate default-site page cache, %d keys left", scope, n)
			}
		})
	}
}

func testD01G06Replay(t *testing.T) {
	c := NewMemoryCache()
	c.RegisterTag(DomainTag("example.test"), "cmsai:page:example.test|zh|/|home|auth0|tpl1")

	evt := Event{
		Scope:              "template",
		ChangedKeys:        []string{"mobile_active"},
		DefaultSiteDomains: []string{"example.test"},
	}

	if err := AfterWrite(context.Background(), c, evt); err != nil {
		t.Fatalf("first AfterWrite: %v", err)
	}
	if seq, _ := c.BumpSeq(context.Background(), DomainConfig); seq != 1 {
		t.Fatalf("config version after first write must be 1, got %d", seq)
	}
	// Replaying the same write must not error and must not resurrect stale
	// entries: the version counter is monotonic and invalidating an already
	// empty tag set deletes zero keys.
	if err := AfterWrite(context.Background(), c, evt); err != nil {
		t.Fatalf("replayed AfterWrite: %v", err)
	}
	if seq, _ := c.BumpSeq(context.Background(), DomainConfig); seq != 2 {
		t.Fatalf("config version after replay must be 2 (monotonic), got %d", seq)
	}
	if n, _ := c.InvalidateTag(context.Background(), DomainTag("example.test")); n != 0 {
		t.Fatalf("replay must not leave stale page-cache keys, %d left", n)
	}
}

func testD01G06NegativeTemplateKey(t *testing.T) {
	c := NewMemoryCache()
	c.RegisterTag(DomainTag("example.test"), "cmsai:page:example.test|zh|/|home|auth0|tpl1")

	err := AfterWrite(context.Background(), c, Event{
		Scope:              "template",
		ChangedKeys:        []string{"site_name"},
		DefaultSiteDomains: []string{"example.test"},
	})
	if err != nil {
		t.Fatalf("AfterWrite: %v", err)
	}
	if seq, _ := c.BumpSeq(context.Background(), DomainConfig); seq != 1 {
		t.Fatalf("config domain version must be 1, got %d", seq)
	}
	// A template key that does not change rendering must not invalidate pages.
	if n, _ := c.InvalidateTag(context.Background(), DomainTag("example.test")); n != 1 {
		t.Fatalf("non-cache template key must leave the page cache alone, deleted %d", n)
	}
}

func testD01G06NegativeLangKey(t *testing.T) {
	c := NewMemoryCache()

	err := AfterWrite(context.Background(), c, Event{
		Scope:              "lang",
		ChangedKeys:        []string{"zh_visible"},
		DefaultSiteDomains: []string{"example.test"},
	})
	if err != nil {
		t.Fatalf("AfterWrite: %v", err)
	}
	if seq, _ := c.BumpSeq(context.Background(), DomainConfig); seq != 1 {
		t.Fatalf("config domain version must be 1, got %d", seq)
	}
	if seq, _ := c.BumpSeq(context.Background(), DomainType); seq != 0 {
		t.Fatalf("non-default lang key must not bump type domain, got %d", seq)
	}
}

func testD01G06FaultConfigBump(t *testing.T) {
	c := NewMemoryCache()
	want := errors.New("valkey down")
	c.FailBumpDomain(DomainConfig, want)

	err := AfterWrite(context.Background(), c, Event{
		Scope:              "template",
		ChangedKeys:        []string{"active"},
		DefaultSiteDomains: []string{"example.test"},
	})
	if !errors.Is(err, want) {
		t.Fatalf("config bump failure must surface, got %v", err)
	}
}

func testD01G06FaultInvalidateTag(t *testing.T) {
	c := NewMemoryCache()
	want := errors.New("valkey down")
	c.FailInvalidateTag(DomainTag("example.test"), want)

	err := AfterWrite(context.Background(), c, Event{
		Scope:              "template",
		ChangedKeys:        []string{"active"},
		DefaultSiteDomains: []string{"example.test"},
	})
	if !errors.Is(err, want) {
		t.Fatalf("invalidate-tag failure must surface, got %v", err)
	}
}

func TestAfterWriteNilCache(t *testing.T) {
	err := AfterWrite(context.Background(), nil, Event{Scope: "template", ChangedKeys: []string{"active"}})
	if !errors.Is(err, ErrNilCache) {
		t.Fatalf("nil cache must return ErrNilCache, got %v", err)
	}
}
