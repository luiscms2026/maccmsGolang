package routediff

import (
	"fmt"
	"strings"
)

// disposition is the resolved treatment of one expected route.
type disposition int

const (
	// dispositionVerify means the route (判定 = 核对) must be mounted.
	dispositionVerify disposition = iota
	// dispositionExcluded means the route is deliberately out of scope
	// (判定 = 排除旧入口 / 仅支付边界) and is not required to be mounted.
	dispositionExcluded
	// dispositionNegative means the route is a recorded negative example (负例):
	// a known gap that must still be reported when not mounted.
	dispositionNegative
	// dispositionUnknown means the 判定 column held no recognized value, so no
	// decision was recorded for this route.
	dispositionUnknown
)

// Missing is one expected route that is absent from the actual registration.
// Negative reports whether it is a recorded negative example (a known,
// explicitly dispositioned gap) as opposed to an unexpected gap.
type Missing struct {
	Entry    Entry
	Negative bool
}

// Result is the three-way route-difference output.
type Result struct {
	// Missing lists expected routes (判定 = 核对) that are not mounted,
	// including recorded negative examples. Never empty when gaps exist —
	// the checker refuses to pass silently.
	Missing []Missing
	// Extra lists actually-registered routes that are absent from the expected
	// inventory.
	Extra []Registered
	// Unhandled lists expected routes whose 判定 is unrecognized and that are
	// also not mounted: no decision (mounted / excluded / negative example)
	// was ever recorded for them.
	Unhandled []Entry
	// Matched is the number of expected routes found in the actual registration.
	Matched int
	// Excluded is the number of expected routes explicitly out of scope.
	Excluded int
	// Negative is the number of recorded negative examples seen.
	Negative int
}

// resolveDisposition maps a raw 判定 value to its resolved treatment, applying
// the negative-example override (a 核对 route whose key is recorded in the
// negatives set becomes a negative example).
func resolveDisposition(raw string, key string, negatives map[string]bool) disposition {
	switch strings.TrimSpace(raw) {
	case "核对":
		if negatives != nil && negatives[key] {
			return dispositionNegative
		}
		return dispositionVerify
	case "排除旧入口", "仅支付边界":
		return dispositionExcluded
	default:
		return dispositionUnknown
	}
}

// mounted reports whether an expected entry is present in the actual
// registration. An ANY or RULE method matches any actual method on the same
// path; a concrete method matches exactly.
func mounted(e Entry, actSet, actPathHas map[string]bool) bool {
	m := normalizeMethod(e.Method)
	p := normalizePath(e.Path)
	if isAnyMethod(m) {
		return actPathHas[p]
	}
	return actSet[m+" "+p]
}

// Check diffs the expected inventory against the actual registration and
// enforces the Q99 invariant that every expected route is mounted, explicitly
// excluded, or a recorded negative example. negatives is the set of negative
// example route keys (as produced by RouteKey); a nil map means none.
//
// The result is deterministic: entries are processed in input order, actual
// routes in input order.
func Check(entries []Entry, actual []Registered, negatives map[string]bool) Result {
	actSet := make(map[string]bool, len(actual))
	actPathHas := make(map[string]bool)
	for _, a := range actual {
		m := normalizeMethod(a.Method)
		p := normalizePath(a.Path)
		actSet[m+" "+p] = true
		actPathHas[p] = true
	}

	// Expected coverage, used to detect 多余 (surplus) actual routes. ANY/RULE
	// expected routes cover every method on their path, so no actually
	// registered method on that path is surplus.
	expSet := make(map[string]bool, len(entries))
	expAnyPath := make(map[string]bool)
	for _, e := range entries {
		m := normalizeMethod(e.Method)
		p := normalizePath(e.Path)
		if isAnyMethod(m) {
			expAnyPath[p] = true
		} else {
			expSet[m+" "+p] = true
		}
	}

	var res Result
	for _, a := range actual {
		m := normalizeMethod(a.Method)
		p := normalizePath(a.Path)
		if expSet[m+" "+p] || expAnyPath[p] {
			continue
		}
		res.Extra = append(res.Extra, Registered{Method: m, Path: p})
	}

	for _, e := range entries {
		key := RouteKey(e.Method, e.Path)
		switch resolveDisposition(e.Disposition, key, negatives) {
		case dispositionExcluded:
			res.Excluded++
		case dispositionNegative:
			res.Negative++
			if mounted(e, actSet, actPathHas) {
				res.Matched++
			} else {
				res.Missing = append(res.Missing, Missing{Entry: e, Negative: true})
			}
		case dispositionVerify:
			if mounted(e, actSet, actPathHas) {
				res.Matched++
			} else {
				res.Missing = append(res.Missing, Missing{Entry: e})
			}
		case dispositionUnknown:
			if mounted(e, actSet, actPathHas) {
				res.Matched++
			} else {
				res.Unhandled = append(res.Unhandled, e)
			}
		}
	}
	return res
}

// UnexpectedGaps returns the missing entries that are not recorded negative
// examples. These are the gaps that break the "mounted or explicitly disposed"
// invariant.
func (r Result) UnexpectedGaps() []Missing {
	var out []Missing
	for _, m := range r.Missing {
		if !m.Negative {
			out = append(out, m)
		}
	}
	return out
}

// Complete reports whether every expected route is mounted or explicitly
// disposed (excluded or a recorded negative example). It returns false when
// any route is unhandled (no decision recorded) or is an unexpected gap.
// Recorded negative examples do not break completeness: they are explicit
// dispositions, and they are still listed in Missing.
//
// Complete deliberately does NOT fail on Extra: the Q99 invariant "每条路由要么
// 已挂载要么有显式处置" is a statement about the expected inventory, not about
// surplus registration. Extra routes (e.g. GVA System/Example infra routes,
// which are not part of the v11 business inventory) are still reported in
// Result.Extra; a caller that needs a strict all-matched result should use
// Clean(), which additionally requires len(Extra) == 0.
func (r Result) Complete() bool {
	return len(r.Unhandled) == 0 && len(r.UnexpectedGaps()) == 0
}

// Clean reports a strict all-matched result: no missing, no extra and no
// unhandled routes. The positive example must satisfy Clean.
func (r Result) Clean() bool {
	return len(r.Missing) == 0 && len(r.Extra) == 0 && len(r.Unhandled) == 0
}

// String renders a one-line summary for logs.
func (r Result) String() string {
	return fmt.Sprintf("matched=%d excluded=%d negative=%d missing=%d extra=%d unhandled=%d",
		r.Matched, r.Excluded, r.Negative, len(r.Missing), len(r.Extra), len(r.Unhandled))
}
