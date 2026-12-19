package update

import "strings"

// Version comparison for the COMPARABLE subset this slice accepts
// (\A\d+(\.\d+)*(?:[-+._][0-9A-Za-z.+_-]*)?\z). It follows PHP
// version_compare's ordering for dotted numeric components with an optional
// pre-release suffix: numeric components compare numerically, and a version
// carrying a pre-release suffix sorts before the same numeric version without
// one (1.0.0-beta < 1.0.0 < 1.0.1). Full PHP version_compare parity (dev/alpha/
// beta/RC/pl special forms) is the integrator's concern; this subset covers the
// version strings the manifest verifier actually gates.
func compareVersion(a, b string) int {
	acore, asuf := splitVersion(a)
	bcore, bsuf := splitVersion(b)

	ap := strings.Split(acore, ".")
	bp := strings.Split(bcore, ".")
	n := len(ap)
	if len(bp) > n {
		n = len(bp)
	}
	for i := 0; i < n; i++ {
		av, bv := 0, 0
		if i < len(ap) {
			av = atoiOr(ap[i], 0)
		}
		if i < len(bp) {
			bv = atoiOr(bp[i], 0)
		}
		if av < bv {
			return -1
		}
		if av > bv {
			return 1
		}
	}

	// Pre-release suffix ordering: a version with no suffix is newer than the
	// same version with one.
	if asuf == "" && bsuf != "" {
		return 1
	}
	if asuf != "" && bsuf == "" {
		return -1
	}
	switch {
	case asuf < bsuf:
		return -1
	case asuf > bsuf:
		return 1
	default:
		return 0
	}
}

// splitVersion splits a COMPARABLE-pattern version into its numeric core
// (\d+(\.\d+)*) and the trailing suffix (starting with one of [-+._], possibly
// empty).
func splitVersion(v string) (core, suffix string) {
	i := 0
	for i < len(v) {
		c := v[i]
		switch {
		case c >= '0' && c <= '9':
			i++
		case c == '.' && i > 0 && i+1 < len(v) && v[i-1] >= '0' && v[i-1] <= '9' && v[i+1] >= '0' && v[i+1] <= '9':
			i++
		default:
			return v[:i], v[i:]
		}
	}
	return v, ""
}

// atoiOr parses s as a base-10 integer, returning def on any failure.
func atoiOr(s string, def int) int {
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return def
		}
		n = n*10 + int(c-'0')
	}
	return n
}
