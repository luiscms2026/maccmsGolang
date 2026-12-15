// Package permissions implements the D01 authorization slice on top of GVA's
// existing Casbin model. It does not introduce a second authorization system:
// a permission is exactly a GVA Casbin policy pair `(path, method)` and a
// permission set is exactly the set of `p` rules a role (authority) owns. The
// package only reasons about these sets — reading the actor's actual policies
// from Casbin and persisting grants stays with the GVA service layer
// (system.CasbinServiceApp) so the single source of truth is unchanged.
//
// The security rules encoded here mirror v11's admin grant guards:
//
//   - a granted set must be a subset of the actor's own set
//     (admin_auth_grant_exceeds_self),
//   - a target's existing set must not exceed the actor's
//     (admin_target_exceeds_self),
//   - an actor must not change their own set (admin_self_auth_forbidden).
//
// A super-admin is represented by the Wildcard action (v11 auth ["*"]): a set
// containing Wildcard authorizes every action. Everything here is pure and
// deterministic; tests run against synthetic sets only, with no database,
// network or real credentials.
package permissions

import (
	"errors"
	"fmt"
	"sort"

	"github.com/casbin/casbin/v3/util"
)

// Action is a single API permission expressed in GVA Casbin terms: the `obj`
// (path) and `act` (method) of a `p` policy row. The `sub` (authority id) is
// carried by the Set that groups actions, not by the Action itself.
type Action struct {
	Path   string
	Method string
}

// Wildcard is the super-admin marker (v11 auth ["*"]). A Set containing
// Wildcard authorizes every Action.
var Wildcard = Action{Path: "*", Method: "*"}

// IsWildcard reports whether the action is the super-admin marker.
func (a Action) IsWildcard() bool {
	return a.Path == "*" && a.Method == "*"
}

// String renders the action in a stable "METHOD path" form for error output.
func (a Action) String() string {
	return a.Method + " " + a.Path
}

// Machine codes carried by Violation. They match the v11 error strings so the
// HTTP adapter can map them 1:1 to 403 responses.
const (
	CodeGrantExceedsSelf  = "admin_auth_grant_exceeds_self"
	CodeTargetExceedsSelf = "admin_target_exceeds_self"
	CodeSelfAuthForbidden = "admin_self_auth_forbidden"
)

// Violation is a structured authorization-rule failure. Code is one of the
// Code* constants; Actions lists the offending actions (sorted, empty for the
// self-change rule).
type Violation struct {
	Code    string
	Actions []Action
}

func (v *Violation) Error() string {
	if v == nil {
		return "<nil>"
	}
	if len(v.Actions) == 0 {
		return v.Code
	}
	parts := make([]string, len(v.Actions))
	for i, a := range v.Actions {
		parts[i] = a.String()
	}
	return fmt.Sprintf("%s: %v", v.Code, parts)
}

// ViolationCode returns the machine code of a Violation, or "" if err is not
// one. It is the cheap assertion hook for tests and HTTP adapters.
func ViolationCode(err error) string {
	var v *Violation
	if errors.As(err, &v) {
		return v.Code
	}
	return ""
}

// Set is an unordered collection of Actions. The zero value is not usable;
// construct with NewSet.
type Set struct {
	m map[Action]struct{}
}

// NewSet builds a Set from the given actions (duplicates collapse).
func NewSet(actions ...Action) *Set {
	s := &Set{m: make(map[Action]struct{}, len(actions))}
	for _, a := range actions {
		s.m[a] = struct{}{}
	}
	return s
}

// Add inserts an action.
func (s *Set) Add(a Action) {
	if s.m == nil {
		s.m = make(map[Action]struct{})
	}
	s.m[a] = struct{}{}
}

// Contains reports whether the action is present exactly (no wildcard
// expansion).
func (s *Set) Contains(a Action) bool {
	if s == nil || s.m == nil {
		return false
	}
	_, ok := s.m[a]
	return ok
}

// IsWildcard reports whether the set holds the super-admin marker.
func (s *Set) IsWildcard() bool {
	return s.Contains(Wildcard)
}

// Allows reports whether the set authorizes the action, expanding the
// super-admin Wildcard marker.
func (s *Set) Allows(a Action) bool {
	if s == nil {
		return false
	}
	return s.Contains(Wildcard) || s.Contains(a)
}

// AllowsRequest reports whether the set authorizes a concrete request path and
// method, applying GVA's Casbin matcher semantics:
//
//	r.sub == p.sub && keyMatch2(r.obj, p.obj) && r.act == p.act
//
// Unlike Allows (which is exact and powers the grant-subset rules), this is the
// runtime authorization judgment for a restricted admin: a policy path may carry
// keyMatch2 placeholders — a `:var` segment matches any single non-empty path
// segment and a trailing `/*` matches the rest — so an admin holding the coarse
// config.read point (`/admin/config/:scope` GET) authorizes any concrete scope
// path such as `/admin/config/mail` GET, while an admin holding only
// config_scope.mail (`/admin/config/mail` GET+PUT) authorizes the mail scope but
// not `/admin/config/sms`. The method is compared exactly and the super-admin
// Wildcard marker still authorizes everything. This mirrors the keyMatch2 model
// GVA's enforcer already uses (utils/casbin_util.go), so the judgment here never
// diverges from the real enforcer.
func (s *Set) AllowsRequest(path, method string) bool {
	if s == nil {
		return false
	}
	if s.Contains(Wildcard) {
		return true
	}
	for a := range s.m {
		if a.Method == method && util.KeyMatch2(path, a.Path) {
			return true
		}
	}
	return false
}

// Len returns the number of distinct actions.
func (s *Set) Len() int {
	if s == nil {
		return 0
	}
	return len(s.m)
}

// Empty reports whether the set holds no actions.
func (s *Set) Empty() bool {
	return s.Len() == 0
}

// Actions returns the actions in a deterministic (path, then method) order.
func (s *Set) Actions() []Action {
	if s == nil {
		return nil
	}
	out := make([]Action, 0, len(s.m))
	for a := range s.m {
		out = append(out, a)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Method < out[j].Method
	})
	return out
}

// SubsetOf reports whether every action in s is authorized by other (with
// wildcard expansion of other).
func (s *Set) SubsetOf(other *Set) bool {
	if s == nil {
		return true
	}
	for a := range s.m {
		if !other.Allows(a) {
			return false
		}
	}
	return true
}

// Equal reports whether two sets hold exactly the same actions.
func (s *Set) Equal(other *Set) bool {
	if s.Len() != other.Len() {
		return false
	}
	for a := range s.m {
		if !other.Contains(a) {
			return false
		}
	}
	return true
}

// Difference returns the actions present in s but not authorized by other,
// in deterministic order. It is the "what would this grant elevate" list.
func (s *Set) Difference(other *Set) []Action {
	if s == nil {
		return nil
	}
	var out []Action
	for a := range s.m {
		if !other.Allows(a) {
			out = append(out, a)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].Method < out[j].Method
	})
	return out
}

// Clone returns a deep copy sharing no map storage.
func (s *Set) Clone() *Set {
	if s == nil {
		return nil
	}
	c := NewSet()
	for a := range s.m {
		c.m[a] = struct{}{}
	}
	return c
}

// Service applies the D01 permission-grant authorization rules to GVA Casbin
// permission sets. It is a zero-value type with no state.
type Service struct{}

// ValidateGrant enforces that every action being granted is a subset of the
// actor's own permissions. It returns a *Violation with
// CodeGrantExceedsSelf listing the offending actions on failure.
func (Service) ValidateGrant(actor, granted *Set) error {
	if diff := granted.Difference(actor); len(diff) > 0 {
		return &Violation{Code: CodeGrantExceedsSelf, Actions: diff}
	}
	return nil
}

// ValidateTarget enforces that a target role's existing permissions do not
// exceed the actor's. It returns a *Violation with CodeTargetExceedsSelf
// listing the offending actions on failure.
func (Service) ValidateTarget(actor, target *Set) error {
	if diff := target.Difference(actor); len(diff) > 0 {
		return &Violation{Code: CodeTargetExceedsSelf, Actions: diff}
	}
	return nil
}

// ValidateSelfChange enforces that an actor never modifies their own permission
// set. It returns a *Violation with CodeSelfAuthForbidden when actorID equals
// targetID.
func (Service) ValidateSelfChange(actorID, targetID uint) error {
	if actorID == targetID {
		return &Violation{Code: CodeSelfAuthForbidden}
	}
	return nil
}

// ValidateGrantPoints resolves the requested permission-point names to a set of
// actions via the catalog, then enforces the grant-subset rule against the
// actor's own set. It composes the two steps an admin CRUD handler performs
// when a role's auth is submitted as a list of points.
func (s Service) ValidateGrantPoints(catalog *Catalog, actor *Set, points []string) error {
	granted, err := catalog.Resolve(points)
	if err != nil {
		return err
	}
	return s.ValidateGrant(actor, granted)
}
