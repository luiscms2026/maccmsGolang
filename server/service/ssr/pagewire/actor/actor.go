// Package actor is the pagewire adapter for the MOD01 actor browsing service
// (server/service/ssr/actorpage): it turns the actorpage.Service into a
// resolve.ContentResolver for the actor detail route, so the integrator can
// slot it into the internal page resolve wiring.
//
// This package is deliberately thin and does NOT touch the shared resolve
// switch, the dependency injection or the cache-licence issuance — those are
// the integrator's (W07) serial-wiring responsibilities, kept out of this
// adapter so it stays a replaceable, testable seam. It only:
//
//   - matches the "actor" detail route (resolve.Route.Kind == "actor");
//   - derives the active language from the request path (the resolve.Service
//     already gated the prefix; this re-derives the tag for the data service);
//   - resolves the trusted request identity and maps it to actorpage.Identity;
//   - delegates to actorpage.Service.Detail and maps its sentinel errors to a
//     resolve verdict (404/403 reject, miss with page, or a real error for the
//     502/503 dependency-unavailable case).
//
// Wiring notes for W07 (integration/modules):
//
//  1. Route: resolve.matchRoute currently only matches the two-segment detail
//     shapes (`/actor/{id}` / `/actor/{id}.html`); the actor list route
//     `/actor` (and `/{lang}/actor`) is not matched and therefore 404s. The
//     integrator must add a list route kind and dispatch it to
//     actorpage.Service.List (a separate small adapter), or extend matchRoute.
//  2. Identity: the internal resolve.Request DTO does not yet carry a
//     user/preview context. The integrator must add it and provide the
//     IdentityResolver below from the authenticated service/member identity —
//     never from browser input alone. A nil IdentityResolver fails closed.
//  3. AccessPolicy: the production detail permission gate (v11
//     UserAccessService::isAllowed + PopedomFilterService) is D08/D01's job.
//     Until it is wired into actorpage.Service (WithAccessPolicy), Detail
//     refuses with dependency_unavailable (503), which is the intended
//     fail-closed behaviour — never a default allow.
//  4. ShowGate: the filtered list verification wall (v11
//     ContentListGateService + VerifyWall) is wired via WithShowGate; until
//     then filtered list requests fail closed with dependency_unavailable.
//  5. SEO/cache licence: the page-level title/description/canonical and the
//     cache-licence issuance are the integrator's seometa/cachewrite wiring;
//     this adapter returns the data page only.
package actor

import (
	"context"
	"errors"
	"net/http"

	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/actorpage"
	"github.com/flipped-aurora/gin-vue-admin/server/service/ssr/resolve"
)

// IdentityResolver resolves a trusted request identity from the resolve
// request context. A nil resolver means "no trusted identity source": Resolve
// then fails closed (returns an error mapped to 502/503) instead of guessing a
// guest, because the detail permission must never default to allow.
type IdentityResolver func(ctx context.Context, req resolve.Request) (actorpage.Identity, error)

// Resolver adapts actorpage.Service to resolve.ContentResolver.
type Resolver struct {
	actor    *actorpage.Service
	identity IdentityResolver
}

// New returns a Resolver. identity may be nil (fail-closed, see IdentityResolver).
func New(actor *actorpage.Service, identity IdentityResolver) *Resolver {
	return &Resolver{actor: actor, identity: identity}
}

// Resolve implements resolve.ContentResolver for the actor detail route. Any
// other route kind is a miss (the shared switch dispatches those elsewhere).
func (r *Resolver) Resolve(ctx context.Context, _ *resolve.Site, route resolve.Route, req resolve.Request) (resolve.Result, error) {
	if route.Kind != "actor" {
		return resolve.Result{Kind: resolve.KindMiss}, nil
	}

	identity := actorpage.Guest
	if r.identity != nil {
		id, err := r.identity(ctx, req)
		if err != nil {
			return resolve.Result{}, err
		}
		identity = id
	} else {
		// No trusted identity source: refuse rather than guess a guest, so a
		// wired permission gate can never be bypassed by a missing identity
		// resolver.
		return resolve.Result{}, errors.New("pagewire/actor: no trusted identity resolver wired")
	}

	data, err := r.actor.Detail(ctx, langFromPath(req.Path), route.ID, identity)
	if err != nil {
		return mapDetailError(err)
	}

	return resolve.Result{
		Kind: resolve.KindMiss,
		Page: buildPage(data),
	}, nil
}

// langFromPath returns the language tag when the first path segment is one of
// the nine v11 tags, else "" (the actorpage default).
func langFromPath(path string) string {
	if len(path) < 2 || path[0] != '/' {
		return ""
	}
	rest := path[1:]
	for i := 0; i < len(rest); i++ {
		if rest[i] == '/' {
			seg := rest[:i]
			if langTags[seg] {
				return seg
			}
			return ""
		}
	}
	if langTags[rest] {
		return rest
	}
	return ""
}

// langTags is the nine v11 language tags recognized in a leading prefix.
var langTags = map[string]bool{
	"zh-Hans": true, "zh-Hant": true, "en": true, "ja": true,
	"ko": true, "de": true, "es": true, "fr": true, "pt": true,
}

// mapDetailError maps actorpage sentinel errors to a resolve verdict. A
// dependency-unavailable (or any other real error) is returned as an error so
// the HTTP boundary maps it to a controlled 502/503, matching the fail-closed
// contract.
func mapDetailError(err error) (resolve.Result, error) {
	switch {
	case errors.Is(err, actorpage.ErrNotFound):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusNotFound}, nil
	case errors.Is(err, actorpage.ErrForbidden):
		return resolve.Result{Kind: resolve.KindReject, Status: http.StatusForbidden}, nil
	default:
		return resolve.Result{}, err
	}
}

// buildPage assembles the resolve.Page for a detail miss. The page-level SEO
// (canonical/description/robots) and the cache licence are the integrator's
// seometa/cachewrite wiring; the title here is the minimal v11
// `{name} - {site_name}` fallback so the page model is never title-less.
func buildPage(data resolve.ActorData) *resolve.Page {
	title := data.SiteName
	if data.Actor != nil {
		if data.Actor.Name != "" {
			title = data.Actor.Name
			if data.SiteName != "" {
				title = data.Actor.Name + " - " + data.SiteName
			}
		}
	}
	return &resolve.Page{
		Template: "actor/detail",
		Title:    title,
		Data:     resolve.PageData{Actors: &data},
	}
}
